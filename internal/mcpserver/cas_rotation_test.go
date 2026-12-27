package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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

const casTestNextHeader = `{"alg":"RS256","typ":"JWT","kid":"k2"}`

func TestCASRotationBoundaries(t *testing.T) {
	b, oldKey := casTestApplication(t)
	next, nextKey := casTestApplication(t)
	b.KeyRotation = &config.MCPCASKeyRotationConfig{NextKeyID: "k2", NextPublicKeyPEM: next.PublicKeyPEM, AcceptFrom: "1970-01-01T00:01:40Z", RetireAt: "1970-01-01T00:02:20Z"}
	v := &casBridgeVerifier{cfg: b, key: &oldKey.PublicKey, nextKey: &nextKey.PublicKey, acceptFrom: 100, retireAt: 140}
	body := casTestClaims(t, b, 100)
	primary := casTestSign(t, oldKey, casTestHeader, casTestClaims(t, b, 98))
	successor := casTestSign(t, nextKey, casTestNextHeader, body)
	early := casTestSign(t, nextKey, casTestNextHeader, casTestClaims(t, b, 99))
	check := func(token string, at, expires int64, second bool) {
		t.Helper()
		c, err := v.claims(token, b.AgentID, at)
		if expires == 0 {
			require.ErrorIs(t, err, errCASAssertion)
			return
		}
		require.NoError(t, err)
		require.Equal(t, expires, c.Expires)
		require.Equal(t, second, c.nextKey)
	}
	for _, now := range []int64{99, 100, 139} {
		check(primary, now, 140, false)
	}
	for _, now := range []int64{140, 141} {
		check(primary, now, 0, false)
	}
	check(early, 99, 0, false)
	check(early, 100, 0, false)
	for _, now := range []int64{100, 139, 140, 141} {
		check(successor, now, 190, true)
	}
	check(casTestSign(t, oldKey, casTestNextHeader, body), 110, 0, false)
	check(casTestSign(t, nextKey, casTestHeader, body), 110, 0, false)
	// Clipping a proof must not turn an overlong signed lifetime into a valid one.
	var c casClaims
	require.NoError(t, json.Unmarshal([]byte(body), &c))
	c.Expires++
	long, err := json.Marshal(c)
	require.NoError(t, err)
	check(casTestSign(t, oldKey, casTestHeader, string(long)), 105, 0, false)
	// The same bounds apply to exchange assertions, including those opened
	// from a previously issued gateway delegation.
	v.cfg.ExchangeAudience = "https://gateway.example.org/api/v1/auth/cas-exchange"
	c.Audience, c.JTI, c.Expires = v.cfg.ExchangeAudience, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", 160
	proof, err := json.Marshal(c)
	require.NoError(t, err)
	first := casTestSign(t, oldKey, `{"alg":"RS256","typ":"agentsql-cas-exchange+jwt","kid":"k1"}`, string(proof))
	second := casTestSign(t, nextKey, `{"alg":"RS256","typ":"agentsql-cas-exchange+jwt","kid":"k2"}`, string(proof))
	check(first, 139, 140, false)
	check(first, 140, 0, false)
	check(second, 140, 160, true)
	c.Expires++
	proof, err = json.Marshal(c)
	require.NoError(t, err)
	check(casTestSign(t, oldKey, `{"alg":"RS256","typ":"agentsql-cas-exchange+jwt","kid":"k1"}`, string(proof)), 139, 0, false)
}

func TestCASRotationDirectIngressAndRollback(t *testing.T) {
	ctx := context.Background()
	b, oldKey := casTestApplication(t)
	next, nextKey := casTestApplication(t)
	f := newMCPFixtureWithOpener(t, "readonly", func(path string) (*store.Store, error) {
		return store.OpenWithSecret(ctx, path, mcpTestSecret)
	}, pipeline.WithCASBridgeTarget(b.AgentID, b.TenantID, b.DatasourceID))
	_, err := f.runtime.Store.RBAC().CreateRole(ctx, model.Role{ID: "sales-reader", Name: "sales-reader", TenantID: b.TenantID, Permissions: []string{rbac.PermissionQueryExecute}})
	require.NoError(t, err)
	cfg := statefulHTTPTestConfig(1000)
	cfg.Server.ConsoleEnabled = true
	cfg.MCP.Delegation.RequireHumanToken = true
	fallback := &testHumanVerifier{principal: rbac.Principal{UserID: "local-1", TenantID: b.TenantID}}
	handler := func(binding config.MCPCASBridgeConfig) http.Handler {
		t.Helper()
		cfg.MCP.CASBridge = binding
		h, err := NewHTTPHandler(f.runtime, cfg, zerolog.Nop(), WithHumanDelegation(fallback))
		require.NoError(t, err)
		return h
	}
	serve := func(h http.Handler, raw string, status int) {
		t.Helper()
		req := newMCPRequest(f.handlers.apiKey, http.MethodPost, initializeRequest, "")
		req.Header.Set(casAssertionHeader, "Bearer "+raw)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		require.Equal(t, status, rec.Code)
		require.NotContains(t, rec.Body.String(), raw)
	}
	read := func() (time.Time, time.Time) { return f.runtime.CASKeyLastSeen(b.TenantID, b.AgentID, b.DatasourceID) }
	now := time.Now().UTC()
	body := casTestClaims(t, b, now.Unix())
	a := casTestSign(t, oldKey, casTestHeader, body)
	z := casTestSign(t, nextKey, casTestNextHeader, body)
	b.KeyRotation = &config.MCPCASKeyRotationConfig{NextKeyID: "k2", NextPublicKeyPEM: next.PublicKeyPEM,
		AcceptFrom: now.Add(-time.Hour).Format(time.RFC3339), RetireAt: now.Add(time.Hour).Format(time.RFC3339)}
	h := handler(b)
	// A running verifier must own a copy of the configured key slots.
	b.KeyRotation.RetireAt = now.Add(-time.Minute).Format(time.RFC3339)
	b.KeyRotation.NextKeyID = "other"
	serve(h, casTestSign(t, oldKey, casTestNextHeader, body), 401)
	first, second := read()
	require.True(t, first.IsZero() && second.IsZero())
	serve(h, a, 200)
	first, second = read()
	require.False(t, first.IsZero())
	require.True(t, second.IsZero())
	serve(h, z, 200)
	_, second = read()
	require.False(t, second.IsZero())
	b.KeyRotation.NextKeyID = "k2"
	onlyNew := handler(b)
	serve(onlyNew, a, 401)
	serve(onlyNew, z, 200)
	b.KeyRotation = nil
	onlyOld := handler(b)
	serve(onlyOld, z, 401)
	serve(onlyOld, a, 200)
	b.KeyID, b.PublicKeyPEM = "k2", next.PublicKeyPEM
	promoted := handler(b)
	serve(promoted, a, 401)
	serve(promoted, z, 200)
	require.Zero(t, fallback.calls)
}
