package parser

import (
	"strings"

	"vitess.io/vitess/go/vt/sqlparser"
)

// MySQLColumnJoinShape records which base relation each column belongs to.
// It is syntax evidence only. Execution must bind both physical catalogs and
// keep their metadata locks for the full authorization and delivery checks.
type MySQLColumnJoinShape struct {
	Relations [2]MySQLColumnSelectShape
	Outputs   []string
}

func ParseMySQLColumnJoinShape(raw string) (shape MySQLColumnJoinShape, parseErr error) {
	defer func() {
		if recover() != nil {
			shape = MySQLColumnJoinShape{}
			parseErr = errMySQLColumnShape
		}
	}()
	node, err := mysqlClosedColumnSelect(raw)
	if err != nil {
		return shape, err
	}
	join, ok := node.From[0].(*sqlparser.JoinTableExpr)
	if !ok || join == nil || join.Join != sqlparser.NormalJoinType ||
		join.Condition == nil || len(join.Condition.Using) != 0 {
		return shape, errMySQLColumnShape
	}
	left, ok := mysqlJoinBase(join.LeftExpr)
	if !ok {
		return shape, errMySQLColumnShape
	}
	right, ok := mysqlJoinBase(join.RightExpr)
	if !ok || right.Schema != left.Schema || strings.EqualFold(right.Table, left.Table) || strings.EqualFold(right.Alias, left.Alias) {
		return shape, errMySQLColumnShape
	}
	shape.Relations = [2]MySQLColumnSelectShape{left, right}
	condition, ok := join.Condition.On.(*sqlparser.ComparisonExpr)
	if !ok || condition == nil || condition.Operator != sqlparser.EqualOp || condition.Modifier != 0 || condition.Escape != nil {
		return MySQLColumnJoinShape{}, errMySQLColumnShape
	}
	firstTable, firstColumn := shape.column(condition.Left)
	secondTable, secondColumn := shape.column(condition.Right)
	if firstTable < 0 || secondTable < 0 || firstTable == secondTable {
		return MySQLColumnJoinShape{}, errMySQLColumnShape
	}
	shape.reference(firstTable, firstColumn, "join_where")
	shape.reference(secondTable, secondColumn, "join_where")
	projections := node.GetColumns()
	if len(projections) == 0 || len(projections) > 128 {
		return MySQLColumnJoinShape{}, errMySQLColumnShape
	}
	outputNames := make(map[string]struct{}, len(projections))
	for index, expression := range projections {
		item, ok := expression.(*sqlparser.AliasedExpr)
		if !ok || item == nil {
			return MySQLColumnJoinShape{}, errMySQLColumnShape
		}
		relation, name := shape.column(item.Expr)
		if relation < 0 {
			return MySQLColumnJoinShape{}, errMySQLColumnShape
		}
		label := item.As.String()
		if label == "" {
			label = name
		}
		folded := strings.ToLower(label)
		if _, duplicate := outputNames[folded]; duplicate || !mysqlColumnIdentifier(label) {
			return MySQLColumnJoinShape{}, errMySQLColumnShape
		}
		outputNames[folded] = struct{}{}
		shape.Outputs = append(shape.Outputs, label)
		shape.Relations[relation].Uses = append(shape.Relations[relation].Uses,
			MySQLColumnUse{Name: name, Usage: "output", Site: "target", OutputIndex: index})
	}
	if node.Where != nil && !shape.addWhere(node.Where.Expr, 0) {
		return MySQLColumnJoinShape{}, errMySQLColumnShape
	}
	if len(node.OrderBy) > 16 {
		return MySQLColumnJoinShape{}, errMySQLColumnShape
	}
	for _, order := range node.OrderBy {
		if order == nil {
			return MySQLColumnJoinShape{}, errMySQLColumnShape
		}
		relation, column := shape.column(order.Expr)
		if relation < 0 {
			return MySQLColumnJoinShape{}, errMySQLColumnShape
		}
		shape.reference(relation, column, "order_by")
	}
	if node.Limit != nil && (node.Limit.Offset != nil || !mysqlColumnBoundedUint(node.Limit.Rowcount, 10000)) {
		return MySQLColumnJoinShape{}, errMySQLColumnShape
	}
	return shape, nil
}

func mysqlJoinBase(node sqlparser.TableExpr) (MySQLColumnSelectShape, bool) {
	item, ok := node.(*sqlparser.AliasedTableExpr)
	if !ok || item == nil || len(item.Partitions) != 0 || len(item.Hints) != 0 || len(item.Columns) != 0 {
		return MySQLColumnSelectShape{}, false
	}
	table, ok := item.Expr.(sqlparser.TableName)
	shape := MySQLColumnSelectShape{Schema: table.Qualifier.String(), Table: table.Name.String(), Alias: item.As.String()}
	return shape, ok && mysqlColumnIdentifier(shape.Schema) && mysqlColumnIdentifier(shape.Table) && mysqlColumnIdentifier(shape.Alias)
}

func (shape *MySQLColumnJoinShape) column(value sqlparser.Expr) (int, string) {
	name, ok := value.(*sqlparser.ColName)
	if !ok || name == nil || name.Qualifier.Name.IsEmpty() {
		return -1, ""
	}
	for index := range shape.Relations {
		if shape.Relations[index].validColumn(name) {
			return index, name.Name.String()
		}
	}
	return -1, ""
}

func (shape *MySQLColumnJoinShape) reference(relation int, column, site string) {
	uses := &shape.Relations[relation].Uses
	*uses = append(*uses, MySQLColumnUse{Name: column, Usage: "reference", Site: site, OutputIndex: -1})
}

func (shape *MySQLColumnJoinShape) addWhere(value sqlparser.Expr, depth int) bool {
	if depth > 16 || len(shape.Relations[0].Uses)+len(shape.Relations[1].Uses) >= 256 {
		return false
	}
	switch predicate := value.(type) {
	case *sqlparser.AndExpr:
		return shape.addWhere(predicate.Left, depth+1) && shape.addWhere(predicate.Right, depth+1)
	case *sqlparser.ComparisonExpr:
		relation, _ := shape.column(predicate.Left)
		return relation >= 0 && shape.Relations[relation].appendPredicate(predicate, depth)
	case *sqlparser.IsExpr:
		relation, _ := shape.column(predicate.Left)
		return relation >= 0 && shape.Relations[relation].appendPredicate(predicate, depth)
	default:
		return false
	}
}
