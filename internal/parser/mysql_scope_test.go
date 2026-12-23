package parser

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMySQLScopeUsesClosedSelectAndPhysicalNames(t *testing.T) {
	cols := []string{"tenant_code", "region", "owner_id"}
	sql, shape, err := BindMySQLScope("SELECT o.order_id AS owner_id FROM orders AS o WHERE o.status='paid' OR o.status='shipped' ORDER BY o.order_id LIMIT 7", "app", cols)
	require.NoError(t, err)
	require.Contains(t, sql, "(o.`status` = 'paid' or o.`status` = 'shipped') AND CAST(`o`.`tenant_code` AS BINARY) = CAST(? AS BINARY)")
	require.Contains(t, sql, "CAST(`o`.`owner_id` AS BINARY) = CAST(? AS BINARY) order by o.order_id")
	require.True(t, strings.HasSuffix(sql, "limit 7"))
	require.Equal(t, 3, strings.Count(sql, "?"))
	require.Equal(t, "app", shape.Schema)
	require.Equal(t, []string{"owner_id"}, shape.Outputs)
	for i, c := range cols {
		use := shape.Uses[len(shape.Uses)-len(cols)+i]
		require.Equal(t, MySQLColumnUse{Name: c, Usage: "reference", Site: "where", OutputIndex: -1}, use)
	}
	q, _, err := BindMySQLScope("select id from app.orders", "app", cols[:2])
	require.NoError(t, err)
	require.Contains(t, q, "from app.orders WHERE CAST(`orders`.`tenant_code` AS BINARY)")
}

func TestMySQLScopeRejectsAmbiguousQueries(t *testing.T) {
	for _, raw := range []string{"SELECT * FROM orders", "SELECT id FROM another.orders", "SELECT id FROM orders UNION SELECT id FROM orders",
		"SELECT x.id FROM orders x JOIN details d ON x.id=d.id", "SELECT id FROM orders; SELECT id FROM orders", "SELECT id FROM orders WHERE id=?",
		"SELECT id FROM orders WHERE status='one''two'", "SELECT id FROM orders WHERE status=\"paid\"", "SELECT id FROM orders WHERE id IN (SELECT id FROM sales)",
		"SELECT id FROM orders LIMIT 1 OFFSET 2", "SELECT id FROM orders FOR UPDATE", "SELECT count(*) FROM orders", "DELETE FROM orders"} {
		q, _, err := BindMySQLScope(raw, "app", []string{"tenant", "owner"})
		require.Error(t, err, raw)
		require.Empty(t, q)
	}
	for _, cols := range [][]string{{"one"}, {"tenant", "other.owner"}, {"tenant", "owner`"}, {"tenant", "region", "owner", "extra"}} {
		_, _, err := BindMySQLScope("SELECT id FROM orders", "app", cols)
		require.Error(t, err)
	}
}
