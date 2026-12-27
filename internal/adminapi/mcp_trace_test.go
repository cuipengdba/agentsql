package adminapi

import (
	"net/http/httptest"
	"testing"

	"github.com/cuipengdba/agentsql/internal/mcptrace"
	"github.com/stretchr/testify/require"
)

func TestMCPTraceAuditFilter(t *testing.T) {
	const path = "/api/v1/audit?mcp_trace_id="
	id := mcptrace.New()
	filter, err := auditFilterFromRequest(httptest.NewRequest("GET", path+id, nil))
	require.NoError(t, err)
	require.False(t, filter.IsEmpty())
	require.NotNil(t, filter.MCPTraceID)
	require.Equal(t, id, *filter.MCPTraceID)
	require.Equal(t, id, buildExportAuditFilters(filter).MCPTraceID)
	for _, value := range []string{"", id + "%0A", "%25", id + "&mcp_trace_id=" + id, id[:12], "private-value"} {
		_, err := auditFilterFromRequest(httptest.NewRequest("GET", path+value, nil))
		require.EqualError(t, err, "invalid mcp_trace_id")
	}
}
