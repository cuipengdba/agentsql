package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/google/uuid"
)

var ErrExternalOffboardingScope = errors.New("offboarding requires a different user with a provisioned external identity")

// lockActiveUserIdentity serializes credential creation with offboarding on
// both SQLite and PostgreSQL. It leaves the user's visible revision unchanged.
func lockActiveUserIdentity(ctx context.Context, tx *sql.Tx, repository repositoryBase, tenantID, userID, username string) error {
	result, err := tx.ExecContext(ctx, repository.bind(`
UPDATE users SET updated_at=updated_at WHERE tenant_id=? AND id=? AND status='active' AND (?='' OR username=?)`),
		tenantID, userID, username, username)
	if err != nil {
		return fmt.Errorf("lock active user identity: %w", err)
	}
	return checkRowsAffected(result, "user", userID)
}

type ExternalOffboardingResult struct {
	UserID              string `json:"user_id"`
	Status              string `json:"status"`
	SessionsRevoked     int64  `json:"sessions_revoked"`
	GrantsRevoked       int64  `json:"grants_revoked"`
	RequestsCanceled    int64  `json:"requests_canceled"`
	WorkloadKeysRevoked int64  `json:"workload_keys_revoked,omitempty"`
}

// OffboardExternalUser disables a mapped identity without deleting its provider
// binding. Local session and grant revocations share the metadata transaction
// with the offboarding audit event.
func (store *Store) OffboardExternalUser(ctx context.Context, tenantID, userID, actorID string) (ExternalOffboardingResult, error) {
	if ctx == nil || rbacScope(tenantID) != nil || strings.TrimSpace(userID) == "" || strings.TrimSpace(actorID) == "" || userID == actorID {
		return ExternalOffboardingResult{}, ErrExternalOffboardingScope
	}
	scoped, err := WithTenant(ctx, tenantID)
	if err != nil {
		return ExternalOffboardingResult{}, err
	}
	repository := store.RBAC()
	tx, err := repository.db.BeginTx(scoped, nil)
	if err != nil {
		return ExternalOffboardingResult{}, err
	}
	defer tx.Rollback()
	now := time.Now().UTC()
	updated, err := tx.ExecContext(scoped, repository.bind(`
UPDATE users SET status='disabled', updated_at=? WHERE tenant_id=? AND id=? AND auth_provider <> 'local'
  AND EXISTS (SELECT 1 FROM auth_identities i WHERE i.tenant_id=users.tenant_id AND i.user_id=users.id)`), now, tenantID, userID)
	if err != nil {
		return ExternalOffboardingResult{}, fmt.Errorf("disable external user: %w", err)
	}
	if err := checkRowsAffected(updated, "user", userID); err != nil {
		return ExternalOffboardingResult{}, err
	}
	if _, err := tx.ExecContext(scoped, repository.bind(`
UPDATE scim_directory_users SET administratively_disabled=1, revision=revision+1
WHERE tenant_id=? AND user_id=? AND administratively_disabled=0`), tenantID, userID); err != nil {
		return ExternalOffboardingResult{}, fmt.Errorf("hold directory user: %w", err)
	}
	result, err := revokeExternalUserAccess(scoped, tx, repository.repositoryBase, tenantID, userID, now)
	if err != nil {
		return ExternalOffboardingResult{}, err
	}
	details, err := json.Marshal(result)
	if err != nil {
		return ExternalOffboardingResult{}, err
	}
	if err := store.Outbox().Append(scoped, tx, model.ManagementAuditOutbox{
		EventUUID: uuid.NewString(), Action: "external_identity.offboard", ActorType: "admin", ActorID: actorID, DetailsJSON: string(details),
	}); err != nil {
		return ExternalOffboardingResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return ExternalOffboardingResult{}, err
	}
	return result, nil
}

func revokeExternalUserAccess(ctx context.Context, tx *sql.Tx, repository repositoryBase, tenantID, userID string, now time.Time) (ExternalOffboardingResult, error) {
	result := ExternalOffboardingResult{UserID: userID, Status: "disabled"}
	steps := []struct {
		query string
		args  []any
		count *int64
	}{
		{`UPDATE admin_refresh_families SET revoked_at=? WHERE tenant_id=? AND user_id=? AND revoked_at IS NULL`, []any{now, tenantID, userID}, &result.SessionsRevoked},
		{`UPDATE task_read_grant_requests SET status='rejected', reviewer_user_id=NULL, reviewed_at=?
WHERE tenant_id=? AND requester_user_id=? AND status IN ('pending','approved')`, []any{now, tenantID, userID}, &result.RequestsCanceled},
		{`UPDATE task_read_grants SET revoked_at=? WHERE tenant_id=? AND issuer_user_id=? AND revoked_at IS NULL`, []any{now, tenantID, userID}, &result.GrantsRevoked},
		{`UPDATE agents SET credential_revoked_at=?, credential_revision=credential_revision+1,
    previous_api_key_hash=NULL, previous_api_key_expires_at=NULL, updated_at=CURRENT_TIMESTAMP
WHERE tenant_id=? AND credential_owner_user_id=? AND credential_revoked_at IS NULL`, []any{now, tenantID, userID}, &result.WorkloadKeysRevoked},
	}
	for _, step := range steps {
		rows, err := tx.ExecContext(ctx, repository.bind(step.query), step.args...)
		if err != nil {
			return ExternalOffboardingResult{}, fmt.Errorf("revoke external user access: %w", err)
		}
		*step.count, err = rows.RowsAffected()
		if err != nil {
			return ExternalOffboardingResult{}, err
		}
	}
	return result, nil
}
