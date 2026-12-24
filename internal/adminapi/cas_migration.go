package adminapi

import (
	"slices"

	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/cuipengdba/agentsql/internal/rowfilter"
	"github.com/cuipengdba/agentsql/internal/store"
)

// Review the configured group mappings, never guess external membership by
// matching a gateway username. The employee in a preview is only a marker.
func (result *migrationResult) reviewCAS(actor rbac.Principal, s store.MCPScopeSnapshot, next *rowfilter.MCPScope, groups map[string][]string) error {
	authorized := false
	for _, u := range s.Users {
		if u.ID != actor.UserID || u.TenantID != actor.TenantID || u.Status != "active" {
			continue
		}
		principal, err := rbac.SnapshotPrincipal(u, s.Roles, s.Assigned[u.ID])
		if err != nil || !canMigrate(principal) {
			return rbac.ErrForbidden
		}
		authorized = true
	}
	if !authorized {
		return rbac.ErrForbidden
	}
	if len(next.Users) != 0 {
		result.issue("cas_users_forbidden", "")
		return nil
	}
	var previous *rowfilter.MCPScope
	if rowfilter.IsMCPScope(s.Current.RowFilter) {
		var err error
		previous, err = rowfilter.ParseMCPScope(*s.Current.RowFilter)
		if err != nil || len(previous.Users) != 0 {
			result.issue("cas_scope_unavailable", "")
			return nil
		}
	}
	names := make([]string, 0, len(groups))
	for name := range groups {
		names = append(names, name)
	}
	slices.Sort(names)
	mapped := map[string]bool{}
	for _, name := range names {
		person, err := rbac.CASBridgePrincipal(actor.TenantID, groups, "cas_preview", []string{name}, s.Roles)
		if err != nil {
			result.issue("cas_role_unavailable", name)
			continue
		}
		show := func(cfg *rowfilter.MCPScope) string {
			if cfg == nil {
				return "DENY"
			}
			preview, err := cfg.WithVerifiedEmployee(person.UserID, "EMPLOYEE_ID")
			if err != nil {
				return "DENY"
			}
			return mcpDisplayScope(preview, person, s.Datasource.DBType)
		}
		after := show(next)
		for _, r := range next.Roles {
			if slices.Contains(person.RoleIDs, r.RoleID) {
				mapped[r.RoleID] = true
				if after == "DENY" {
					result.issue("role_conflict", name)
				}
			}
		}
		result.Changes = append(result.Changes, migrationChange{UserID: "group:" + name, Before: show(previous), After: after})
	}
	for _, r := range next.Roles {
		if !mapped[r.RoleID] {
			result.issue("cas_role_unmapped", r.RoleID)
		}
	}
	return nil
}
