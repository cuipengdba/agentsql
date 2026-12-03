package store

import (
	"testing"
	"time"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/stretchr/testify/require"
)

func TestAgentAccessRollsBackWhenManagementAuditCannotPersist(t *testing.T) {
	opened := openTestStore(t)
	ctx := t.Context()
	_, err := opened.metaDB.ExecContext(ctx, `
CREATE TRIGGER deny_ceiling_audit BEFORE INSERT ON audit_logs
WHEN NEW.action = 'agent_access_ceiling_update'
BEGIN SELECT RAISE(ABORT, 'audit unavailable'); END`)
	require.NoError(t, err)
	_, err = opened.UpdateAgentAccess(ctx, model.AgentAccessDisabled, 0, "actor")
	require.ErrorContains(t, err, "audit agent access ceiling update")
	settings, err := opened.AgentAccess(ctx)
	require.NoError(t, err)
	require.Equal(t, model.AgentAccessSettings{Mode: model.AgentAccessPolicy}, settings)
}

func TestAgentAccessSuspendsTaskKeysAndRevocationIsAudited(t *testing.T) {
	opened, request := taskGrantRequestFixture(t)
	ctx := t.Context()
	uses := int64(1)
	request.MaxUses = &uses
	repository := opened.TaskReadGrantRequests()
	_, err := repository.Create(ctx, request)
	require.NoError(t, err)
	_, err = repository.Review(ctx, request.ID, "reviewer-task", true)
	require.NoError(t, err)
	_, err = opened.UpdateAgentAccess(ctx, model.AgentAccessDisabled, 0, "reviewer-task")
	require.NoError(t, err)

	_, hash, err := GenerateAPIKey()
	require.NoError(t, err)
	const id = "ceiling-task-key"
	_, err = repository.Issue(ctx, request.ID, request.RequesterUserID, id, hash)
	require.ErrorIs(t, err, ErrTaskReadGrantRequestConflict)
	_, err = opened.UpdateAgentAccess(ctx, model.AgentAccessReadOnly, 1, "reviewer-task")
	require.NoError(t, err)
	_, err = repository.Issue(ctx, request.ID, request.RequesterUserID, id, hash)
	require.NoError(t, err)
	grants, err := opened.TaskReadGrants().ListByAgent(ctx, request.AgentID)
	require.NoError(t, err)
	require.Len(t, grants, 1)
	grants, err = opened.TaskReadGrants().ListByAgent(ctx, "unrelated-agent")
	require.NoError(t, err)
	require.Empty(t, grants)

	validate := func() error {
		_, err := opened.TaskReadGrants().Validate(ctx, id, request.TenantID, request.AgentID, request.DatasourceID, request.SQLSHA256, time.Now())
		return err
	}
	require.NoError(t, validate())
	_, err = opened.UpdateAgentAccess(ctx, model.AgentAccessDisabled, 2, "reviewer-task")
	require.NoError(t, err)
	require.ErrorIs(t, validate(), ErrTaskReadGrantInvalid)
	err = opened.TaskReadGrants().Consume(ctx, id, request.TenantID, request.AgentID, request.DatasourceID, request.SQLSHA256, time.Now())
	require.ErrorIs(t, err, ErrTaskReadGrantInvalid)

	revoked, err := opened.RevokeTaskReadGrant(ctx, id, "reviewer-task")
	require.NoError(t, err)
	require.NotNil(t, revoked.RevokedAt)
	again, err := opened.RevokeTaskReadGrant(ctx, id, "reviewer-task")
	require.NoError(t, err)
	require.Equal(t, revoked.RevokedAt, again.RevokedAt)
	_, err = opened.UpdateAgentAccess(ctx, model.AgentAccessPolicy, 3, "reviewer-task")
	require.NoError(t, err)
	require.ErrorIs(t, validate(), ErrTaskReadGrantInvalid)

	action := "task_read_grant_revoke"
	page, err := opened.AuditLogs().FilteredPage(ctx, model.AuditFilter{Action: &action, AgentID: &request.AgentID}, 1, 20)
	require.NoError(t, err)
	require.EqualValues(t, 1, page.Total)
}

func TestAgentAccessKeepsTaskGrantRevokedWhenAuditFails(t *testing.T) {
	opened, request := taskGrantRequestFixture(t)
	ctx := t.Context()
	repository := opened.TaskReadGrantRequests()
	_, err := repository.Create(ctx, request)
	require.NoError(t, err)
	_, err = repository.Review(ctx, request.ID, "reviewer-task", true)
	require.NoError(t, err)
	_, hash, err := GenerateAPIKey()
	require.NoError(t, err)
	_, err = repository.Issue(ctx, request.ID, request.RequesterUserID, "revoke-audit-fault", hash)
	require.NoError(t, err)
	_, err = opened.metaDB.ExecContext(ctx, `
CREATE TRIGGER deny_revoke_audit BEFORE INSERT ON audit_logs
WHEN NEW.action = 'task_read_grant_revoke'
BEGIN SELECT RAISE(ABORT, 'audit unavailable'); END`)
	require.NoError(t, err)
	_, err = opened.RevokeTaskReadGrant(ctx, "revoke-audit-fault", "reviewer-task")
	require.ErrorContains(t, err, "task read grant revoked; audit could not be written")
	grant, err := opened.TaskReadGrants().Get(ctx, "revoke-audit-fault")
	require.NoError(t, err)
	require.NotNil(t, grant.RevokedAt)
	_, err = opened.Agents().GetByAPIKeyHash(ctx, hash)
	require.ErrorIs(t, err, ErrAgentNotFound)
}
