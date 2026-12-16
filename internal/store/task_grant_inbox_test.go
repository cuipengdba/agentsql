package store

import (
	"testing"
	"time"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/stretchr/testify/require"
)

func TestTaskGrantInboxTracksRoleAndExpiry(t *testing.T) {
	opened, input := taskGrantRequestFixture(t)
	ctx := t.Context()
	repo := opened.TaskReadGrantRequests()
	const reviewer = "reviewer-task"
	const role = "inbox-protected-role"
	_, err := opened.metaDB.ExecContext(ctx, `INSERT INTO roles (id,tenant_id,name) VALUES (?,?,?)`, role, DefaultTenantID, role)
	require.NoError(t, err)
	assign := func() {
		t.Helper()
		_, err := opened.metaDB.ExecContext(ctx, `INSERT INTO user_roles (tenant_id,user_id,role_id) VALUES (?,?,?)`, DefaultTenantID, reviewer, role)
		require.NoError(t, err)
	}
	assign()
	_, err = repo.SaveReviewPolicy(ctx, model.TaskReadGrantReviewPolicy{
		DatasourceID: input.DatasourceID, RequiredApprovals: 2, MaxValiditySeconds: 600, MaxUses: 1,
		RiskLevel: model.TaskReadGrantRiskHigh, ReviewerRoleID: role,
	}, input.RequesterUserID)
	require.NoError(t, err)
	one := int64(1)
	input.MaxUses = &one
	input.ExpiresAt = time.Now().UTC().Add(5 * time.Minute)
	input.TicketReference = "OPS-42"
	request, err := repo.Create(ctx, input)
	require.NoError(t, err)
	load := func() []TaskGrantReviewItem {
		t.Helper()
		items, err := repo.VisibleReviews(ctx, reviewer, true, input.AgentID, request.ID)
		require.NoError(t, err)
		return items
	}
	items := load()
	require.Len(t, items, 1)
	require.True(t, items[0].CanReview)
	require.Equal(t, "OPS-42", items[0].Request.TicketReference)
	_, err = opened.metaDB.ExecContext(ctx, `DELETE FROM user_roles WHERE tenant_id=? AND user_id=? AND role_id=?`, DefaultTenantID, reviewer, role)
	require.NoError(t, err)
	require.Empty(t, load())
	_, err = repo.Review(ctx, request.ID, reviewer, true)
	require.ErrorIs(t, err, ErrTaskReviewRoleRequired)
	assign()
	request.ExpiresAt = time.Now().UTC().Add(-time.Minute)
	_, err = opened.metaDB.ExecContext(ctx, `UPDATE task_read_grant_requests SET expires_at=?, request_digest=? WHERE id=? AND tenant_id=?`,
		request.ExpiresAt, taskRequestDigest(request), request.ID, DefaultTenantID)
	require.NoError(t, err)
	items = load()
	require.Len(t, items, 1)
	require.False(t, items[0].CanReview)
	_, err = repo.Review(ctx, request.ID, reviewer, true)
	require.ErrorIs(t, err, ErrTaskReadGrantRequestConflict)
}
