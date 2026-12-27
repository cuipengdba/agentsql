package adminapi

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/cuipengdba/agentsql/internal/auth"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/stretchr/testify/require"
)

func TestAgentEffectiveAccessInventoryAndPreview(t *testing.T) {
	fixture := newAdminFixture(t)
	ctx := context.Background()
	const endpoint = "/api/v1/agents/agent-1/effective-access"
	const input = `{"datasource_id":"ds-1","sql":"SELECT id FROM public.customers LIMIT 1","proposed_ceiling":"disabled"}`
	_, err := fixture.store.MaskRules().Create(ctx, model.MaskRule{
		ID: "mask-email", DatasourceID: &fixture.datasource.ID, SchemaName: "public",
		TableName: "customers", ColumnName: "email", SensitiveType: "email", Algo: "full", Enabled: true,
	})
	require.NoError(t, err)
	before, err := fixture.store.AuditLogs().Page(ctx, 1, 1)
	require.NoError(t, err)

	status, body := fixture.request(http.MethodPost, endpoint, fixture.adminToken, input)
	require.Equal(t, http.StatusOK, status, body)
	var envelope struct {
		Data agentAccessInventory `json:"data"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &envelope))
	view := envelope.Data
	require.Equal(t, "agent-1", view.AgentID)
	require.Equal(t, "dml", view.ConfiguredLevel)
	require.Equal(t, model.AgentAccessPolicy, view.Current.Ceiling)
	require.Equal(t, "table_candidate", view.Current.SQLState)
	require.Len(t, view.Current.SQLObjects, 1)
	require.Equal(t, []string{"policy-1"}, view.Current.SQLObjects[0].AllowPolicyIDs)
	require.NotNil(t, view.Proposed)
	require.Equal(t, "identity_blocked", view.Proposed.SQLState)
	require.Equal(t, "workspace_paused", view.Proposed.KeyState)
	require.Len(t, view.Policies, 1)
	require.Len(t, view.MaskRules, 1)
	require.Equal(t, "mask-email", view.MaskRules[0].ID)
	require.NotNil(t, view.Grants)
	require.NotContains(t, body, fixture.agentKey)
	require.NotContains(t, body, fixture.agent.APIKeyHash)
	require.NotContains(t, body, "database-password")
	require.NotContains(t, body, "SELECT id")
	require.Zero(t, fixture.pinger.calls)
	after, err := fixture.store.AuditLogs().Page(ctx, 1, 1)
	require.NoError(t, err)
	require.Equal(t, before.Total, after.Total)
	settings, err := fixture.store.AgentAccess(ctx)
	require.NoError(t, err)
	require.Equal(t, model.AgentAccessPolicy, settings.Mode)
	require.Zero(t, settings.Revision)
	authenticator := auth.NewAuthenticator(fixture.store.Agents())
	runtimeAgent, err := authenticator.Authenticate(ctx, fixture.agentKey)
	require.NoError(t, err)
	require.Equal(t, view.Current.EffectiveLevel, runtimeAgent.Level)
	require.Equal(t, view.Current.Ceiling, runtimeAgent.AccessCeiling)

	_, err = fixture.store.Policies().Create(ctx, model.Policy{
		ID: "deny-customers", AgentID: fixture.agent.ID, DatasourceID: fixture.datasource.ID,
		ObjectType: "table", ObjectName: "public.customers", Action: "deny",
	})
	require.NoError(t, err)
	status, body = fixture.request(http.MethodPost, endpoint, fixture.adminToken, input)
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"sql_state":"table_blocked"`)
	require.Contains(t, body, `"deny_policy_ids":["deny-customers"]`)

	status, body = fixture.request(http.MethodPost, endpoint, fixture.adminToken,
		`{"datasource_id":"ds-1","sql":"SELECT id FROM customers"}`)
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"sql_state":"runtime_check"`)
	require.NotContains(t, body, `"sql_objects"`)

	status, body = fixture.request(http.MethodPut, "/api/v1/agent-access", fixture.adminToken,
		`{"mode":"disabled","revision":0}`)
	require.Equal(t, http.StatusOK, status, body)
	_, err = authenticator.Authenticate(ctx, fixture.agentKey)
	require.ErrorIs(t, err, auth.ErrAgentDisabled)
	status, body = fixture.request(http.MethodPost, endpoint, fixture.adminToken, input)
	require.Equal(t, http.StatusOK, status, body)
	require.NoError(t, json.Unmarshal([]byte(body), &envelope))
	require.Equal(t, "identity_blocked", envelope.Data.Current.SQLState)
	require.Equal(t, view.Proposed.KeyState, envelope.Data.Current.KeyState)
}

func TestAgentEffectiveAccessRequiresWorkspaceAndPolicyPermissions(t *testing.T) {
	fixture := newAdminFixture(t)
	const endpoint = "/api/v1/agents/agent-1/effective-access"
	const input = `{"datasource_id":"ds-1"}`
	datasourceAdmin := taskGrantTestToken(t, fixture, rbac.DefaultTenantID, "access-datasource-admin", []string{rbac.PermissionDatasourceManage})
	policyOnly := taskGrantTestToken(t, fixture, rbac.DefaultTenantID, "access-policy-only", []string{rbac.PermissionStrategyManage})
	strategyAdmin := taskGrantTestToken(t, fixture, rbac.DefaultTenantID, "access-policy-admin", []string{rbac.PermissionDatasourceManage, rbac.PermissionStrategyManage})
	foreignAdmin := taskGrantTestToken(t, fixture, "other-access-workspace", "access-foreign-admin",
		[]string{rbac.PermissionDatasourceManage, rbac.PermissionStrategyManage, rbac.PermissionQueryExecute})

	status, _ := fixture.request(http.MethodPost, endpoint, "", input)
	require.Equal(t, http.StatusUnauthorized, status)
	status, _ = fixture.request(http.MethodPost, endpoint, datasourceAdmin, input)
	require.Equal(t, http.StatusForbidden, status)
	status, _ = fixture.request(http.MethodPost, endpoint, policyOnly, input)
	require.Equal(t, http.StatusForbidden, status)
	status, body := fixture.request(http.MethodPost, endpoint, foreignAdmin, input)
	require.Equal(t, http.StatusNotFound, status, body)
	require.NotContains(t, body, "public.customers")
	require.NotContains(t, body, "mcp_identity")
	status, body = fixture.request(http.MethodPost, endpoint, strategyAdmin, input)
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"mcp_identity":{"mode":"unavailable"`)
	require.NotContains(t, body, `"task_grants"`)
	status, _ = fixture.request(http.MethodPost, endpoint, fixture.adminToken,
		`{"datasource_id":"ds-1","proposed_ceiling":"unlimited"}`)
	require.Equal(t, http.StatusUnprocessableEntity, status)
}
