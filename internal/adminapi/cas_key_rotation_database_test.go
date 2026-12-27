package adminapi

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cuipengdba/agentsql/internal/bootstrap"
	"github.com/cuipengdba/agentsql/internal/config"
	"github.com/cuipengdba/agentsql/internal/mcpserver"
	"github.com/cuipengdba/agentsql/internal/mcptrace"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/golang-jwt/jwt/v5"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

type rotationCredential struct {
	kid string
	key *rsa.PrivateKey
}

type rotationQuery func(*httptest.Server, config.MCPCASBridgeConfig, string, string, int, string, ...string)

// Both database fixtures call this after installing independent role mappings
// for the same subject and group in the orders and support applications.
func exerciseCASKeyHandover(t *testing.T, ctx context.Context, cfg config.Config, runtime *bootstrap.Runtime, pg bool,
	query rotationQuery, ordersAPI, supportAPI string, ordersKey, supportKey *rsa.PrivateKey) {
	t.Helper()
	require.Len(t, cfg.MCP.CASBridges, 2)
	a, b := cfg.MCP.CASBridges[0], cfg.MCP.CASBridges[1]
	current := rotationCredential{a.KeyID, ordersKey}
	other := rotationCredential{b.KeyID, supportKey}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	next := rotationCredential{"orders-replacement", key}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	require.NoError(t, err)
	public := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))

	// Rebuild the HTTP verifier for each deployment snapshot. Keep the same
	// TLS origin, gateway signer and role database throughout. Never sleep
	// or change the system clock to simulate the end of the overlap.
	var active atomic.Value
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		active.Load().(http.Handler).ServeHTTP(w, r)
	}))
	defer server.Close()
	cfg.MCP.Delegation.JWT = testJWTConfig(t, "handover-gateway")
	tokenKey := DeriveTokenKey([]byte(adminTestSecret))
	signer, err := LoadDelegationJWT(cfg.MCP, tokenKey)
	require.NoError(t, err)
	verifier, err := NewHumanDelegationVerifier(tokenKey, runtime.Store.AdminSessions(), rbac.NewService(runtime.Store.RBAC()), signer)
	require.NoError(t, err)
	a.Audience, b.Audience = signer.CASAudience(), signer.CASAudience()
	deploy := func(binding config.MCPCASBridgeConfig) {
		t.Helper()
		cfg.MCP.CASBridges = []config.MCPCASBridgeConfig{binding, b}
		h, err := mcpserver.NewHTTPHandler(runtime, cfg, zerolog.Nop(), mcpserver.WithHumanDelegation(verifier), mcpserver.WithCASExchange(signer))
		require.NoError(t, err)
		active.Store(h)
	}
	planned := func(start, end time.Time) config.MCPCASBridgeConfig {
		binding := a
		binding.KeyRotation = &config.MCPCASKeyRotationConfig{NextKeyID: next.kid, NextPublicKeyPEM: public, AcceptFrom: start.UTC().Format(time.RFC3339), RetireAt: end.UTC().Format(time.RFC3339)}
		return binding
	}
	queries := func() int64 {
		t.Helper()
		tool := "query"
		page, err := runtime.Store.AuditLogs().FilteredPage(ctx, model.AuditFilter{MCPTool: &tool}, 1, 1)
		require.NoError(t, err)
		return page.Total
	}
	seen := func() [2]time.Time {
		currentSeen, nextSeen := runtime.CASKeyLastSeen(a.TenantID, a.AgentID, a.DatasourceID)
		return [2]time.Time{currentSeen, nextSeen}
	}
	const subject = "sampleAlice"
	check := func(credential rotationCredential, want int, capAt int64) string {
		t.Helper()
		before, observed := queries(), seen()
		binding, api, rows := a, ordersAPI, []string{orderID(pg, "101")}
		if credential == other {
			binding, api = b, supportAPI
			rows = append(rows, orderID(pg, "103"))
		}
		token := rotationAssertion(t, binding, credential, subject)
		if binding.ExchangeAudience != "" {
			token = exchangeRotationProof(t, ctx, server, api, token, want, capAt)
		}
		if token != "" {
			query(server, binding, api, token, want, subject, rows...)
		}
		if want == http.StatusOK {
			require.Equal(t, before+1, queries())
		} else {
			require.Equal(t, before, queries())
			require.Equal(t, observed, seen())
		}
		if credential == other {
			require.Equal(t, observed, seen())
		}
		return token
	}
	for _, exchange := range []bool{false, true} {
		if exchange {
			a.ExchangeAudience = server.URL + "/api/v1/auth/cas-exchange"
			b.ExchangeAudience = a.ExchangeAudience
		}
		now := time.Now().UTC().Truncate(time.Second)
		deploy(planned(now.Add(time.Minute), now.Add(2*time.Minute)))
		check(next, 401, 0)
		check(current, 200, 0)
		require.False(t, seen()[0].IsZero())
		check(other, 200, 0)

		deploy(planned(now.Add(-time.Minute), now.Add(time.Minute)))
		check(next, 200, 0)
		require.False(t, seen()[1].IsZero())
		check(current, 200, 0)
		// A still-trusted original key can be restored during the overlap.
		deploy(a)
		check(current, 200, 0)
		check(next, 401, 0)
		check(other, 200, 0)

		now = time.Now().UTC().Truncate(time.Second)
		cutoff := now.Add(40 * time.Second)
		deploy(planned(now.Add(-time.Minute), cutoff))
		oldToken := check(current, 200, cutoff.Unix())
		deploy(planned(now.Add(-time.Minute), now.Add(-time.Second)))
		// The unexpired proof or JWT must not survive an earlier cutoff.
		require.True(t, time.Now().Before(cutoff))
		if exchange {
			_, _, err := signer.OpenCAS(oldToken, a.TenantID, a.AgentID)
			require.NoError(t, err)
		}
		count, observed := queries(), seen()
		query(server, a, ordersAPI, oldToken, 401, subject)
		require.Equal(t, count, queries())
		require.Equal(t, observed, seen())
		check(current, 401, 0)
		check(next, 200, 0)
		check(other, 200, 0)

		// The post-cutover single-key configuration remains usable on
		// versions without key_rotation. Do not restore the retired key.
		promoted := a
		promoted.KeyID, promoted.PublicKeyPEM = next.kid, public
		deploy(promoted)
		check(current, 401, 0)
		check(next, 200, 0)
	}
	dialect := "mysql"
	if pg {
		dialect = "postgres"
	}
	t.Logf("CAS_KEY_ROTATION_%s_DIRECT_EXCHANGE_CUTOFF_ROLLBACK=PASS", dialect)
}

func rotationAssertion(t *testing.T, c config.MCPCASBridgeConfig, key rotationCredential, subject string) string {
	t.Helper()
	now := time.Now().Unix()
	claims := jwt.MapClaims{"iss": c.Issuer, "aud": c.Audience, "client_id": c.ClientID, "sub": subject,
		"tenant_id": c.TenantID, "agent_id": c.AgentID, "datasource_id": c.DatasourceID,
		"employee_id": "E101", "groups": []string{"sales"}, "iat": now, "nbf": now, "exp": now + 55}
	typ := "JWT"
	if c.ExchangeAudience != "" {
		id, err := randomHex(16)
		require.NoError(t, err)
		claims["jti"], claims["aud"], typ = id, c.ExchangeAudience, "agentsql-cas-exchange+jwt"
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	tok.Header["kid"], tok.Header["typ"] = key.kid, typ
	raw, err := tok.SignedString(key.key)
	require.NoError(t, err)
	return raw
}

func exchangeRotationProof(t *testing.T, ctx context.Context, server *httptest.Server, api, proof string, want int, capAt int64) string {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/api/v1/auth/cas-exchange", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+api)
	req.Header.Set("X-AgentSQL-Exchange-Assertion", "Bearer "+proof)
	res, err := server.Client().Do(req)
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, want, res.StatusCode)
	require.Equal(t, "no-store", res.Header.Get("Cache-Control"))
	require.True(t, mcptrace.Valid(res.Header.Get(mcptrace.Header)))
	if want != http.StatusOK {
		return ""
	}
	var reply struct {
		Token   string `json:"token"`
		Expires int64  `json:"expires_at"`
	}
	require.NoError(t, json.NewDecoder(res.Body).Decode(&reply))
	require.NotEmpty(t, reply.Token)
	if capAt != 0 {
		require.Equal(t, capAt, reply.Expires)
	}
	return reply.Token
}
