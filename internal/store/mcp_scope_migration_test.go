package store

import (
	"context"
	"strings"
	"testing"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/stretchr/testify/require"
)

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
