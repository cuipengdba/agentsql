package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/google/uuid"
)

var ErrAgentAccessRevision = errors.New("agent access ceiling revision changed")

// AgentAccess reads the ceiling of the authenticated tenant.
func (store *Store) AgentAccess(ctx context.Context) (model.AgentAccessSettings, error) {
	base := repositoryBase{db: store.metaDB, dialect: store.metaDriver}
	tenantID, err := base.requireTenant(ctx, "read agent access ceiling")
	if err != nil {
		return model.AgentAccessSettings{}, err
	}
	var settings model.AgentAccessSettings
	err = base.db.QueryRowContext(ctx, base.bind(`SELECT agent_access_mode, agent_access_revision FROM tenants WHERE id = ?`), tenantID).
		Scan(&settings.Mode, &settings.Revision)
	if err != nil {
		return model.AgentAccessSettings{}, fmt.Errorf("read agent access ceiling: %w", err)
	}
	if !settings.Mode.Valid() || settings.Revision < 0 {
		return model.AgentAccessSettings{}, errors.New("invalid stored agent access ceiling")
	}
	return settings, nil
}

// UpdateAgentAccess commits the tenant ceiling and its durable management
// record together. The revision prevents stale forms from overwriting a
// more recent restriction.
func (store *Store) UpdateAgentAccess(ctx context.Context, mode model.AgentAccessMode, expectedRevision int64, actorID string) (model.AgentAccessSettings, error) {
	if !mode.Valid() || expectedRevision < 0 || actorID == "" {
		return model.AgentAccessSettings{}, errors.New("invalid agent access change")
	}
	before, err := store.AgentAccess(ctx)
	if err != nil {
		return model.AgentAccessSettings{}, err
	}
	if before.Revision != expectedRevision {
		return model.AgentAccessSettings{}, ErrAgentAccessRevision
	}
	base := repositoryBase{db: store.metaDB, dialect: store.metaDriver}
	tenantID, err := base.requireTenant(ctx, "update agent access ceiling")
	if err != nil {
		return model.AgentAccessSettings{}, err
	}
	tx, err := base.db.BeginTx(ctx, nil)
	if err != nil {
		return model.AgentAccessSettings{}, err
	}
	defer tx.Rollback() //nolint:errcheck // A completed transaction already released the connection.
	result, err := tx.ExecContext(ctx, base.bind(`UPDATE tenants
SET agent_access_mode = ?, agent_access_revision = agent_access_revision + 1
WHERE id = ? AND agent_access_revision = ?`), mode, tenantID, expectedRevision)
	if err != nil {
		return model.AgentAccessSettings{}, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return model.AgentAccessSettings{}, err
	}
	if count != 1 {
		return model.AgentAccessSettings{}, ErrAgentAccessRevision
	}

	after := model.AgentAccessSettings{Mode: mode, Revision: expectedRevision + 1}
	details, err := json.Marshal(struct {
		Before model.AgentAccessSettings `json:"before"`
		After  model.AgentAccessSettings `json:"after"`
	}{Before: before, After: after})
	if err != nil {
		return model.AgentAccessSettings{}, err
	}
	if err := store.appendAgentAccessAudit(ctx, tx, tenantID, nil, nil, "agent_access_ceiling_update", actorID, string(details)); err != nil {
		return model.AgentAccessSettings{}, fmt.Errorf("audit agent access ceiling update: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return model.AgentAccessSettings{}, fmt.Errorf("commit agent access ceiling update: %w", err)
	}
	return after, nil
}

func (store *Store) appendAgentAccessAudit(ctx context.Context, tx *sql.Tx, tenantID string, agentID, datasourceID *string, action, actorID, details string) error {
	eventID, actorType := uuid.NewString(), "user"
	if store.auditSeparate {
		return store.Outbox().Append(ctx, tx, model.ManagementAuditOutbox{
			EventUUID: eventID, Action: action, ActorType: actorType, ActorID: actorID, DetailsJSON: details,
		})
	}
	_, err := insertAuditLog(ctx, tx, store.metaDriver, model.AuditLog{
		TenantID: tenantID, AgentID: agentID, DatasourceID: datasourceID, Decision: string(model.DecisionAllow),
		Action: &action, ActorType: &actorType, ActorID: &actorID, DetailsJSON: &details, EventUUID: &eventID,
	})
	return err
}

// RevokeTaskReadGrant normally writes revocation and its audit together.
// An audit failure must not leave an otherwise revocable credential active.
func (store *Store) RevokeTaskReadGrant(ctx context.Context, id, actorID string) (model.TaskReadGrant, error) {
	if actorID == "" {
		return model.TaskReadGrant{}, ErrTaskReadGrantInvalid
	}
	repository := store.TaskReadGrants()
	tenantID, err := repository.requireTenant(ctx, "revoke task read grant")
	if err != nil {
		return model.TaskReadGrant{}, err
	}
	tx, err := repository.db.BeginTx(ctx, nil)
	if err != nil {
		return model.TaskReadGrant{}, err
	}
	defer func() { _ = tx.Rollback() }()
	grant, err := scanTaskReadGrant(tx.QueryRowContext(ctx, repository.bind(`
UPDATE task_read_grants SET revoked_at = CURRENT_TIMESTAMP
WHERE id = ? AND tenant_id = ? AND revoked_at IS NULL
RETURNING id, tenant_id, issuer_user_id, agent_id, datasource_id, sql_sha256,
          key_hash, expires_at, revoked_at, created_at, max_uses, used_count`), id, tenantID))
	if errors.Is(err, sql.ErrNoRows) {
		_ = tx.Rollback()
		return repository.Get(ctx, id)
	}
	if err != nil {
		return model.TaskReadGrant{}, fmt.Errorf("revoke task read grant: %w", err)
	}
	details, err := json.Marshal(map[string]string{
		"grant_id": grant.ID, "agent_id": grant.AgentID, "datasource_id": grant.DatasourceID,
		"sql_sha256": grant.SQLSHA256, "issuer_user_id": grant.IssuerUserID,
	})
	if err != nil {
		return model.TaskReadGrant{}, err
	}
	if _, err := tx.ExecContext(ctx, "SAVEPOINT task_grant_audit"); err != nil {
		return model.TaskReadGrant{}, err
	}
	auditErr := store.appendAgentAccessAudit(ctx, tx, tenantID, &grant.AgentID, &grant.DatasourceID,
		"task_read_grant_revoke", actorID, string(details))
	if auditErr != nil {
		if _, err := tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT task_grant_audit"); err != nil {
			return model.TaskReadGrant{}, errors.Join(auditErr, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return model.TaskReadGrant{}, err
	}
	if auditErr != nil {
		return grant, fmt.Errorf("task read grant revoked; audit could not be written: %w", auditErr)
	}
	return grant, nil
}
