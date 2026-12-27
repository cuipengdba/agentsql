package adminapi

import (
	"context"
	"slices"

	"github.com/cuipengdba/agentsql/internal/config"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/policy"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/cuipengdba/agentsql/internal/rowfilter"
	"github.com/cuipengdba/agentsql/internal/store"
)

// Only the public side view goes on the wire. Equality terms, values and
// physical catalog identities stay local to one read-only comparison.
type mcpComparisonSide struct {
	AgentID      string   `json:"agent_id"`
	DatasourceID string   `json:"datasource_id"`
	Dialect      string   `json:"dialect"`
	Groups       []string `json:"groups"`
	Mode         string   `json:"mode"`
	State        string   `json:"state"`
	Scope        string   `json:"scope"`
	Issues       []string `json:"issues"`
	Outputs      []string `json:"outputs"`
	References   []string `json:"references"`
	MaskRules    int      `json:"mask_rules"`
}

type mcpComparisonResult struct {
	ReadAt         string              `json:"read_at"`
	Left           mcpComparisonSide   `json:"left"`
	Right          mcpComparisonSide   `json:"right"`
	RowChange      string              `json:"row_change"`
	OutputChange   string              `json:"output_change"`
	AddedOutputs   []string            `json:"added_outputs"`
	RemovedOutputs []string            `json:"removed_outputs"`
	Reasons        []string            `json:"reasons"`
	Review         mcpComparisonReview `json:"review"`
}

type comparisonColumn struct {
	ordinal int
	digest  string
}
type comparisonEvidence struct {
	view                               mcpComparisonSide
	object, fingerprint, schema, table string
	tenant, term                       rowfilter.ScopeTerm
	columns                            map[string]comparisonColumn
}

func (e *comparisonEvidence) stop(state, reason string) {
	e.view.State = state
	e.view.Issues = append(e.view.Issues, reason)
}

// Validate all known fields against the current, enrolled relation. Scope
// references are required for enforcement but confer no output grant.
func (e *comparisonEvidence) projection(grant model.Policy) bool {
	b := grant.RelationBinding
	// loadChildrenWith filters children by tenant in SQL, without populating
	// their optional TenantID. Reject any conflicting explicit identifier.
	if b == nil || (b.TenantID != "" && b.TenantID != grant.TenantID) || b.StableObjectID == nil || b.CatalogFingerprint == nil ||
		*b.StableObjectID == "" || *b.CatalogFingerprint == "" || b.SchemaName == "" || b.RelationName == "" {
		return false
	}
	e.object, e.fingerprint, e.schema, e.table = *b.StableObjectID, *b.CatalogFingerprint, b.SchemaName, b.RelationName
	e.columns = make(map[string]comparisonColumn)
	ordinals := make(map[int]string)
	outputs, references := []string{}, []string{}
	// Formal output/reference grants can legitimately be narrower than
	// legacy CSV columns. The latter must never create additional outputs.
	for _, p := range grant.ColumnPermissions {
		key := comparisonColumn{p.ColumnOrdinal, p.ColumnTypeDigest}
		if (p.TenantID != "" && p.TenantID != grant.TenantID) || p.ColumnName == "" || key.ordinal <= 0 || key.digest == "" {
			return false
		}
		if known, ok := e.columns[p.ColumnName]; ok && known != key {
			return false
		}
		if name, ok := ordinals[key.ordinal]; ok && name != p.ColumnName {
			return false
		}
		e.columns[p.ColumnName], ordinals[key.ordinal] = key, p.ColumnName
		switch p.Usage {
		case "output":
			outputs = append(outputs, p.ColumnName)
		case "reference":
			references = append(references, p.ColumnName)
		default:
			return false
		}
	}
	slices.Sort(outputs)
	slices.Sort(references)
	if len(outputs) == 0 || len(slices.Compact(outputs)) != len(outputs) || len(slices.Compact(references)) != len(references) {
		return false
	}
	e.view.Outputs, e.view.References = outputs, references
	return true
}

type comparisonCatalog func(context.Context, model.Datasource, model.Policy, map[string][]string) (func() error, error)

func compareMCPService(ctx context.Context, deps Deps, app config.MCPCASBridgeConfig, s store.AgentAccessSnapshot, roles []model.Role, groups []string, verify comparisonCatalog) comparisonEvidence {
	a, ds := s.Agent, s.Datasource
	e := comparisonEvidence{view: mcpComparisonSide{AgentID: a.ID, DatasourceID: ds.ID, Dialect: ds.DBType, Groups: groups,
		Mode: "unavailable", State: "blocked", Scope: "none", Issues: []string{}, Outputs: []string{}, References: []string{}, MaskRules: len(s.MaskRules)}}
	current := evaluateAgentAccess(policy.NewResolver(), s, a, nil, false)
	if !app.Enabled || a.ID != app.AgentID || a.TenantID != app.TenantID || a.Level != "readonly" || current.KeyState != "conditions_met" || a.TaskGrantID != "" {
		e.stop("blocked", "service_unavailable")
		return e
	}
	if ds.ID != app.DatasourceID || ds.TenantID != app.TenantID || (ds.DBType != "postgres" && ds.DBType != "mysql") {
		e.stop("blocked", "source_unavailable")
		return e
	}
	identity := inspectMCPIdentity(deps, app.TenantID, s, current)
	if identity == nil || (identity.Mode != "direct" && identity.Mode != "exchange") {
		e.stop("blocked", "identity_unavailable")
		return e
	}
	e.view.Mode = identity.Mode
	for _, check := range identity.Checks {
		if check.State != "blocked" {
			continue
		}
		switch check.Code {
		case "column_grant", "row_scope":
			e.stop("blocked", "policy_unavailable")
		case "agent":
			e.stop("blocked", "service_unavailable")
		default:
			e.stop("blocked", "identity_unavailable")
		}
		return e
	}
	var table model.Policy
	for _, p := range s.Policies {
		if rowfilter.IsMCPScope(p.RowFilter) {
			table = p
		}
	}
	if table.RowFilter == nil || table.LegacyUnrepresentable {
		e.stop("blocked", "policy_unavailable")
		return e
	}
	scope, err := rowfilter.ParseMCPScope(*table.RowFilter)
	if err != nil || len(scope.Users) != 0 {
		e.stop("blocked", "policy_unavailable")
		return e
	}
	var review migrationResult
	grant, refs := review.reviewTable(store.MCPScopeSnapshot{Current: table, Policies: s.Policies, Datasource: ds}, *table.RowFilter, scope)
	if len(review.Issues) != 0 || grant.ID == "" || len(refs) == 0 || verify == nil {
		e.stop("blocked", "policy_unavailable")
		return e
	}
	// Use the same fixed metadata checks as migration, releasing each lease
	// before acquiring the next (even when the same pool has one slot).
	closeLease, err := verify(ctx, ds, grant, refs)
	if closeLease != nil {
		if closeErr := closeLease(); closeErr != nil {
			err = closeErr
		}
	}
	if err != nil || closeLease == nil || ctx.Err() != nil {
		e.stop("blocked", "catalog_unavailable")
		return e
	}
	if !e.projection(grant) {
		e.stop("blocked", "policy_unavailable")
		return e
	}
	e.tenant = rowfilter.ScopeTerm{Column: scope.TenantColumn, Value: scope.TenantValue}
	e.resolveScope(app, roles, scope)
	return e
}

func (e *comparisonEvidence) resolveScope(app config.MCPCASBridgeConfig, roles []model.Role, scope *rowfilter.MCPScope) {
	for _, group := range e.view.Groups {
		if len(app.GroupRoleMap[group]) == 0 {
			e.stop("missing_mapping", "group_unmapped")
			return
		}
	}
	person, err := rbac.CASBridgePrincipal(app.TenantID, app.GroupRoleMap, "cas_preview", e.view.Groups, roles)
	if err != nil {
		e.stop("blocked", "role_unavailable")
		return
	}
	// The employee is a symbolic input, not an actual identity. Choose a
	// marker distinct from all fixed values so a coincidental equality
	// can never turn a conditional conflict into an apparent grant.
	matched := map[string]bool{}
	fixed := map[string]bool{}
	self, fixedOwner, otherColumn := false, false, false
	for _, rule := range scope.Roles {
		if !slices.Contains(person.RoleIDs, rule.RoleID) {
			continue
		}
		matched[rule.RoleID] = true
		if rule.Scope == "self" {
			self = true
			continue
		}
		fixed[rule.Value] = true
		if rule.Column == scope.OwnerColumn {
			fixedOwner = true
		} else {
			otherColumn = true
		}
	}
	if len(matched) == 0 {
		e.stop("missing_mapping", "scope_unmapped")
		return
	}
	if len(matched) != len(person.RoleIDs) {
		e.view.Issues = append(e.view.Issues, "partial_mapping")
	}
	marker := "P"
	for fixed[marker] {
		marker += "P"
	}
	dynamic, err := scope.WithVerifiedEmployee(person.UserID, marker)
	if err != nil {
		e.stop("blocked", "policy_unavailable")
		return
	}
	terms, err := dynamic.Terms(person.UserID, person.RoleIDs)
	if err != nil || len(terms) != 2 {
		if self && fixedOwner && !otherColumn && len(fixed) == 1 {
			e.stop("conflict", "employee_dependent")
		} else {
			e.stop("conflict", "scope_conflict")
		}
		return
	}
	e.view.Scope = "fixed"
	if self {
		e.view.Scope = "self"
		terms[1].Value = "" // Symbols from two services compare by column only.
	}
	e.term = terms[1]
	e.view.State = "conditional"
}

func sameComparisonObject(l, r comparisonEvidence) bool {
	if l.view.DatasourceID != r.view.DatasourceID || l.view.Dialect != r.view.Dialect || l.object == "" || l.object != r.object ||
		l.fingerprint == "" || l.fingerprint != r.fingerprint || l.schema != r.schema || l.table != r.table {
		return false
	}
	byOrdinal := map[int]string{}
	for name, col := range l.columns {
		byOrdinal[col.ordinal] = name
	}
	for name, col := range r.columns {
		if known, ok := l.columns[name]; ok && known != col {
			return false
		}
		if prior, ok := byOrdinal[col.ordinal]; ok && prior != name {
			return false
		}
	}
	return true
}

func compareMCPProjections(l, r comparisonEvidence) mcpComparisonResult {
	out := mcpComparisonResult{Left: l.view, Right: r.view, RowChange: "blocked", OutputChange: "blocked",
		AddedOutputs: []string{}, RemovedOutputs: []string{}, Reasons: []string{}}
	for _, s := range []mcpComparisonSide{l.view, r.view} {
		if s.State != "conditional" && s.State != "missing_mapping" {
			out.Reasons = append(out.Reasons, "side_blocked")
			return out
		}
	}
	sameObject := sameComparisonObject(l, r)
	if !sameObject || l.tenant != r.tenant {
		out.RowChange, out.OutputChange = "review", "review"
		if !sameObject {
			out.Reasons = append(out.Reasons, "different_object")
		} else {
			out.Reasons = append(out.Reasons, "different_tenant_scope")
		}
		return out
	}
	if l.view.State == "missing_mapping" || r.view.State == "missing_mapping" {
		out.Reasons = append(out.Reasons, "mapping_missing")
		if l.view.State == "conditional" {
			out.RowChange = "narrower"
		}
		if r.view.State == "conditional" {
			out.RowChange = "wider"
		}
		return out
	}
	switch {
	case l.view.Scope != r.view.Scope || l.term != r.term:
		out.RowChange = "review"
		out.Reasons = append(out.Reasons, "different_predicate")
	case l.view.Scope == "self":
		out.RowChange = "same"
		out.Reasons = append(out.Reasons, "same_employee_assumption")
	default:
		out.RowChange = "same"
	}
	for _, name := range r.view.Outputs {
		if _, found := slices.BinarySearch(l.view.Outputs, name); !found {
			out.AddedOutputs = append(out.AddedOutputs, name)
		}
	}
	for _, name := range l.view.Outputs {
		if _, found := slices.BinarySearch(r.view.Outputs, name); !found {
			out.RemovedOutputs = append(out.RemovedOutputs, name)
		}
	}
	switch {
	case len(out.AddedOutputs) > 0 && len(out.RemovedOutputs) > 0:
		out.OutputChange = "mixed"
	case len(out.AddedOutputs) > 0:
		out.OutputChange = "wider"
	case len(out.RemovedOutputs) > 0:
		out.OutputChange = "narrower"
	default:
		out.OutputChange = "same"
	}
	return out
}
