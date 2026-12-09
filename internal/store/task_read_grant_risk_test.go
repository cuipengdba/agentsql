package store

import (
	"testing"
	"time"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/stretchr/testify/require"
)

func TestHighRiskTaskGrantRoutesReviewsAndRechecksRoleBeforeIssue(t *testing.T) {
	opened, input := taskGrantRequestFixture(t)
	ctx := t.Context()
	repository := opened.TaskReadGrantRequests()
	one := int64(1)
	input.MaxUses = &one
	input.ExpiresAt = time.Now().Add(5 * time.Minute)
	const roleID, second = "protected-task-reviewers", "second-task-reviewer"
	_, err := opened.metaDB.ExecContext(ctx, `INSERT INTO users (id,tenant_id,username,display_name,password_hash,status)
VALUES (?, ?, ?, ?, 'test-hash', 'active')`, second, DefaultTenantID, second, second)
	require.NoError(t, err)
	_, err = opened.metaDB.ExecContext(ctx, `INSERT INTO roles (id,tenant_id,name) VALUES (?,?,?)`, roleID, DefaultTenantID, roleID)
	require.NoError(t, err)
	_, err = opened.metaDB.ExecContext(ctx, `INSERT INTO user_roles (tenant_id,user_id,role_id) VALUES (?,?,?)`,
		DefaultTenantID, second, roleID)
	require.NoError(t, err)
	profile, err := repository.SaveReviewPolicy(ctx, model.TaskReadGrantReviewPolicy{
		DatasourceID: input.DatasourceID, RequiredApprovals: 2, MaxValiditySeconds: 600, MaxUses: 1,
		RiskLevel: model.TaskReadGrantRiskHigh, ReviewerRoleID: roleID,
	}, input.RequesterUserID)
	require.NoError(t, err)
	require.Equal(t, model.TaskReadGrantRiskHigh, profile.RiskLevel)
	_, err = repository.Create(ctx, input)
	require.ErrorIs(t, err, ErrTaskReadGrantRequestInvalid)
	input.TicketReference = "OPS-42"
	request, err := repository.Create(ctx, input)
	require.NoError(t, err)
	require.Equal(t, "OPS-42", request.TicketReference)
	reusedKey := input
	reusedKey.TicketReference = "OPS-43"
	_, err = repository.Create(ctx, reusedKey)
	require.ErrorIs(t, err, ErrTaskReadGrantRequestConflict)

	_, err = repository.Review(ctx, request.ID, "reviewer-task", true)
	require.ErrorIs(t, err, ErrTaskReviewRoleRequired)
	ineligible, err := repository.List(ctx, "reviewer-task", true)
	require.NoError(t, err)
	require.Empty(t, ineligible)
	eligible, err := repository.List(ctx, second, true)
	require.NoError(t, err)
	require.Len(t, eligible, 1)
	first, err := repository.Review(ctx, request.ID, second, true)
	require.NoError(t, err)
	require.Equal(t, "pending", first.Status)

	_, err = opened.metaDB.ExecContext(ctx, `INSERT INTO user_roles (tenant_id,user_id,role_id) VALUES (?,?,?)`,
		DefaultTenantID, "reviewer-task", roleID)
	require.NoError(t, err)
	approved, err := repository.Review(ctx, request.ID, "reviewer-task", true)
	require.NoError(t, err)
	require.Equal(t, "approved", approved.Status)
	_, err = opened.metaDB.ExecContext(ctx, `DELETE FROM user_roles WHERE tenant_id=? AND user_id=? AND role_id=?`,
		DefaultTenantID, second, roleID)
	require.NoError(t, err)
	_, err = repository.Issue(ctx, request.ID, input.RequesterUserID, "protected-grant", HashAPIKey("test-unique-key"))
	require.ErrorIs(t, err, ErrTaskReviewRoleRequired)
	stored, err := repository.Get(ctx, request.ID)
	require.NoError(t, err)
	require.Equal(t, "approved", stored.Status)
	require.Nil(t, stored.GrantID)
}
