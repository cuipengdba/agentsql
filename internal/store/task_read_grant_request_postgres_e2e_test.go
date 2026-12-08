package store

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/stretchr/testify/require"
)

func TestTaskReadGrantRequestPostgresSplitAuditE2E(t *testing.T) {
	if testing.Short() {
		t.Skip("two PostgreSQL instances are required")
	}
	ctx := dockerTestContext(t)
	metadataDSN := startPostgres18StoreContainer(t, ctx, "agentsql_task_request_meta", "metadata-password")
	auditDSN := startPostgres18StoreContainer(t, ctx, "agentsql_task_request_audit", "audit-password")
	opened, err := OpenMetadata(ctx, MetadataOptions{
		Driver: DialectPostgres, PostgresDSN: metadataDSN, AutoMigrate: true,
		Audit: AuditOptions{Separate: true, Driver: DialectPostgres, PostgresDSN: auditDSN, AutoMigrate: true},
	}, []byte(testSecret))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, opened.Close()) })
	current, latest, err := MetadataMigrationVersions(ctx, opened.metaDB, DialectPostgres, true)
	require.NoError(t, err)
	require.GreaterOrEqual(t, current, 29, "the two-reviewer grant migration must be applied")
	require.Equal(t, current, latest)
	agent, datasource := createPolicyDependencies(t, opened)
	for _, id := range []string{"pg-requester", "pg-reviewer", "pg-second-reviewer"} {
		_, err := opened.RBAC().CreateUser(ctx, model.User{
			ID: id, TenantID: DefaultTenantID, Username: id, DisplayName: id,
			PasswordHash: "opaque-test-hash", Status: "active",
		})
		require.NoError(t, err)
	}
	sqlDigest := sha256.Sum256([]byte("SELECT id FROM public.orders LIMIT 1"))
	maxUses := int64(1)
	input := model.TaskReadGrantRequest{
		ID: "pg-request-one", TenantID: DefaultTenantID, RequesterUserID: "pg-requester",
		AgentID: agent.ID, DatasourceID: datasource.ID, SQLSHA256: hex.EncodeToString(sqlDigest[:]),
		SQLCiphertext: "encrypted-sql-test-value", IdempotencyKey: "pg-request-key-one",
		ExpiresAt: time.Now().Add(time.Hour).Truncate(time.Microsecond).Add(789 * time.Nanosecond), MaxUses: &maxUses,
	}
	repository := opened.TaskReadGrantRequests()
	legacy := input
	legacy.ID, legacy.IdempotencyKey = "pg-request-legacy", "pg-request-key-legacy"
	legacyCreated, err := repository.Create(ctx, legacy)
	require.NoError(t, err)
	require.Equal(t, taskRequestDigest(legacy), legacyCreated.RequestDigest)
	legacyRetry, err := repository.Create(ctx, legacy)
	require.NoError(t, err)
	require.Equal(t, legacyCreated.ID, legacyRetry.ID)
	legacyApproved, err := repository.Review(ctx, legacyCreated.ID, "pg-reviewer", true)
	require.NoError(t, err)
	require.Equal(t, "approved", legacyApproved.Status)

	policy, err := repository.SaveReviewPolicy(ctx, model.TaskReadGrantReviewPolicy{
		DatasourceID: datasource.ID, RequiredApprovals: 2, MaxValiditySeconds: 7200, MaxUses: 2,
	}, "pg-reviewer")
	require.NoError(t, err)
	require.EqualValues(t, 1, policy.Revision)
	created, err := repository.Create(ctx, input)
	require.NoError(t, err)
	require.True(t, created.ExpiresAt.Equal(input.ExpiresAt.Truncate(time.Microsecond)))
	repeated, err := repository.Create(ctx, input)
	require.NoError(t, err)
	require.Equal(t, created.ID, repeated.ID)
	changed := input
	changed.ExpiresAt = input.ExpiresAt.Add(time.Second)
	_, err = repository.Create(ctx, changed)
	require.ErrorIs(t, err, ErrTaskReadGrantRequestConflict)
	_, err = repository.Review(ctx, created.ID, input.RequesterUserID, true)
	require.ErrorIs(t, err, ErrTaskReadGrantRequestConflict)
	partiallyApproved, err := repository.Review(ctx, created.ID, "pg-reviewer", true)
	require.NoError(t, err)
	require.Equal(t, "pending", partiallyApproved.Status)
	require.Equal(t, 1, partiallyApproved.CompletedApprovals)
	_, hash, err := GenerateAPIKey()
	require.NoError(t, err)
	_, err = repository.Issue(ctx, legacyCreated.ID, legacy.RequesterUserID, "pg-task-legacy-grant", hash)
	require.ErrorIs(t, err, ErrTaskReadGrantRequestConflict)
	_, err = repository.Issue(ctx, created.ID, input.RequesterUserID, "pg-task-grant", hash)
	require.ErrorIs(t, err, ErrTaskReadGrantRequestConflict)
	results := make(chan error, 2)
	for iteration := 0; iteration < 2; iteration++ {
		go func() {
			_, err := repository.Review(ctx, created.ID, "pg-second-reviewer", true)
			results <- err
		}()
	}
	first, second := <-results, <-results
	if first == nil {
		require.ErrorIs(t, second, ErrTaskReadGrantRequestConflict)
	} else {
		require.NoError(t, second)
		require.ErrorIs(t, first, ErrTaskReadGrantRequestConflict)
	}
	_, err = opened.metaDB.ExecContext(ctx, `UPDATE users SET status='disabled' WHERE id='pg-reviewer'`)
	require.NoError(t, err)
	_, err = repository.Issue(ctx, created.ID, input.RequesterUserID, "pg-task-grant", hash)
	require.ErrorIs(t, err, ErrTaskReadGrantRequestConflict)
	_, err = opened.metaDB.ExecContext(ctx, `UPDATE users SET status='active' WHERE id='pg-reviewer'`)
	require.NoError(t, err)
	issued, err := repository.Issue(ctx, created.ID, input.RequesterUserID, "pg-task-grant", hash)
	require.NoError(t, err)
	require.Equal(t, "issued", issued.Status)
	grant, err := opened.TaskReadGrants().Get(ctx, "pg-task-grant")
	require.NoError(t, err)
	require.Equal(t, input.SQLSHA256, grant.SQLSHA256)
	require.NotNil(t, grant.MaxUses)
	require.EqualValues(t, 1, *grant.MaxUses)
	items, err := opened.TaskReadGrants().ListByAgent(ctx, grant.AgentID)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, "conditions_met", items[0].InventoryStatus)
	require.NoError(t, opened.TaskReadGrants().Consume(ctx, grant.ID, grant.TenantID, grant.AgentID, grant.DatasourceID, grant.SQLSHA256, time.Now()))
	require.ErrorIs(t, opened.TaskReadGrants().Consume(ctx, grant.ID, grant.TenantID, grant.AgentID, grant.DatasourceID, grant.SQLSHA256, time.Now()), ErrTaskReadGrantInvalid)
	consumed, err := opened.TaskReadGrants().Get(ctx, grant.ID)
	require.NoError(t, err)
	require.EqualValues(t, 1, consumed.UsedCount)
	items, err = opened.TaskReadGrants().ListByAgent(ctx, grant.AgentID)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, "exhausted", items[0].InventoryStatus)
	pending, _, err := opened.Outbox().PendingStats(ctx)
	require.NoError(t, err)
	require.Equal(t, 7, pending, "legacy request and review, policy change, request, both approvals, and issue each enqueue one audit event")
	tenantCtx, err := WithTenant(ctx, DefaultTenantID)
	require.NoError(t, err)
	tenantPending, retrying, oldestAge, err := opened.Outbox().TenantPendingStats(tenantCtx)
	require.NoError(t, err)
	require.Equal(t, pending, tenantPending)
	require.Zero(t, retrying)
	require.GreaterOrEqual(t, oldestAge, time.Duration(0))

	const roleID = "pg-risk-reviewers"
	_, err = opened.metaDB.ExecContext(ctx, `INSERT INTO roles(id,tenant_id,name) VALUES($1,$2,$3)`, roleID, DefaultTenantID, roleID)
	require.NoError(t, err)
	for _, reviewer := range []string{"pg-reviewer", "pg-second-reviewer"} {
		_, err = opened.metaDB.ExecContext(ctx, `INSERT INTO user_roles(tenant_id,user_id,role_id) VALUES($1,$2,$3)`, DefaultTenantID, reviewer, roleID)
		require.NoError(t, err)
	}
	policy.RiskLevel, policy.ReviewerRoleID = model.TaskReadGrantRiskHigh, roleID
	policy.MaxValiditySeconds, policy.MaxUses = 600, 1
	policy, err = repository.SaveReviewPolicy(ctx, policy, "pg-reviewer")
	require.NoError(t, err)
	previousGrant, err := opened.TaskReadGrants().Get(ctx, "pg-task-grant")
	require.NoError(t, err)
	require.NotNil(t, previousGrant.RevokedAt)
	protected := input
	protected.ID, protected.IdempotencyKey = "pg-risk-request", "pg-risk-reference"
	protected.TicketReference, protected.ExpiresAt = "OPS-202", time.Now().Add(5*time.Minute)
	protected, err = repository.Create(ctx, protected)
	require.NoError(t, err)
	require.Equal(t, "OPS-202", protected.TicketReference)
	for _, reviewer := range []string{"pg-reviewer", "pg-second-reviewer"} {
		_, err = repository.Review(ctx, protected.ID, reviewer, true)
		require.NoError(t, err)
	}
	_, err = opened.metaDB.ExecContext(ctx, `DELETE FROM user_roles WHERE tenant_id=$1 AND user_id=$2 AND role_id=$3`,
		DefaultTenantID, "pg-reviewer", roleID)
	require.NoError(t, err)
	_, err = repository.Issue(ctx, protected.ID, input.RequesterUserID, "pg-risk-key", HashAPIKey("witness-risk-key"))
	require.ErrorIs(t, err, ErrTaskReviewRoleRequired)
	_, err = opened.metaDB.ExecContext(ctx, `INSERT INTO user_roles(tenant_id,user_id,role_id) VALUES($1,$2,$3)`,
		DefaultTenantID, "pg-reviewer", roleID)
	require.NoError(t, err)
	protected, err = repository.Issue(ctx, protected.ID, input.RequesterUserID, "pg-risk-key", HashAPIKey("witness-risk-key"))
	require.NoError(t, err)
	require.Equal(t, "issued", protected.Status)
	t.Log("high-risk role revoke and restore verified before task key issuance")

}
