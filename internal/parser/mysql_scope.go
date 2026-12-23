package parser

import (
	"strings"

	"vitess.io/vitess/go/vt/sqlparser"
)

// BindMySQLScope builds only from the already closed single-table grammar.
// Keep the entire original boolean expression in parentheses, attach only
// source-qualified physical columns, and bind identity values separately.
// No user SQL is scanned for a WHERE position or spliced into the query.
func BindMySQLScope(raw, database string, columns []string) (string, MySQLColumnSelectShape, error) {
	reject := func() (string, MySQLColumnSelectShape, error) {
		return "", MySQLColumnSelectShape{}, errMySQLColumnShape
	}
	if len(columns) < 2 || len(columns) > 3 || !mysqlColumnIdentifier(database) || strings.ContainsAny(raw, "\\\"\x00") {
		return reject()
	}
	shape, err := ParseMySQLColumnSelectShape(raw)
	if err != nil || shape.Schema != "" && shape.Schema != database {
		return reject()
	}
	shape.Schema = database
	node, err := mysqlClosedColumnSelect(raw)
	if err != nil {
		return reject()
	}
	// Escaping of string delimiters must not depend on the server sql_mode.
	err = sqlparser.Walk(func(n sqlparser.SQLNode) (bool, error) {
		if literal, ok := n.(*sqlparser.Literal); ok && literal.Type == sqlparser.StrVal && strings.ContainsAny(literal.Val, "'\\\x00\n\r\t\b\x1a") {
			return false, errMySQLColumnShape
		}
		return true, nil
	}, node)
	if err != nil {
		return reject()
	}
	source := node.From[0].(*sqlparser.AliasedTableExpr)
	table := source.Expr.(sqlparser.TableName)
	table.Qualifier = sqlparser.NewIdentifierCS(database)
	source.Expr = table
	qualifier := shape.Alias
	if qualifier == "" {
		qualifier = shape.Table
	}
	where, order, limit := node.Where, node.OrderBy, node.Limit
	node.Where, node.OrderBy, node.Limit = nil, nil, nil
	parts := make([]string, 0, 4)
	if where != nil {
		parts = append(parts, "("+sqlparser.String(where.Expr)+")")
	}
	for _, name := range columns {
		if !mysqlColumnIdentifier(name) {
			return reject()
		}
		parts = append(parts, "CAST(`"+qualifier+"`.`"+name+"` AS BINARY) = CAST(? AS BINARY)")
		shape.Uses = append(shape.Uses, MySQLColumnUse{Name: name, Usage: "reference", Site: "where", OutputIndex: -1})
	}
	out := sqlparser.String(node) + " WHERE " + strings.Join(parts, " AND ")
	if len(order) > 0 {
		out += " " + strings.TrimSpace(sqlparser.String(order))
	}
	if limit != nil {
		out += " " + strings.TrimSpace(sqlparser.String(limit))
	}
	if len(out) > 64<<10 || len(shape.Uses) > 256 {
		return reject()
	}
	return out, shape, nil
}
