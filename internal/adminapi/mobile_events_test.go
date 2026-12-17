package adminapi

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/stretchr/testify/require"
)

func TestMobileSecuritySignals(t *testing.T) {
	f, _, reviewer := phoneReviewFixture(t)
	perms := []string{rbac.PermissionStrategyManage, rbac.PermissionQueryExecute, rbac.PermissionAuditView}
	operator := taskGrantTestToken(t, f, rbac.DefaultTenantID, "response", perms)
	outside := taskGrantTestToken(t, f, "outside", "other", perms)
	const q = "SELECT id FROM public.customers LIMIT 1"
	_, id, key := approveAndIssueTaskGrant(t, f, f.adminToken, reviewer, q)
	ctx := context.Background()
	g, e := f.store.TaskReadGrants().Get(ctx, id)
	require.NoError(t, e)
	scope := map[string]any{"agent": g.AgentID, "source": g.DatasourceID}
	phoneReviewPost(t, f, outside, "events", scope, 404)
	phoneReviewPost(t, f, reviewer, "events", scope, 403)
	start := phoneReviewPost(t, f, operator, "events", scope, 200)
	require.Equal(t, false, start["high_volume"])
	require.Equal(t, false, start["high_denials"])
	require.NotEmpty(t, start["grants"])
	for i := 0; i < 100; i++ {
		dec := "allow"
		if i < 3 {
			dec = "deny"
		}
		_, err := f.store.AuditLogs().Insert(ctx, model.AuditLog{AgentID: &g.AgentID, DatasourceID: &g.DatasourceID, Decision: dec, SQLRaw: stringPointerAdmin("private fixture")})
		require.NoError(t, err)
	}
	end := phoneReviewPost(t, f, operator, "events", scope, 200)
	require.Equal(t, true, end["high_volume"])
	require.Equal(t, true, end["high_denials"])
	require.Equal(t, start["denials"].(float64)+3, end["denials"])
	require.NotEmpty(t, end["last_denial"])
	require.InDelta(t, time.Now().Unix(), end["at"], 20)
	b, err := json.Marshal(end)
	require.NoError(t, err)
	require.NotContains(t, string(b), "private fixture")
	require.NotContains(t, string(b), key)
	_, err = f.store.RevokeTaskReadGrant(ctx, id, "response")
	require.NoError(t, err)
	require.Empty(t, phoneReviewPost(t, f, operator, "events", scope, 200)["grants"])
}
