package pipeline

import (
	"context"
	"testing"

	executor "github.com/cuipengdba/agentsql/internal/authorizedexecute"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/stretchr/testify/require"
)

func TestCASBridgeRequiresReservedAgentAndLiveIdentity(t *testing.T) {
	const user = "cas_test"
	const raw = `mcp_scope_v1:{"tenant_column":"tenant","tenant_value":"ACME","owner_column":"owner","roles":[{"role_id":"staff","scope":"self"}],"users":[]}`
	scope := raw
	agent := model.Agent{ID: "agent", TenantID: "t", Level: "readonly", Status: "active"}
	policy := model.Policy{ID: "p", TenantID: "t", AgentID: "agent", DatasourceID: "ds", ObjectType: "table", ObjectName: "app.orders", Action: "allow", RowFilter: &scope, Revision: 1}
	auth := &fakeAuthenticator{agent: agent}
	loader := &fakePolicyLoader{policies: []model.Policy{policy}}
	run := pipelineRun{pipeline: &Pipeline{bridge: bridgeTarget{"agent", "t", "ds"}, ports: Ports{Authenticator: auth, Policies: loader}}, agent: &agent,
		datasource: &model.Datasource{ID: "ds", TenantID: "t", DBType: "postgres"},
		request:    Request{MCPTool: "query", DatasourceID: "ds", DelegatedUserID: user, DelegatedTenantID: "t"}, storedPolicies: loader.policies}
	build := func() executor.ColumnAuthorizationRequest {
		return executor.ColumnAuthorizationRequest{Policies: loader.policies, ControlRevisionDigest: "revision"}
	}
	active := true
	ctx := WithMCPRoleCheck(context.Background(), func(context.Context, string, string, string) ([]string, bool) { return []string{"staff"}, active })
	actor := func(employee string) context.Context { return WithMCPBridge(ctx, "agent", "t", "ds", user, employee) }
	one, two := actor("E001"), actor("E002")
	require.True(t, run.acceptsBridge(one, runModeProduction))
	require.False(t, run.acceptsBridge(ctx, runModeProduction))
	require.False(t, run.acceptsBridge(one, runModeApproved))
	require.False(t, run.acceptsBridge(WithMCPBridge(ctx, "agent", "t", "other", user, "E001"), runModeProduction))
	a, b := build(), build()
	require.NoError(t, run.bindMCPScope(one, &a))
	require.NoError(t, run.bindMCPScope(two, &b))
	require.Contains(t, *a.Policies[0].RowFilter, "'E001'")
	require.Contains(t, *b.Policies[0].RowFilter, "'E002'")
	require.NotEqual(t, a.ControlRevisionDigest, b.ControlRevisionDigest)
	require.Equal(t, raw, *loader.policies[0].RowFilter)
	require.NoError(t, a.CheckMCPScope(one))
	require.Error(t, a.CheckMCPScope(two))
	active = false
	require.Error(t, a.CheckMCPScope(one))
	active = true
	invalid := build()
	require.Error(t, run.bindMCPScope(actor("E 01"), &invalid))
	run.pipeline.bridge = bridgeTarget{}
	require.False(t, run.acceptsBridge(one, runModeProduction))
}
