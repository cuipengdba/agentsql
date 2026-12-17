package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/cuipengdba/agentsql/internal/model"
)

const AgentAccessSnapshotLimit = 256

var ErrAgentAccessSnapshotLimit = errors.New("agent access snapshot exceeds inventory limit")

// AgentAccessSnapshot holds one workspace-scoped metadata snapshot. Its contents
// describe configuration and cannot be used as an execution authorization.
type AgentAccessSnapshot struct {
	Agent      model.Agent
	Datasource model.Datasource
	Policies   []model.Policy
	MaskRules  []model.MaskRule
	Grants     []model.TaskReadGrant
	ReadAt     time.Time
}

func (store *Store) ReadAgentAccessSnapshot(
	ctx context.Context, agentID, datasourceID string, includeGrants bool,
) (AgentAccessSnapshot, error) {
	options := &sql.TxOptions{ReadOnly: true}
	if store.metaDriver == DialectPostgres {
		options.Isolation = sql.LevelRepeatableRead
	}
	tx, err := store.metaDB.BeginTx(ctx, options)
	if err != nil {
		return AgentAccessSnapshot{}, err
	}
	defer tx.Rollback()

	snapshot, err := store.readAgentAccessTx(ctx, tx, agentID, datasourceID, includeGrants)
	if err != nil {
		return AgentAccessSnapshot{}, err
	}
	if err := tx.Commit(); err != nil {
		return AgentAccessSnapshot{}, err
	}
	return snapshot, nil
}

func (store *Store) readAgentAccessTx(ctx context.Context, tx *sql.Tx, agentID, datasourceID string, includeGrants bool) (AgentAccessSnapshot, error) {
	var err error
	snapshot := AgentAccessSnapshot{ReadAt: time.Now().UTC()}
	snapshot.Agent, err = store.Agents().getWith(ctx, tx, agentID)
	if err != nil {
		return AgentAccessSnapshot{}, err
	}
	snapshot.Datasource, err = store.Datasources().getWith(ctx, tx, datasourceID)
	if err != nil {
		return AgentAccessSnapshot{}, err
	}
	snapshot.Policies, err = store.Policies().listWith(ctx, tx,
		" WHERE agent_id=? AND datasource_id=? ORDER BY created_at ASC,id ASC LIMIT ?",
		agentID, datasourceID, AgentAccessSnapshotLimit+1)
	if err != nil {
		return AgentAccessSnapshot{}, err
	}
	snapshot.MaskRules, err = store.MaskRules().listByDatasourceWith(ctx, tx, datasourceID, true, AgentAccessSnapshotLimit+1)
	if err != nil {
		return AgentAccessSnapshot{}, err
	}
	if includeGrants {
		snapshot.Grants, err = store.TaskReadGrants().listByScope(ctx, tx, agentID, datasourceID, snapshot.ReadAt, AgentAccessSnapshotLimit+1)
		if err != nil {
			return AgentAccessSnapshot{}, err
		}
	}
	if len(snapshot.Policies) > AgentAccessSnapshotLimit || len(snapshot.MaskRules) > AgentAccessSnapshotLimit ||
		len(snapshot.Grants) > AgentAccessSnapshotLimit {
		return AgentAccessSnapshot{}, ErrAgentAccessSnapshotLimit
	}
	return snapshot, nil
}
