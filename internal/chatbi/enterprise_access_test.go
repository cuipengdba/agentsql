package chatbi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type enterpriseFixtureGateway struct {
	*fakeGateway
	revision int64
}

func (g *enterpriseFixtureGateway) resolve(_ context.Context, _ Principal, b Binding) (resolvedBinding, error) {
	return resolvedBinding{ID: b.BindingID, Agent: "reader", Datasource: "fixture", Schema: "public", Dialect: "pg", Revision: g.revision}, nil
}

func enterpriseFixture(t *testing.T) (*Service, http.Handler, string, string, *enterpriseFixtureGateway) {
	t.Helper()
	s, h, a, u := adminUsersFixture(t)
	g := &enterpriseFixtureGateway{fakeGateway: s.Gateway.(*fakeGateway), revision: 1}
	g.columns = []Column{
		{"public", "sales", "amount", "numeric"}, {"public", "sales", "region", "text"}, {"public", "sales", "employee", "text"},
		{"public", "orders", "amount", "numeric"}, {"public", "orders", "region", "text"}, {"public", "orders", "employee", "text"},
		{"public", "other", "secret", "text"},
	}
	s.Gateway = g
	p, err := s.Identity.Verify(t.Context(), u)
	require.NoError(t, err)
	b := Binding{Datasource: "10", Workspace: "1", User: p.User.ID, Name: "fixture", Dialect: "pg", BindingID: "member", ConnectorToken: "synthetic-connector", AgentKey: "synthetic-agent"}
	require.NoError(t, s.Store.put(t.Context(), bindingKey(p, b.Datasource), b, 0))
	return s, h, a, u, g
}

func testEnterprisePolicy() enterprisePolicy {
	return enterprisePolicy{
		Departments: []enterpriseDepartment{{"hq", "HQ", ""}, {"east", "East", "hq"}, {"child", "Child", "east"}, {"west", "West", "hq"}},
		Members:     []enterpriseMember{{"1", "hq", "A", []string{}}, {"2", "east", "B", []string{"lead"}}},
		Roles:       []enterpriseRole{{"lead", "Lead"}},
		Resources:   []enterpriseResource{{"sales", "10", "public", "sales", "employee", "region"}, {"orders", "10", "public", "orders", "employee", "region"}},
		Grants:      []enterpriseGrant{{"role", "lead", "subtree", []string{"sales", "orders"}, ""}},
	}
}

const enterprisePath = "/api/v1/enterprise/access"

func enterpriseRequest(t *testing.T, h http.Handler, token, action string, in enterpriseInput, want int) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(in)
	require.NoError(t, err)
	r := accountRequest(t, h, http.MethodPost, enterprisePath+action, string(body), token)
	require.Equal(t, want, r.Code, r.Body.String())
	return r
}
func enterprisePreview(t *testing.T, h http.Handler, token string, revision int64, policy enterprisePolicy) enterpriseInput {
	t.Helper()
	in := enterpriseInput{Revision: &revision, Policy: policy}
	r := enterpriseRequest(t, h, token, "/preview", in, 200)
	require.NotContains(t, r.Body.String(), "synthetic-agent")
	require.NotContains(t, r.Body.String(), "Predicate")
	var envelope struct {
		Data struct {
			Digest    string               `json:"digest"`
			Decisions []enterpriseDecision `json:"decisions"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(r.Body.Bytes(), &envelope))
	require.NotEmpty(t, envelope.Data.Digest)
	compiled, err := policy.compile()
	require.NoError(t, err)
	require.NotNil(t, envelope.Data.Decisions)
	require.Len(t, envelope.Data.Decisions, len(compiled))
	in.Digest = envelope.Data.Digest
	in.Confirm = true
	return in
}

func TestEnterprisePreviewCommitAtomicAndGuarded(t *testing.T) {
	s, h, a, u, _ := enterpriseFixture(t)
	ctx := t.Context()
	p := testEnterprisePolicy()
	for _, token := range []string{"", u} {
		require.Equal(t, 401, accountRequest(t, h, http.MethodGet, enterprisePath, "", token).Code)
		for _, action := range []string{"/preview", "/commit"} {
			enterpriseRequest(t, h, token, action, enterpriseInput{}, 401)
		}
	}
	initial := accountRequest(t, h, http.MethodGet, enterprisePath, "", a)
	require.Equal(t, 200, initial.Code)
	require.JSONEq(t, `{"code":0,"data":{"revision":0,"policy":{"departments":[],"roles":[],"members":[],"resources":[],"grants":[]}},"msg":null}`, initial.Body.String())
	input := enterprisePreview(t, h, a, 0, p)
	empty := input
	empty.Confirm = false
	enterpriseRequest(t, h, a, "/commit", empty, 422)
	changed := input
	changed.Policy = testEnterprisePolicy()
	changed.Policy.Grants[0].Scope = "self"
	enterpriseRequest(t, h, a, "/commit", changed, 409)
	// A failed journal write cannot leave a partial enrollment or grant.
	_, err := s.Store.db.Exec(`CREATE TRIGGER fail_access BEFORE INSERT ON chatbi_objects WHEN NEW.kind='management-audit' BEGIN SELECT RAISE(ABORT,'synthetic'); END`)
	require.NoError(t, err)
	enterpriseRequest(t, h, a, "/commit", input, 503)
	state, err := s.Store.enterpriseRead(ctx, "1")
	require.NoError(t, err)
	require.Nil(t, state)
	_, err = s.Store.db.Exec("DROP TRIGGER fail_access")
	require.NoError(t, err)
	saved := enterpriseRequest(t, h, a, "/commit", input, 200)
	require.Contains(t, saved.Body.String(), `"revision":1`)
	enterpriseRequest(t, h, a, "/commit", input, 409)
	state, err = s.Store.enterpriseRead(ctx, "1")
	require.NoError(t, err)
	require.Len(t, state.Rules, 2)
	raw, err := s.Store.list(ctx, "management-audit", "system", "system")
	require.NoError(t, err)
	require.Contains(t, string(raw[len(raw)-1]), "enterprise-access.commit")
	require.NotContains(t, string(raw[len(raw)-1]), "employee")
	other, err := s.Store.enterpriseRead(ctx, "2")
	require.NoError(t, err)
	require.Nil(t, other)
	require.NoError(t, s.Store.delete(ctx, enterpriseKeyFor("1", "enterprise-access"), 1))
	_, err = s.dataPermissionSnapshot(ctx, "1")
	require.ErrorIs(t, err, ErrGateway)
}

func TestEnterpriseSubjectScopeAndInvalidBatches(t *testing.T) {
	p := testEnterprisePolicy()
	p.Members = append(p.Members, enterpriseMember{"3", "child", "C", nil}, enterpriseMember{"4", "west", "D", nil})
	for _, tc := range []struct {
		kind, id, scope string
		users           []ID
		first           string
	}{
		{"user", "2", "self", []ID{"2"}, `"employee" = 'B'`},
		{"role", "lead", "subtree", []ID{"2"}, `"region" = 'child' OR "region" = 'east'`},
		{"department", "east", "department", []ID{"2"}, `"region" = 'east'`},
		{"subtree", "east", "self", []ID{"2", "3"}, `"employee" = 'B'`},
	} {
		p.Grants = []enterpriseGrant{{tc.kind, tc.id, tc.scope, []string{"sales"}, ""}}
		rules, err := p.compile()
		require.NoError(t, err)
		require.Len(t, rules, len(tc.users))
		require.Equal(t, tc.first, rules[0].Predicate)
		for i, u := range tc.users {
			require.Equal(t, u, rules[i].Decision.User)
		}
	}
	for _, change := range []func(*enterprisePolicy){
		func(q *enterprisePolicy) { q.Departments[0].Parent = "child" },
		func(q *enterprisePolicy) { q.Departments[0].Parent = "unknown" },
		func(q *enterprisePolicy) { q.Members[0].Roles = []string{"invalid"} },
		func(q *enterprisePolicy) { q.Members[0].Person = q.Members[1].Person },
		func(q *enterprisePolicy) { q.Members[1].Person = "x'" },
		func(q *enterprisePolicy) { q.Resources[0].Department = "region x" },
		func(q *enterprisePolicy) { q.Grants[0].Resources = []string{"sales", "missing"} },
		func(q *enterprisePolicy) {
			q.Grants = append(q.Grants, enterpriseGrant{"user", "2", "self", []string{"sales"}, ""})
		},
		func(q *enterprisePolicy) { q.Grants[0].Scope = "all" },
		func(q *enterprisePolicy) { q.Grants[0].SubjectType = "unknown" },
	} {
		q := testEnterprisePolicy()
		change(&q)
		_, err := q.compile()
		require.ErrorIs(t, err, ErrInvalidDataPermission)
	}
}

func TestEnterpriseQueryFencesAndUnlistedSources(t *testing.T) {
	s, h, a, u, g := enterpriseFixture(t)
	ctx := t.Context()
	policy := testEnterprisePolicy()
	p, err := s.Identity.Verify(ctx, u)
	require.NoError(t, err)
	b, err := s.binding(ctx, p, "10")
	require.NoError(t, err)
	alias := b
	alias.Datasource = "11"
	require.NoError(t, s.Store.put(ctx, bindingKey(p, "11"), alias, 0))
	input := enterprisePreview(t, h, a, 0, policy)
	enterpriseRequest(t, h, a, "/commit", input, 200)
	col, err := s.schema(ctx, p, b)
	require.NoError(t, err)
	require.Len(t, col, 6)
	admin, err := s.Identity.Verify(ctx, a)
	require.NoError(t, err)
	_, err = s.binding(ctx, admin, "10")
	require.ErrorIs(t, err, ErrGateway)
	require.Contains(t, accountRequest(t, h, http.MethodGet, "/api/v1/datasource/list", "", a).Body.String(), `"data":[]`)
	_, err = s.binding(ctx, p, "11")
	require.ErrorIs(t, err, ErrGateway)
	for _, query := range []string{"SELECT secret FROM public.other", "SELECT amount FROM sales", "SELECT amount FROM public.sales JOIN public.orders USING (employee)", "WITH x AS (SELECT * FROM public.sales) SELECT * FROM x"} {
		_, err = s.query(ctx, p, b, query)
		require.ErrorIs(t, err, ErrGateway)
	}
	require.Zero(t, g.queries)
	const sql = "SELECT amount FROM public.sales WHERE amount > 11 OR amount < 5"
	_, err = s.query(ctx, p, b, sql)
	require.NoError(t, err)
	require.Contains(t, g.lastQuery, "(amount > 11 OR amount < 5) AND (region = 'child' OR region = 'east')")
	_, err = s.query(ctx, p, b, "SELECT amount FROM public.orders")
	require.NoError(t, err)
	require.Equal(t, 2, g.queries)
	g.revision++
	_, err = s.query(ctx, p, b, sql)
	require.ErrorIs(t, err, ErrGateway)
	g.revision--
	g.columns[1].DataType = "integer"
	_, err = s.query(ctx, p, b, sql)
	require.ErrorIs(t, err, ErrGateway)
	g.columns[1].DataType = "text"
	require.Equal(t, 2, g.queries)
	policy.Grants = []enterpriseGrant{}
	revoke := enterprisePreview(t, h, a, 1, policy)
	g.afterQuery = func() { enterpriseRequest(t, h, a, "/commit", revoke, 200) }
	data, err := s.query(ctx, p, b, sql)
	require.ErrorIs(t, err, ErrGateway)
	require.Empty(t, data.Data)
	require.Equal(t, 3, g.queries)
	_, err = s.query(ctx, p, b, sql)
	require.ErrorIs(t, err, ErrGateway)
	require.Equal(t, 3, g.queries)
	g.afterQuery = nil
	restore := enterprisePreview(t, h, a, 2, testEnterprisePolicy())
	enterpriseRequest(t, h, a, "/commit", restore, 200)
	require.NoError(t, s.Store.put(ctx, bindingKey(p, b.Datasource), b, 1))
	_, err = s.query(ctx, p, b, sql)
	require.ErrorIs(t, err, ErrGateway)
	require.Equal(t, 3, g.queries)
}

func TestEnterpriseFullAskLegacyIntersectionAndRevocation(t *testing.T) {
	s, h, a, u, g := enterpriseFixture(t)
	ctx := t.Context()
	policy := testEnterprisePolicy()
	policy.Grants = []enterpriseGrant{{"user", "2", "self", []string{"sales"}, ""}}
	legacy := testActiveRowPermission(t, "east")
	legacy.Users = []int64{2}
	require.NoError(t, s.Store.put(ctx, permissionRuleKey("1", legacy.ID), legacy, 0))
	enterpriseRequest(t, h, a, "/commit", enterprisePreview(t, h, a, 0, policy), 200)
	p, err := s.Identity.Verify(ctx, u)
	require.NoError(t, err)
	s.Model = &historyModel{}
	chat, err := s.Start(ctx, p, "10", "sales", 0)
	require.NoError(t, err)
	check := func(c context.Context) error { return s.live(c, p) }
	record, err := s.Ask(ctx, p, chat.ID, "sales", check, nil)
	require.NoError(t, err)
	require.NotNil(t, record.Data)
	require.True(t, strings.Contains(g.lastQuery, "region = 'east'") && strings.Contains(g.lastQuery, "employee = 'B'"), g.lastQuery)
	before := accountRequest(t, h, "GET", "/api/v1/chat/"+string(chat.ID)+"/with_data", "", u)
	require.Equal(t, 200, before.Code)
	require.Contains(t, before.Body.String(), "SELECT amount")
	policy.Grants = []enterpriseGrant{}
	enterpriseRequest(t, h, a, "/commit", enterprisePreview(t, h, a, 1, policy), 200)
	after := accountRequest(t, h, "GET", "/api/v1/chat/"+string(chat.ID)+"/with_data", "", u)
	require.NotContains(t, after.Body.String(), "SELECT amount")
	require.NotContains(t, after.Body.String(), `"amount":"123"`)
	policy.Grants = []enterpriseGrant{{"user", "2", "self", []string{"sales"}, ""}}
	enterpriseRequest(t, h, a, "/commit", enterprisePreview(t, h, a, 2, policy), 200)
	again := accountRequest(t, h, "GET", "/api/v1/chat/"+string(chat.ID)+"/with_data", "", u)
	require.NotContains(t, again.Body.String(), "SELECT amount")
	require.NotContains(t, again.Body.String(), `"amount":"123"`)
}

func TestEnterpriseModelTimeRevocationBlocksExecution(t *testing.T) {
	s, h, a, u, g := enterpriseFixture(t)
	ctx := t.Context()
	policy := testEnterprisePolicy()
	enterpriseRequest(t, h, a, "/commit", enterprisePreview(t, h, a, 0, policy), 200)
	p, err := s.Identity.Verify(ctx, u)
	require.NoError(t, err)
	chat, err := s.Start(ctx, p, "10", "sales", 0)
	require.NoError(t, err)
	policy.Grants = []enterpriseGrant{}
	revoke := enterprisePreview(t, h, a, 1, policy)
	s.Model = &fakeModel{after: func() { enterpriseRequest(t, h, a, "/commit", revoke, 200) }}
	record, err := s.Ask(ctx, p, chat.ID, "show sales", func(c context.Context) error { return s.live(c, p) }, nil)
	require.Error(t, err)
	require.Empty(t, record.SQL)
	require.Nil(t, record.Data)
	require.Zero(t, g.queries)
	require.Equal(t, 403, accountRequest(t, h, "POST", "/api/v1/datasource/parseExcel", "", a).Code)
}

func TestEnterpriseDirectoryAndProofAreBoundToCurrentIdentity(t *testing.T) {
	s, h, a, u, g := enterpriseFixture(t)
	ctx := t.Context()
	policy := testEnterprisePolicy()
	proposal := enterprisePreview(t, h, a, 0, policy)
	p, err := s.Identity.Verify(ctx, u)
	require.NoError(t, err)
	member, rev, err := s.Store.User(ctx, p.User.ID)
	require.NoError(t, err)
	member.Name = "New staff member"
	member.AuthRevision++
	require.NoError(t, s.Store.put(ctx, userKey(p.User.ID), member, rev))
	enterpriseRequest(t, h, a, "/commit", proposal, 409)
	enterpriseRequest(t, h, a, "/commit", enterprisePreview(t, h, a, 0, policy), 200)
	member, rev, err = s.Store.User(ctx, p.User.ID)
	require.NoError(t, err)
	member.AuthRevision++
	require.NoError(t, s.Store.put(ctx, userKey(p.User.ID), member, rev))
	p.User = member
	_, err = s.binding(ctx, p, "10")
	require.ErrorIs(t, err, ErrGateway)
	require.Zero(t, g.queries)
}
