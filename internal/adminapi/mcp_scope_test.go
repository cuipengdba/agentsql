package adminapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/stretchr/testify/require"
)

func TestMySQLMCPScopePreflightDoesNotAuthorizeOffline(t *testing.T) {
	f := newAdminFixture(t)
	ctx := context.Background()
	a := f.agent
	a.Level = "readonly"
	_, err := f.store.Agents().Update(ctx, a)
	require.NoError(t, err)
	ds, err := f.store.Datasources().Create(ctx, model.Datasource{ID: "scope-db", Name: "Scope", DBType: "mysql",
		Host: "127.0.0.1", Port: 3306, Database: "app", Username: "reader", ConnLimit: 2, StmtTimeoutMS: 5000, RowLimit: 100}, "synthetic-password")
	require.NoError(t, err)
	input := policyInput{ID: "scope-table", AgentID: a.ID, DatasourceID: ds.ID, ObjectType: "table", ObjectName: "orders", Action: "allow", RowFilter: stringPointerAdmin(migrationFixtureFilter)}
	payload, err := json.Marshal(input)
	require.NoError(t, err)
	code, _ := f.request(http.MethodPost, "/api/v1/policies", f.adminToken, string(payload))
	require.Equal(t, 422, code, "editing a MySQL scope requires live column enrollment")
	// A previously stored policy can still be inspected while B2 is offline.
	_, err = f.store.Policies().Create(ctx, policyFromInput(input))
	require.NoError(t, err)
	preflight := func(name string) string {
		t.Helper()
		payload, err := json.Marshal(policyPreflightInput{AgentID: a.ID, DatasourceID: ds.ID, SQL: "SELECT id FROM " + name + " LIMIT 10"})
		require.NoError(t, err)
		code, raw := f.request(http.MethodPost, "/api/v1/policies/preflight", f.adminToken, string(payload))
		require.Equal(t, 200, code)
		require.NotContains(t, raw, "S001")
		require.Contains(t, raw, `"live_check":true`)
		return raw
	}
	require.Contains(t, preflight("orders"), `"decision":"deny"`, "missing column policy")
	column := model.Policy{ID: "scope-column", AgentID: a.ID, DatasourceID: ds.ID, ObjectType: "column",
		ObjectName: "app.orders", Action: "allow", Columns: stringPointerAdmin("id,tenant_id,staff_id,region")}
	_, err = f.store.Policies().Create(ctx, column)
	require.NoError(t, err)
	for _, name := range []string{"orders", "app.orders"} {
		raw := preflight(name)
		require.Contains(t, raw, `"decision":"unknown"`)
		require.Contains(t, raw, `"allow_policy_ids":["scope-table"]`)
	}
	require.Contains(t, preflight("other.orders"), `"decision":"deny"`)
	column.ID = "scope-duplicate"
	_, err = f.store.Policies().Create(ctx, column)
	require.NoError(t, err)
	require.Contains(t, preflight("orders"), `"decision":"deny"`, "duplicate column policies")
}

func TestAdminMCPScopeProtectsExistingPolicy(t *testing.T) {
	f := newAdminFixture(t)
	ctx := context.Background()
	const id = "policy-1"
	const path = "/api/v1/policies/" + id
	scope := `mcp_scope_v1:{"tenant_column":"company","tenant_value":"ACME","owner_column":"owner_id","roles":[],"users":[]}`
	input := policyInput{AgentID: f.agent.ID, DatasourceID: f.datasource.ID, ObjectType: "table", ObjectName: "public.customers", Action: "allow", RowFilter: &scope}
	put := func(revision int64, want int) {
		t.Helper()
		data, err := json.Marshal(input)
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPut, path, strings.NewReader(string(data)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", f.adminToken)
		req.Header.Set("If-Match", policyETag(id, revision))
		res := httptest.NewRecorder()
		f.handler.ServeHTTP(res, req)
		require.Equal(t, want, res.Code, res.Body.String())
	}
	stored, err := f.store.Policies().Get(ctx, id)
	require.NoError(t, err)
	rev := stored.Revision
	put(rev, 422) // dml
	agent := f.agent
	agent.Level = "readonly"
	_, err = f.store.Agents().Update(ctx, agent)
	require.NoError(t, err)
	put(rev, 200)
	put(rev, 412)
	current, err := f.store.Policies().Get(ctx, id)
	require.NoError(t, err)
	require.Equal(t, scope, *current.RowFilter)
	input.ObjectName = "app.other"
	put(current.Revision, 409)
	input.ObjectName = current.ObjectName
	input.RowFilter = nil
	put(current.Revision, 409)
	static := "id = 1"
	input.RowFilter = &static
	put(current.Revision, 409)
	malformed := scope + " []"
	input.RowFilter = &malformed
	put(current.Revision, 422)
	saved, err := f.store.Policies().Get(ctx, id)
	require.NoError(t, err)
	require.Equal(t, current.Revision, saved.Revision)
	require.Equal(t, scope, *saved.RowFilter)
	require.NotContains(t, f.logs.String(), "ACME")
}
