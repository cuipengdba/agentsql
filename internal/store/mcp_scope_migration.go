package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/google/uuid"
)

// MCPScopeSnapshot is internal control-plane data. It is never a response DTO.
type MCPScopeSnapshot struct {
	Current        model.Policy
	Policies       []model.Policy
	Agent          model.Agent
	Datasource     model.Datasource
	Users          []model.User
	Roles          []model.Role
	Assigned       map[string][]string
	DirectoryLimit bool
}

type MCPScopeDecision struct {
	RowFilter    string
	Digest       string
	UsersChanged int
	Release      func() error
}

// ReviewMCPScope re-runs the review under the same mutation fence as all
// other policy writers. A failed outbox insertion rolls back the whole change.
func (s *Store) ReviewMCPScope(ctx context.Context, id string, revision int64, actor, operation string,
	decide func(MCPScopeSnapshot) (MCPScopeDecision, error)) error {
	repo := s.Policies()
	tenant, err := repo.requireTenant(ctx, "MCP migration")
	if err != nil {
		return err
	}
	write := operation == "apply" || operation == "rollback"
	if actor == "" || decide == nil || (!write && operation != "preview" && operation != "rollback-preview") {
		return errors.New("invalid MCP review")
	}
	var tx *sql.Tx
	if write {
		tx, err = repo.beginMutation(ctx)
	} else {
		var opts *sql.TxOptions
		if repo.dialect == DialectPostgres {
			opts = &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead}
		}
		tx, err = repo.db.BeginTx(ctx, opts)
	}
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if write {
		if _, err = repo.lockPolicy(ctx, tx, id); err != nil {
			return err
		}
	}
	var snap MCPScopeSnapshot
	current, err := scanPolicy(tx.QueryRowContext(ctx, repo.bind(policySelect+" WHERE tenant_id=? AND id=?"), tenant, id))
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if current.Revision != revision {
		return ErrRevisionMismatch
	}
	locked := write && repo.dialect == DialectPostgres
	if err = s.mcpPolicySnapshot(ctx, tx, current, tenant, locked, &snap); err != nil {
		return err
	}
	if err = repo.mcpDirectory(ctx, tx, tenant, locked, &snap); err != nil {
		return err
	}
	proposal, err := decide(snap)
	if proposal.Release != nil {
		defer proposal.Release()
	}
	if err != nil || !write {
		return err
	}
	if proposal.RowFilter == "" || len(proposal.Digest) != 64 || proposal.Release == nil || current.Action != "allow" || current.ObjectType != "table" {
		return errors.New("incomplete MCP scope review")
	}
	// Only row_filter may change. The revision is advanced in a second
	// statement so existing policy mutation guards see the old revision.
	for _, step := range []struct {
		sql string
		arg any
	}{
		{"UPDATE policies SET row_filter=?,updated_at=CURRENT_TIMESTAMP WHERE tenant_id=? AND id=? AND revision=?", proposal.RowFilter},
		{"UPDATE policies SET revision=? WHERE tenant_id=? AND id=? AND revision=?", revision + 1},
	} {
		res, err := tx.ExecContext(ctx, repo.bind(step.sql), step.arg, tenant, id, revision)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return errors.Join(ErrRevisionMismatch, err)
		}
	}
	info, err := json.Marshal(map[string]any{"policy_id": id, "from_revision": revision, "to_revision": revision + 1, "digest": proposal.Digest, "users_changed": proposal.UsersChanged})
	if err != nil {
		return err
	}
	if err = s.Outbox().Append(ctx, tx, model.ManagementAuditOutbox{EventUUID: uuid.NewString(), ActorType: "admin", ActorID: actor, Action: "mcp_scope." + operation, DetailsJSON: string(info)}); err != nil {
		return err
	}
	return tx.Commit()
}

// SaveMySQLMCPScope checks a direct policy edit under the same mutation
// fence and metadata lock as migration. A zero revision means create.
func (s *Store) SaveMySQLMCPScope(ctx context.Context, candidate model.Policy, revision int64,
	verify func(MCPScopeSnapshot) (func() error, error)) (model.Policy, error) {
	repo := s.Policies()
	tenant, err := repo.requireTenant(ctx, "MySQL MCP policy")
	if err != nil {
		return model.Policy{}, err
	}
	if verify == nil || candidate.RowFilter == nil || candidate.ObjectType != "table" || candidate.Action != "allow" || revision < 0 {
		return model.Policy{}, errors.New("invalid MySQL MCP policy")
	}
	review := func(tx *sql.Tx) (func() error, error) {
		var snap MCPScopeSnapshot
		candidate.Revision = revision + 1
		if err := s.mcpPolicySnapshot(ctx, tx, candidate, tenant, repo.dialect == DialectPostgres, &snap); err != nil {
			return nil, err
		}
		if snap.Datasource.DBType != "mysql" || snap.Agent.Level != "readonly" {
			return nil, ErrRevisionMismatch
		}
		return verify(snap)
	}
	if revision == 0 {
		return repo.create(ctx, candidate, review)
	}
	return repo.update(ctx, candidate, revision, true, review)
}

func (s *Store) mcpPolicySnapshot(ctx context.Context, tx *sql.Tx, current model.Policy, tenant string, locked bool, snap *MCPScopeSnapshot) error {
	repo := s.Policies()
	var err error
	snap.Policies, err = repo.listWith(ctx, tx, " WHERE agent_id=? AND datasource_id=? ORDER BY id", current.AgentID, current.DatasourceID)
	if err != nil {
		return err
	}
	for _, p := range snap.Policies {
		if p.ID == current.ID {
			snap.Current = p
			break
		}
	}
	if snap.Current.ID == "" || snap.Current.Revision != current.Revision {
		return ErrRevisionMismatch
	}
	if locked {
		// Block changes to the current tenant, Agent and connection, including
		// changes to its access ceiling, for the duration of the final review.
		var one int
		for _, q := range []struct {
			sql  string
			args []any
		}{
			{"SELECT 1 FROM tenants WHERE id=? AND status='active' FOR SHARE", []any{tenant}},
			{"SELECT 1 FROM agents WHERE tenant_id=? AND id=? FOR SHARE", []any{tenant, current.AgentID}},
			{"SELECT 1 FROM datasources WHERE tenant_id=? AND id=? FOR SHARE", []any{tenant, current.DatasourceID}},
		} {
			if err = tx.QueryRowContext(ctx, repo.bind(q.sql), q.args...).Scan(&one); err != nil {
				return err
			}
		}
	}
	snap.Agent, err = s.Agents().getWith(ctx, tx, current.AgentID)
	if err != nil {
		return err
	}
	snap.Datasource, err = s.Datasources().getWith(ctx, tx, current.DatasourceID)
	if err != nil {
		return err
	}
	return nil
}

// Only read stable IDs, lifecycle and membership, never credential material.
// Bound each scan and fail the whole review if the directory cannot fit.
func (repo *PolicyRepository) mcpDirectory(ctx context.Context, tx *sql.Tx, tenant string, locked bool, s *MCPScopeSnapshot) error {
	return repo.mcpDirectoryForActor(ctx, tx, tenant, locked, s, "")
}

// Pass a specific operator ID for comparisons. The role graph is shared with
// migrations, but that preview never needs a roster of unrelated users.
func (repo *PolicyRepository) mcpDirectoryForActor(ctx context.Context, tx *sql.Tx, tenant string, locked bool, s *MCPScopeSnapshot, actor string) error {
	scan := func(query string, limit int, parent bool, each func(*sql.Rows) error, extra ...any) error {
		if s.DirectoryLimit {
			return nil
		}
		query += " LIMIT ?"
		if locked {
			if parent {
				query += " FOR UPDATE"
			} else {
				query += " FOR SHARE"
			}
		}
		args := append([]any{tenant}, extra...)
		rows, err := tx.QueryContext(ctx, repo.bind(query), append(args, limit+1)...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if limit == 0 {
				s.DirectoryLimit = true
				return nil
			}
			if err := each(rows); err != nil {
				return err
			}
			limit--
		}
		return rows.Err()
	}
	s.Assigned = make(map[string][]string)
	users, assignments := "SELECT id,status,auth_provider,created_at,updated_at FROM users WHERE tenant_id=?", "SELECT user_id,role_id FROM user_roles WHERE tenant_id=?"
	var operator []any
	if actor != "" {
		users += " AND id=?"
		assignments += " AND user_id=?"
		operator = []any{actor}
	}
	if err := scan(users+" ORDER BY id", 4096, true, func(rows *sql.Rows) error {
		user := model.User{TenantID: tenant}
		var created, updated databaseTimestamp
		if err := rows.Scan(&user.ID, &user.Status, &user.AuthProvider, &created, &updated); err != nil {
			return err
		}
		var err error
		if user.CreatedAt, err = created.required("created_at"); err != nil {
			return err
		}
		if user.UpdatedAt, err = updated.required("updated_at"); err != nil {
			return err
		}
		s.Users = append(s.Users, user)
		return nil
	}, operator...); err != nil {
		return err
	}
	index := make(map[string]int)
	if err := scan("SELECT id,tenant_id,name,description,builtin,created_at,updated_at FROM roles WHERE tenant_id=? ORDER BY id", 512, true, func(rows *sql.Rows) error {
		role, err := scanRole(rows)
		if err != nil {
			return err
		}
		index[role.ID] = len(s.Roles)
		s.Roles = append(s.Roles, role)
		return nil
	}); err != nil {
		return err
	}
	for kind, query := range []string{
		"SELECT role_id,parent_role_id FROM role_inheritance WHERE tenant_id=? ORDER BY role_id,parent_role_id",
		"SELECT role_id,permission_code FROM role_permissions WHERE tenant_id=? ORDER BY role_id,permission_code",
		assignments + " ORDER BY user_id,role_id",
	} {
		var extra []any
		if kind == 2 {
			extra = operator
		}
		if err := scan(query, 32768, false, func(rows *sql.Rows) error {
			var id, value string
			if err := rows.Scan(&id, &value); err != nil {
				return err
			}
			if kind == 2 {
				s.Assigned[id] = append(s.Assigned[id], value)
				return nil
			}
			i, ok := index[id]
			if !ok {
				return errors.New("invalid role membership")
			}
			r := &s.Roles[i]
			if kind == 0 {
				r.ParentIDs = append(r.ParentIDs, value)
			} else {
				r.Permissions = append(r.Permissions, value)
			}
			return nil
		}, extra...); err != nil {
			return err
		}
	}
	return nil
}
