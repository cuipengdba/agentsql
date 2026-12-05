package adminapi

import (
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/cuipengdba/agentsql/internal/compliance"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/cuipengdba/agentsql/internal/store"
	"github.com/stretchr/testify/require"
)

func TestAuditEvidenceExportScopeAndAuditRequirement(t *testing.T) {
	fixture := newAdminFixture(t)
	member := taskGrantTestToken(t, fixture, rbac.DefaultTenantID, "evidence-member", []string{rbac.PermissionQueryExecute})
	other := taskGrantTestToken(t, fixture, "evidence-other", "evidence-auditor", []string{rbac.PermissionAuditView})
	secret := "query-private-marker"
	start := time.Now().UTC().Add(-2 * time.Second)
	_, err := fixture.store.AuditLogs().Insert(t.Context(), model.AuditLog{Decision: "allow", SQLRaw: &secret})
	require.NoError(t, err)
	otherCtx, err := store.WithTenant(t.Context(), "evidence-other")
	require.NoError(t, err)
	_, err = fixture.store.AuditLogs().Insert(otherCtx, model.AuditLog{TenantID: "evidence-other", Decision: "deny"})
	require.NoError(t, err)
	values := url.Values{
		"from":  {start.Format(time.RFC3339Nano)},
		"until": {time.Now().UTC().Format(time.RFC3339Nano)},
	}
	path := "/api/v1/audit/evidence?" + values.Encode()
	status, _ := fixture.request(http.MethodGet, path, member, "")
	require.Equal(t, http.StatusForbidden, status)
	status, _ = fixture.request(http.MethodGet, path+"&tenant_id=evidence-other", fixture.adminToken, "")
	require.Equal(t, http.StatusBadRequest, status)
	status, contents := fixture.request(http.MethodGet, path, fixture.adminToken, "")
	require.Equal(t, http.StatusOK, status)
	scope, err := compliance.VerifyAuditEvidence([]byte(contents))
	require.NoError(t, err)
	require.Equal(t, rbac.DefaultTenantID, scope.Workspace)
	require.Equal(t, 1, scope.Events)
	status, contents = fixture.request(http.MethodGet, path, other, "")
	require.Equal(t, http.StatusOK, status)
	scope, err = compliance.VerifyAuditEvidence([]byte(contents))
	require.NoError(t, err)
	require.Equal(t, "evidence-other", scope.Workspace)
	require.Equal(t, 1, scope.Events)
	fixture.runtime.ManagementAudit = failingAuditExportRecorder{}
	status, _ = fixture.request(http.MethodGet, path, fixture.adminToken, "")
	require.Equal(t, http.StatusInternalServerError, status)
}
