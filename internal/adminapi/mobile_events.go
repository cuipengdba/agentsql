package adminapi

import (
	"net/http"
	"time"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/rbac"
)

// Alerts are computed on demand. Never return raw audit entries, query text or keys.
func (h *Handler) mobileEvents(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p, ok := h.taskReadGrantPrincipal(w, r)
	if !ok {
		return
	}
	if h.deps.Config.DemoEnabled() || !p.Has(rbac.PermissionAuditView) || r.URL.RawQuery != "" {
		h.fail(w, 403, "forbidden")
		return
	}
	var x struct {
		Agent  string `json:"agent"`
		Source string `json:"source"`
	}
	if decodeJSON(w, r, &x) != nil || !mobileIdentifier.MatchString(x.Agent) || !mobileIdentifier.MatchString(x.Source) {
		h.fail(w, 400, "invalid scope")
		return
	}
	st := h.deps.Runtime.Store
	snap, err := st.ReadAgentAccessSnapshot(r.Context(), x.Agent, x.Source, true)
	if err != nil || snap.Agent.TenantID != p.TenantID || snap.Datasource.TenantID != p.TenantID {
		h.notFound(w)
		return
	}
	now := time.Now().UTC()
	begin := now.Add(-15 * time.Minute)
	f := model.AuditFilter{AgentID: &x.Agent, DatasourceID: &x.Source, TimeStart: &begin, TimeEnd: &now, Decisions: []string{"deny"}}
	d, err := st.AuditLogs().FilteredPage(r.Context(), f, 1, 1)
	if err != nil {
		h.fail(w, 503, "audit unavailable")
		return
	}
	f.Decisions = []string{"allow", "deny", "error"}
	a, err := st.AuditLogs().FilteredPage(r.Context(), f, 1, 1)
	if err != nil {
		h.fail(w, 503, "audit unavailable")
		return
	}
	out := map[string]any{"agent": x.Agent, "source": x.Source, "at": now.Unix(), "denials": d.Total, "events": a.Total, "high_denials": d.Total >= 3, "high_volume": a.Total >= 100}
	if len(d.List) > 0 {
		out["last_denial"] = d.List[0].ID
	}
	if len(a.List) > 0 {
		out["last_event"] = a.List[0].ID
	}
	grants := []map[string]any{}
	for _, g := range snap.Grants {
		if g.TenantID != p.TenantID || g.AgentID != x.Agent || g.DatasourceID != x.Source {
			h.fail(w, 503, "unverified grant")
			return
		}
		if g.RevokedAt != nil || g.ExpiresAt.Before(now.Add(-time.Hour)) || g.ExpiresAt.After(now.Add(time.Hour)) {
			continue
		}
		if len(grants) >= 30 {
			out["more"] = true
			break
		}
		grants = append(grants, map[string]any{"id": g.ID, "expired": !g.ExpiresAt.After(now), "expires": g.ExpiresAt.Unix()})
	}
	out["grants"] = grants
	h.ok(w, out)
}
