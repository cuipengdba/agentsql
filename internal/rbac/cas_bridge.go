package rbac

import "github.com/cuipengdba/agentsql/internal/model"

// CASBridgeRoleLimit includes inherited roles for a single assertion.
const CASBridgeRoleLimit = 128

// CASBridgePrincipal derives a transient query-only principal from a verified
// application subject. Check each mapped role independently so a second role
// cannot supply a missing permission or conceal an administrative grant.
func CASBridgePrincipal(tenantID string, groupRoleMap map[string][]string, userID string, groups []string, roles []model.Role) (Principal, error) {
	if len(groups) == 0 || len(groups) > 32 {
		return Principal{}, ErrForbidden
	}
	user := model.User{TenantID: tenantID, ID: userID, Status: "active"}
	seenGroups, seenRoles := map[string]bool{}, map[string]bool{}
	var assigned []string
	for _, group := range groups {
		ids := groupRoleMap[group]
		if group == "" || seenGroups[group] || len(ids) == 0 || len(ids) > 32 {
			return Principal{}, ErrForbidden
		}
		seenGroups[group] = true
		for _, id := range ids {
			if seenRoles[id] {
				continue
			}
			principal, err := SnapshotPrincipal(user, roles, []string{id})
			if err != nil || len(principal.Permissions) != 1 || !principal.Has(PermissionQueryExecute) {
				return Principal{}, ErrForbidden
			}
			seenRoles[id] = true
			assigned = append(assigned, id)
		}
	}
	p, err := SnapshotPrincipal(user, roles, assigned)
	if err != nil || len(p.RoleIDs) > CASBridgeRoleLimit {
		return Principal{}, ErrForbidden
	}
	return p, nil
}
