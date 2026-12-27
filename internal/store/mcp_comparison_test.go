package store

import (
	"context"
	"testing"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/stretchr/testify/require"
)

func TestMCPComparisonExplicitTenantAndOperator(t *testing.T) {
	s := openTestStore(t)
	a, d := createPolicyDependencies(t, s)
	ctx, err := WithTenant(context.Background(), DefaultTenantID)
	require.NoError(t, err)
	_, hash, err := GenerateAPIKey()
	require.NoError(t, err)
	b, err := s.Agents().Create(ctx, model.Agent{ID: "compare-other", Name: "Second app", Level: "readonly", Status: "active", APIKeyHash: hash})
	require.NoError(t, err)
	for _, id := range []string{"operator-a", "operator-b"} {
		_, err = s.RBAC().CreateUser(ctx, model.User{ID: id, TenantID: DefaultTenantID, Username: id, PasswordHash: "unused"})
		require.NoError(t, err)
		_, err = s.RBAC().CreateRole(ctx, model.Role{ID: id, TenantID: DefaultTenantID, Name: id})
		require.NoError(t, err)
		require.NoError(t, s.RBAC().SetUserRoles(ctx, DefaultTenantID, id, []string{id}))
	}
	targets := []MCPComparisonTarget{{a.ID, d.ID}, {b.ID, d.ID}}
	_, err = s.ReadMCPComparison(context.Background(), "operator-a", targets, false)
	require.ErrorIs(t, err, ErrTenantRequired)
	foreign, err := WithTenant(ctx, "other-tenant")
	require.NoError(t, err)
	_, err = s.ReadMCPComparison(foreign, "operator-a", targets, false)
	require.ErrorIs(t, err, ErrNotFound)
	_, err = s.ReadMCPComparison(ctx, "unknown", targets, false)
	require.ErrorIs(t, err, ErrNotFound)
	snap, err := s.ReadMCPComparison(ctx, "operator-a", targets, false)
	require.NoError(t, err)
	require.Equal(t, "operator-a", snap.Operator.ID)
	require.Empty(t, snap.Operator.PasswordHash)
	require.Empty(t, snap.Operator.Username)
	require.Equal(t, []string{"operator-a"}, snap.Assigned)
	require.Equal(t, a.ID, snap.Sides[0].Agent.ID)
	require.Equal(t, b.ID, snap.Sides[1].Agent.ID)
	require.Equal(t, snap.ReadAt, snap.Sides[1].ReadAt)
	require.Equal(t, snap.Sides[0].ReadAt, snap.Sides[1].ReadAt)
	options, err := s.ReadMCPComparison(ctx, "operator-b", targets, true)
	require.NoError(t, err)
	require.Equal(t, []string{"operator-b"}, options.Assigned)
	require.Equal(t, map[string]string{a.ID: a.Name, b.ID: b.Name}, options.Names)
	require.Zero(t, options.Sides)
	targets[1].DatasourceID = "removed"
	options, err = s.ReadMCPComparison(ctx, "operator-b", targets, true)
	require.NoError(t, err)
	require.Equal(t, map[string]string{a.ID: a.Name}, options.Names)
	snap, err = s.ReadMCPComparison(ctx, "operator-a", targets, false)
	require.ErrorIs(t, err, ErrNotFound)
	require.Zero(t, snap)
}
