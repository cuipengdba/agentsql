package mcpserver

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/cuipengdba/agentsql/internal/mcptrace"
	"github.com/cuipengdba/agentsql/internal/model"
)

const casExchangeHeader = "X-AgentSQL-Exchange-Assertion"
const casExchangePath = "/api/v1/auth/cas-exchange"

// CASExchangeSigner binds the proof to a different JWT purpose and audience.
// It cannot make a CAS proof usable as an admin session or ordinary delegation.
type CASExchangeSigner interface {
	SignCAS(proof, userID, tenantID, agentID string, expires int64) (string, error)
	OpenCAS(raw, tenantID, agentID string) (proof, userID string, err error)
	CASAudience() string
}

func WithCASExchange(s CASExchangeSigner) HTTPOption {
	return func(o *httpHandlerOptions) { o.exchange = s }
}

func (v *casBridgeVerifier) exchangeProof(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	started := time.Now()
	traceID := mcptrace.New()
	ctx := r.Context()
	identity, ok := identityFromContext(ctx)
	a := identity.agent
	actor := ""
	record := func(allowed bool) bool {
		if v.runtime.ManagementAudit == nil {
			return false
		}
		action, kind, decision := "cas_exchange", "agent", string(model.DecisionDeny)
		id := a.ID
		if actor != "" {
			kind, id = "user", actor
		}
		if allowed {
			decision = string(model.DecisionAllow)
		}
		details := `{"mcp_trace_id":"` + traceID + `"}`
		elapsed := time.Since(started).Milliseconds()
		entry, err := v.runtime.ManagementAudit.Record(ctx, model.AuditLog{AgentID: &a.ID,
			DetailsJSON: &details, LatencyMS: &elapsed,
			Decision: decision, Action: &action, ActorType: &kind, ActorID: &id})
		if err != nil {
			return false
		}
		v.runtime.PublishManagementAudit(entry)
		w.Header().Set(mcptrace.Header, traceID)
		return true
	}
	reject := func(cause error) {
		if !record(false) {
			writeHTTPError(w, 503, "audit unavailable")
			return
		}
		casAuthError(w, cause)
	}
	deny := func() { reject(errCASAssertion) }
	values := r.Header.Values(casExchangeHeader)
	if !ok || !v.cfg.Enabled || v.exchange == nil || v.cfg.ExchangeAudience == "" || a.ID != v.cfg.AgentID || a.TenantID != v.cfg.TenantID || a.Level != "readonly" || a.TaskGrantID != "" ||
		r.ContentLength != 0 || len(r.TransferEncoding) != 0 || r.URL.RawQuery != "" || r.URL.ForceQuery ||
		len(values) != 1 || len(r.Header.Values("Authorization")) != 1 ||
		r.Header.Get("Authorization") != "Bearer "+identity.plainKey {
		deny()
		return
	}
	for _, h := range []string{humanDelegationHeader, oauthAgentHeader, casAssertionHeader, "X-AgentSQL-Managed-Preview", "Mcp-Session-Id", "Cookie"} {
		if len(r.Header.Values(h)) != 0 {
			deny()
			return
		}
	}
	proof, valid := bearerKey(values[0])
	if !valid || len(proof) > 7500 || values[0] != "Bearer "+proof {
		deny()
		return
	}
	c, err := v.claims(proof, a.ID, time.Now().Unix())
	if err != nil {
		deny()
		return
	}
	principal, err := v.authorize(ctx, c, a.ID)
	if err != nil {
		reject(err)
		return
	}
	actor = principal.UserID
	digest := sha256.Sum256([]byte(strings.Join([]string{c.Issuer, c.ClientID, c.TenantID, c.AgentID, c.JTI}, "\x00")))
	consumed, err := v.runtime.Store.AdminSessions().ConsumeCASProof(ctx, hex.EncodeToString(digest[:]), time.Now().UTC())
	if err != nil {
		writeHTTPError(w, 503, "exchange unavailable")
		return
	}
	if !consumed {
		deny()
		return
	}
	// The assertion remains consumed even if the source revokes its session
	// while the transaction or signer is running.
	expires, err := v.sessionExpiry(ctx, c)
	if err != nil {
		reject(err)
		return
	}
	if a.ExpiresAt != nil {
		expires = min(expires, a.ExpiresAt.Unix())
	}
	if time.Now().Unix() >= expires {
		deny()
		return
	}
	token, err := v.exchange.SignCAS(proof, actor, a.TenantID, a.ID, expires)
	if err != nil || token == "" {
		writeHTTPError(w, 503, "exchange unavailable")
		return
	}
	traceID = mcptrace.Issued(a.TenantID, a.ID, token)
	if time.Now().Unix() >= expires || !record(true) || time.Now().Unix() >= expires {
		writeHTTPError(w, 503, "exchange unavailable")
		return
	}
	if v.cfg.SessionEvents != nil {
		// Audit persistence can block long enough to race a committed logout.
		// Record an outcome denial on the same trace and discard the token.
		if until, err := v.sessionExpiry(ctx, c); err != nil || until < expires || time.Now().Unix() >= expires {
			reject(err)
			return
		}
	}
	if v.cfg.KeyRotation != nil {
		v.runtime.RecordCASKeyUse(a.TenantID, a.ID, v.cfg.DatasourceID, c.nextKey, time.Now())
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"token": token, "expires_at": expires})
}
