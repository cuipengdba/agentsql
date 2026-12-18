package adminapi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/cuipengdba/agentsql/internal/store"
)

// Mobile handoff does not create a web session or provision accounts.
// Reuse the database's atomic, expiring OIDC request store, in a separate
// key space. An authorization state never doubles as a mobile ticket.
const mobileReturn = "/mobile/qa"
const mobilePurpose = "agentsql:mobile-oidc:v1"

type mobileAssertion struct {
	Issuer, Tenant, Subject, Person string
	Workspace, Member, Anchor       string
	Revision                        int64
	Until                           int64
}

func (h *Handler) mobileKey() []byte {
	mac := hmac.New(sha256.New, h.tokenKey)
	mac.Write([]byte(mobilePurpose))
	return mac.Sum(nil)
}
func (h *Handler) mobileHash(code string) string {
	mac := hmac.New(sha256.New, h.mobileKey())
	mac.Write([]byte(code))
	return hex.EncodeToString(mac.Sum(nil))
}

func (h *Handler) mobileOIDCPage(w http.ResponseWriter, r *http.Request, subject string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	code, err := h.newMobileTicket(r.Context(), subject)
	if err != nil {
		h.fail(w, 403, "Mobile sign-in unavailable")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprintf(w, "AgentSQL 企业问数\n\n仅在你确认的企业问数客户端中输入下方一次性登录码。两分钟内有效，请勿转发。\n\n%s\n", code)
}

func (h *Handler) mobileUser(ctx context.Context, m mobileAssertion) bool {
	if h.oidc == nil || !h.oidc.config.MobileQA || m.Tenant != h.oidc.config.TenantID || m.Issuer != h.oidc.config.IssuerURL || m.Subject == "" || m.Until <= time.Now().Unix() {
		return false
	}
	u, err := h.deps.Runtime.Store.HumanAuth().UserByExternalSubject(ctx, m.Tenant, "oidc", m.Subject)
	return err == nil && u.ID == m.Person && u.TenantID == m.Tenant && u.Status == "active"
}

func (h *Handler) newMobileTicket(ctx context.Context, subject string) (string, error) {
	if h.oidc == nil || !h.oidc.config.MobileQA || len(h.tokenKey) < 32 || len(subject) > 255 || subject == "" {
		return "", store.ErrNotFound
	}
	cfg := h.oidc.config
	if !strings.HasPrefix(cfg.RedirectURL, "https://") || !strings.HasPrefix(cfg.IssuerURL, "https://") {
		return "", store.ErrNotFound
	}
	repo := h.deps.Runtime.Store.HumanAuth()
	u, err := repo.UserByExternalSubject(ctx, cfg.TenantID, "oidc", subject)
	if err != nil || u.Status != "active" || u.TenantID != cfg.TenantID {
		return "", store.ErrNotFound
	}
	code, _, err := newOpaqueToken()
	if err != nil {
		return "", err
	}
	expiration := time.Now().UTC().Add(2 * time.Minute)
	m := mobileAssertion{Issuer: cfg.IssuerURL, Tenant: u.TenantID, Subject: subject, Person: u.ID, Until: expiration.Unix()}
	body, err := json.Marshal(m)
	if err != nil {
		return "", err
	}
	sealed, err := encryptMFASecret(h.mobileKey(), string(body))
	if err != nil {
		return "", err
	}
	if err = repo.CreateOIDCRequest(ctx, store.OIDCAuthRequest{StateHash: h.mobileHash(code), Nonce: mobilePurpose, PKCEVerifier: sealed, ReturnTo: mobileReturn, ExpiresAt: expiration}); err != nil {
		return "", err
	}
	return code, nil
}

// The proof alone cannot be used as a login code, MCP credential, or console
// token. Resolution still requires the connector and a live matching binding.
func (h *Handler) resolveMobile(ctx context.Context, b store.SQLBotBinding, code, proof string) (string, error) {
	deny := func() (string, error) { return "", store.ErrNotFound }
	if h.oidc == nil || !h.oidc.config.MobileQA || len(h.tokenKey) < 32 || (code == "") == (proof == "") || len(proof) > 3072 {
		return deny()
	}
	sealed := proof
	if code != "" {
		if _, ok := opaqueTokenHash(code); !ok {
			return deny()
		}
		t, err := h.deps.Runtime.Store.HumanAuth().ConsumeOIDCRequest(ctx, h.mobileHash(code), time.Now().UTC())
		if err != nil || t.Nonce != mobilePurpose || t.ReturnTo != mobileReturn {
			return deny()
		}
		sealed = t.PKCEVerifier
	}
	raw, err := decryptMFASecret(h.mobileKey(), sealed)
	var m mobileAssertion
	if err != nil || json.Unmarshal([]byte(raw), &m) != nil || b.TenantID != m.Tenant || b.AgentSQLUserID != m.Person || !h.mobileUser(ctx, m) {
		return deny()
	}
	if code == "" {
		if m.Anchor == "" || m.Member != b.SQLBotUserID || m.Workspace != b.WorkspaceID || (m.Anchor == b.ID && m.Revision != b.Revision) {
			return deny()
		}
		return proof, nil
	}
	if m.Anchor != "" {
		return deny()
	}
	m.Member, m.Workspace, m.Anchor, m.Revision = b.SQLBotUserID, b.WorkspaceID, b.ID, b.Revision
	m.Until = time.Now().Add(30 * time.Minute).Unix()
	body, err := json.Marshal(m)
	if err != nil {
		return deny()
	}
	return encryptMFASecret(h.mobileKey(), string(body))
}
