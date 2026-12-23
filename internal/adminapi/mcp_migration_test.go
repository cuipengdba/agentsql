package adminapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/cuipengdba/agentsql/internal/rowfilter"
	"github.com/cuipengdba/agentsql/internal/store"
	"github.com/stretchr/testify/require"
)

const migrationFixtureFilter = `mcp_scope_v1:{"tenant_column":"tenant_id","tenant_value":"T01","owner_column":"staff_id","roles":[{"role_id":"sales","scope":"self"},{"role_id":"east","scope":"fixed","column":"region","value":"EAST"}],"users":[{"user_id":"alice","value":"S001","restrict":true},{"user_id":"bob","value":"S002"}]}`

func TestMySQLMCPScopeMigrationReviewRequiresExactEnrollment(t *testing.T) {
	scope, err := rowfilter.ParseMCPScope(migrationFixtureFilter)
	require.NoError(t, err)
	alice := rbac.Principal{UserID: "alice", RoleIDs: []string{"east"}}
	require.Equal(t, "tenant_id = 'T01' AND region = 'EAST' AND staff_id = 'S001'", mcpDisplayScope(scope, alice, "mysql"))
	alice.RoleIDs = append(alice.RoleIDs, "sales")
	require.Equal(t, "DENY", mcpDisplayScope(scope, alice, "mysql"))
	fixture := func() store.MCPScopeSnapshot {
		p := model.Policy{ID: "table", AgentID: "agent", DatasourceID: "source", TenantID: "our", ObjectType: "table", ObjectName: "orders", Action: "allow", Revision: 1}
		column := p
		column.ID, column.ObjectType, column.ObjectName = "column", "column", "app.orders"
		column.RelationBinding = &model.RelationPolicyBinding{ID: "enrollment", PolicyID: column.ID, DatasourceID: p.DatasourceID,
			SchemaName: "app", RelationName: "orders", Status: "healthy", StableObjectID: stringPointerAdmin("mysql:server:1"), CatalogFingerprint: stringPointerAdmin("digest")}
		column.RelationBindingID = &column.RelationBinding.ID
		for n, name := range []string{"id", "tenant_id", "staff_id", "region"} {
			usage := "reference"
			if n == 0 {
				usage = "output"
			}
			column.ColumnPermissions = append(column.ColumnPermissions, model.PolicyColumnPermission{PolicyID: column.ID, RelationEnrollmentID: column.RelationBinding.ID,
				ColumnOrdinal: n + 1, ColumnName: name, ColumnTypeDigest: "digest", Usage: usage, ParentRevision: column.Revision})
		}
		return store.MCPScopeSnapshot{Current: p, Policies: []model.Policy{p, column}, Datasource: model.Datasource{ID: p.DatasourceID, Database: "app", DBType: "mysql"}}
	}
	for _, name := range []string{"orders", "app.orders"} {
		s := fixture()
		s.Current.ObjectName = name
		var review migrationResult
		grant, refs := review.reviewTable(s, migrationFixtureFilter, scope)
		require.Empty(t, review.Issues)
		require.Equal(t, "column", grant.ID)
		require.Equal(t, map[string][]string{"tenant_id": {"T01"}, "staff_id": {"S001", "S002"}, "region": {"EAST"}}, refs)
	}
	for _, corrupt := range []func(*store.MCPScopeSnapshot){
		func(s *store.MCPScopeSnapshot) { s.Current.ObjectName = "elsewhere.orders" },
		func(s *store.MCPScopeSnapshot) { s.Current.ObjectName = "app.*" },
		func(s *store.MCPScopeSnapshot) { s.Current.ObjectName = "Orders" },
		func(s *store.MCPScopeSnapshot) { s.Policies[1].ObjectName = "orders" },
		func(s *store.MCPScopeSnapshot) { s.Policies[1].TenantID = "other" },
		func(s *store.MCPScopeSnapshot) { s.Policies[1].RelationBinding.SchemaName = "other" },
		func(s *store.MCPScopeSnapshot) { s.Policies[1].RelationBinding.Status = "stale" },
		func(s *store.MCPScopeSnapshot) { s.Policies[1].ColumnPermissions[0].Usage = "reference" },
		func(s *store.MCPScopeSnapshot) { s.Policies[1].ColumnPermissions[2].Usage = "output" },
		func(s *store.MCPScopeSnapshot) { s.Policies[1].ColumnPermissions[2].ParentRevision++ },
		func(s *store.MCPScopeSnapshot) { s.Policies[1].ColumnPermissions[3].RelationEnrollmentID = "another" },
		func(s *store.MCPScopeSnapshot) {
			s.Policies = append(s.Policies, model.Policy{ID: "extra", ObjectType: "table", ObjectName: "app.orders", Action: "allow"})
		},
	} {
		s := fixture()
		corrupt(&s)
		var review migrationResult
		grant, _ := review.reviewTable(s, migrationFixtureFilter, scope)
		require.True(t, grant.ID == "" || len(review.Issues) > 0)
	}
}

func TestMCPScopeMigrationPreviewRecomputesEffectivePeople(t *testing.T) {
	actor := rbac.Principal{UserID: "admin", TenantID: "our"}
	s := store.MCPScopeSnapshot{
		Roles: []model.Role{
			{ID: "admin", TenantID: "our", Permissions: rbac.AllPermissions()},
			{ID: "sales", TenantID: "our", Permissions: []string{rbac.PermissionQueryExecute}},
			{ID: "junior", TenantID: "our", ParentIDs: []string{"sales"}},
			{ID: "east", TenantID: "our", Permissions: []string{rbac.PermissionQueryExecute}},
		},
		Assigned: map[string][]string{"admin": {"admin"}, "alice": {"east"}, "bob": {"junior"}, "carol": {"east"}, "other": {}},
	}
	for _, id := range []string{"admin", "alice", "bob", "carol", "other"} {
		s.Users = append(s.Users, model.User{ID: id, TenantID: "our", Status: "active"})
	}
	old := strings.Replace(migrationFixtureFilter, "S002", "S003", 1)
	s.Current.RowFilter = &old
	preview := func(raw string) migrationResult {
		t.Helper()
		next, err := rowfilter.ParseMCPScope(raw)
		require.NoError(t, err)
		var actual migrationResult
		require.NoError(t, actual.reviewPeople(actor, s, next, true))
		return actual
	}
	baseline := preview(migrationFixtureFilter)
	require.Empty(t, baseline.Issues)
	require.Len(t, baseline.Changes, 3)
	require.Contains(t, baseline.Changes[0].After, "S001")
	require.Contains(t, baseline.Changes[0].After, "EAST")
	require.Contains(t, baseline.Changes[1].Before, "S003")
	require.Contains(t, baseline.Changes[1].After, "S002")
	require.Contains(t, baseline.Changes[2].After, "EAST")
	require.NotContains(t, baseline.Changes[2].After, "staff_id")
	require.Contains(t, preview(strings.Replace(migrationFixtureFilter, `"bob"`, `"foreign"`, 1)).Issues, migrationIssue{"invalid_user", "foreign"})
	require.Contains(t, preview(strings.Replace(migrationFixtureFilter, `"east"`, `"unknown"`, 1)).Issues, migrationIssue{"unknown_role", "unknown"})
	s.Assigned["bob"] = []string{"east", "junior"}
	require.Contains(t, preview(migrationFixtureFilter).Issues, migrationIssue{"role_conflict", "bob"})
	s.Assigned["carol"] = []string{"junior"}
	require.Contains(t, preview(migrationFixtureFilter).Issues, migrationIssue{"missing_user_mapping", "carol"})
	s.Assigned["alice"] = nil
	require.Contains(t, preview(migrationFixtureFilter).Issues, migrationIssue{"missing_query_permission", "alice"})
	s.Users[1].Status = "disabled"
	require.Contains(t, preview(migrationFixtureFilter).Issues, migrationIssue{"invalid_user", "alice"})
	s.Assigned["admin"] = []string{"sales"}
	next, err := rowfilter.ParseMCPScope(migrationFixtureFilter)
	require.NoError(t, err)
	require.ErrorIs(t, baseline.reviewPeople(actor, s, next, true), rbac.ErrForbidden)
}

func TestMCPScopeMigrationHTTPDoesNotMutateFromPartialReview(t *testing.T) {
	f := newAdminFixture(t)
	ctx := context.Background()
	p, err := f.store.Policies().Get(ctx, "policy-1")
	require.NoError(t, err)
	etag := policyETag(p.ID, p.Revision)
	call := func(in migrationInput, token, tag string, status int) migrationResult {
		t.Helper()
		data, err := json.Marshal(in)
		require.NoError(t, err)
		r := httptest.NewRequest(http.MethodPost, "/api/v1/policies/"+p.ID+"/mcp-migration", bytes.NewReader(data))
		if token != "" {
			r.Header.Set("Authorization", token)
		}
		if tag != "" {
			r.Header.Set("If-Match", tag)
		}
		r.Header.Set("Content-Type", "application/json")
		out := httptest.NewRecorder()
		f.handler.ServeHTTP(out, r)
		require.Equal(t, status, out.Code, out.Body.String())
		var reply struct {
			Data migrationResult `json:"data"`
		}
		if status == 200 {
			require.Equal(t, "no-store", out.Header().Get("Cache-Control"))
			require.NoError(t, json.Unmarshal(out.Body.Bytes(), &reply))
			require.Empty(t, reply.Data.Digest)
			require.False(t, reply.Data.Ready)
			require.NotNil(t, reply.Data.Changes)
		}
		return reply.Data
	}
	input := migrationInput{Operation: "preview", RowFilter: migrationFixtureFilter}
	call(input, "", etag, 401)
	strategyOnly := taskGrantTestToken(t, f, rbac.DefaultTenantID, "migration-strategy", []string{rbac.PermissionStrategyManage})
	foreign := taskGrantTestToken(t, f, "foreign-tenant", "migration-foreign", rbac.AllPermissions())
	call(input, strategyOnly, etag, 403)
	call(input, foreign, etag, 404)
	call(input, f.adminToken, "", 428)
	call(input, f.adminToken, policyETag(p.ID, p.Revision+1), 412)
	call(input, f.adminToken, policyETag("foreign", p.Revision), 400)
	blocked := call(input, f.adminToken, etag, 200)
	for _, issue := range []migrationIssue{{"agent_unavailable", ""}, {"columns_unavailable", ""}, {"identity_unavailable", ""}, {"unknown_role", "sales"}, {"invalid_user", "alice"}} {
		require.Contains(t, blocked.Issues, issue)
	}
	for _, bad := range []string{"staff = 'alice'", strings.Replace(migrationFixtureFilter, "S002", "S001", 1), strings.Replace(migrationFixtureFilter, `"users":`, `"users":[],"users":`, 1)} {
		res := call(migrationInput{Operation: "preview", RowFilter: bad}, f.adminToken, etag, 200)
		require.Contains(t, res.Issues, migrationIssue{"invalid_scope", ""})
	}
	input.Operation = "apply"
	call(input, f.adminToken, etag, 409)
	input.Digest = strings.Repeat("f", 64)
	call(input, strategyOnly, etag, 403)
	call(input, foreign, etag, 404)
	call(input, f.adminToken, etag, 409)
	input.Operation = "rollback"
	input.RollbackProof = strings.Repeat("f", 64)
	call(input, f.adminToken, etag, 409)
	current, err := f.store.Policies().Get(ctx, p.ID)
	require.NoError(t, err)
	require.Equal(t, p, current)
	require.NotContains(t, f.logs.String(), "S001")
}

func TestMCPScopeMigrationCanonicalReview(t *testing.T) {
	next, err := rowfilter.ParseMCPScope(migrationFixtureFilter)
	require.NoError(t, err)
	next.Users[0], next.Users[1] = next.Users[1], next.Users[0]
	next.Roles[0], next.Roles[1] = next.Roles[1], next.Roles[0]
	manual := strings.Replace(migrationFixtureFilter, `"S002"`, `"S002","restrict":false`, 1)
	require.True(t, sameMigrationScope(manual, next))
	require.Equal(t, "bob", next.Users[0].UserID)
	next.Users[0].Restrict = true
	require.False(t, sameMigrationScope(manual, next))
	for _, body := range []string{
		`{"operation":"preview","operation":"apply"}`,
		`{"operation":"preview","Operation":"apply"}`,
		`{"operation":"preview","digest":null}`,
		`{"operation":"preview","foreign":""}`,
	} {
		require.Error(t, json.Unmarshal([]byte(body), &migrationInput{}))
	}
}

func TestMCPScopeMigrationRecoveryProofIsBoundToScope(t *testing.T) {
	h := Handler{tokenKey: []byte("review-signature-for-test")}
	p := model.Policy{TenantID: "our", ID: "id", AgentID: "agent", DatasourceID: "source", ObjectName: "public.orders"}
	previous := strings.Replace(migrationFixtureFilter, "S001", "S301", 1)
	proof := h.rollbackProof(p, 5, migrationFixtureFilter, previous)
	require.Len(t, proof, 64)
	require.NotEqual(t, proof, h.rollbackProof(p, 6, migrationFixtureFilter, previous))
	require.NotEqual(t, proof, h.rollbackProof(p, 5, migrationFixtureFilter, migrationFixtureFilter))
	require.NotEqual(t, proof, h.rollbackProof(p, 5, previous, previous))
	p.TenantID = "other"
	require.NotEqual(t, proof, h.rollbackProof(p, 5, migrationFixtureFilter, previous))
}
