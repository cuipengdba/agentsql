package adminapi

import (
	"net/http"
	"time"

	"github.com/cuipengdba/agentsql/internal/rbac"
)

// Keep the mobile inbox separate from management detail views. The same
// repository evaluates current role assignment, policy revisions and votes.
func (h *Handler) mobileReviews(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p, ok := h.taskReadGrantRequestPrincipal(w, r)
	if !ok {
		return
	}
	if !p.Has(rbac.PermissionStrategyManage) || h.deps.Config.DemoEnabled() {
		h.fail(w, http.StatusForbidden, "forbidden")
		return
	}
	if r.URL.RawQuery != "" {
		h.fail(w, http.StatusBadRequest, "no client filters")
		return
	}
	rows, err := h.deps.Runtime.Store.TaskReadGrantRequests().VisibleReviews(r.Context(), p.UserID, true, "", "")
	if err != nil {
		h.internal(w, err)
		return
	}
	now := time.Now().UTC()
	items := make([]map[string]any, 0)
	more := false
	for _, row := range rows {
		item := row.Request
		seconds := int64(item.ExpiresAt.Sub(now) / time.Second)
		if !row.CanReview || item.RequesterUserID == p.UserID || seconds < 1 || taskGrantRequestState(item, now) != "pending" {
			continue
		}
		if len(items) == 100 {
			more = true
			break
		}
		items = append(items, map[string]any{"id": item.ID, "risk_level": item.RiskLevel, "ticket_reference": item.TicketReference, "remaining_seconds": seconds, "required_approvals": item.RequiredApprovals, "completed_approvals": item.CompletedApprovals})
	}
	h.ok(w, map[string]any{"items": items, "more": more})
}
