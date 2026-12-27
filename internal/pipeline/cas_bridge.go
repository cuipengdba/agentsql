package pipeline

import (
	"context"
	"strings"
)

type bridgeKey struct{}
type bridgeTarget struct{ agent, tenant, datasource string }
type bridgeAssertion struct {
	target         bridgeTarget
	user, employee string
}

// WithCASBridgeTarget reserves one Agent even on non-HTTP execution paths.
// A missing scope, a stale binding, or a delegated request alone cannot use it.
func WithCASBridgeTarget(agentID, tenantID, datasourceID string) Option {
	return withCASBridgeReservation(bridgeTarget{agentID, tenantID, datasourceID}, true)
}

// WithDisabledCASBridgeAgent prevents fallback to ordinary delegation, stdio
// or a different application's binding while this application is paused.
func WithDisabledCASBridgeAgent(agentID string) Option {
	return withCASBridgeReservation(bridgeTarget{agent: agentID}, false)
}

func withCASBridgeReservation(target bridgeTarget, enabled bool) Option {
	return func(options *pipelineOptions) error {
		if target.agent == "" || enabled && (target.tenant == "" || target.datasource == "") {
			return ErrInvalidOption
		}
		if _, found := options.bridges[target.agent]; found {
			return ErrInvalidOption
		}
		if options.bridges == nil {
			options.bridges = make(map[string]bridgeTarget)
		}
		options.bridges[target.agent] = target
		return nil
	}
}

func (p *Pipeline) IsCASBridgeAgent(agentID string) bool {
	return p != nil && agentID != "" && p.bridges[agentID].agent == agentID
}

// MatchesCASBridgeTarget requires the same enabled binding in both the
// pipeline and the HTTP verifier. An empty reservation can never match.
func (p *Pipeline) MatchesCASBridgeTarget(agentID, tenantID, datasourceID string) bool {
	return p != nil && agentID != "" && tenantID != "" && datasourceID != "" &&
		p.bridges[agentID] == (bridgeTarget{agentID, tenantID, datasourceID})
}

// WithMCPBridge is set by the HTTP verifier for this request only. It requires
// the independent live role check installed by verifiedHumanContext.
func WithMCPBridge(ctx context.Context, agentID, tenantID, datasourceID, userID, employeeID string) context.Context {
	return context.WithValue(ctx, bridgeKey{}, bridgeAssertion{bridgeTarget{agentID, tenantID, datasourceID}, userID, employeeID})
}

func (run *pipelineRun) acceptsBridge(ctx context.Context, mode pipelineRunMode) bool {
	b, ok := ctx.Value(bridgeKey{}).(bridgeAssertion)
	a, r := run.agent, run.request
	if !run.pipeline.IsCASBridgeAgent(a.ID) {
		return !ok
	}
	return ok && mode == runModeProduction && b.target.agent == a.ID && run.pipeline.MatchesCASBridgeTarget(a.ID, b.target.tenant, b.target.datasource) &&
		a.TenantID == b.target.tenant && a.Level == "readonly" && a.TaskGrantID == "" &&
		b.user == r.DelegatedUserID && strings.HasPrefix(b.user, "cas_") && b.employee != "" &&
		r.DelegatedTenantID == b.target.tenant && r.DatasourceID == b.target.datasource &&
		r.MCPTool == "query" && !r.ExplainOnly && !r.RequireApproval &&
		r.DelegatedBindingID == "" && r.ManagedPreviewScope == ""
}
