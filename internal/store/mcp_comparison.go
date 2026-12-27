package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/cuipengdba/agentsql/internal/model"
)

// MCPComparisonTarget is resolved from trusted application configuration.
type MCPComparisonTarget struct{ AgentID, DatasourceID string }

// MCPComparisonSnapshot is internal and must never be serialized to clients.
// The directory contains only the requesting administrator and tenant roles.
type MCPComparisonSnapshot struct {
	ReadAt         time.Time
	AccessRevision int64
	Operator       model.User
	Assigned       []string
	Roles          []model.Role
	Names          map[string]string
	Sides          [2]AgentAccessSnapshot
}

// ReadMCPComparison uses one read-only snapshot for both service bindings and
// the administrator's live role graph. In options mode no policies, connection
// parameters or Agent credentials are loaded.
func (s *Store) ReadMCPComparison(ctx context.Context, actor string, targets []MCPComparisonTarget, optionsOnly bool) (MCPComparisonSnapshot, error) {
	var empty MCPComparisonSnapshot
	repo := s.Policies()
	tenant, explicit, err := repo.explicitTenant(ctx)
	if err != nil || !explicit || actor == "" {
		return empty, ErrTenantRequired
	}
	if len(targets) == 0 || len(targets) > 128 || (!optionsOnly && len(targets) != 2) {
		return empty, ErrNotFound
	}
	opts := &sql.TxOptions{ReadOnly: true}
	if repo.dialect == DialectPostgres {
		opts.Isolation = sql.LevelRepeatableRead
	}
	tx, err := repo.db.BeginTx(ctx, opts)
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	snap := MCPComparisonSnapshot{ReadAt: time.Now().UTC()}
	var tenantStatus string
	err = tx.QueryRowContext(ctx, repo.bind("SELECT status,agent_access_revision FROM tenants WHERE id=?"), tenant).Scan(&tenantStatus, &snap.AccessRevision)
	if errors.Is(err, sql.ErrNoRows) || err == nil && (tenantStatus != "active" || snap.AccessRevision < 0) {
		return empty, ErrNotFound
	} else if err != nil {
		return empty, err
	}
	var directory MCPScopeSnapshot
	if err = repo.mcpDirectoryForActor(ctx, tx, tenant, false, &directory, actor); err != nil {
		return empty, err
	}
	if directory.DirectoryLimit {
		return empty, ErrAgentAccessSnapshotLimit
	}
	if len(directory.Users) != 1 || directory.Users[0].ID != actor || directory.Users[0].Status != "active" {
		return empty, ErrNotFound
	}
	snap.Operator, snap.Assigned, snap.Roles = directory.Users[0], directory.Assigned[actor], directory.Roles
	if optionsOnly {
		snap.Names, err = repo.comparisonServices(ctx, tx, tenant, targets)
		if err != nil {
			return empty, err
		}
	} else {
		for i, target := range targets {
			side, err := s.readAgentAccessTx(ctx, tx, target.AgentID, target.DatasourceID, false)
			if err != nil {
				return empty, err
			}
			side.ReadAt = snap.ReadAt
			snap.Sides[i] = side
		}
	}
	if err = tx.Commit(); err != nil {
		return empty, err
	}
	return snap, nil
}

func (repo *PolicyRepository) comparisonServices(ctx context.Context, tx *sql.Tx, tenant string, targets []MCPComparisonTarget) (map[string]string, error) {
	values := make([]string, 0, len(targets))
	args := make([]any, 0, len(targets)*2+1)
	for _, target := range targets {
		values = append(values, "(?,?)")
		args = append(args, target.AgentID, target.DatasourceID)
	}
	query := `WITH requested(agent_id,datasource_id) AS (VALUES ` + strings.Join(values, ",") + `)
SELECT a.id,a.name FROM requested r
JOIN agents a ON a.id=r.agent_id
JOIN datasources d ON d.id=r.datasource_id AND d.tenant_id=a.tenant_id
WHERE a.tenant_id=?`
	rows, err := tx.QueryContext(ctx, repo.bind(query), append(args, tenant)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names := make(map[string]string, len(targets))
	for rows.Next() {
		var id, name string
		if err = rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		names[id] = name
	}
	return names, rows.Err()
}
