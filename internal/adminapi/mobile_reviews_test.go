package adminapi

import (
	"context"
	"net/http"
	"testing"

	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/stretchr/testify/require"
)

func TestMobileReviewerInboxReevaluatesEligibility(t *testing.T) {
	const path = "/api/v1/mobile/review-inbox"
	f := newAdminFixture(t)
	perms := []string{rbac.PermissionQueryExecute, rbac.PermissionStrategyManage}
	viewer := taskGrantTestToken(t, f, rbac.DefaultTenantID, "phone-reviewer", perms)
	ordinary := taskGrantTestToken(t, f, rbac.DefaultTenantID, "phone-user", perms[:1])
	other := taskGrantTestToken(t, f, "foreign", "phone-other", perms)
	query := "SELECT id FROM public.orders LIMIT 1"
	id := submitTaskGrantRequest(t, f, f.adminToken, query, "inbox-mobile-test")
	check := func(token string, expected int) string {
		raw, body := f.request(http.MethodGet, path, token, "")
		require.Equal(t, expected, raw)
		for _, key := range []string{query, "sql_sha256", "sql_ciphertext", "requester_user_id", "tenant_id", "api_key", "agent_id"} {
			require.NotContains(t, body, key)
		}
		return body
	}
	check("Bearer synthetic-question-token", 401)
	check(ordinary, 403)
	require.NotContains(t, check(other, 200), id)
	require.NotContains(t, check(f.adminToken, 200), id)
	body := check(viewer, 200)
	for _, key := range []string{id, "remaining_seconds", "ticket_reference", "risk_level", "standard"} {
		require.Contains(t, body, key)
	}
	s, _ := f.request(http.MethodGet, path+"?review=all", viewer, "")
	require.Equal(t, 400, s)
	s, _ = f.request(http.MethodPost, "/api/v1/task-read-grant-requests/"+id+"/reject", viewer, "")
	require.Equal(t, 200, s)
	require.NotContains(t, check(viewer, 200), id)
	require.NoError(t, f.store.RBAC().SetUserRoles(context.Background(), rbac.DefaultTenantID, "user-phone-reviewer", nil))
	// Changing roles revokes the existing gateway session.
	check(viewer, 401)
}
