package mcpserver

import (
	"context"
	"time"

	"github.com/cuipengdba/agentsql/internal/store"
)

// A task key can discover its own query contract, never sibling grants. This
// snapshot does not reserve a result or authorize SQL. The pipeline checks the
// statement, current policies and atomic result budget independently.
type taskDataTool struct {
	Name         string    `json:"name"`
	DatasourceID string    `json:"datasource_id"`
	Required     []string  `json:"required_parameters"`
	ExactSQL     bool      `json:"exact_sql_required"`
	ExpiresAt    time.Time `json:"expires_at"`
	MaxUses      *int64    `json:"max_uses,omitempty"`
	Remaining    *int64    `json:"remaining_uses,omitempty"`
	Used         int64     `json:"used_count"`
}

func (h *toolHandlers) listDataTools(ctx context.Context) ToolResponse {
	denied := denyToolResponse("任务工具目录不可用", "请检查任务授权及其有效期")
	identity, ok := identityFromContext(ctx)
	a := identity.agent
	if !ok || a.TaskGrantID == "" || a.TaskGrantID != h.agent.TaskGrantID || a.ID != h.agent.ID || a.TenantID != h.agent.TenantID || a.TaskGrantIssuerUserID == "" || a.APIKeyHash == "" {
		return denied
	}
	tenantCtx, err := store.WithTenant(ctx, a.TenantID)
	if err != nil {
		return denied
	}
	grants := h.runtime.Store.TaskReadGrants()
	scope, err := grants.Get(tenantCtx, a.TaskGrantID)
	if err != nil {
		return denied
	}
	grant, err := grants.Validate(tenantCtx, a.TaskGrantID, a.TenantID, a.ID, scope.DatasourceID, scope.SQLSHA256, time.Now().UTC())
	if err != nil || grant.IssuerUserID != a.TaskGrantIssuerUserID || grant.KeyHash != a.APIKeyHash || grant.UsedCount < 0 {
		return denied
	}
	tool := taskDataTool{Name: "query", DatasourceID: grant.DatasourceID, Required: []string{"datasource_id", "sql"}, ExactSQL: true, ExpiresAt: grant.ExpiresAt.UTC(), Used: grant.UsedCount, MaxUses: grant.MaxUses}
	if a.ExpiresAt != nil && a.ExpiresAt.Before(tool.ExpiresAt) {
		tool.ExpiresAt = a.ExpiresAt.UTC()
	}
	if grant.MaxUses != nil {
		remaining := *grant.MaxUses - grant.UsedCount
		if remaining <= 0 {
			return denied
		}
		tool.Remaining = &remaining
	}
	return allowToolResponse("当前任务的只读工具与结果额度，执行时重新校验", []taskDataTool{tool})
}
