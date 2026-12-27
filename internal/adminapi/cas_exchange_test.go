package adminapi

import (
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

type exchangeTokens struct{ proof, alice, bob, manager, support string }

func orderID(pg bool, id string) string {
	if pg {
		return "ORD_" + id[1:]
	}
	return id
}

func exerciseCASExchange(t *testing.T, ctx context.Context, cfg config.Config, runtime *bootstrap.Runtime, appKey, supportKey *rsa.PrivateKey, apiKey, supportAPI, direct, sql string, pg bool) (*httptest.Server, exchangeTokens) {
	t.Helper()
	cfg.MCP.Delegation.JWT = testJWTConfig(t, "gateway")
	require.Len(t, cfg.MCP.CASBridges, 2)
	cfg.MCP.CASBridges = append([]config.MCPCASBridgeConfig(nil), cfg.MCP.CASBridges...)
	server := httptest.NewUnstartedServer(nil)
	t.Cleanup(server.Close)
	for i := range cfg.MCP.CASBridges {
		cfg.MCP.CASBridges[i].Audience = cfg.MCP.Delegation.JWT.Audience
		cfg.MCP.CASBridges[i].ExchangeAudience = "https://" + server.Listener.Addr().String() + "/api/v1/auth/cas-exchange"
	}
	c := cfg.MCP.CASBridges[0]
	require.NoError(t, c.Validate())
	key := DeriveTokenKey([]byte(adminTestSecret))
	signer, err := LoadDelegationJWT(cfg.MCP, key)
	require.NoError(t, err)
	verifier, err := NewHumanDelegationVerifier(key, runtime.Store.AdminSessions(), rbac.NewService(runtime.Store.RBAC()), signer)
	require.NoError(t, err)
	_, err = mcpserver.NewHTTPHandler(runtime, cfg, zerolog.Nop(), mcpserver.WithHumanDelegation(verifier))
	require.Error(t, err)
	admin, err := NewHandler(Deps{Runtime: runtime, Config: cfg, DelegationJWT: signer, AdminUsername: "admin", AdminPassword: "password", TokenKey: key}, zerolog.Nop())
	require.NoError(t, err)
	handler, err := mcpserver.NewHTTPHandler(runtime, cfg, zerolog.Nop(), mcpserver.WithHumanDelegation(verifier), mcpserver.WithCASExchange(signer), mcpserver.WithAdminAPI(admin))
	require.NoError(t, err)
	server.Config.Handler = handler
	server.StartTLS()
	if os.Getenv("AGENTSQL_HUB_INTEROP") == "1" {
		cert := filepath.Join(t.TempDir(), "test-server.crt")
		require.NoError(t, os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600))
		raw, err := x509.MarshalPKCS8PrivateKey(appKey)
		require.NoError(t, err)
		input, err := json.Marshal(map[string]any{
			"key": pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw}), "agent": apiKey, "origin": server.URL,
			"issuer": c.Issuer, "client": c.ClientID, "tenant": c.TenantID, "agent_id": c.AgentID, "ds": c.DatasourceID,
			"sql": sql, "expected": [][]string{{orderID(pg, "101")}, {orderID(pg, "102"), orderID(pg, "106")}, {orderID(pg, "101"), orderID(pg, "103")}},
		})
		require.NoError(t, err)
		cmd := exec.CommandContext(ctx, "node", "testdata/hub-interop.mjs")
		cmd.Stdin = bytes.NewReader(input)
		cmd.Env = append(os.Environ(), "NODE_EXTRA_CA_CERTS="+cert)
		out, err := cmd.Output()
		if err != nil || !strings.HasPrefix(string(out), "HUB_TLS_CAS_JWKS_MCP=PASS ") {
			t.Fatalf("Node Hub integration failed: %v", err)
		}
		timings, receipts, ok := strings.Cut(strings.TrimSpace(string(out)), "\n")
		require.True(t, ok)
		var ids [][2]string
		require.NoError(t, json.Unmarshal([]byte(receipts), &ids))
		require.Len(t, ids, 4)
		for _, pair := range ids {
			require.True(t, mcptrace.Valid(pair[0]) && mcptrace.Valid(pair[1]))
			list, err := runtime.Store.AuditLogs().FilteredPage(ctx, model.AuditFilter{MCPTraceID: &pair[0]}, 1, 10)
			require.NoError(t, err)
			var issued, queried bool
			for _, entry := range list.List {
				require.Equal(t, "allow", entry.Decision)
				require.NotNil(t, entry.DetailsJSON)
				var detail struct {
					Trace string `json:"mcp_trace_id"`
					Call  string `json:"mcp_call_id"`
				}
				require.NoError(t, json.Unmarshal([]byte(*entry.DetailsJSON), &detail))
				require.Equal(t, pair[0], detail.Trace)
				if entry.Action != nil && *entry.Action == "cas_exchange" {
					require.Empty(t, detail.Call)
					require.NotNil(t, entry.LatencyMS)
					issued = true
				} else {
					require.NotNil(t, entry.MCPTool)
					require.Equal(t, "query", *entry.MCPTool)
					require.Equal(t, pair[1], detail.Call)
					queried = true
				}
			}
			require.True(t, issued && queried, "missing exchange or query audit")
		}
		t.Log(timings)
		t.Log("MCP_TRACE_CONCURRENT_EMPLOYEE_AUDIT=PASS")
	}

	now := time.Now().Unix()
	proofFor := func(c config.MCPCASBridgeConfig, appKey *rsa.PrivateKey, subject, employee, group string, change jwt.MapClaims) string {
		id, err := randomHex(16)
		require.NoError(t, err)
		claims := jwt.MapClaims{"iss": c.Issuer, "aud": c.ExchangeAudience, "client_id": c.ClientID, "sub": subject, "employee_id": employee, "groups": []string{group}, "tenant_id": c.TenantID, "agent_id": c.AgentID, "datasource_id": c.DatasourceID, "iat": now, "nbf": now, "exp": now + 55, "jti": id}
		for k, v := range change {
			claims[k] = v
		}
		token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
		token.Header["kid"] = c.KeyID
		token.Header["typ"] = "agentsql-cas-exchange+jwt"
		signed, err := token.SignedString(appKey)
		require.NoError(t, err)
		return signed
	}
	proof := func(subject, employee, group string, change jwt.MapClaims) string {
		t.Helper()
		return proofFor(c, appKey, subject, employee, group, change)
	}
	type result struct {
		status int
		token  string
		expiry int64
	}
	exchange := func(assertion, credential, other string) result {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/api/v1/auth/cas-exchange", nil)
		if err != nil {
			return result{}
		}
		req.Header.Set("Authorization", "Bearer "+credential)
		req.Header.Set("X-AgentSQL-Exchange-Assertion", "Bearer "+assertion)
		req.Header.Set(mcptrace.Header, "mct_11111111111111111111111111111111")
		if other != "" {
			req.Header.Add(other, "Bearer "+assertion)
		}
		res, err := server.Client().Do(req)
		if err != nil {
			return result{}
		}
		defer res.Body.Close()
		var out struct {
			Token   string `json:"token"`
			Expires int64  `json:"expires_at"`
		}
		if res.StatusCode == 200 && (!mcptrace.Valid(res.Header.Get(mcptrace.Header)) || res.Header.Get(mcptrace.Header) == req.Header.Get(mcptrace.Header) ||
			res.Header.Get("Cache-Control") != "no-store" || json.NewDecoder(res.Body).Decode(&out) != nil) {
			return result{}
		}
		return result{res.StatusCode, out.Token, out.Expires}
	}
	alice := proof("sampleAlice", "E101", "sales", nil)
	require.Equal(t, 401, exchange(alice, "wrong", "").status)
	require.Equal(t, 401, exchange(direct, apiKey, "").status)
	for _, h := range []string{"X-AgentSQL-Exchange-Assertion", "X-AgentSQL-User-Authorization", "X-AgentSQL-CAS-Assertion", "Authorization"} {
		require.Equal(t, 401, exchange(alice, apiKey, h).status)
	}
	for _, change := range []jwt.MapClaims{{"exp": now - 1}, {"exp": now + 61}, {"tenant_id": "other"}, {"agent_id": "other"}, {"datasource_id": "other"}, {"aud": c.Audience}, {"groups": []string{"unknown"}}, {"jti": ""}} {
		require.Equal(t, 401, exchange(proof("sampleAlice", "E101", "sales", change), apiKey, "").status)
	}
	results := make(chan result, 2)
	for range 2 {
		go func() { results <- exchange(alice, apiKey, "") }()
	}
	first, second := <-results, <-results
	if first.status != 200 {
		first, second = second, first
	}
	require.Equal(t, 200, first.status)
	require.Equal(t, 401, second.status)
	require.Equal(t, now+55, first.expiry)
	require.Equal(t, 401, exchange(first.token, apiKey, "").status)
	_, err = signer.parse(first.token, time.Now())
	require.Error(t, err)
	_, _, err = signer.OpenCAS(first.token, c.TenantID, "another-agent")
	require.Error(t, err)
	denied := queryMCPScopeWithHeader(ctx, server, apiKey, alice, c.DatasourceID, "SELECT 1", false, "X-AgentSQL-Exchange-Assertion")
	require.NoError(t, denied.err)
	require.Equal(t, 401, denied.status)
	bob := exchange(proof("sampleBob", "E102", "sales", nil), apiKey, "")
	manager := exchange(proof("sampleCarol", "E103", "east", nil), apiKey, "")
	require.Equal(t, 200, bob.status)
	require.Equal(t, 200, manager.status)
	supportProof := proofFor(cfg.MCP.CASBridges[1], supportKey, "sampleAlice", "E101", "sales", nil)
	require.Equal(t, 401, exchange(supportProof, apiKey, "").status)
	require.Equal(t, 401, exchange(proof("sampleAlice", "E101", "sales", nil), supportAPI, "").status)
	// In a mixed deployment the direct-only Agent must not acquire
	// access to the other application's exchange endpoint.
	mixed := cfg
	mixed.MCP.CASBridges = append([]config.MCPCASBridgeConfig(nil), cfg.MCP.CASBridges...)
	mixed.MCP.CASBridges[1].ExchangeAudience = ""
	mixedHandler, err := mcpserver.NewHTTPHandler(runtime, mixed, zerolog.Nop(), mcpserver.WithHumanDelegation(verifier), mcpserver.WithCASExchange(signer))
	require.NoError(t, err)
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/auth/cas-exchange", nil)
	req.Header.Set("Authorization", "Bearer "+supportAPI)
	req.Header.Set("X-AgentSQL-Exchange-Assertion", "Bearer "+supportProof)
	res := httptest.NewRecorder()
	mixedHandler.ServeHTTP(res, req)
	require.Equal(t, 401, res.Code)
	require.Equal(t, "no-store", res.Header().Get("Cache-Control"))
	support := exchange(supportProof, supportAPI, "")
	require.Equal(t, 200, support.status)
	require.Equal(t, 401, exchange(supportProof, supportAPI, "").status)
	return server, exchangeTokens{alice, first.token, bob.token, manager.token, support.token}
}
