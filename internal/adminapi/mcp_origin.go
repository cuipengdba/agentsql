package adminapi

import (
	"net/http"
	"slices"
	"sort"

	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/cuipengdba/agentsql/internal/rowfilter"
	"github.com/cuipengdba/agentsql/internal/store"
)

// Never return employee codes, configured predicates, or credentials. CAS
// groups are identities of groups, not a local directory of their members.
type originSubject struct {
	Key       string   `json:"key"`
	Direct    []string `json:"direct"`
	Inherited []string `json:"inherited"`
	Filters   []string `json:"filters"`
	State     string   `json:"state"`
}

type originSummary struct {
	Application string          `json:"application"`
	Agent       string          `json:"agent"`
	Source      string          `json:"source"`
	Policy      string          `json:"policy"`
	Group       bool            `json:"group"`
	Outputs     []string        `json:"outputs"`
	References  []string        `json:"references"`
	Subjects    []originSubject `json:"subjects"`
}

func (out *originSummary) addSubject(key string, actor rbac.Principal, direct []string, rule *rowfilter.MCPScope) {
	entry := originSubject{Key: key, State: "review", Direct: []string{}, Inherited: []string{}, Filters: []string{}}
	for _, r := range rule.Roles {
		if !slices.Contains(actor.RoleIDs, r.RoleID) {
			continue
		}
		if slices.Contains(direct, r.RoleID) {
			entry.Direct = append(entry.Direct, r.RoleID)
		} else {
			entry.Inherited = append(entry.Inherited, r.RoleID)
		}
	}
	if len(entry.Direct)+len(entry.Inherited) == 0 {
		return
	}
	if terms, err := rule.Terms(actor.UserID, actor.RoleIDs); err == nil && actor.Has(rbac.PermissionQueryExecute) {
		for _, term := range terms {
			entry.Filters = append(entry.Filters, term.Column)
		}
		entry.State = "conditional"
	}
	out.Subjects = append(out.Subjects, entry)
}

func (h *Handler) mcpOrigin(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.comparisonActor(w, r)
	if !ok {
		return
	}
	var in struct {
		Revision int64  `json:"revision"`
		Agent    string `json:"agent_id"`
		Source   string `json:"datasource_id"`
	}
	if decodeJSON(w, r, &in) != nil || in.Revision < 1 || in.Agent == "" || in.Source == "" {
		h.fail(w, 400, "invalid selection")
		return
	}
	cfg := h.deps.Config.EffectiveMCP()
	out := originSummary{Application: in.Agent, Agent: in.Agent, Source: in.Source, Policy: r.PathValue("id"), Subjects: []originSubject{}, Outputs: []string{}, References: []string{}}
	err := h.deps.Runtime.Store.ReviewMCPScope(r.Context(), out.Policy, in.Revision, actor.UserID, "preview",
		func(s store.MCPScopeSnapshot) (store.MCPScopeDecision, error) {
			var noChange store.MCPScopeDecision
			p := s.Current
			if p.TenantID != actor.TenantID || p.AgentID != in.Agent || p.DatasourceID != in.Source || s.Agent.TenantID != actor.TenantID || s.Datasource.TenantID != actor.TenantID || s.DirectoryLimit || !rowfilter.IsMCPScope(p.RowFilter) {
				return noChange, store.ErrNotFound
			}
			rule, e := rowfilter.ParseMCPScope(*p.RowFilter)
			if e != nil {
				return noChange, e
			}
			verified := false
			for _, u := range s.Users {
				if u.ID == actor.UserID && u.TenantID == actor.TenantID && u.Status == "active" {
					current, e := rbac.SnapshotPrincipal(u, s.Roles, s.Assigned[u.ID])
					verified = e == nil && canCompareMCP(current)
				}
			}
			if !verified {
				return noChange, rbac.ErrForbidden
			}
			var result migrationResult
			grant, _ := result.reviewTable(s, *p.RowFilter, rule)
			if grant.ID == "" || len(result.Issues) > 0 {
				return noChange, store.ErrNotFound
			}
			for _, c := range grant.ColumnPermissions {
				if c.Usage == "output" {
					out.Outputs = append(out.Outputs, c.ColumnName)
				}
			}
			for _, c := range grant.ColumnPermissions {
				if c.Usage == "reference" && !slices.Contains(out.Outputs, c.ColumnName) {
					out.References = append(out.References, c.ColumnName)
				}
			}
			if cas, ok := cfg.CASBindingForAgent(in.Agent); ok {
				if !cas.Enabled || cas.DatasourceID != in.Source || cas.TenantID != actor.TenantID || len(rule.Users) > 0 {
					return noChange, store.ErrNotFound
				}
				out.Group = true
				out.Application = cas.ClientID
				for group, roles := range cas.GroupRoleMap {
					person, e := rbac.CASBridgePrincipal(actor.TenantID, cas.GroupRoleMap, "cas_preview", []string{group}, s.Roles)
					if e != nil {
						continue
					}
					mapped, e := rule.WithVerifiedEmployee(person.UserID, "EMPLOYEE_ID")
					if e == nil {
						out.addSubject(group, person, roles, mapped)
					}
				}
			} else {
				for _, u := range s.Users {
					if u.Status != "active" || u.TenantID != actor.TenantID {
						continue
					}
					person, e := rbac.SnapshotPrincipal(u, s.Roles, s.Assigned[u.ID])
					if e != nil {
						return noChange, e
					}
					out.addSubject(u.ID, person, s.Assigned[u.ID], rule)
				}
			}
			return noChange, nil
		})
	if err != nil {
		h.notFound(w)
		return
	}
	sort.Slice(out.Subjects, func(i, j int) bool { return out.Subjects[i].Key < out.Subjects[j].Key })
	h.ok(w, out)
}
