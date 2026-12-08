package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/cuipengdba/agentsql/internal/model"
)

var (
	ErrCredentialConflict    = errors.New("Agent credential revision or state changed")
	ErrCredentialWindow      = errors.New("invalid Agent credential validity or grace window")
	ErrCredentialRevokeAudit = errors.New("Agent credential revoked but its audit could not be recorded")
	ErrCredentialOwner       = errors.New("workload credential owner must be an active directory user in this workspace")
)

type AgentCredentialChange struct {
	Revision    int64
	KeyDigest   string
	ExpiresAt   *time.Time
	Grace       time.Duration
	Revoke      string
	OwnerUserID string
}

// ChangeAgentCredential commits rotation with its audit. Revocation still
// takes effect if audit persistence fails. Split stores use the audit outbox.
func (store *Store) ChangeAgentCredential(ctx context.Context, id, actorID string, change AgentCredentialChange, now time.Time) (model.Agent, error) {
	if id == "" || actorID == "" || change.Revision < 1 || now.IsZero() {
		return model.Agent{}, ErrCredentialWindow
	}
	repository := store.Agents()
	tenantID, err := repository.requireTenant(ctx, "change Agent credential")
	if err != nil {
		return model.Agent{}, err
	}
	tx, err := repository.db.BeginTx(ctx, nil)
	if err != nil {
		return model.Agent{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if change.OwnerUserID != "" {
		if change.Revoke != "" || change.Grace != 0 || change.ExpiresAt == nil ||
			!change.ExpiresAt.After(now) || change.ExpiresAt.After(now.Add(24*time.Hour)) {
			return model.Agent{}, ErrCredentialWindow
		}
		// Lock the human subject before the Agent. Directory offboarding
		// uses the same order before revoking that subject's workload keys.
		result, err := tx.ExecContext(ctx, repository.bind(`
UPDATE users SET updated_at=updated_at WHERE tenant_id=? AND id=? AND status='active' AND EXISTS (
  SELECT 1 FROM scim_directory_users d WHERE d.tenant_id=users.tenant_id AND d.user_id=users.id
    AND d.deleted_at IS NULL AND d.administratively_disabled=0)
  AND EXISTS (SELECT 1 FROM user_roles r WHERE r.tenant_id=users.tenant_id AND r.user_id=users.id)`),
			tenantID, change.OwnerUserID)
		if err != nil {
			return model.Agent{}, err
		}
		if err := checkRowsAffected(result, "credential owner", change.OwnerUserID); err != nil {
			if errors.Is(err, ErrNotFound) {
				return model.Agent{}, ErrCredentialOwner
			}
			return model.Agent{}, err
		}
	}
	current, err := scanAgent(tx.QueryRowContext(ctx, repository.bind(`SELECT `+agentColumns+` FROM agents WHERE id = ? AND tenant_id = ?`), id, tenantID))
	if errors.Is(err, sql.ErrNoRows) {
		return model.Agent{}, ErrNotFound
	}
	if err != nil {
		return model.Agent{}, err
	}
	if current.Credential.Revision != change.Revision {
		return model.Agent{}, ErrCredentialConflict
	}

	var previousHash *string
	var action string
	credential := current.Credential
	currentHash := current.APIKeyHash
	switch change.Revoke {
	case "":
		if credential.OwnerUserID != nil && change.OwnerUserID == "" {
			return model.Agent{}, ErrCredentialOwner
		}
		if validateAPIKeyHash(change.KeyDigest) != nil || change.KeyDigest == currentHash || change.Grace < 0 || change.Grace > time.Hour ||
			(change.ExpiresAt != nil && (!change.ExpiresAt.After(now) || change.ExpiresAt.After(now.Add(365*24*time.Hour)))) {
			return model.Agent{}, ErrCredentialWindow
		}
		credential.PreviousExpiresAt = nil
		if change.Grace != 0 {
			deadline := now.Add(change.Grace)
			deadlinePtr := earlierKeyExpiry(earlierKeyExpiry(&deadline, current.Credential.ExpiresAt), current.ExpiresAt)
			if current.Status != "active" || current.Credential.RevokedAt != nil || !deadlinePtr.After(now) {
				return model.Agent{}, ErrCredentialWindow
			}
			previousHash = &current.APIKeyHash
			credential.PreviousExpiresAt = deadlinePtr
		}
		if change.ExpiresAt != nil {
			credential.ExpiresAt = change.ExpiresAt
		}
		if credential.ExpiresAt != nil && !credential.ExpiresAt.After(now) {
			return model.Agent{}, ErrCredentialWindow
		}
		currentHash = change.KeyDigest
		credential.RevokedAt = nil
		action = "agent_credential_rotate"
		if change.OwnerUserID != "" {
			credential.OwnerUserID = &change.OwnerUserID
			action = "agent_workload_credential_rotate"
		}
	case "previous", "all":
		if change.KeyDigest != "" || change.ExpiresAt != nil || change.Grace != 0 {
			return model.Agent{}, ErrCredentialWindow
		}
		if credential.RevokedAt != nil || (change.Revoke == "previous" && credential.PreviousExpiresAt == nil) {
			return model.Agent{}, ErrCredentialConflict
		}
		credential.PreviousExpiresAt = nil
		if change.Revoke == "all" {
			credential.RevokedAt = &now
		}
		action = "agent_credential_revoke"
	default:
		return model.Agent{}, ErrCredentialWindow
	}

	updated, err := scanAgent(tx.QueryRowContext(ctx, repository.bind(`
UPDATE agents SET api_key_hash = ?, credential_expires_at = ?, credential_revoked_at = ?,
    credential_owner_user_id = ?,
    previous_api_key_hash = ?, previous_api_key_expires_at = ?, credential_revision = credential_revision + 1,
    updated_at = CURRENT_TIMESTAMP
WHERE id = ? AND tenant_id = ? AND credential_revision = ?
RETURNING `+agentColumns), currentHash, optionalTime(credential.ExpiresAt), optionalTime(credential.RevokedAt),
		optionalString(credential.OwnerUserID), optionalString(previousHash), optionalTime(credential.PreviousExpiresAt), id, tenantID, change.Revision))
	if errors.Is(err, sql.ErrNoRows) {
		return model.Agent{}, ErrCredentialConflict
	}
	if err != nil {
		return model.Agent{}, fmt.Errorf("update Agent credential: %w", err)
	}
	details, err := json.Marshal(struct {
		AgentID  string                `json:"agent_id"`
		Scope    string                `json:"scope,omitempty"`
		Previous model.AgentCredential `json:"previous"`
		Current  model.AgentCredential `json:"current"`
	}{id, change.Revoke, current.Credential, updated.Credential})
	if err != nil {
		return model.Agent{}, err
	}
	if change.Revoke != "" {
		if _, err := tx.ExecContext(ctx, "SAVEPOINT agent_credential_audit"); err != nil {
			return model.Agent{}, err
		}
	}
	auditErr := store.appendAgentAccessAudit(ctx, tx, tenantID, &id, nil, action, actorID, string(details))
	if auditErr != nil {
		if change.Revoke == "" {
			return model.Agent{}, auditErr
		}
		if _, err := tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT agent_credential_audit"); err != nil {
			return model.Agent{}, errors.Join(auditErr, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return model.Agent{}, err
	}
	if auditErr != nil {
		return updated, errors.Join(ErrCredentialRevokeAudit, auditErr)
	}
	return updated, nil
}
