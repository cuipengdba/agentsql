package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/cuipengdba/agentsql/internal/model"
)

// ErrAgentNotFound indicates that an Agent lookup returned no record.
var ErrAgentNotFound = errors.New("agent not found")

const agentColumns = `id, tenant_id, name, owner, status, api_key_hash, level, expires_at, created_at, updated_at,
       credential_revision, credential_expires_at, previous_api_key_expires_at, credential_revoked_at,
       credential_owner_user_id,
       COALESCE((SELECT t.agent_access_mode FROM tenants t WHERE t.id = agents.tenant_id), 'disabled')`

// AgentRepository provides CRUD operations for agents.
type AgentRepository struct {
	repositoryBase
}

// Create inserts an agent and returns the stored record.
func (repository *AgentRepository) Create(ctx context.Context, agent model.Agent) (model.Agent, error) {
	tenantID, err := repository.requireTenant(ctx, "create agent")
	if err != nil {
		return model.Agent{}, err
	}
	if err := validateAPIKeyHash(agent.APIKeyHash); err != nil {
		return model.Agent{}, fmt.Errorf("create agent %q: %w", agent.ID, err)
	}
	_, err = repository.db.ExecContext(ctx, repository.bind(`
INSERT INTO agents (id, tenant_id, name, owner, status, api_key_hash, level, expires_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)`),
		agent.ID,
		tenantID,
		agent.Name,
		optionalString(agent.Owner),
		agent.Status,
		agent.APIKeyHash,
		agent.Level,
		optionalTime(agent.ExpiresAt),
	)
	if err != nil {
		return model.Agent{}, fmt.Errorf("create agent %q: %w", agent.ID, err)
	}
	created, err := repository.Get(ctx, agent.ID)
	if err != nil {
		return model.Agent{}, fmt.Errorf("read created agent %q: %w", agent.ID, err)
	}
	return created, nil
}

// Get returns an agent by ID.
func (repository *AgentRepository) Get(ctx context.Context, id string) (model.Agent, error) {
	return repository.getWith(ctx, repository.db, id)
}

func (repository *AgentRepository) getWith(ctx context.Context, queryer sqlExecutor, id string) (model.Agent, error) {
	tenantID, tenantErr := repository.requireTenant(ctx, "get agent")
	if tenantErr != nil {
		return model.Agent{}, tenantErr
	}
	agent, err := scanAgent(queryer.QueryRowContext(ctx, repository.bind(`
SELECT `+agentColumns+`
FROM agents
WHERE id = ? AND tenant_id = ?`), id, tenantID))
	if errors.Is(err, sql.ErrNoRows) {
		return model.Agent{}, fmt.Errorf("get agent %q: %w", id, errors.Join(ErrNotFound, err))
	}
	if err != nil {
		return model.Agent{}, fmt.Errorf("get agent %q: %w", id, err)
	}
	return agent, nil
}

// List returns all agents ordered by creation time and ID.
func (repository *AgentRepository) List(ctx context.Context) ([]model.Agent, error) {
	if ctx == nil {
		return nil, fmt.Errorf("list agents: %w", ErrNilContext)
	}
	tenantID, err := repository.requireTenant(ctx, "list agents")
	if err != nil {
		return nil, err
	}
	rows, err := repository.db.QueryContext(ctx, repository.bind(`
SELECT `+agentColumns+`
FROM agents
WHERE tenant_id = ?
ORDER BY created_at ASC, id ASC`), tenantID)
	if err != nil {
		return nil, fmt.Errorf("list agents: %w", err)
	}
	agents := make([]model.Agent, 0)
	for rows.Next() {
		agent, err := scanAgent(rows)
		if err != nil {
			return nil, fmt.Errorf("scan agents: %w", closeRowsAfterError(rows, err))
		}
		agents = append(agents, agent)
	}
	iterationError := rows.Err()
	closeError := rows.Close()
	if iterationError != nil || closeError != nil {
		return nil, fmt.Errorf("finish agents: %w", errors.Join(iterationError, closeError))
	}
	return agents, nil
}

// GetByAPIKeyHash returns an Agent by an exact SHA-256 API key digest.
func (repository *AgentRepository) GetByAPIKeyHash(
	ctx context.Context,
	hash string,
) (model.Agent, error) {
	if err := validateAPIKeyHash(hash); err != nil {
		return model.Agent{}, fmt.Errorf("get agent by API key hash: %w", err)
	}
	query := `
SELECT ` + agentColumns + `
FROM agents` + indexHint(repository.dialect, " INDEXED BY idx_agents_keyhash") + `
WHERE api_key_hash = ?`
	agent, err := scanAgent(repository.db.QueryRowContext(ctx, repository.bind(query), hash))
	if errors.Is(err, sql.ErrNoRows) {
		return repository.getByPreviousOrTaskKeyHash(ctx, hash)
	}
	if err != nil {
		return model.Agent{}, fmt.Errorf("get agent by API key hash: %w", err)
	}
	if agent.Credential.RevokedAt != nil {
		return model.Agent{}, ErrAgentNotFound
	}
	agent.ExpiresAt = earlierKeyExpiry(agent.ExpiresAt, agent.Credential.ExpiresAt)
	return agent, nil
}

func (repository *AgentRepository) getByPreviousOrTaskKeyHash(ctx context.Context, hash string) (model.Agent, error) {
	agent, err := scanAgent(repository.db.QueryRowContext(ctx, repository.bind(`
SELECT `+agentColumns+` FROM agents WHERE previous_api_key_hash = ?`), hash))
	if errors.Is(err, sql.ErrNoRows) {
		return repository.getByTaskReadKeyHash(ctx, hash)
	}
	if err != nil {
		return model.Agent{}, fmt.Errorf("get agent by previous key hash: %w", err)
	}
	if agent.Credential.RevokedAt != nil || agent.Credential.PreviousExpiresAt == nil {
		return model.Agent{}, ErrAgentNotFound
	}
	agent.APIKeyHash = hash
	agent.ExpiresAt = earlierKeyExpiry(agent.ExpiresAt, agent.Credential.PreviousExpiresAt)
	return agent, nil
}

func earlierKeyExpiry(agent, key *time.Time) *time.Time {
	if key != nil && (agent == nil || key.Before(*agent)) {
		return key
	}
	return agent
}

// A task key resolves to the current Agent, so permanent status and expiry
// continue to apply. Its hash and readonly level exist only in this result.
func (repository *AgentRepository) getByTaskReadKeyHash(ctx context.Context, hash string) (model.Agent, error) {
	var grantID, tenantID, agentID, issuerUserID string
	var expiresAt databaseTimestamp
	err := repository.db.QueryRowContext(ctx, repository.bind(`
SELECT id, tenant_id, agent_id, issuer_user_id, expires_at FROM task_read_grants
WHERE key_hash = ? AND revoked_at IS NULL`), hash).Scan(
		&grantID, &tenantID, &agentID, &issuerUserID, &expiresAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return model.Agent{}, fmt.Errorf("get agent by API key hash: %w", errors.Join(ErrAgentNotFound, ErrNotFound, err))
	}
	if err != nil {
		return model.Agent{}, fmt.Errorf("get agent by task key hash: %w", err)
	}
	bound, err := WithTenant(ctx, tenantID)
	if err != nil {
		return model.Agent{}, err
	}
	agent, err := repository.Get(bound, agentID)
	if err != nil || agent.TenantID != tenantID {
		return model.Agent{}, fmt.Errorf("get agent by task key hash: %w", ErrAgentNotFound)
	}
	grantExpiry, err := expiresAt.required("task_read_grants.expires_at")
	if err != nil {
		return model.Agent{}, err
	}
	agent.ExpiresAt = earlierKeyExpiry(agent.ExpiresAt, &grantExpiry)
	agent.APIKeyHash = hash
	agent.Level = "readonly"
	agent.TaskGrantID = grantID
	agent.TaskGrantIssuerUserID = issuerUserID
	return agent, nil
}

// Update replaces mutable agent fields and returns the stored record.
func (repository *AgentRepository) Update(ctx context.Context, agent model.Agent) (model.Agent, error) {
	tenantID, err := repository.requireTenant(ctx, "update agent")
	if err != nil {
		return model.Agent{}, err
	}
	if err := validateAPIKeyHash(agent.APIKeyHash); err != nil {
		return model.Agent{}, fmt.Errorf("update agent %q: %w", agent.ID, err)
	}
	result, err := repository.db.ExecContext(ctx, repository.bind(`
UPDATE agents
SET name = ?, owner = ?, status = ?, api_key_hash = ?, level = ?, expires_at = ?,
    updated_at = CURRENT_TIMESTAMP
WHERE id = ? AND tenant_id = ? AND credential_revision = ?`),
		agent.Name,
		optionalString(agent.Owner),
		agent.Status,
		agent.APIKeyHash,
		agent.Level,
		optionalTime(agent.ExpiresAt),
		agent.ID,
		tenantID,
		agent.Credential.Revision,
	)
	if err != nil {
		return model.Agent{}, fmt.Errorf("update agent %q: %w", agent.ID, err)
	}
	if err := checkRowsAffected(result, "agent", agent.ID); err != nil {
		if errors.Is(err, ErrNotFound) {
			if current, lookupErr := repository.Get(ctx, agent.ID); lookupErr == nil && current.Credential.Revision != agent.Credential.Revision {
				return model.Agent{}, ErrCredentialConflict
			}
		}
		return model.Agent{}, fmt.Errorf("update agent %q: %w", agent.ID, err)
	}
	updated, err := repository.Get(ctx, agent.ID)
	if err != nil {
		return model.Agent{}, fmt.Errorf("read updated agent %q: %w", agent.ID, err)
	}
	return updated, nil
}

// Delete removes an agent by ID.
func (repository *AgentRepository) Delete(ctx context.Context, id string) error {
	tenantID, err := repository.requireTenant(ctx, "delete agent")
	if err != nil {
		return err
	}
	result, err := repository.db.ExecContext(ctx, repository.bind("DELETE FROM agents WHERE id = ? AND tenant_id = ?"), id, tenantID)
	if err != nil {
		return fmt.Errorf("delete agent %q: %w", id, err)
	}
	if err := checkRowsAffected(result, "agent", id); err != nil {
		return fmt.Errorf("delete agent %q: %w", id, err)
	}
	return nil
}

func scanAgent(scanner rowScanner) (model.Agent, error) {
	var agent model.Agent
	var owner, credentialOwner sql.NullString
	var expiresAt, createdAt, updatedAt databaseTimestamp
	var keyExpires, previousExpires, revoked databaseTimestamp
	if err := scanner.Scan(
		&agent.ID,
		&agent.TenantID,
		&agent.Name,
		&owner,
		&agent.Status,
		&agent.APIKeyHash,
		&agent.Level,
		&expiresAt,
		&createdAt,
		&updatedAt,
		&agent.Credential.Revision,
		&keyExpires,
		&previousExpires,
		&revoked,
		&credentialOwner,
		&agent.AccessCeiling,
	); err != nil {
		return model.Agent{}, fmt.Errorf("scan agent: %w", err)
	}

	agent.Owner = stringPointer(owner)
	agent.ExpiresAt = expiresAt.pointer()
	agent.Credential.ExpiresAt = keyExpires.pointer()
	agent.Credential.PreviousExpiresAt = previousExpires.pointer()
	agent.Credential.RevokedAt = revoked.pointer()
	agent.Credential.OwnerUserID = stringPointer(credentialOwner)
	var err error
	agent.CreatedAt, err = createdAt.required("agents.created_at")
	if err != nil {
		return model.Agent{}, fmt.Errorf("scan agent: %w", err)
	}
	agent.UpdatedAt, err = updatedAt.required("agents.updated_at")
	if err != nil {
		return model.Agent{}, fmt.Errorf("scan agent: %w", err)
	}
	return agent, nil
}
