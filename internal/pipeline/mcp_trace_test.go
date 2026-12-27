package pipeline

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/cuipengdba/agentsql/internal/mcptrace"
	"github.com/stretchr/testify/require"
)

func TestMCPTraceAuditDoesNotChangeAuthorizationOrLogFailedSQL(t *testing.T) {
	req := Request{MCPTool: "query", DelegatedUserID: "synthetic", SQL: "SELECT 'sample-value'", MCPTraceID: mcptrace.New(), MCPCallID: mcptrace.New()}
	for _, decision := range []string{"allow", "deny", "error"} {
		event, err := mapAuditLog(req, nil, nil, nil, Response{}, nil, decision, nil, time.Now())
		require.NoError(t, err)
		require.NotNil(t, event.DetailsJSON)
		var detail auditEventDetails
		require.NoError(t, json.Unmarshal([]byte(*event.DetailsJSON), &detail))
		require.Equal(t, req.MCPTraceID, detail.MCPTraceID)
		require.Equal(t, req.MCPCallID, detail.MCPCallID)
		require.Equal(t, req.DelegatedUserID, detail.DelegatedUserID)
		require.NotContains(t, *event.DetailsJSON, "sample-value")
		if decision == "allow" {
			require.NotNil(t, event.SQLRaw)
		} else {
			require.Nil(t, event.SQLRaw)
			require.Nil(t, event.SQLNorm)
		}
	}
	req.MCPTraceID = "invalid-receipt"
	log, err := mapAuditLog(req, nil, nil, nil, Response{}, nil, "deny", nil, time.Now())
	require.NoError(t, err)
	require.NotNil(t, log.DetailsJSON)
	require.NotContains(t, *log.DetailsJSON, "invalid-receipt")
	require.NotContains(t, *log.DetailsJSON, "mcp_call_id")
}
