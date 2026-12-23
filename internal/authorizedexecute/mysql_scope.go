package authorizedexecute

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"

	"github.com/cuipengdba/agentsql/internal/authorizedexecute/internal/businessdb"
	"github.com/cuipengdba/agentsql/internal/parser"
	"github.com/cuipengdba/agentsql/internal/rowfilter"
)

type mysqlScopePlan struct {
	relation, digest string
	terms            []rowfilter.ScopeTerm
	values           []string
}

func (plan mysqlScopePlan) validateCatalog(catalog businessdb.MySQLBoundCatalog) error {
	if plan.relation != catalog.Schema+"."+catalog.Table {
		return &AuthError{Reason: ReasonRowFilterUnsupported}
	}
	for _, term := range plan.terms {
		found := false
		for _, col := range catalog.Columns {
			if col.Name == term.Column && col.AcceptsScopeValue(term.Value) {
				found = true
				break
			}
		}
		if !found {
			return &AuthError{Reason: ReasonRowFilterUnsupported}
		}
	}
	return nil
}

// Resolve at most one dedicated, verified template. An unmatched scope
// blocks the request, including joins and unrelated tables on the same Agent.
func resolveMySQLScope(ctx context.Context, request *authorizedSelectRequest, shape *parser.MySQLColumnSelectShape) (mysqlScopePlan, error) {
	var plan mysqlScopePlan
	denied := &AuthError{Reason: ReasonRowFilterUnsupported}
	index := -1
	for i, p := range request.Policies {
		if p.RowFilter != nil {
			if index != -1 {
				return plan, denied
			}
			index = i
		}
	}
	if index < 0 {
		if request.CheckMCPScope != nil || request.MySQLScopeUser != "" || request.MySQLScopeEmployee != "" || len(request.MySQLScopeRoles) != 0 || len(request.ScopeColumns) != 0 {
			return plan, denied
		}
		return plan, nil
	}
	p, a, ds := request.Policies[index], request.Agent, request.Datasource
	if shape == nil || ds.DBType != "mysql" || a.ID == "" || a.TenantID == "" || ds.ID == "" || a.TenantID != ds.TenantID || a.Level != "readonly" || a.TaskGrantID != "" ||
		p.AgentID != a.ID || p.DatasourceID != ds.ID || p.TenantID != a.TenantID || p.ID == "" || p.Revision <= 0 || p.Action != "allow" || p.ObjectType != "table" ||
		p.Columns != nil || p.RelationBindingID != nil || p.RelationBinding != nil || len(p.ColumnPermissions) != 0 || len(p.ColumnStaging) != 0 || p.LegacyUnrepresentable ||
		request.CheckMCPScope == nil || request.MySQLScopeUser == "" || len(request.MySQLScopeRoles) == 0 || len(request.ScopeColumns) != 0 ||
		request.ControlRevisionDigest == "" || request.CheckMCPScope(ctx) != nil {
		return plan, denied
	}
	target, ok := rowfilter.MySQLScopeTable(p.ObjectName, ds.Database)
	if !ok || shape.Schema != ds.Database || target != shape.Schema+"."+shape.Table || len(request.Policies) != 2 {
		return plan, denied
	}
	grant := request.Policies[1-index]
	if grant.AgentID != a.ID || grant.TenantID != a.TenantID || grant.DatasourceID != ds.ID ||
		grant.ObjectName != target || grant.ObjectType != "column" || grant.Action != "allow" {
		return plan, denied
	}
	cfg, err := rowfilter.ParseMCPScope(*p.RowFilter)
	if err != nil {
		return plan, denied
	}
	if request.MySQLScopeEmployee != "" {
		cfg, err = cfg.WithVerifiedEmployee(request.MySQLScopeUser, request.MySQLScopeEmployee)
		if err != nil {
			return plan, denied
		}
	}
	terms, err := cfg.Terms(request.MySQLScopeUser, request.MySQLScopeRoles)
	if err != nil {
		return plan, denied
	}
	var names, values []string
	for _, term := range terms {
		names = append(names, term.Column)
		values = append(values, term.Value)
	}
	effective, bound, err := parser.BindMySQLScope(request.SQL, ds.Database, names)
	if err != nil || bound.Schema != shape.Schema || bound.Table != shape.Table || bound.Alias != shape.Alias || !slices.Equal(bound.Outputs, shape.Outputs) {
		return plan, denied
	}
	// The binder fingerprints the rewritten SQL and exact uses. The audit
	// digest also binds the positional parameters without recording their text.
	payload, err := json.Marshal([]any{"mysql-scope-v1", target, request.ControlRevisionDigest, effective, terms})
	if err != nil {
		return plan, denied
	}
	sum := sha256.Sum256(payload)
	request.Policies = slices.Clone(request.Policies)
	request.Policies[index].ObjectName = target
	request.SQL = effective
	*shape = bound
	return mysqlScopePlan{relation: target, digest: hex.EncodeToString(sum[:]), terms: terms, values: values}, nil
}
