package store

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/stretchr/testify/require"
)

func TestMySQLMCPScopeDirectEditReviewIsAtomic(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	agent, _ := createPolicyDependencies(t, s)
	ds, err := s.Datasources().Create(ctx, model.Datasource{ID: "mysql-scope", Name: "MySQL", DBType: "mysql",
		Host: "127.0.0.1", Port: 3306, Database: "app", Username: "reader", ConnLimit: 2, StmtTimeoutMS: 5000, RowLimit: 100}, "synthetic-password")
	require.NoError(t, err)
	p := model.Policy{ID: "scope", AgentID: agent.ID, DatasourceID: ds.ID, ObjectType: "table", ObjectName: "orders", Action: "allow",
		RowFilter: pointer(`mcp_scope_v1:{"tenant_column":"tenant_id","tenant_value":"A","owner_column":"staff","roles":[],"users":[]}`)}
	col, err := s.Policies().Create(ctx, model.Policy{ID: "column", AgentID: agent.ID, DatasourceID: ds.ID, ObjectType: "column", ObjectName: "app.orders", Action: "allow"})
	require.NoError(t, err)
	unavailable := errors.New("catalog unavailable")
	var released int
	review := func(snapshot MCPScopeSnapshot) (func() error, error) {
		require.Equal(t, ds.ID, snapshot.Datasource.ID)
		require.Equal(t, agent.ID, snapshot.Agent.ID)
		require.Equal(t, p.RowFilter, snapshot.Current.RowFilter)
		require.Len(t, snapshot.Policies, 2)
		return func() error { released++; return nil }, unavailable
	}
	_, err = s.SaveMySQLMCPScope(ctx, p, 0, review)
	require.ErrorIs(t, err, unavailable)
	_, err = s.Policies().Get(ctx, p.ID)
	require.ErrorIs(t, err, ErrNotFound)
	unavailable = nil
	created, err := s.SaveMySQLMCPScope(ctx, p, 0, review)
	require.NoError(t, err)
	require.ErrorIs(t, s.Policies().DeleteIfRevision(ctx, col.ID, col.Revision), ErrPolicyDeleteWouldWiden)
	col.ObjectName = "app.other"
	_, err = s.Policies().UpdateIfRevision(ctx, col, col.Revision)
	require.ErrorIs(t, err, ErrPolicyUpdateWouldWiden)
	p.RowFilter = pointer(strings.Replace(*p.RowFilter, `"A"`, `"B"`, 1))
	unavailable = errors.New("catalog changed")
	_, err = s.SaveMySQLMCPScope(ctx, p, created.Revision, review)
	require.ErrorIs(t, err, unavailable)
	current, err := s.Policies().Get(ctx, p.ID)
	require.NoError(t, err)
	require.Equal(t, created, current)
	require.Equal(t, 3, released)
}

func TestMCPScopeMigrationCommitAndAuditAreAtomic(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	a, ds := createPolicyDependencies(t, s)
	current, err := s.Policies().Create(ctx, model.Policy{ID: "migration-table", AgentID: a.ID, DatasourceID: ds.ID, ObjectType: "table", ObjectName: "public.orders", Action: "allow"})
	require.NoError(t, err)
	const filter = `mcp_scope_v1:{"tenant_column":"company","tenant_value":"EXAMPLE","owner_column":"staff_id","roles":[{"role_id":"east","scope":"fixed","column":"region","value":"EAST"}],"users":[]}`
	released := 0
	approve := func(s MCPScopeSnapshot) (MCPScopeDecision, error) {
		require.Equal(t, current.ID, s.Current.ID)
		require.Equal(t, current.TenantID, s.Agent.TenantID)
		require.Equal(t, current.TenantID, s.Datasource.TenantID)
		return MCPScopeDecision{RowFilter: filter, Digest: strings.Repeat("a", 64), UsersChanged: 1, Release: func() error { released++; return nil }}, nil
	}
	attempt := func(op string) error {
		return s.ReviewMCPScope(ctx, current.ID, current.Revision, "admin", op, approve)
	}
	require.NoError(t, attempt("preview"))
	_, err = s.metaDB.ExecContext(ctx, `CREATE TRIGGER fail_scope_event BEFORE INSERT ON management_audit_outbox BEGIN SELECT RAISE(ABORT,'audit unavailable'); END`)
	require.NoError(t, err)
	require.ErrorContains(t, attempt("apply"), "audit unavailable")
	after, err := s.Policies().Get(ctx, current.ID)
	require.NoError(t, err)
	require.Equal(t, current, after)
	_, err = s.metaDB.ExecContext(ctx, "DROP TRIGGER fail_scope_event")
	require.NoError(t, err)
	require.NoError(t, attempt("apply"))
	require.ErrorIs(t, attempt("apply"), ErrRevisionMismatch)
	require.Equal(t, 3, released)
	after, err = s.Policies().Get(ctx, current.ID)
	require.NoError(t, err)
	require.Equal(t, filter, *after.RowFilter)
	require.Equal(t, current.Revision+1, after.Revision)
	require.Equal(t, current.ObjectName, after.ObjectName)
	var details string
	err = s.metaDB.QueryRowContext(ctx, "SELECT details_json FROM management_audit_outbox WHERE action='mcp_scope.apply' AND tenant_id=? AND actor_id='admin'", current.TenantID).Scan(&details)
	require.NoError(t, err)
	require.Contains(t, details, `"users_changed":1`)
	require.NotContains(t, details, "EXAMPLE")
	require.NotContains(t, details, "mcp_scope_v1:")
}
