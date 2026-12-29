package chatbi

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSingleRelationPromptUsesOnlyCurrentVisibleTable(t *testing.T) {
	cols := []Column{{Schema: "app", Table: "orders", Name: "order_id"}, {Schema: "app", Table: "orders", Name: "region"}}
	require.Contains(t, singleRelationPrompt("mysql", cols), "COUNT(*) AS total_rows FROM app.orders")
	require.Contains(t, singleRelationPrompt("pg", cols), "pg_catalog.count(*) AS total_rows FROM app.orders")
	require.Empty(t, singleRelationPrompt("pg", nil))
	for _, c := range []Column{{Schema: "app", Table: "items"}, {Schema: "ops", Table: "orders"}, {Schema: "app", Table: "order details"}, {Table: "orders"}} {
		require.Empty(t, singleRelationPrompt("pg", []Column{cols[0], c}))
	}
	require.Empty(t, singleRelationPrompt("pg", []Column{{Schema: "sales region", Table: "orders"}}))
}
