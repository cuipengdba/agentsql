package mcpserver

import (
	"context"
	"net/http"

	"github.com/cuipengdba/agentsql/internal/mcptrace"
)

type mcpTraceKey struct{}
type mcpTrace struct{ id, call string }

// Only installed by authenticated HTTP middleware. Never copy an incoming
// request ID, and never attach per-request IDs to a persistent MCP session.
func withQueryTrace(ctx context.Context, w http.ResponseWriter, tenant, agent, issued string) context.Context {
	call := mcptrace.New()
	id := call
	if issued != "" {
		id = mcptrace.Issued(tenant, agent, issued)
	}
	w.Header().Set(mcptrace.Header, id)
	w.Header().Set(mcptrace.CallHeader, call)
	return context.WithValue(ctx, mcpTraceKey{}, mcpTrace{id, call})
}
