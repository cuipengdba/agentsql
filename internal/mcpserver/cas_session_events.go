package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/cuipengdba/agentsql/internal/store"
)

const (
	casSessionEventsPath  = "/api/v1/auth/cas-session-events"
	casSessionEventHeader = "X-AgentSQL-Session-Event"
	casSessionEventType   = "agentsql-cas-session+jwt"
)

var errCASSessionUnavailable = errors.New("session state unavailable")

func validAccountEpoch(epoch int64) bool {
	return epoch > 0 && epoch <= 1<<53-1
}

func (v *casBridgeVerifier) session(subject, sid string, epoch int64) store.CASSession {
	b := v.cfg
	return store.CASSession{
		TenantID: b.TenantID, AgentID: b.AgentID, DatasourceID: b.DatasourceID,
		SubjectID: CASBridgeUserID(b.TenantID, b.Issuer, b.ClientID, subject), SID: sid, AccountEpoch: epoch,
	}
}

// Read from the shared primary on every authorization check. A prior success,
// including a signed delegation, is never a substitute for current state.
func (v *casBridgeVerifier) sessionExpiry(ctx context.Context, c casClaims) (int64, error) {
	if v.cfg.SessionEvents == nil {
		return c.Expires, nil
	}
	until, err := v.runtime.Store.CheckCASSession(ctx, v.session(c.Subject, c.SID, c.AccountEpoch))
	switch {
	case errors.Is(err, store.ErrCASSessionInactive), errors.Is(err, store.ErrCASSessionInvalid):
		return 0, errCASAssertion
	case err != nil || ctx.Err() != nil:
		return 0, errCASSessionUnavailable
	}
	expires := min(until, c.Expires)
	if time.Now().Unix() >= expires {
		return 0, errCASAssertion
	}
	return expires, nil
}

// Events have an independent purpose, audience and exact field set. They
// never carry a directory snapshot and cannot grant roles or issue tokens.
type casEventClaims struct {
	Issuer       string `json:"iss"`
	Audience     string `json:"aud"`
	ClientID     string `json:"client_id"`
	Subject      string `json:"sub"`
	TenantID     string `json:"tenant_id"`
	AgentID      string `json:"agent_id"`
	DatasourceID string `json:"datasource_id"`
	IssuedAt     int64  `json:"iat"`
	NotBefore    int64  `json:"nbf"`
	Expires      int64  `json:"exp"`
	EventID      string `json:"event_id"`
	Action       string `json:"action"`
	AccountEpoch int64  `json:"account_epoch"`
	SID          string `json:"sid,omitempty"`
	SessionUntil int64  `json:"session_until,omitempty"`
}

func (v *casBridgeVerifier) sessionEvent(token string, now int64) (store.CASSessionEvent, error) {
	var empty store.CASSessionEvent
	if v == nil || v.cfg.SessionEvents == nil || v.cfg.SessionEvents.Audience == "" {
		return empty, errCASAssertion
	}
	payload, next, err := v.verifiedPayload(token, casSessionEventType, now)
	if err != nil {
		return empty, errCASAssertion
	}
	raw, ok := casSegment(payload)
	var c casEventClaims
	if !ok || json.Unmarshal(raw, &c) != nil {
		return empty, errCASAssertion
	}
	fields := []string{"iss", "aud", "client_id", "sub", "tenant_id", "agent_id", "datasource_id", "iat", "nbf", "exp", "event_id", "action", "account_epoch"}
	switch c.Action {
	case "login":
		if c.SessionUntil <= now || c.IssuedAt <= 0 || c.SessionUntil-c.IssuedAt > 86400 {
			return empty, errCASAssertion
		}
		fields = append(fields, "session_until")
		fallthrough
	case "logout":
		if !exchangeID.MatchString(c.SID) {
			return empty, errCASAssertion
		}
		fields = append(fields, "sid")
	case "disable", "enable":
	default:
		return empty, errCASAssertion
	}
	if !casObject(payload, &c, fields...) || !exchangeID.MatchString(c.EventID) || !validAccountEpoch(c.AccountEpoch) ||
		c.Issuer != v.cfg.Issuer || c.Audience != v.cfg.SessionEvents.Audience || c.ClientID != v.cfg.ClientID ||
		c.TenantID != v.cfg.TenantID || c.AgentID != v.cfg.AgentID || c.DatasourceID != v.cfg.DatasourceID ||
		!casSubject.MatchString(c.Subject) || c.IssuedAt <= 0 || c.NotBefore < c.IssuedAt || c.NotBefore > now ||
		c.Expires <= now || c.Expires-c.IssuedAt > 60 || (next && c.IssuedAt < v.acceptFrom) {
		return empty, errCASAssertion
	}
	return store.CASSessionEvent{
		Session: v.session(c.Subject, c.SID, c.AccountEpoch), EventID: c.EventID, Action: c.Action, SessionUntil: c.SessionUntil,
	}, nil
}

func (routes casRoutes) sessionEvents(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	deny := func() { writeHTTPError(w, http.StatusUnauthorized, "unauthorized") }
	identity, ok := identityFromContext(r.Context())
	a := identity.agent
	v := routes[a.ID]
	values := r.Header.Values(casSessionEventHeader)
	if !ok || v == nil || !v.cfg.Enabled || v.cfg.SessionEvents == nil ||
		v.cfg.AgentID != a.ID || v.cfg.TenantID != a.TenantID || a.Level != "readonly" || a.TaskGrantID != "" ||
		r.Method != http.MethodPost || r.URL.Path != casSessionEventsPath || r.URL.RawQuery != "" || r.URL.ForceQuery ||
		r.ContentLength != 0 || len(r.TransferEncoding) != 0 || len(values) != 1 ||
		len(r.Header.Values("Authorization")) != 1 || r.Header.Get("Authorization") != "Bearer "+identity.plainKey {
		deny()
		return
	}
	for _, h := range []string{casAssertionHeader, casExchangeHeader, humanDelegationHeader, oauthAgentHeader, "X-AgentSQL-Managed-Preview", "Mcp-Session-Id", "Cookie"} {
		if len(r.Header.Values(h)) != 0 {
			deny()
			return
		}
	}
	raw, ok := bearerKey(values[0])
	if !ok || values[0] != "Bearer "+raw {
		deny()
		return
	}
	// Confirm the persisted read-only binding, without asking a disabled
	// employee to present a still-active role or an existing user record.
	if err := v.checkApplication(r.Context()); err != nil {
		casAuthError(w, err)
		return
	}
	event, err := v.sessionEvent(raw, time.Now().Unix())
	if err != nil {
		deny()
		return
	}
	// The store commits its receipt and audit (or outbox) atomically.
	receipt, err := v.runtime.Store.ApplyCASSessionEvent(r.Context(), event)
	switch {
	case errors.Is(err, store.ErrCASSessionInvalid):
		deny()
	case errors.Is(err, store.ErrCASSessionConflict):
		writeHTTPError(w, http.StatusConflict, "event conflict")
	case errors.Is(err, store.ErrCASSessionPending):
		writeHTTPError(w, http.StatusPreconditionFailed, "account update required")
	case errors.Is(err, store.ErrCASSessionInactive):
		writeHTTPError(w, http.StatusForbidden, "inactive session")
	case err != nil:
		casAuthError(w, errCASSessionUnavailable)
	default:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"result": receipt.Result, "duplicate": receipt.Duplicate})
	}
}

func casAuthError(w http.ResponseWriter, err error) {
	if errors.Is(err, errCASSessionUnavailable) {
		writeHTTPError(w, http.StatusServiceUnavailable, "session state unavailable")
		return
	}
	writeHTTPError(w, http.StatusUnauthorized, "unauthorized")
}
