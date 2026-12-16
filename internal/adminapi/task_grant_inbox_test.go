package adminapi

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/stretchr/testify/require"
)

func TestTaskGrantInboxEligibilityAndDisclosure(t *testing.T) {
	f := newAdminFixture(t)
	permissions := []string{rbac.PermissionQueryExecute, rbac.PermissionStrategyManage}
	first := taskGrantTestToken(t, f, rbac.DefaultTenantID, "inbox-first", permissions)
	second := taskGrantTestToken(t, f, rbac.DefaultTenantID, "inbox-second", permissions)
	outsider := taskGrantTestToken(t, f, "inbox-other", "other-inbox", permissions)
	reader := taskGrantTestToken(t, f, rbac.DefaultTenantID, "inbox-reader", []string{rbac.PermissionQueryExecute})
	const base = "/api/v1/task-read-grant-requests"
	policyPath := "/api/v1/task-read-grant-review-policies/" + f.datasource.ID
	status, body := f.request(http.MethodPut, policyPath, f.adminToken, `{"revision":0,"required_approvals":2,"max_validity_seconds":7200,"max_uses":2}`)
	require.Equal(t, http.StatusOK, status, body)
	const query = "SELECT id FROM public.orders LIMIT 1"
	id := submitTaskGrantRequest(t, f, f.adminToken, query, "two-step-inbox")
	list := func(token, filter string) []taskReadGrantRequestView {
		t.Helper()
		status, body := f.request(http.MethodGet, base+filter, token, "")
		require.Equal(t, http.StatusOK, status, body)
		require.NotContains(t, body, query)
		require.NotContains(t, body, `"sql":`)
		require.NotContains(t, body, "sql_ciphertext")
		require.NotContains(t, body, "review_timeline")
		require.NotContains(t, body, "api_key")
		var envelope struct {
			Data []taskReadGrantRequestView `json:"data"`
		}
		require.NoError(t, json.Unmarshal([]byte(body), &envelope))
		return envelope.Data
	}
	require.Empty(t, list(f.adminToken, "?review=mine"))
	require.Empty(t, list(outsider, "?review=mine"))
	require.Empty(t, list(first, "?review=mine&agent_id=another"))
	mine := list(first, "?review=mine&status=pending")
	require.Len(t, mine, 1)
	require.True(t, mine[0].CanReview)
	require.Equal(t, id, mine[0].ID)
	require.False(t, mine[0].ExpiresAt.IsZero())
	status, _ = f.request(http.MethodGet, base+"?review=mine", reader, "")
	require.Equal(t, http.StatusForbidden, status)
	for _, filter := range []string{"?review=someone", "?status=other", "?review=mine&review=mine", "?status=pending&status=issued"} {
		status, _ = f.request(http.MethodGet, base+filter, first, "")
		require.Equal(t, http.StatusBadRequest, status)
	}
	path := base + "/" + id
	status, body = f.request(http.MethodPost, path+"/approve", first, "")
	require.Equal(t, http.StatusOK, status, body)
	require.Empty(t, list(first, "?review=mine"))
	require.Len(t, list(second, "?review=mine"), 1)
	pending := list(first, "?status=pending")
	require.Len(t, pending, 1)
	require.False(t, pending[0].CanReview)
	status, body = f.request(http.MethodGet, path, first, "")
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"can_review":false`)
	status, _ = f.request(http.MethodPost, path+"/approve", first, "")
	require.Equal(t, http.StatusConflict, status)
	status, body = f.request(http.MethodPut, policyPath, f.adminToken, `{"revision":1,"required_approvals":1,"max_validity_seconds":7200,"max_uses":1}`)
	require.Equal(t, http.StatusOK, status, body)
	require.Empty(t, list(second, "?review=mine"))
	require.Len(t, list(second, "?status=policy_changed"), 1)
	status, _ = f.request(http.MethodPost, path+"/approve", second, "")
	require.Equal(t, http.StatusConflict, status)
}
