package adminapi

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/policy"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/cuipengdba/agentsql/internal/rowfilter"
	"github.com/cuipengdba/agentsql/internal/store"
)

type migrationInput struct {
	Operation     string `json:"operation"`
	RowFilter     string `json:"row_filter"`
	Digest        string `json:"digest"`
	RollbackProof string `json:"rollback_proof"`
}

// Reject duplicate or case-folded operation names. A preview must never
// become a write because two decoders pick different fields.
func (in *migrationInput) UnmarshalJSON(raw []byte) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	invalid := errors.New("invalid MCP migration envelope")
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return invalid
	}
	var input migrationInput
	fields := map[string]*string{"operation": &input.Operation, "row_filter": &input.RowFilter,
		"digest": &input.Digest, "rollback_proof": &input.RollbackProof}
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		if err != nil || !ok || fields[name] == nil {
			return invalid
		}
		token, err := d.Token()
		value, ok := token.(string)
		if err != nil || !ok {
			return invalid
		}
		*fields[name] = value
		delete(fields, name)
	}
	if t, err := d.Token(); err != nil || t != json.Delim('}') {
		return invalid
	}
	*in = input
	return nil
}

type migrationChecks struct {
	CASBridge  bool `json:"cas_bridge,omitempty"`
	Delegation bool `json:"delegation"`
	OAuth      bool `json:"oauth"`
	Agent      bool `json:"agent"`
	Datasource bool `json:"datasource"`
	Columns    bool `json:"columns"`
}
type migrationIssue struct {
	Code string `json:"code"`
	ID   string `json:"id,omitempty"`
}
type migrationChange struct {
	UserID string `json:"user_id"`
	Before string `json:"before"`
	After  string `json:"after"`
}
type migrationResult struct {
	Ready          bool              `json:"ready"`
	Checks         migrationChecks   `json:"checks"`
	Issues         []migrationIssue  `json:"issues"`
	Changes        []migrationChange `json:"changes"`
	Digest         string            `json:"digest"`
	Revision       int64             `json:"revision"`
	RollbackFilter string            `json:"rollback_filter,omitempty"`
	RollbackProof  string            `json:"rollback_proof,omitempty"`
}

var errMigrationConflict = errors.New("MCP review has changed")

func (result *migrationResult) issue(code, id string) {
	result.Issues = append(result.Issues, migrationIssue{code, id})
}

// The approval is a server-authenticated review of the exact candidate,
// operator, tenant, policy revision, directory and column authorization.
// Recovery additionally requires the previously issued, revision-bound receipt.
func (h *Handler) migrationProof(purpose string, facts ...any) string {
	encoded, err := json.Marshal(facts)
	if err != nil {
		return ""
	}
	mac := hmac.New(sha256.New, h.tokenKey)
	mac.Write([]byte("agentsql/mcp-scope/v1/" + purpose + "\x00"))
	mac.Write(encoded)
	return hex.EncodeToString(mac.Sum(nil))
}
func (h *Handler) rollbackProof(p model.Policy, revision int64, active, restore string) string {
	return h.migrationProof("recovery", p.TenantID, p.ID, p.AgentID, p.DatasourceID, p.ObjectName, p.CreatedAt, revision, active, restore)
}

func (h *Handler) migrateMCPScope(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	actor, ok := requestPrincipal(r)
	if !ok || !canMigrate(actor) || h.deps.Config.DemoEnabled() {
		h.fail(w, http.StatusForbidden, "forbidden")
		return
	}
	id, revision, status := parsePolicyIfMatch(r)
	if status != 0 {
		h.fail(w, status, http.StatusText(status))
		return
	}
	if id != r.PathValue("id") {
		h.fail(w, 400, "policy identity mismatch")
		return
	}
	var in migrationInput
	if decodeJSON(w, r, &in) != nil || len(in.RowFilter) > 16384 || len(in.Digest) > 64 || len(in.RollbackProof) > 64 {
		h.fail(w, 400, "invalid migration request")
		return
	}
	write := in.Operation == "apply" || in.Operation == "rollback"
	restore := in.Operation == "rollback" || in.Operation == "rollback-preview"
	if (!write && in.Operation != "preview" && !restore) || (!write && in.Digest != "") || (!restore && in.RollbackProof != "") {
		h.fail(w, 400, "invalid migration operation")
		return
	}
	if (write && len(in.Digest) != 64) || (restore && len(in.RollbackProof) != 64) {
		h.fail(w, 409, "missing migration proof")
		return
	}
	result := migrationResult{Revision: revision, Issues: []migrationIssue{}, Changes: []migrationChange{}}
	err := h.deps.Runtime.Store.ReviewMCPScope(r.Context(), id, revision, actor.UserID, in.Operation,
		func(s store.MCPScopeSnapshot) (store.MCPScopeDecision, error) {
			var out store.MCPScopeDecision
			p := s.Current
			if restore && (!rowfilter.IsMCPScope(p.RowFilter) || !hmac.Equal([]byte(in.RollbackProof), []byte(h.rollbackProof(p, revision, *p.RowFilter, in.RowFilter)))) {
				return out, errMigrationConflict
			}
			cfg := h.deps.Config.EffectiveMCP()
			checks := &result.Checks
			checks.Delegation = cfg.Delegation.RequireHumanToken && h.deps.Config.Server.ConsoleEnabled
			checks.OAuth = cfg.OAuth.Enabled && cfg.OAuth.TenantID == actor.TenantID
			cas := cfg.CASBridge
			bridge := cas.Enabled && cas.AgentID == s.Agent.ID
			if bridge {
				checks.CASBridge = checks.Delegation && cas.TenantID == actor.TenantID && cas.DatasourceID == s.Datasource.ID
				checks.Delegation, checks.OAuth = false, false
				if !checks.CASBridge {
					result.issue("cas_scope_unavailable", "")
					if write {
						return out, errMigrationConflict
					}
					return out, nil
				}
			}
			if !bridge && !checks.Delegation && !checks.OAuth {
				result.issue("identity_unavailable", "")
			}
			a := s.Agent
			now := time.Now()
			checks.Agent = a.TenantID == actor.TenantID && a.WithAccessCeiling().Status == "active" && a.Level == "readonly" &&
				a.Credential.RevokedAt == nil && a.APIKeyHash != "" && (a.ExpiresAt == nil || a.ExpiresAt.After(now)) &&
				(a.Credential.ExpiresAt == nil || a.Credential.ExpiresAt.After(now))
			if !checks.Agent {
				result.issue("agent_unavailable", "")
			}
			checks.Datasource = s.Datasource.TenantID == actor.TenantID &&
				(s.Datasource.DBType == "postgres" || s.Datasource.DBType == "mysql")
			if !checks.Datasource {
				result.issue("datasource_unavailable", "")
			}
			proposal, err := rowfilter.ParseMCPScope(in.RowFilter)
			if err != nil || (!restore && len(proposal.Roles) == 0) {
				result.issue("invalid_scope", "")
			} else {
				if s.DirectoryLimit {
					result.issue("directory_limit", "")
				} else if bridge {
					if err := result.reviewCAS(actor, s, proposal, cas.GroupRoleMap); err != nil {
						return out, err
					}
				} else if err := result.reviewPeople(actor, s, proposal, checks.Delegation); err != nil {
					return out, err
				}
				if p.RowFilter != nil {
					if !rowfilter.IsMCPScope(p.RowFilter) {
						result.issue("policy_conflict", p.ID)
					}
					if sameMigrationScope(*p.RowFilter, proposal) {
						result.issue("unchanged", p.ID)
					}
				}
				grant, refs := result.reviewTable(s, in.RowFilter, proposal)
				if checks.Datasource && checks.Agent && grant.ID != "" && h.deps.Config.ColumnAuthorization.Enabled {
					out.Release, err = h.deps.Runtime.VerifyMCPScopeColumns(r.Context(), s.Datasource, grant, refs)
					checks.Columns = err == nil && out.Release != nil
				}
				if !checks.Columns {
					result.issue("columns_unavailable", "")
				}
			}
			if len(result.Issues) > 0 {
				if write {
					return out, errMigrationConflict
				}
				return out, nil
			}
			material := []any{actor.TenantID, actor.UserID, restore, in.RowFilter, s.Policies, s.Users, s.Roles, s.Assigned,
				a.UpdatedAt, a.Credential, a.AccessCeiling, s.Datasource.UpdatedAt, result.Checks, result.Changes}
			if bridge {
				material = append(material, cas)
			}
			result.Digest = h.migrationProof("review", material...)
			if result.Digest == "" || write && !hmac.Equal([]byte(result.Digest), []byte(in.Digest)) {
				return out, errMigrationConflict
			}
			result.Ready = true
			if write {
				out.RowFilter, out.Digest = in.RowFilter, result.Digest
				for _, c := range result.Changes {
					if c.Before != c.After {
						out.UsersChanged++
					}
				}
				result.Revision++
				if p.RowFilter != nil {
					result.RollbackFilter = *p.RowFilter
				} else {
					// Never revert to table-wide visibility. A first migration
					// can be rolled back only to an explicit deny-all scope.
					empty := *proposal
					empty.Roles = empty.Roles[:0]
					empty.Users = empty.Users[:0]
					data, err := json.Marshal(empty)
					if err != nil {
						return out, err
					}
					result.RollbackFilter = "mcp_scope_v1:" + string(data)
				}
				result.RollbackProof = h.rollbackProof(p, result.Revision, in.RowFilter, result.RollbackFilter)
				if result.RollbackProof == "" {
					return out, errMigrationConflict
				}
			}
			return out, nil
		})
	switch {
	case errors.Is(err, store.ErrNotFound):
		h.notFound(w)
	case errors.Is(err, store.ErrRevisionMismatch):
		h.fail(w, 412, "policy revision changed")
	case errors.Is(err, rbac.ErrForbidden):
		h.fail(w, 403, "forbidden")
	case errors.Is(err, errMigrationConflict):
		h.fail(w, 409, "review or receipt is stale")
	case err != nil:
		h.fail(w, 503, "MCP migration unavailable")
	default:
		w.Header().Set("ETag", policyETag(id, result.Revision))
		h.ok(w, result)
	}
}

func canMigrate(p rbac.Principal) bool {
	return p.Has(rbac.PermissionStrategyManage) && p.Has(rbac.PermissionRoleManage) && p.Has(rbac.PermissionUserManage)
}

func (result *migrationResult) reviewPeople(actor rbac.Principal, s store.MCPScopeSnapshot, next *rowfilter.MCPScope, delegation bool) error {
	var old *rowfilter.MCPScope
	if rowfilter.IsMCPScope(s.Current.RowFilter) {
		var err error
		old, err = rowfilter.ParseMCPScope(*s.Current.RowFilter)
		if err != nil {
			return errMigrationConflict
		}
	}
	for _, rule := range next.Roles {
		if !slices.ContainsFunc(s.Roles, func(r model.Role) bool { return r.ID == rule.RoleID && r.TenantID == actor.TenantID }) {
			result.issue("unknown_role", rule.RoleID)
		}
	}
	for _, m := range next.Users {
		if !slices.ContainsFunc(s.Users, func(u model.User) bool {
			return u.ID == m.UserID && u.TenantID == actor.TenantID && u.Status == "active"
		}) {
			result.issue("invalid_user", m.UserID)
		}
	}
	authorized := false
	for _, u := range s.Users {
		if u.Status != "active" {
			continue
		}
		principal, err := rbac.SnapshotPrincipal(u, s.Roles, s.Assigned[u.ID])
		if err != nil {
			return err
		}
		if u.ID == actor.UserID && canMigrate(principal) {
			authorized = true
		}
		mapped := false
		for _, mapping := range next.Users {
			if mapping.UserID == u.ID {
				mapped = true
				break
			}
		}
		matched, self := false, false
		for _, role := range next.Roles {
			if slices.Contains(principal.RoleIDs, role.RoleID) {
				matched = true
				self = self || role.Scope == "self"
			}
		}
		if !principal.Has(rbac.PermissionQueryExecute) || !delegation && u.AuthProvider != "oidc" {
			if mapped {
				result.issue("missing_query_permission", u.ID)
			}
			continue
		}
		before := "UNSCOPED"
		if old != nil {
			before = mcpDisplayScope(old, principal, s.Datasource.DBType)
		}
		after := mcpDisplayScope(next, principal, s.Datasource.DBType)
		if matched && after == "DENY" {
			if self && !mapped {
				result.issue("missing_user_mapping", u.ID)
			} else {
				result.issue("role_conflict", u.ID)
			}
		}
		if matched || mapped || before != "DENY" {
			result.Changes = append(result.Changes, migrationChange{UserID: u.ID, Before: before, After: after})
		}
	}
	if !authorized {
		return rbac.ErrForbidden
	}
	return nil
}

func mcpDisplayScope(cfg *rowfilter.MCPScope, person rbac.Principal, dialect string) string {
	if dialect == "mysql" {
		// Display only. The MySQL execution path binds these terms as
		// parameters and never accepts this text as a predicate.
		terms, err := cfg.Terms(person.UserID, person.RoleIDs)
		if err != nil {
			return "DENY"
		}
		labels := make([]string, 0, len(terms))
		for _, term := range terms {
			labels = append(labels, term.Column+" = '"+term.Value+"'")
		}
		return strings.Join(labels, " AND ")
	}
	predicate, _, err := cfg.Predicate(person.UserID, person.RoleIDs)
	if err != nil {
		return "DENY"
	}
	return predicate
}

// The parser already guarantees unique user and role IDs. Normalize order
// and omitted optional fields without rewriting the original receipt.
func sameMigrationScope(current string, proposed *rowfilter.MCPScope) bool {
	previous, err := rowfilter.ParseMCPScope(current)
	if err != nil || previous.TenantColumn != proposed.TenantColumn ||
		previous.TenantValue != proposed.TenantValue || previous.OwnerColumn != proposed.OwnerColumn {
		return false
	}
	candidate := *proposed
	candidate.Roles = slices.Clone(proposed.Roles)
	candidate.Users = slices.Clone(proposed.Users)
	for _, scope := range []*rowfilter.MCPScope{previous, &candidate} {
		sort.Slice(scope.Roles, func(i, j int) bool { return scope.Roles[i].RoleID < scope.Roles[j].RoleID })
		sort.Slice(scope.Users, func(i, j int) bool { return scope.Users[i].UserID < scope.Users[j].UserID })
	}
	return slices.Equal(previous.Roles, candidate.Roles) && slices.Equal(previous.Users, candidate.Users)
}

func (result *migrationResult) reviewTable(s store.MCPScopeSnapshot, filter string, rule *rowfilter.MCPScope) (model.Policy, map[string][]string) {
	var grant model.Policy
	p := s.Current
	p.RowFilter = &filter
	resolve := policy.NewResolver().ResolveWithPostgresRowPolicies
	qualified := p.ObjectName
	mysql := s.Datasource.DBType == "mysql"
	if mysql {
		resolve = policy.NewResolver().ResolveWithMySQLRowPolicies
		var ok bool
		qualified, ok = rowfilter.MySQLScopeTable(p.ObjectName, s.Datasource.Database)
		if !ok {
			result.issue("policy_conflict", p.ID)
			return grant, nil
		}
	}
	if _, err := resolve([]model.Policy{p}, "readonly"); err != nil {
		result.issue("policy_conflict", p.ID)
		return grant, nil
	}
	// Validate every mapped value, including dormant mappings. Even a
	// deny-all recovery scope needs an enrolled owner column.
	required := map[string][]string{rule.TenantColumn: {rule.TenantValue}, rule.OwnerColumn: nil}
	for _, u := range rule.Users {
		required[rule.OwnerColumn] = append(required[rule.OwnerColumn], u.Value)
	}
	for _, r := range rule.Roles {
		if r.Scope == "fixed" {
			required[r.Column] = append(required[r.Column], r.Value)
		}
	}
	for _, other := range s.Policies {
		if other.ID == p.ID {
			continue
		}
		if other.ObjectName != qualified || other.Action != "allow" || rowfilter.IsMCPScope(other.RowFilter) ||
			other.TenantID != p.TenantID || other.DatasourceID != p.DatasourceID || other.AgentID != p.AgentID {
			result.issue("policy_conflict", other.ID)
			continue
		}
		if !mysql && other.ObjectType == "table" && other.RowFilter != nil {
			continue
		}
		if other.ObjectType != "column" || grant.ID != "" || other.RowFilter != nil {
			result.issue("policy_conflict", other.ID)
			continue
		}
		grant = other
	}
	b := grant.RelationBinding
	if b == nil || b.Status != "healthy" || b.StableObjectID == nil || b.CatalogFingerprint == nil || grant.RelationBindingID == nil ||
		*grant.RelationBindingID != b.ID || b.PolicyID != grant.ID || b.SchemaName+"."+b.RelationName != qualified ||
		b.DatasourceID != p.DatasourceID || len(grant.ColumnStaging) > 0 {
		return model.Policy{}, nil
	}
	found := map[string]bool{}
	output := false
	for _, permission := range grant.ColumnPermissions {
		if permission.PolicyID != grant.ID || permission.ParentRevision != grant.Revision || permission.RelationEnrollmentID != b.ID {
			return model.Policy{}, nil
		}
		if permission.Usage == "reference" {
			found[permission.ColumnName] = true
		}
		if permission.Usage == "output" {
			output = true
		}
	}
	for name := range required {
		if !found[name] {
			return model.Policy{}, nil
		}
	}
	if !output {
		return model.Policy{}, nil
	}
	return grant, required
}
