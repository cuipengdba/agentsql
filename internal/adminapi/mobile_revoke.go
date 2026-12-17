package adminapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"time"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/rbac"
)

// Only a specific grant can be inspected or revoked. This route does not
// disclose raw SQL, key material, unrelated actors or audit payloads.
func (h *Handler) mobileRevoke(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p, ok := h.taskReadGrantPrincipal(w, r)
	if !ok {
		return
	}
	if h.deps.Config.DemoEnabled() || r.URL.RawQuery != "" || !p.Has(rbac.PermissionAuditView) {
		h.fail(w, 403, "forbidden")
		return
	}
	var x struct {
		ID      string `json:"id"`
		Action  string `json:"action"`
		Issued  int64  `json:"issued"`
		Receipt string `json:"receipt"`
		Code    string `json:"code"`
	}
	if decodeJSON(w, r, &x) != nil || !mobileIdentifier.MatchString(x.ID) || (x.Action != "inspect" && x.Action != "revoke") {
		h.fail(w, 400, "invalid grant")
		return
	}
	st := h.deps.Runtime.Store
	g, err := st.TaskReadGrants().Get(r.Context(), x.ID)
	if err != nil || g.TenantID != p.TenantID {
		h.notFound(w)
		return
	}
	now := time.Now().UTC()
	if x.Action == "inspect" {
		x.Issued = now.Unix()
	}
	mac := hmac.New(sha256.New, h.tokenKey)
	if json.NewEncoder(mac).Encode([]any{"mobile-revoke-v1", p.TenantID, p.UserID, g, x.Issued}) != nil {
		h.fail(w, 503, "unavailable")
		return
	}
	receipt := hex.EncodeToString(mac.Sum(nil))
	if x.Action == "revoke" {
		if g.RevokedAt != nil || x.Issued > now.Unix() || x.Issued < now.Unix()-60 || !hmac.Equal([]byte(x.Receipt), []byte(receipt)) {
			h.fail(w, 409, "refresh grant")
			return
		}
		if !h.confirmPhoneFactor(r, p, x.Code) {
			h.fail(w, 403, "verification required")
			return
		}
		g, err = st.RevokeTaskReadGrant(r.Context(), x.ID, p.UserID)
		if err != nil || g.RevokedAt == nil {
			h.fail(w, 503, "verify revocation and audit separately")
			return
		}
	}
	out := map[string]any{"id": g.ID, "agent": g.AgentID, "source": g.DatasourceID, "issuer": g.IssuerUserID, "expires": g.ExpiresAt.Unix(), "revoked": g.RevokedAt != nil, "used": g.UsedCount, "max": g.MaxUses}
	if g.RevokedAt == nil {
		out["receipt"] = receipt
		out["issued"] = x.Issued
	}
	// A failed inventory must never prevent an emergency revocation.
	if snap, e := st.ReadAgentAccessSnapshot(r.Context(), g.AgentID, g.DatasourceID, true); e == nil {
		var other int
		for _, v := range snap.Grants {
			if v.ID != g.ID && v.InventoryStatus == "conditions_met" {
				other++
			}
		}
		out["other_candidates"] = other
		out["policy_count"] = len(snap.Policies)
	}
	if g.RevokedAt != nil {
		out["revoked_at"] = g.RevokedAt.Unix()
		action := "task_read_grant_revoke"
		if page, e := st.AuditLogs().FilteredPage(r.Context(), model.AuditFilter{Action: &action}, 1, 50); e == nil {
			for _, log := range page.List {
				var link struct {
					ID string `json:"grant_id"`
				}
				if log.TenantID == p.TenantID && log.DetailsJSON != nil && json.Unmarshal([]byte(*log.DetailsJSON), &link) == nil && link.ID == g.ID {
					out["audit_id"] = log.ID
					break
				}
			}
		}
	}
	h.ok(w, out)
}
