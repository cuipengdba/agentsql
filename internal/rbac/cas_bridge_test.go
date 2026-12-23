package rbac

import (
	"testing"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/stretchr/testify/require"
)

func TestCASBridgePrincipalChecksEveryGroupAndInheritedPermission(t *testing.T) {
	roles := []model.Role{
		{ID: "reader", TenantID: "tenant", Permissions: []string{PermissionQueryExecute}},
		{ID: "sales", TenantID: "tenant", ParentIDs: []string{"reader"}},
		{ID: "owner", TenantID: "tenant", Permissions: []string{PermissionStrategyManage, PermissionQueryExecute}},
		{ID: "admin-child", TenantID: "tenant", ParentIDs: []string{"owner"}},
		{ID: "empty", TenantID: "tenant"},
		{ID: "loop", TenantID: "tenant", ParentIDs: []string{"loop"}},
	}
	mapping := map[string][]string{"shop": {"sales"}, "east": {"reader"}, "admin": {"owner"}, "power": {"admin-child"}, "mixed": {"sales", "empty"}, "missing": {"absent"}, "loop": {"loop"}}
	resolve := func(groups ...string) (Principal, error) {
		return CASBridgePrincipal("tenant", mapping, "cas_external", groups, roles)
	}
	p, err := resolve("shop", "east")
	require.NoError(t, err)
	require.Equal(t, "cas_external", p.UserID)
	require.Equal(t, []string{"reader", "sales"}, p.RoleIDs)
	require.Equal(t, []string{PermissionQueryExecute}, p.Permissions)
	for _, groups := range [][]string{nil, {"unknown"}, {"shop", "shop"}, {"shop", "unknown"}, {"admin"}, {"power"}, {"mixed"}, {"missing"}, {"loop"}} {
		_, err := resolve(groups...)
		require.ErrorIs(t, err, ErrForbidden)
	}
	roles[0].Permissions = nil
	_, err = resolve("shop")
	require.ErrorIs(t, err, ErrForbidden)
	roles[0].TenantID = "foreign"
	roles[0].Permissions = []string{PermissionQueryExecute}
	_, err = resolve("shop")
	require.ErrorIs(t, err, ErrForbidden)
}
