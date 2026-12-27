package store

import (
	"context"
	"testing"

	"github.com/cuipengdba/agentsql/internal/mcptrace"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/stretchr/testify/require"
)

func TestMCPTraceAuditExactTenantScope(t *testing.T) {
	db := openTestStore(t)
	own, err := WithTenant(context.Background(), DefaultTenantID)
	require.NoError(t, err)
	other, err := WithTenant(context.Background(), "other")
	require.NoError(t, err)
	repo := db.AuditLogs()
	id, call := mcptrace.New(), mcptrace.New()
	insert := func(ctx context.Context, action, tool, detail string) {
		t.Helper()
		_, err := repo.Insert(ctx, model.AuditLog{Decision: "allow", Action: &action, MCPTool: &tool, DetailsJSON: &detail})
		require.NoError(t, err)
	}
	exchange := `{"mcp_trace_id":"` + id + `"}`
	query := `{"mcp_trace_id":"` + id + `","mcp_call_id":"` + call + `"}`
	insert(own, "cas_exchange", "", exchange)
	insert(own, "", "query", query)
	insert(own, "", "query", `{"mcp_trace_id":"`+id+`xxx"}`)
	insert(own, "", "query", `{"request_id":"`+id+`"}`)
	insert(own, "other", "", exchange)
	insert(other, "", "query", query)
	page, err := repo.FilteredPage(own, model.AuditFilter{MCPTraceID: &id}, 1, 10)
	require.NoError(t, err)
	require.Equal(t, int64(2), page.Total)
	single, err := repo.FilteredPage(own, model.AuditFilter{MCPTraceID: &call}, 1, 10)
	require.NoError(t, err)
	require.Equal(t, int64(1), single.Total)
	require.Equal(t, DefaultTenantID, single.List[0].TenantID)
}
