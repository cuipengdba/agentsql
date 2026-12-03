package adminapi

import (
	"context"
	"net/http"
	"testing"

	"github.com/cuipengdba/agentsql/internal/auth"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/stretchr/testify/require"
)

func TestAgentAccessTenantRBACAndAudit(t *testing.T) {
	fixture := newAdminFixture(t)
	const access = "/api/v1/agent-access"
	readonlyAdmin := taskGrantTestToken(t, fixture, rbac.DefaultTenantID, "ceiling-reader", []string{rbac.PermissionDatasourceManage})
	otherAdmin := taskGrantTestToken(t, fixture, "tenant-ceiling-other", "ceiling-other",
		[]string{rbac.PermissionDatasourceManage, rbac.PermissionTenantManage, rbac.PermissionAuditView})
	status, raw := fixture.request(http.MethodGet, access, readonlyAdmin, "")
	require.Equal(t, http.StatusOK, status, raw)
	require.Contains(t, raw, `"mode":"policy"`)
	status, _ = fixture.request(http.MethodPut, access, readonlyAdmin, `{"mode":"disabled","revision":0}`)
	require.Equal(t, http.StatusForbidden, status)
	status, _ = fixture.request(http.MethodPut, access, fixture.adminToken, `{"mode":"disabled"}`)
	require.Equal(t, http.StatusBadRequest, status)
	status, raw = fixture.request(http.MethodPut, access, fixture.adminToken, `{"mode":"read_only","revision":0}`)
	require.Equal(t, http.StatusOK, status, raw)
	require.Contains(t, raw, `"revision":1`)
	status, _ = fixture.request(http.MethodPut, access, fixture.adminToken, `{"mode":"disabled","revision":0}`)
	require.Equal(t, http.StatusConflict, status)
	status, raw = fixture.request(http.MethodGet, access, otherAdmin, "")
	require.Equal(t, http.StatusOK, status, raw)
	require.Contains(t, raw, `"mode":"policy"`)

	authenticator := auth.NewAuthenticator(fixture.store.Agents())
	agent, err := authenticator.Authenticate(context.Background(), fixture.agentKey)
	require.NoError(t, err)
	require.Equal(t, "readonly", agent.Level)
	stored, err := fixture.store.Agents().Get(context.Background(), fixture.agent.ID)
	require.NoError(t, err)
	require.Equal(t, "dml", stored.Level)

	const history = "/api/v1/audit?action=agent_access_ceiling_update"
	status, raw = fixture.request(http.MethodGet, history, fixture.adminToken, "")
	require.Equal(t, http.StatusOK, status, raw)
	require.Contains(t, raw, "agent_access_ceiling_update")
	require.Contains(t, raw, "read_only")
	require.NotContains(t, raw, fixture.agentKey)
	status, raw = fixture.request(http.MethodGet, history, otherAdmin, "")
	require.Equal(t, http.StatusOK, status, raw)
	require.Contains(t, raw, `"total":0`)
}
