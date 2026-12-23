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
	return func(options *pipelineOptions) error {
		if agentID == "" || tenantID == "" || datasourceID == "" || options.bridge.agent != "" {
			return ErrInvalidOption
		}
		options.bridge = bridgeTarget{agentID, tenantID, datasourceID}
		return nil
	}
}

func (p *Pipeline) IsCASBridgeAgent(agentID string) bool {
	return p != nil && agentID != "" && p.bridge.agent == agentID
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
	return ok && mode == runModeProduction && b.target == run.pipeline.bridge &&
		a.TenantID == b.target.tenant && a.Level == "readonly" && a.TaskGrantID == "" &&
		b.user == r.DelegatedUserID && strings.HasPrefix(b.user, "cas_") && b.employee != "" &&
		r.DelegatedTenantID == b.target.tenant && r.DatasourceID == b.target.datasource &&
		r.MCPTool == "query" && !r.ExplainOnly && !r.RequireApproval &&
		r.DelegatedBindingID == "" && r.ManagedPreviewScope == ""
}
