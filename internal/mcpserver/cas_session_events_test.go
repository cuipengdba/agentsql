package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cuipengdba/agentsql/internal/config"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/pipeline"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/cuipengdba/agentsql/internal/store"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

const (
	sessionEventTestHeader   = `{"alg":"RS256","typ":"agentsql-cas-session+jwt","kid":"k1"}`
	sessionEventTestAudience = "https://gateway.example.org/api/v1/auth/cas-session-events"
)

func sessionTestJSON(t *testing.T, val any) string {
	t.Helper()
	raw, err := json.Marshal(val)
	require.NoError(t, err)
	return string(raw)
}

func sessionTestLogin(b config.MCPCASBridgeConfig, now int64) casEventClaims {
	return casEventClaims{
		Issuer: b.Issuer, Audience: sessionEventTestAudience, ClientID: b.ClientID, Subject: "customer-A",
		TenantID: b.TenantID, AgentID: b.AgentID, DatasourceID: b.DatasourceID,
		IssuedAt: now, NotBefore: now, Expires: now + 60, EventID: strings.Repeat("a", 32),
		Action: "login", AccountEpoch: 1, SID: strings.Repeat("b", 32), SessionUntil: now + 600,
	}
}

func TestCASSessionEventsBoundaries(t *testing.T) {
	b, key := casTestApplication(t)
	_, next := casTestApplication(t)
	b.SessionEvents = &config.MCPCASSessionEventsConfig{Audience: sessionEventTestAudience}
	b.KeyRotation = &config.MCPCASKeyRotationConfig{NextKeyID: "k2"}
	v := &casBridgeVerifier{cfg: b, key: &key.PublicKey, nextKey: &next.PublicKey, acceptFrom: 100, retireAt: 130}
	login := sessionTestLogin(b, 100)
	body := sessionTestJSON(t, login)
	sign := func(raw string) string { return casTestSign(t, key, sessionEventTestHeader, raw) }
	check := func(token string, at int64, valid bool) {
		t.Helper()
		event, err := v.sessionEvent(token, at)
		if !valid {
			require.ErrorIs(t, err, errCASAssertion)
			require.Zero(t, event)
			return
		}
		require.NoError(t, err)
		require.Equal(t, v.session(login.Subject, login.SID, login.AccountEpoch), event.Session)
		require.Equal(t, login.EventID, event.EventID)
		require.Equal(t, login.SessionUntil, event.SessionUntil)
	}
	primary := sign(body)
	nextHeader := strings.Replace(sessionEventTestHeader, "k1", "k2", 1)
	successor := casTestSign(t, next, nextHeader, body)
	check(primary, 99, false)
	check(primary, 129, true)
	check(primary, 130, false)
	check(successor, 100, true)
	check(successor, 130, true)
	check(successor, 160, false)
	check(casTestSign(t, next, nextHeader, sessionTestJSON(t, sessionTestLogin(b, 99))), 100, false)
	check(casTestSign(t, key, casTestHeader, body), 101, false)
	check(casTestSign(t, next, sessionEventTestHeader, body), 101, false)
	_, err := v.claims(primary, b.AgentID, 101)
	require.ErrorIs(t, err, errCASAssertion)
	for _, change := range []func(*casEventClaims){
		func(c *casEventClaims) { c.Issuer += "x" },
		func(c *casEventClaims) { c.Audience = b.Audience },
		func(c *casEventClaims) { c.ClientID += "x" },
		func(c *casEventClaims) { c.Subject = "" },
		func(c *casEventClaims) { c.AgentID += "x" },
		func(c *casEventClaims) { c.TenantID += "x" },
		func(c *casEventClaims) { c.DatasourceID += "x" },
		func(c *casEventClaims) { c.AccountEpoch = 0 },
		func(c *casEventClaims) { c.AccountEpoch = 1 << 53 },
		func(c *casEventClaims) { c.SessionUntil = 101 },
		func(c *casEventClaims) { c.SessionUntil = c.IssuedAt + 86401 },
		func(c *casEventClaims) { c.Expires++ },
		func(c *casEventClaims) { c.EventID = "invalid" },
		func(c *casEventClaims) { c.SID = strings.ToUpper(c.SID) },
		func(c *casEventClaims) { c.Action = "logout" },
		func(c *casEventClaims) { c.Action = "disable"; c.SessionUntil = 0 },
		func(c *casEventClaims) { c.Action = "unknown" },
	} {
		bad := login
		change(&bad)
		check(sign(sessionTestJSON(t, bad)), 101, false)
	}
	for _, extra := range []string{`"groups":["sales"]`, `"action":"login"`, `"ACCOUNT_EPOCH":1`} {
		check(sign(strings.TrimSuffix(body, "}")+","+extra+"}"), 101, false)
	}
	v.cfg.SessionEvents = nil
	check(primary, 101, false)
}

func sessionTestFixture(t *testing.T, b config.MCPCASBridgeConfig) *mcpFixture {
	t.Helper()
	ctx := context.Background()
	f := newMCPFixtureWithOpener(t, "readonly", func(path string) (*store.Store, error) {
		return store.OpenWithSecret(ctx, path, mcpTestSecret)
	}, pipeline.WithCASBridgeTarget(b.AgentID, b.TenantID, b.DatasourceID))
	_, err := f.runtime.Store.RBAC().CreateRole(ctx, model.Role{ID: "sales-reader", Name: "sales-reader", TenantID: b.TenantID, Permissions: []string{rbac.PermissionQueryExecute}})
	require.NoError(t, err)
	return f
}

func TestCASSessionEventsHTTPAndFreshTransport(t *testing.T) {
	b, key := casTestApplication(t)
	b.SessionEvents = &config.MCPCASSessionEventsConfig{Audience: sessionEventTestAudience}
	f := sessionTestFixture(t, b)
	cfg := statefulHTTPTestConfig(1000)
	cfg.Server.ConsoleEnabled = true
	cfg.MCP.Delegation.RequireHumanToken = true
	cfg.MCP.CASBridge = b
	fallback := &testHumanVerifier{principal: rbac.Principal{UserID: "local-1", TenantID: b.TenantID}}
	h, err := NewHTTPHandler(f.runtime, cfg, zerolog.Nop(), WithHumanDelegation(fallback))
	require.NoError(t, err)
	now := time.Now().Unix()
	login := sessionTestLogin(b, now)
	event := func(c casEventClaims, status int, change func(*http.Request)) string {
		t.Helper()
		raw := casTestSign(t, key, sessionEventTestHeader, sessionTestJSON(t, c))
		req := httptest.NewRequest(http.MethodPost, casSessionEventsPath, nil)
		req.Header.Set("Authorization", "Bearer "+f.handlers.apiKey)
		req.Header.Set(casSessionEventHeader, "Bearer "+raw)
		if change != nil {
			change(req)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		require.Equal(t, status, rec.Code)
		require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
		for _, private := range []string{raw, c.Subject, c.SID, c.EventID} {
			if private != "" {
				require.NotContains(t, rec.Body.String(), private)
			}
		}
		return rec.Body.String()
	}
	query := func(c casClaims, body, session string, status int) string {
		t.Helper()
		req := newMCPRequest(f.handlers.apiKey, http.MethodPost, body, session)
		req.Header.Set(casAssertionHeader, "Bearer "+casTestSign(t, key, casTestHeader, sessionTestJSON(t, c)))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		require.Equal(t, status, rec.Code)
		return rec.Header().Get(mcpSessionIDHeader)
	}
	var c casClaims
	require.NoError(t, json.Unmarshal([]byte(casTestClaims(t, b, now)), &c))
	query(c, initializeRequest, "", 401)
	c.SID, c.AccountEpoch = login.SID, login.AccountEpoch
	for _, change := range []func(*http.Request){
		func(r *http.Request) { r.Header.Del("Authorization") },
		func(r *http.Request) { r.Header.Add(casSessionEventHeader, r.Header.Get(casSessionEventHeader)) },
		func(r *http.Request) { r.Header.Set(casAssertionHeader, "other") },
		func(r *http.Request) { r.Header.Set("Cookie", "unused") },
		func(r *http.Request) { r.URL.RawQuery = "a=1" },
		func(r *http.Request) { r.URL.Path = "/mcp" },
	} {
		event(login, 401, change)
	}
	query(c, initializeRequest, "", 401)
	require.JSONEq(t, `{"result":"applied","duplicate":false}`, event(login, 200, nil))
	require.JSONEq(t, `{"result":"applied","duplicate":true}`, event(login, 200, nil))
	conflict := login
	conflict.SessionUntil++
	event(conflict, 409, nil)
	session := query(c, initializeRequest, "", 200)
	require.NotEmpty(t, session)
	query(c, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, session, 202)
	query(c, listToolsRequest, session, 200)
	logout := login
	logout.EventID, logout.Action, logout.SessionUntil = strings.Repeat("c", 32), "logout", 0
	event(logout, 200, nil)
	event(login, 200, nil) // Duplicate delivery must never revive a closed alias.
	query(c, listToolsRequest, session, 401)
	login.EventID, login.SID = strings.Repeat("d", 32), strings.Repeat("e", 32)
	event(login, 200, nil)
	c.SID = login.SID
	query(c, listToolsRequest, session, 403)
	query(c, initializeRequest, "", 200)
	disable := login
	disable.EventID, disable.Action, disable.SessionUntil, disable.SID, disable.AccountEpoch = strings.Repeat("f", 32), "disable", 0, "", 2
	event(disable, 200, nil)
	query(c, initializeRequest, "", 401)
	enable := disable
	enable.Action, enable.EventID, enable.AccountEpoch = "enable", strings.Repeat("1", 32), 3
	event(enable, 200, nil)
	query(c, initializeRequest, "", 401)
	login.EventID, login.SID, login.AccountEpoch = strings.Repeat("2", 32), strings.Repeat("3", 32), 3
	event(login, 200, nil)
	c.SID, c.AccountEpoch = login.SID, 3
	query(c, initializeRequest, "", 200)
	require.Zero(t, fallback.calls)
}

type sessionTestSigner struct{ expires int64 }

func (s *sessionTestSigner) SignCAS(_, _, _, _ string, expires int64) (string, error) {
	s.expires = expires
	return "synthetic-issued-value", nil
}
func (*sessionTestSigner) OpenCAS(_, _, _ string) (string, string, error) {
	return "", "", errCASAssertion
}
func (*sessionTestSigner) CASAudience() string { return "https://gateway.example.org/mcp" }

type sessionAuditHook func(context.Context, model.AuditLog) (model.AuditLog, error)

func (f sessionAuditHook) Record(ctx context.Context, row model.AuditLog) (model.AuditLog, error) {
	return f(ctx, row)
}

func TestCASSessionEventsExchangeRevokedDuringAudit(t *testing.T) {
	b, key := casTestApplication(t)
	b.ExchangeAudience = "https://gateway.example.org/api/v1/auth/cas-exchange"
	b.SessionEvents = &config.MCPCASSessionEventsConfig{Audience: sessionEventTestAudience}
	f := sessionTestFixture(t, b)
	ctx, err := store.WithTenant(context.Background(), b.TenantID)
	require.NoError(t, err)
	v, err := newCASBridgeVerifier(b, f.runtime)
	require.NoError(t, err)
	signer := &sessionTestSigner{}
	v.exchange = signer
	now := time.Now().Unix()
	login := sessionTestLogin(b, now)
	event := store.CASSessionEvent{Session: v.session(login.Subject, login.SID, login.AccountEpoch), EventID: login.EventID, Action: "login", SessionUntil: now + 40}
	_, err = f.runtime.Store.ApplyCASSessionEvent(ctx, event)
	require.NoError(t, err)
	var records []model.AuditLog
	f.runtime.ManagementAudit = sessionAuditHook(func(ctx context.Context, row model.AuditLog) (model.AuditLog, error) {
		records = append(records, row)
		if row.Decision == "allow" {
			event.Action, event.EventID, event.SessionUntil = "logout", strings.Repeat("c", 32), 0
			_, err := f.runtime.Store.ApplyCASSessionEvent(ctx, event)
			require.NoError(t, err)
		}
		return row, nil
	})
	var c casClaims
	require.NoError(t, json.Unmarshal([]byte(casTestClaims(t, b, now)), &c))
	c.SID, c.AccountEpoch, c.Audience, c.JTI, c.Expires = login.SID, login.AccountEpoch, b.ExchangeAudience, strings.Repeat("f", 32), now+60
	proof := casTestSign(t, key, `{"alg":"RS256","typ":"agentsql-cas-exchange+jwt","kid":"k1"}`, sessionTestJSON(t, c))
	req := httptest.NewRequest(http.MethodPost, casExchangePath, nil)
	req.Header.Set("Authorization", "Bearer "+f.handlers.apiKey)
	req.Header.Set(casExchangeHeader, "Bearer "+proof)
	req = req.WithContext(context.WithValue(ctx, requestIdentityContextKey{}, requestIdentity{agent: f.agent, plainKey: f.handlers.apiKey}))
	rec := httptest.NewRecorder()
	v.exchangeProof(rec, req)
	require.Equal(t, now+40, signer.expires)
	require.Equal(t, 401, rec.Code)
	require.NotContains(t, rec.Body.String(), "synthetic-issued-value")
	require.Len(t, records, 2)
	require.Equal(t, "allow", records[0].Decision)
	require.Equal(t, "deny", records[1].Decision)
	require.NotNil(t, records[0].DetailsJSON)
	require.Equal(t, records[0].DetailsJSON, records[1].DetailsJSON)
	for _, private := range []string{proof, login.Subject, login.EventID, login.SID, "synthetic-issued-value"} {
		require.NotContains(t, *records[0].DetailsJSON, private)
	}
}
