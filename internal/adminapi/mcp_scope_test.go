package adminapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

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
