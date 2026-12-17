package adminapi

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/cuipengdba/agentsql/internal/auth"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/stretchr/testify/require"
)

func TestMobileEmergencyRevokeOneGrant(t *testing.T) {
	f, _, reviewer := phoneReviewFixture(t)
	perms := []string{rbac.PermissionStrategyManage, rbac.PermissionQueryExecute, rbac.PermissionAuditView}
	operator := taskGrantTestToken(t, f, rbac.DefaultTenantID, "response", perms)
	outside := taskGrantTestToken(t, f, "outside", "other", perms)
	const q = "SELECT id FROM public.customers LIMIT 1"
	_, id, key := approveAndIssueTaskGrant(t, f, f.adminToken, reviewer, q)
	_, second, other := approveAndIssueTaskGrant(t, f, f.adminToken, reviewer, q)
	authn := auth.NewAuthenticator(f.store.Agents())
	_, err := authn.Authenticate(context.Background(), key)
	require.NoError(t, err)
	inspect := map[string]any{"action": "inspect", "id": id}
	phoneReviewPost(t, f, outside, "grants", inspect, 404)
	phoneReviewPost(t, f, reviewer, "grants", inspect, 403)
	offer := phoneReviewPost(t, f, operator, "grants", inspect, 200)
	require.Equal(t, float64(1), offer["other_candidates"])
	input := map[string]any{"action": "revoke", "id": second, "issued": offer["issued"], "receipt": offer["receipt"], "code": testReviewCode(t, f, "user-response")}
	phoneReviewPost(t, f, operator, "grants", input, 409)
	input["id"] = id
	raw := phoneReviewPost(t, f, operator, "grants", input, 200)
	require.Equal(t, true, raw["revoked"])
	require.Equal(t, float64(1), raw["other_candidates"])
	require.NotEmpty(t, raw["audit_id"])
	require.NotContains(t, raw, "receipt")
	b, err := json.Marshal(raw)
	require.NoError(t, err)
	require.NotContains(t, string(b), key)
	require.NotContains(t, string(b), other)
	phoneReviewPost(t, f, operator, "grants", input, 409)
	require.Equal(t, true, phoneReviewPost(t, f, operator, "grants", inspect, 200)["revoked"])
	_, err = authn.Authenticate(context.Background(), key)
	require.Error(t, err)
	_, err = authn.Authenticate(context.Background(), other)
	require.NoError(t, err)
}
