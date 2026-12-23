package policy

import (
	"fmt"
	"strings"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/rowfilter"
)

// Resolver merges already-loaded policy rows without accessing storage.
type Resolver struct{}

// NewResolver returns a stateless policy resolver.
func NewResolver() *Resolver {
	return &Resolver{}
}

// Resolve merges policy rows for one Agent and datasource. The caller supplies
// the authenticated Agent level; the resolver never infers it.
func (resolver *Resolver) Resolve(
	policies []model.Policy,
	level string,
) (*model.PolicyDecision, error) {
	return resolver.resolve(policies, level, "")
}

// ResolveWithPostgresRowPolicies validates the narrow PostgreSQL row-rule
// shape for policy configuration and B2 preflight. For data queries, callers
// must also route the exact SELECT through the active B2 binder; this coarse
// decision alone cannot authorize or execute a row-filtered SQL.
func (resolver *Resolver) ResolveWithPostgresRowPolicies(policies []model.Policy, level string) (*model.PolicyDecision, error) {
	return resolver.resolve(policies, level, "postgres")
}

// ResolveWithMySQLRowPolicies admits only structured scopes. The selected
// database and physical table still require verification by the MySQL binder.
func (resolver *Resolver) ResolveWithMySQLRowPolicies(policies []model.Policy, level string) (*model.PolicyDecision, error) {
	return resolver.resolve(policies, level, "mysql")
}

func (resolver *Resolver) resolve(policies []model.Policy, level string, dialect string) (*model.PolicyDecision, error) {
	if resolver == nil {
		return nil, fmt.Errorf("resolve policies: nil resolver")
	}
	if !validLevel(level) {
		return nil, fmt.Errorf("resolve policies: invalid agent level %q", level)
	}

	decision := &model.PolicyDecision{
		AllowedTables: []string{},
		DeniedTables:  []string{},
		AllowedKeys:   []string{},
		DeniedKeys:    []string{},
		HashFieldACL:  make(map[string][]string),
		ColumnACL:     make(map[string][]string),
		Level:         level,
	}
	allowedSeen := make(map[string]struct{})
	deniedSeen := make(map[string]struct{})
	columnSeen := make(map[string]map[string]struct{})

	for index, stored := range policies {
		objectType := strings.TrimSpace(stored.ObjectType)
		action := strings.TrimSpace(stored.Action)
		if objectType != stored.ObjectType || !validObjectType(objectType) {
			return nil, fmt.Errorf(
				"resolve policy at position %d: invalid object type %q",
				index,
				stored.ObjectType,
			)
		}
		if action != stored.Action || (action != "allow" && action != "deny") {
			return nil, fmt.Errorf(
				"resolve policy at position %d: invalid action %q",
				index,
				stored.Action,
			)
		}
		if stored.RowFilter != nil {
			parts := strings.Split(stored.ObjectName, ".")
			exact := dialect == "postgres" && len(parts) == 2 && parts[0] != "" && parts[1] != "" && parts[0] != "*" && parts[1] != "*"
			if dialect == "mysql" && rowfilter.IsMCPScope(stored.RowFilter) {
				exact = rowfilter.MySQLScopeName(stored.ObjectName)
			}
			if !exact || objectType != "table" || action != "allow" || stored.Columns != nil ||
				stored.RelationBindingID != nil || stored.RelationBinding != nil ||
				len(stored.ColumnPermissions) != 0 || len(stored.ColumnStaging) != 0 || stored.LegacyUnrepresentable {
				return nil, fmt.Errorf("resolve policy at position %d: row filter requires an exact B2 table allow", index)
			}
			if rowfilter.IsMCPScope(stored.RowFilter) {
				if _, err := rowfilter.ParseMCPScope(*stored.RowFilter); err != nil || level != "readonly" || stored.AgentID == "" || stored.DatasourceID == "" {
					return nil, fmt.Errorf("resolve policy at position %d: invalid MCP row scope", index)
				}
			} else if _, err := rowfilter.CompilePredicate(*stored.RowFilter); err != nil {
				return nil, fmt.Errorf("resolve policy at position %d: unsupported row filter: %w", index, err)
			}
		}
		if objectType == "key_field" {
			keyScope, field, err := ParseHashFieldScope(stored.ObjectName)
			if err != nil {
				return nil, fmt.Errorf("resolve policy at position %d: %w", index, err)
			}
			if action != "allow" || stored.Columns != nil || stored.RowFilter != nil ||
				stored.RelationBindingID != nil || len(stored.ColumnPermissions) != 0 {
				return nil, fmt.Errorf("resolve policy at position %d: invalid Hash field grant", index)
			}
			decision.HashFieldACL[keyScope] = append(decision.HashFieldACL[keyScope], field)
			continue
		}
		if objectType == "key" {
			if err := ValidateKeyScope(stored.ObjectName); err != nil {
				return nil, fmt.Errorf("resolve policy at position %d: %w", index, err)
			}
			if stored.Columns != nil || stored.RowFilter != nil || stored.RelationBindingID != nil || len(stored.ColumnPermissions) != 0 {
				return nil, fmt.Errorf("resolve policy at position %d: key policy cannot carry SQL constraints", index)
			}
			if action == "deny" {
				decision.DeniedKeys = append(decision.DeniedKeys, stored.ObjectName)
			} else {
				decision.AllowedKeys = append(decision.AllowedKeys, stored.ObjectName)
			}
			continue
		}
		if err := ValidateTablePatterns([]string{stored.ObjectName}); err != nil {
			return nil, fmt.Errorf("resolve policy at position %d: %w", index, err)
		}

		if objectType == "column" {
			if err := validateColumnObject(stored.ObjectName); err != nil {
				return nil, fmt.Errorf("resolve policy at position %d: %w", index, err)
			}
			if action != "allow" {
				return nil, fmt.Errorf(
					"resolve policy at position %d: column deny cannot be represented safely",
					index,
				)
			}
			columns, err := policyColumns(stored.Columns)
			if stored.Columns == nil && stored.RelationBinding != nil &&
				stored.RelationBinding.Status == "healthy" && stored.RelationBindingID != nil &&
				*stored.RelationBindingID == stored.RelationBinding.ID {
				// Formal grants can be narrower by usage than the legacy CSV. The
				// R010 projection gate uses only output names as a coarse check;
				// the B2 authorizer remains authoritative for every reference.
				columns = nil
				for _, permission := range stored.ColumnPermissions {
					if permission.RelationEnrollmentID == stored.RelationBinding.ID && permission.Usage == "output" {
						columns = append(columns, permission.ColumnName)
					}
				}
				if len(columns) != 0 {
					err = nil
				}
			}
			if err != nil {
				return nil, fmt.Errorf("resolve policy at position %d: %w", index, err)
			}
			if _, exists := columnSeen[stored.ObjectName]; !exists {
				columnSeen[stored.ObjectName] = make(map[string]struct{})
			}
			for _, column := range columns {
				if _, exists := columnSeen[stored.ObjectName][column]; exists {
					continue
				}
				columnSeen[stored.ObjectName][column] = struct{}{}
				decision.ColumnACL[stored.ObjectName] = append(
					decision.ColumnACL[stored.ObjectName],
					column,
				)
			}
			continue
		}

		if action == "deny" {
			if _, exists := deniedSeen[stored.ObjectName]; !exists {
				deniedSeen[stored.ObjectName] = struct{}{}
				decision.DeniedTables = append(decision.DeniedTables, stored.ObjectName)
			}
			continue
		}
		if _, denied := deniedSeen[stored.ObjectName]; denied {
			continue
		}
		if _, exists := allowedSeen[stored.ObjectName]; !exists {
			allowedSeen[stored.ObjectName] = struct{}{}
			decision.AllowedTables = append(decision.AllowedTables, stored.ObjectName)
		}
	}

	if len(deniedSeen) > 0 {
		filtered := make([]string, 0, len(decision.AllowedTables))
		for _, pattern := range decision.AllowedTables {
			if _, denied := deniedSeen[pattern]; !denied {
				filtered = append(filtered, pattern)
			}
		}
		decision.AllowedTables = filtered
	}
	return decision, nil
}

func validLevel(level string) bool {
	switch level {
	case "readonly", "dml", "ddl":
		return true
	default:
		return false
	}
}

func validObjectType(objectType string) bool {
	switch objectType {
	case "database", "schema", "table", "column", "key", "key_field":
		return true
	default:
		return false
	}
}

func policyColumns(columns *string) ([]string, error) {
	if columns == nil {
		return nil, fmt.Errorf("column policy has no columns")
	}
	parts := strings.Split(*columns, ",")
	result := make([]string, 0, len(parts))
	seen := make(map[string]struct{})
	for _, part := range parts {
		// Preserve identifier case for quoted names; only storage separators are trimmed.
		column := strings.TrimSpace(part)
		if column == "" {
			return nil, fmt.Errorf("column policy contains an empty identifier")
		}
		if _, exists := seen[column]; exists {
			continue
		}
		seen[column] = struct{}{}
		result = append(result, column)
	}
	return result, nil
}
