package chatbi

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSingleRelationPromptUsesOnlyCurrentVisibleTable(t *testing.T) {
	cols := []Column{{Schema: "app", Table: "orders", Name: "order_id"}, {Schema: "app", Table: "orders", Name: "region"}}
	require.Contains(t, singleRelationPrompt(cols), "FROM app.orders")
	require.Contains(t, singleRelationPrompt(cols[:1]), "only visible column is order_id")
	require.Empty(t, singleRelationPrompt(nil))
	for _, c := range []Column{{Schema: "app", Table: "items"}, {Schema: "ops", Table: "orders"}, {Schema: "app", Table: "order details"}, {Table: "orders"}} {
		require.Empty(t, singleRelationPrompt([]Column{cols[0], c}))
	}
	require.Empty(t, singleRelationPrompt([]Column{{Schema: "sales region", Table: "orders"}}))
}
