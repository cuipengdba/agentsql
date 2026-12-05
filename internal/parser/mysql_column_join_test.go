package parser

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseMySQLColumnJoinShapeBindsEachUse(t *testing.T) {
	const query = `SELECT o.id AS order_id, c.phone AS contact
		FROM app.orders AS o INNER JOIN app.customers AS c ON o.customer_id = c.id
		WHERE o.id = 10 AND c.phone IS NOT NULL ORDER BY o.id LIMIT 20`
	shape, err := ParseMySQLColumnJoinShape(query)
	require.NoError(t, err)
	require.Equal(t, []string{"order_id", "contact"}, shape.Outputs)
	require.Equal(t, "orders", shape.Relations[0].Table)
	require.Equal(t, "customers", shape.Relations[1].Table)
	require.Equal(t, []MySQLColumnUse{
		{Name: "customer_id", Usage: "reference", Site: "join_where", OutputIndex: -1},
		{Name: "id", Usage: "output", Site: "target", OutputIndex: 0},
		{Name: "id", Usage: "reference", Site: "where", OutputIndex: -1},
		{Name: "id", Usage: "reference", Site: "order_by", OutputIndex: -1},
	}, shape.Relations[0].Uses)
	require.Equal(t, []MySQLColumnUse{
		{Name: "id", Usage: "reference", Site: "join_where", OutputIndex: -1},
		{Name: "phone", Usage: "output", Site: "target", OutputIndex: 1},
		{Name: "phone", Usage: "reference", Site: "where", OutputIndex: -1},
	}, shape.Relations[1].Uses)
}

func TestParseMySQLColumnJoinShapeRejectsUnprovenRelations(t *testing.T) {
	for _, tc := range []struct {
		name string
		sql  string
	}{
		{"unqualified output", `SELECT id FROM app.orders o JOIN app.customers c ON o.customer_id = c.id`},
		{"wildcard output", `SELECT c.* FROM app.orders o JOIN app.customers c ON o.customer_id = c.id`},
		{"duplicate output labels", `SELECT o.id AS item, c.id AS ITEM FROM app.orders o JOIN app.customers c ON o.customer_id = c.id`},
		{"outer join", `SELECT o.id FROM app.orders o LEFT JOIN app.customers c ON o.customer_id = c.id`},
		{"left operand only", `SELECT o.id FROM app.orders o JOIN app.customers c ON o.customer_id = o.id`},
		{"implicit keys", `SELECT o.id FROM app.orders o JOIN app.customers c USING (id)`},
		{"cross database", `SELECT o.id FROM app.orders o JOIN other.customers c ON o.customer_id = c.id`},
		{"multiple joins", `SELECT o.id FROM app.orders o JOIN app.customers c ON o.customer_id = c.id JOIN app.items i ON i.id = o.id`},
		{"derived relation", `SELECT o.id FROM app.orders o JOIN (SELECT id FROM app.customers) c ON o.customer_id = c.id`},
		{"same table twice", `SELECT o.id FROM app.orders o JOIN app.orders c ON o.id = c.id`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseMySQLColumnJoinShape(tc.sql)
			require.ErrorIs(t, err, errMySQLColumnShape)
		})
	}
}
