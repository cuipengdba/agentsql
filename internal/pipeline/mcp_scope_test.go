package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	executor "github.com/cuipengdba/agentsql/internal/authorizedexecute"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/stretchr/testify/require"
)

func TestMySQLScopePreflightResolvesOnlyTheDedicatedTable(t *testing.T) {
	scope := "mcp_scope_v1:{}"
	table := model.Policy{ObjectName: "orders", ObjectType: "table", Action: "allow", RowFilter: &scope}
	column := model.Policy{ObjectName: "app.orders", ObjectType: "column", Action: "allow"}
	rows := []model.Policy{column, table}
	normalized, ok := MySQLScopePreflight(rows, "app")
	require.True(t, ok)
	require.Equal(t, "app.orders", normalized[1].ObjectName)
	require.Equal(t, "orders", rows[1].ObjectName)
	other, denied := column, column
	other.ObjectName = "another.orders"
	denied.Action = "deny"
	for _, bad := range [][]model.Policy{{table}, {table, table}, {table, other}, {table, denied}, {column, column}, {table, column, column}} {
		_, ok = MySQLScopePreflight(bad, "app")
		require.False(t, ok)
	}
}

func TestMCPScopeSnapshotAndLiveFence(t *testing.T) {
	raw := `mcp_scope_v1:{"tenant_column":"tenant","tenant_value":"ACME","owner_column":"owner","roles":[{"role_id":"staff","scope":"self"}],"users":[{"user_id":"a","value":"E1"},{"user_id":"b","value":"E2"}]}`
	agent := model.Agent{ID: "agent", TenantID: "t", Level: "readonly", Status: "active"}
	policy := model.Policy{ID: "bound", TenantID: "t", AgentID: "agent", DatasourceID: "ds", ObjectType: "table", ObjectName: "app.orders", Action: "allow", RowFilter: &raw, Revision: 3}
	auth := &fakeAuthenticator{agent: agent}
	loader := &fakePolicyLoader{policies: []model.Policy{policy}}
	run := pipelineRun{pipeline: &Pipeline{ports: Ports{Authenticator: auth, Policies: loader}},
		agent: &agent, datasource: &model.Datasource{ID: "ds", TenantID: "t", DBType: "postgres"},
		request: Request{MCPTool: "query", DelegatedUserID: "a", DelegatedTenantID: "t"}, storedPolicies: []model.Policy{policy}}
	build := func() executor.ColumnAuthorizationRequest {
		return executor.ColumnAuthorizationRequest{Policies: []model.Policy{policy}, ControlRevisionDigest: "revision"}
	}
	ctx := context.Background()
	untrusted := build()
	require.Error(t, run.bindMCPScope(ctx, &untrusted), "attribution alone is insufficient")
	roles := []string{"staff"}
	ctx = WithMCPRoleCheck(ctx, func(_ context.Context, id, tenant, user string) ([]string, bool) {
		return slices.Clone(roles), id == "agent" && tenant == "t" && (user == "a" || user == "b")
	})
	req := build()
	require.NoError(t, run.bindMCPScope(ctx, &req))
	require.NotNil(t, req.CheckMCPScope)
	require.NoError(t, req.CheckMCPScope(ctx))
	require.Contains(t, *req.Policies[0].RowFilter, "'E1'")
	require.Equal(t, raw, *run.storedPolicies[0].RowFilter)
	require.Len(t, req.ControlRevisionDigest, 64)
	run.request.DelegatedUserID = "b"
	second := build()
	require.NoError(t, run.bindMCPScope(ctx, &second))
	require.NotEqual(t, req.ControlRevisionDigest, second.ControlRevisionDigest)
	require.Contains(t, *second.Policies[0].RowFilter, "'E2'")
	run.request.DelegatedUserID = "a"
	roles = []string{"staff", "manager"}
	require.Error(t, req.CheckMCPScope(ctx))
	roles = nil
	require.Error(t, req.CheckMCPScope(ctx))
	roles = []string{"staff"}
	loader.policies[0].Revision++
	require.Error(t, req.CheckMCPScope(ctx))
	loader.policies[0] = policy
	loader.err = errors.New("metadata offline")
	require.Error(t, req.CheckMCPScope(ctx))
	loader.err = nil
	auth.err = errors.New("credential revoked")
	require.Error(t, req.CheckMCPScope(ctx))
	auth.err = nil
	gone := build()
	gone.Policies = nil
	require.Error(t, run.bindMCPScope(ctx, &gone))
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	require.Error(t, req.CheckMCPScope(canceled))
	for _, mod := range []func(*pipelineRun){
		func(r *pipelineRun) { r.request.RequireApproval = true },
		func(r *pipelineRun) { r.request.ExplainOnly = true },
		func(r *pipelineRun) { r.request.DelegatedTenantID = "elsewhere" },
		func(r *pipelineRun) { r.request.DelegatedBindingID = "sqlbot" },
		func(r *pipelineRun) { r.request.MCPTool = "execute_write" },
		func(r *pipelineRun) { r.request.DelegatedUserID = "" },
		func(r *pipelineRun) {
			r.agent = &model.Agent{ID: "agent", TenantID: "t", Level: "readonly", TaskGrantID: "task"}
		},
		func(r *pipelineRun) { r.datasource = &model.Datasource{ID: "ds", TenantID: "t", DBType: "mysql"} },
	} {
		check := run
		mod(&check)
		current := build()
		require.Error(t, check.bindMCPScope(ctx, &current))
	}
}

func TestMCPScopeFailedDeliveryLinksOutcome(t *testing.T) {
	for _, offline := range []bool{false, true} {
		f := newPipelineFixture(t)
		ctx := context.Background()
		run := newPipelineRun(f.pipeline, Request{MCPTool: "query", DatasourceID: f.datasources.datasource.ID, DelegatedUserID: "member", SQL: "SELECT id FROM app.orders"}, runModeProduction)
		run.agent = &f.authenticator.agent
		run.datasource = &f.datasources.datasource
		run.response.Decision = model.DecisionAllow
		run.response.ColumnAuth = &executor.ColumnAuthorizationAudit{MCPScopeDigest: "scope"}
		run.response.Result = &model.QueryResult{Rows: [][]string{{"previous-value"}}, RowCount: 1}
		run.executionResult = run.response.Result
		if offline {
			f.audit.err = errors.New("audit unavailable")
			f.audit.errAtAttempt = 1
		}
		err := run.audit(ctx, "allow", nil, auditPhaseSingle)
		if offline {
			require.Error(t, err)
		} else {
			require.NoError(t, err)
		}
		response, _ := run.finish(ctx, &executor.AuthError{Reason: executor.ReasonRowFilterUnsupported})
		require.Nil(t, response.Result)
		require.Equal(t, model.DecisionDeny, response.Decision)
		if offline {
			require.Equal(t, 1, f.audit.attempts)
			require.Empty(t, f.audit.snapshot())
			continue
		}
		entries := f.audit.snapshot()
		require.Len(t, entries, 2)
		require.Equal(t, "deny", entries[1].Decision)
		require.Nil(t, entries[1].RowsReturned)
		var detail auditEventDetails
		require.NoError(t, json.Unmarshal([]byte(*entries[1].DetailsJSON), &detail))
		require.Equal(t, "outcome", detail.AuditPhase)
		require.Equal(t, entries[0].ID, detail.RelatedAuditID)
		require.Equal(t, "member", detail.DelegatedUserID)
		require.NotContains(t, *entries[1].DetailsJSON, "previous-value")
	}
}
