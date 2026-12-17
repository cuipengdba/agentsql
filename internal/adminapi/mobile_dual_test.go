package adminapi

import (
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestMobileDualReviewRoleAndStep(t *testing.T) {
	f, owner, first := phoneReviewFixture(t)
	perms := []string{rbac.PermissionStrategyManage, rbac.PermissionQueryExecute}
	second := taskGrantTestToken(t, f, rbac.DefaultTenantID, "dual", perms)
	setRoles := func(user string, roles ...string) {
		require.NoError(t, f.store.RBAC().SetUserRoles(t.Context(), rbac.DefaultTenantID, "user-"+user, roles))
	}
	code, raw := f.request("PUT", "/api/v1/task-read-grant-review-policies/"+f.datasource.ID, f.adminToken, `{"revision":0,"required_approvals":2,"max_validity_seconds":600,"max_uses":1,"risk_level":"high","reviewer_role_id":"role-checker"}`)
	require.Equal(t, 200, code, raw)
	id := phonePending(t, f, owner, "OPS-90")
	read := map[string]any{"id": id, "action": "inspect"}
	phoneReviewPost(t, f, second, "review", read, 404)
	setRoles("dual", "role-dual", "role-checker")
	stale := phoneReviewPost(t, f, second, "review", read, 200)
	vote := func(token, otp string, d map[string]any, expect int) map[string]any {
		return phoneReviewPost(t, f, token, "review", map[string]any{"id": id, "action": "approve", "code": otp, "receipt": d["receipt"], "issued": d["issued"]}, expect)
	}
	offer := phoneReviewPost(t, f, first, "review", read, 200)
	require.Equal(t, "high", offer["risk"])
	require.Equal(t, float64(2), offer["total"])
	require.Equal(t, "pending", vote(first, testReviewCode(t, f, "user-checker"), offer, 200)["status"])
	phoneReviewPost(t, f, first, "review", read, 409)
	otp := testReviewCode(t, f, "user-dual")
	vote(second, otp, stale, 409)
	fresh := phoneReviewPost(t, f, second, "review", read, 200)
	require.Equal(t, float64(1), fresh["done"])
	setRoles("dual", "role-dual")
	vote(second, otp, fresh, 404)
	setRoles("dual", "role-dual", "role-checker")
	require.Equal(t, "approved", vote(second, otp, fresh, 200)["status"])
	phoneReviewPost(t, f, second, "review", read, 409)
}

func TestMobileSecondApprovalRechecksFirstReviewer(t *testing.T) {
	f, owner, first := phoneReviewFixture(t)
	second := taskGrantTestToken(t, f, rbac.DefaultTenantID, "dual", []string{rbac.PermissionStrategyManage, rbac.PermissionQueryExecute})
	code, raw := f.request("PUT", "/api/v1/task-read-grant-review-policies/"+f.datasource.ID, f.adminToken, `{"revision":0,"required_approvals":2,"max_validity_seconds":600,"max_uses":1,"risk_level":"high","reviewer_role_id":"role-checker"}`)
	require.Equal(t, 200, code, raw)
	require.NoError(t, f.store.RBAC().SetUserRoles(t.Context(), rbac.DefaultTenantID, "user-dual", []string{"role-checker"}))
	id := phonePending(t, f, owner, "OPS-91")
	vote := func(who, user string, expect int) {
		d := phoneReviewPost(t, f, who, "review", map[string]any{"id": id, "action": "inspect"}, 200)
		phoneReviewPost(t, f, who, "review", map[string]any{"id": id, "action": "approve", "code": testReviewCode(t, f, user), "receipt": d["receipt"], "issued": d["issued"]}, expect)
	}
	vote(first, "user-checker", 200)
	require.NoError(t, f.store.RBAC().SetUserRoles(t.Context(), rbac.DefaultTenantID, "user-checker", []string{"role-dual"}))
	vote(second, "user-dual", 409)
	require.Equal(t, "pending", phoneReviewPost(t, f, second, "review", map[string]any{"id": id, "action": "status"}, 200)["status"])
}
