package chatbi

import (
	"slices"
	"strconv"
	"strings"

	"github.com/cuipengdba/agentsql/internal/parser"
	pgquery "github.com/pganalyze/pg_query_go/v5"
)

// Shared chart queries start with an owner-approved projection containing
// only references to columns of one PostgreSQL table. The viewer's own
// gateway binding supplies all row restrictions at execution.
func sharedDashboardProjection(sql string) (string, error) {
	const maximumColumns = 8
	const maximumRows = 100
	if len(sql) > 4096 {
		return "", ErrInvalidDashboard
	}
	query, err := parser.ParsePostgresClosedSelect(sql)
	if err != nil || len(query.Relations) != 1 || query.From.Relation == nil ||
		query.Where != nil || len(query.Targets) < 2 || len(query.Targets) > maximumColumns {
		return "", ErrInvalidDashboard
	}
	relation := *query.From.Relation
	if relation.Alias != "" || relation.Schema == "" || relation.Name == "" {
		return "", ErrInvalidDashboard
	}
	columns := make([]string, 0, len(query.Targets))
	for _, target := range query.Targets {
		if target.Kind != parser.PostgresClosedColumn || len(target.Column) != 1 ||
			target.Column[0] == "" || slices.Contains(columns, target.Column[0]) {
			return "", ErrInvalidDashboard
		}
		columns = append(columns, target.Column[0])
	}
	tree, err := pgquery.Parse(sql)
	if err != nil || len(tree.GetStmts()) != 1 {
		return "", ErrInvalidDashboard
	}
	selectStmt := tree.GetStmts()[0].GetStmt().GetSelectStmt()
	if selectStmt == nil {
		return "", ErrInvalidDashboard
	}
	for _, item := range selectStmt.GetTargetList() {
		if item.GetResTarget().GetName() != "" {
			return "", ErrInvalidDashboard
		}
	}
	rows := maximumRows
	if limit := selectStmt.GetLimitCount(); limit != nil {
		rows = int(limit.GetAConst().GetIval().GetIval())
		if rows < 1 || rows > maximumRows {
			return "", ErrInvalidDashboard
		}
	}

	quote := func(identifier string) string {
		return `"` + strings.ReplaceAll(identifier, `"`, `""`) + `"`
	}
	identifiers := make([]string, 0, len(columns))
	for _, column := range columns {
		identifiers = append(identifiers, quote(column))
	}
	return "SELECT " + strings.Join(identifiers, ", ") + " FROM " +
		quote(relation.Schema) + "." + quote(relation.Name) + " LIMIT " + strconv.Itoa(rows), nil
}
