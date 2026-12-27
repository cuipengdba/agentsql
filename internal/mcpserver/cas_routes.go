package mcpserver

import (
	"errors"
	"net/http"

	"github.com/cuipengdba/agentsql/internal/bootstrap"
	"github.com/cuipengdba/agentsql/internal/config"
)

// Routes are built once after configuration validation. Select the application
// solely by the independently authenticated Agent, never an assertion, subject,
// client identifier or key identifier supplied by the caller.
type casRoutes map[string]*casBridgeVerifier

func newCASRoutes(m config.MCPConfig, runtime *bootstrap.Runtime, signer CASExchangeSigner) (casRoutes, error) {
	routes := make(casRoutes)
	for _, b := range m.CASBindings() {
		if !b.Enabled {
			if !runtime.Pipeline.IsCASBridgeAgent(b.AgentID) {
				return nil, errors.New("disabled CAS application requires a reserved Agent")
			}
			continue
		}
		v, err := newCASBridgeVerifier(b, runtime)
		if err != nil {
			return nil, err
		}
		if b.ExchangeAudience != "" {
			if signer == nil || !m.Delegation.JWT.Enabled || signer.CASAudience() != b.Audience || !m.Delegation.RequireHumanToken {
				return nil, errors.New("create MCP HTTP handler: missing or mismatched CAS exchange signer")
			}
			v.exchange = signer
		}
		routes[b.AgentID] = v
	}
	return routes, nil
}

func (routes casRoutes) exchangeHandler(runtime *bootstrap.Runtime) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		identity, _ := identityFromContext(r.Context())
		v := routes[identity.agent.ID]
		if v == nil {
			// Unknown or paused applications use the same audited denial as
			// a direct-only application. They never receive a signing key.
			v = &casBridgeVerifier{runtime: runtime}
		}
		v.exchangeProof(w, r)
	})
}
