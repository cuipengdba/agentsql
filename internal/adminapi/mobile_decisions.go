package adminapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/rbac"
)

func (h *Handler) confirmPhoneFactor(r *http.Request, p rbac.Principal, code string) bool {
	if !h.deps.Config.Auth.MFA.Enabled || len(code) != 6 {
		return false
	}
	allowed, err := h.allowLoginAttempt(r.Context(), p.TenantID, p.Username)
	if err != nil || !allowed {
		return false
	}
	auth := h.deps.Runtime.Store.HumanAuth()
	record, err := auth.MFA(r.Context(), p.TenantID, p.UserID)
	if err != nil || record.Status != "enabled" {
		return false
	}
	secret, err := decryptMFASecret(h.tokenKey, record.SecretCiphertext)
	if err != nil {
		return false
	}
	counter, valid := validateTOTP(secret, code, time.Now().UTC())
	return valid && counter > record.LastCounter && auth.AdvanceMFACounter(r.Context(), p.TenantID, p.UserID, counter) == nil
}

func allowedPhoneReview(item model.TaskReadGrantRequest) bool {
	return (item.RiskLevel == "standard" && item.RequiredApprovals == 1) || (item.RiskLevel == model.TaskReadGrantRiskHigh && item.RequiredApprovals == 2 && item.ReviewerRoleID != "")
}

// A mobile reviewer can decide only on a one-use presence check whose
// full, sealed statement still matches the requester's assigned template.
func (h *Handler) mobileReviewDecision(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p, ok := h.taskReadGrantRequestPrincipal(w, r)
	if !ok {
		return
	}
	if !p.Has(rbac.PermissionStrategyManage) || h.deps.Config.DemoEnabled() || r.URL.RawQuery != "" {
		h.fail(w, 403, "forbidden")
		return
	}
	var input struct {
		ID      string `json:"id"`
		Action  string `json:"action"`
		Receipt string `json:"receipt"`
		Issued  int64  `json:"issued"`
		Code    string `json:"code"`
	}
	if decodeJSON(w, r, &input) != nil || !mobileIdentifier.MatchString(input.ID) {
		h.fail(w, 400, "invalid request")
		return
	}
	repo := h.deps.Runtime.Store.TaskReadGrantRequests()
	rows, err := repo.VisibleReviews(r.Context(), p.UserID, true, "", input.ID)
	if err != nil || len(rows) != 1 || rows[0].Request.ID != input.ID {
		h.notFound(w)
		return
	}
	row := rows[0]
	item := row.Request
	if !allowedPhoneReview(item) || item.RequesterUserID == p.UserID {
		h.notFound(w)
		return
	}
	now := time.Now().UTC()
	state := taskGrantRequestState(item, now)
	if input.Action == "status" {
		h.ok(w, map[string]any{"id": item.ID, "status": state, "done": item.CompletedApprovals, "total": item.RequiredApprovals})
		return
	}
	if !row.CanReview || state != "pending" || item.MaxUses == nil || *item.MaxUses != 1 || !mobileTicket.MatchString(item.TicketReference) || !mobileIdentifier.MatchString(item.RequesterUserID) {
		h.fail(w, 409, "review unavailable")
		return
	}
	sql, err := openTaskGrantSQL(h.tokenKey, item.SQLCiphertext)
	sum := sha256.Sum256([]byte(sql))
	if err != nil || hex.EncodeToString(sum[:]) != item.SQLSHA256 {
		h.fail(w, 409, "scope unavailable")
		return
	}
	var summary []byte
	var scope string
	for _, t := range h.deps.Config.MobilePresenceTemplates {
		if t.AgentID != item.AgentID || t.DatasourceID != item.DatasourceID || t.UserID != item.RequesterUserID || t.TenantID != p.TenantID {
			continue
		}
		statement, bound, permitted := h.mobileTaskScope(r.Context(), rbac.Principal{UserID: item.RequesterUserID, TenantID: p.TenantID}, t, item.ExpiresAt)
		if permitted && statement == sql {
			summary = bound
			scope = t.Schema + "." + t.Table
			break
		}
	}
	if scope == "" {
		h.fail(w, 409, "use gateway review")
		return
	}
	purpose := "unspecified"
	if k := strings.Split(item.IdempotencyKey, "."); len(k) == 3 && k[0] == "phone" && (k[1] == "check" || k[1] == "audit" || k[1] == "reconcile") {
		purpose = k[1]
	}
	if input.Action == "inspect" {
		input.Issued = now.Unix()
	}
	mac := hmac.New(sha256.New, h.tokenKey)
	if json.NewEncoder(mac).Encode([]any{"phone-review-v1", p.TenantID, p.UserID, item.ID, item.RequestDigest, item.CompletedApprovals, summary, input.Issued}) != nil {
		h.fail(w, 503, "unavailable")
		return
	}
	receipt := hex.EncodeToString(mac.Sum(nil))
	if input.Action == "inspect" {
		h.ok(w, map[string]any{"id": item.ID, "requester": item.RequesterUserID, "agent": item.AgentID, "source": item.DatasourceID, "table": scope, "ticket": item.TicketReference, "purpose": purpose, "expires": item.ExpiresAt.Unix(), "risk": item.RiskLevel, "done": item.CompletedApprovals, "total": item.RequiredApprovals, "issued": input.Issued, "receipt": receipt})
		return
	}
	if (input.Action != "approve" && input.Action != "reject") || input.Issued < now.Unix()-60 || input.Issued > now.Unix() || !hmac.Equal([]byte(receipt), []byte(input.Receipt)) {
		h.fail(w, 409, "refresh review")
		return
	}
	if !h.confirmPhoneFactor(r, p, input.Code) {
		h.fail(w, 403, "verification required")
		return
	}
	result, err := repo.ReviewAtStep(r.Context(), item.ID, p.UserID, input.Action == "approve", item.RequestDigest, item.CompletedApprovals)
	if err != nil {
		h.fail(w, 409, "check review status")
		return
	}
	h.ok(w, map[string]any{"id": result.ID, "status": taskGrantRequestState(result, time.Now().UTC()), "done": result.CompletedApprovals, "total": result.RequiredApprovals})
}
