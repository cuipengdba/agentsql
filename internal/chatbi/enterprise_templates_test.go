package chatbi

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func templatePolicyFixture() enterprisePolicy {
	p := testEnterprisePolicy()
	p.Templates = []enterpriseTemplate{{"team", "Team scope", "self", []string{"sales", "orders"}}}
	p.Grants = []enterpriseGrant{
		{SubjectType: "role", SubjectID: "lead", Template: "team"},
		{SubjectType: "user", SubjectID: "1", Template: "team"},
	}
	return p
}

func TestEnterpriseTemplateImpactAndForcedRevalidation(t *testing.T) {
	s, h, a, u, g := enterpriseFixture(t)
	ctx := t.Context()
	policy := templatePolicyFixture()
	p, err := s.Identity.Verify(ctx, u)
	require.NoError(t, err)
	b, err := s.binding(ctx, p, "10")
	require.NoError(t, err)
	type impact struct {
		Changes  []enterpriseChange `json:"changes"`
		Affected int                `json:"affected_users"`
		Digest   string             `json:"digest"`
	}
	preview := func(revision int64, wantUsers int, kinds ...string) enterpriseInput {
		t.Helper()
		in := enterpriseInput{Revision: &revision, Policy: policy}
		reply := enterpriseRequest(t, h, a, "/preview", in, 200)
		var out struct {
			Data impact `json:"data"`
		}
		require.NoError(t, json.Unmarshal(reply.Body.Bytes(), &out))
		require.Equal(t, wantUsers, out.Data.Affected)
		require.NotNil(t, out.Data.Changes)
		actual := []string{}
		for _, c := range out.Data.Changes {
			actual = append(actual, c.Change)
			if c.Change != "added" {
				require.NotEmpty(t, c.Before)
				require.Positive(t, c.BeforeCount)
			}
			if c.Change != "removed" {
				require.NotEmpty(t, c.After)
				require.Positive(t, c.AfterCount)
			}
		}
		require.ElementsMatch(t, kinds, actual)
		require.NotContains(t, reply.Body.String(), "Predicate")
		require.NotContains(t, reply.Body.String(), "employee")
		in.Digest, in.Confirm = out.Data.Digest, true
		return in
	}
	first := preview(0, 2, "added", "added", "added", "added")
	enterpriseRequest(t, h, u, "/commit", first, 401)
	enterpriseRequest(t, h, a, "/commit", first, 200)
	got := accountRequest(t, h, http.MethodGet, enterprisePath, "", a)
	require.Contains(t, got.Body.String(), `"template_id":"team"`)
	require.NotContains(t, got.Body.String(), "Binding")
	preview(1, 0)
	const sql = "SELECT amount FROM public.sales"
	_, err = s.query(ctx, p, b, sql)
	require.NoError(t, err)
	require.Contains(t, g.lastQuery, "employee = 'B'")
	policy.Templates[0].Scope = "department"
	second := preview(1, 2, "changed", "changed", "changed", "changed")
	second.Policy.Templates[0].Scope = "subtree"
	enterpriseRequest(t, h, a, "/commit", second, 409)
	_, err = s.query(ctx, p, b, sql)
	require.NoError(t, err)
	require.Contains(t, g.lastQuery, "employee = 'B'")
	policy.Templates[0].Scope = "department"
	enterpriseRequest(t, h, a, "/commit", preview(1, 2, "changed", "changed", "changed", "changed"), 200)
	_, err = s.query(ctx, p, b, sql)
	require.NoError(t, err)
	require.Contains(t, g.lastQuery, "region = 'east'")
	// Same number of keys and same scope name, different isolated department.
	policy.Members[1].Department = "west"
	enterpriseRequest(t, h, a, "/commit", preview(2, 1, "changed", "changed"), 200)
	_, err = s.query(ctx, p, b, sql)
	require.NoError(t, err)
	require.Contains(t, g.lastQuery, "region = 'west'")
	policy.Grants = policy.Grants[1:]
	enterpriseRequest(t, h, a, "/commit", preview(3, 1, "removed", "removed"), 200)
	_, err = s.query(ctx, p, b, sql)
	require.ErrorIs(t, err, ErrGateway)
	oldClient := testEnterprisePolicy()
	oldRev := int64(4)
	enterpriseRequest(t, h, a, "/preview", enterpriseInput{Revision: &oldRev, Policy: oldClient}, 422)
	state, err := s.Store.enterpriseRead(ctx, "1")
	require.NoError(t, err)
	require.Equal(t, int64(4), state.Revision)
}

func TestEnterpriseTemplateRejectsStaleAndMixedReferences(t *testing.T) {
	for _, mutate := range []func(p *enterprisePolicy){
		func(p *enterprisePolicy) { p.Templates = []enterpriseTemplate{} },
		func(p *enterprisePolicy) { p.Templates = append(p.Templates, p.Templates[0]) },
		func(p *enterprisePolicy) { p.Templates[0].Resources = []string{"sales", "sales"} },
		func(p *enterprisePolicy) { p.Templates[0].Resources = []string{"unlisted"} },
		func(p *enterprisePolicy) { p.Templates[0].Scope = "all" },
		func(p *enterprisePolicy) { p.Resources[1].Owner = "" },
		func(p *enterprisePolicy) { p.Grants[0].Template = "stale" },
		func(p *enterprisePolicy) { p.Grants[0].Scope = "department" },
		func(p *enterprisePolicy) { p.Grants[0].Resources = []string{"sales"} },
	} {
		p := templatePolicyFixture()
		mutate(&p)
		_, err := p.compile()
		require.ErrorIs(t, err, ErrInvalidDataPermission)
	}
}
