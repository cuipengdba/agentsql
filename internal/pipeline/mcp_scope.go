package pipeline

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"slices"

	executor "github.com/cuipengdba/agentsql/internal/authorizedexecute"
	"github.com/cuipengdba/agentsql/internal/mask"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/rowfilter"
)

type mcpRoleKey struct{}
type mcpRoleCheck func(context.Context, string, string, string) ([]string, bool)

// WithMCPRoleCheck is set only by HTTP middleware after independently verifying
// the Agent and human. A delegated ID used for attribution is not sufficient.
func WithMCPRoleCheck(ctx context.Context, check mcpRoleCheck) context.Context {
	return context.WithValue(ctx, mcpRoleKey{}, check)
}

func hasMCPScope(policies []model.Policy) bool {
	for _, p := range policies {
		if rowfilter.IsMCPScope(p.RowFilter) {
			return true
		}
	}
	return false
}

func (run *pipelineRun) scopedPrincipal(ctx context.Context) ([]string, bool) {
	check, _ := ctx.Value(mcpRoleKey{}).(mcpRoleCheck)
	r, a := run.request, run.agent
	if check == nil || ctx.Err() != nil || run.isDemo() || r.MCPTool != "query" || r.ExplainOnly || r.RequireApproval ||
		r.DelegatedUserID == "" || r.DelegatedTenantID == "" || r.DelegatedTenantID != a.TenantID || r.DelegatedBindingID != "" ||
		a.Level != "readonly" || a.TaskGrantID != "" || run.datasource.DBType != "postgres" || run.datasource.TenantID != a.TenantID {
		return nil, false
	}
	roles, ok := check(ctx, a.ID, a.TenantID, r.DelegatedUserID)
	return roles, ok && len(roles) > 0
}

// Resolve only a private copy of the authoritative snapshot. Even a scope
// added or removed between coarse preflight and B2 must invalidate this call.
func (run *pipelineRun) bindMCPScope(ctx context.Context, request *executor.ColumnAuthorizationRequest) error {
	original := request.Policies
	if !hasMCPScope(original) && !hasMCPScope(run.storedPolicies) {
		return nil
	}
	denied := &executor.AuthError{Reason: executor.ReasonRowFilterUnsupported}
	roles, ok := run.scopedPrincipal(ctx)
	if !ok || !reflect.DeepEqual(original, run.storedPolicies) {
		return denied
	}
	request.Policies = slices.Clone(original)
	var revisions []int64
	for i, p := range original {
		if !rowfilter.IsMCPScope(p.RowFilter) {
			continue
		}
		if p.TenantID != run.agent.TenantID || p.ID == "" || p.Revision <= 0 {
			return denied
		}
		cfg, err := rowfilter.ParseMCPScope(*p.RowFilter)
		if err != nil {
			return denied
		}
		filter, columns, err := cfg.Predicate(run.request.DelegatedUserID, roles)
		if err != nil {
			return denied
		}
		request.Policies[i].RowFilter = &filter
		request.ScopeColumns = append(request.ScopeColumns, columns...)
		revisions = append(revisions, p.Revision)
	}
	data, err := json.Marshal([]any{"mcp_scope_v1", request.ControlRevisionDigest, run.agent.TenantID, run.agent.ID, run.request.DelegatedUserID, roles, original})
	if err != nil {
		return denied
	}
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	request.ControlRevisionDigest = digest
	audit := request.DurableAudit
	request.DurableAudit = func(ctx context.Context, info executor.ColumnAuthorizationAudit, result *model.QueryResult, report mask.RedactReport) error {
		info.MCPScopeDigest = digest
		info.MCPScopeRevisions = revisions
		return audit(ctx, info, result, report)
	}
	request.CheckMCPScope = func(check context.Context) error {
		agent, err := run.pipeline.ports.Authenticator.Authenticate(check, run.request.APIKey)
		if err != nil || agent.ID != run.agent.ID || agent.TenantID != run.agent.TenantID || agent.Level != run.agent.Level || agent.TaskGrantID != "" || agent.AccessCeiling != run.agent.AccessCeiling || !agent.UpdatedAt.Equal(run.agent.UpdatedAt) {
			return denied
		}
		fresh, err := run.pipeline.ports.Policies.ListByAgentAndDatasource(check, agent.ID, run.datasource.ID)
		if err != nil || !reflect.DeepEqual(fresh, original) {
			return denied
		}
		live, ok := run.scopedPrincipal(check)
		if !ok || !slices.Equal(roles, live) {
			return denied
		}
		return check.Err()
	}
	return nil
}
