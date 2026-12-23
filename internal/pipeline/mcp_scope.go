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

// MySQLScopePreflight uses the configured database on both sides of the static table check.
// Keep the original rows intact for the locked snapshot comparison.
func MySQLScopePreflight(rows []model.Policy, database string) ([]model.Policy, bool) {
	if len(rows) != 2 {
		return nil, false
	}
	normalized := slices.Clone(rows)
	target := ""
	for i, p := range normalized {
		if p.Action != "allow" {
			return nil, false
		}
		if p.ObjectType == "column" && p.RowFilter == nil {
			continue
		}
		if p.ObjectType != "table" || !rowfilter.IsMCPScope(p.RowFilter) || target != "" {
			return nil, false
		}
		name, ok := rowfilter.MySQLScopeTable(p.ObjectName, database)
		if !ok {
			return nil, false
		}
		target = name
		normalized[i].ObjectName = name
	}
	for _, p := range normalized {
		if p.ObjectName != target {
			return nil, false
		}
	}
	return normalized, target != ""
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
		a.Level != "readonly" || a.TaskGrantID != "" || run.datasource.TenantID != a.TenantID ||
		(run.datasource.DBType != "postgres" && run.datasource.DBType != "mysql") {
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
	bridge, bridged := ctx.Value(bridgeKey{}).(bridgeAssertion)
	if bridged != run.pipeline.IsCASBridgeAgent(run.agent.ID) || (bridged && !run.acceptsBridge(ctx, runModeProduction)) {
		return denied
	}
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
		if bridged {
			cfg, err = cfg.WithVerifiedEmployee(bridge.user, bridge.employee)
			if err != nil {
				return denied
			}
		}
		if run.datasource.DBType == "mysql" {
			if _, ok := rowfilter.MySQLScopeTable(p.ObjectName, run.datasource.Database); !ok || len(revisions) != 0 {
				return denied
			}
			if _, err := cfg.Terms(run.request.DelegatedUserID, roles); err != nil {
				return denied
			}
			// Keep the template intact. The MySQL binder resolves its values on
			// the locked catalog and sends them as separate driver parameters.
			request.MySQLScopeUser = run.request.DelegatedUserID
			request.MySQLScopeEmployee = bridge.employee
			request.MySQLScopeRoles = slices.Clone(roles)
			revisions = append(revisions, p.Revision)
			continue
		}
		filter, columns, err := cfg.Predicate(run.request.DelegatedUserID, roles)
		if err != nil {
			return denied
		}
		request.Policies[i].RowFilter = &filter
		request.ScopeColumns = append(request.ScopeColumns, columns...)
		revisions = append(revisions, p.Revision)
	}
	values := []any{"mcp_scope_v1", request.ControlRevisionDigest, run.agent.TenantID, run.agent.ID, run.request.DelegatedUserID, roles, original}
	if bridged {
		values = append(values, "cas-bridge-v1", bridge.employee)
	}
	data, err := json.Marshal(values)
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
		if current, ok := check.Value(bridgeKey{}).(bridgeAssertion); ok != bridged || current != bridge {
			return denied
		}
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
