package mcpserver

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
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

const casTestHeader = `{"alg":"RS256","typ":"JWT","kid":"k1"}`

func casTestApplication(t *testing.T) (config.MCPCASBridgeConfig, *rsa.PrivateKey) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	require.NoError(t, err)
	return config.MCPCASBridgeConfig{
		Enabled: true, Issuer: "https://orders.example.test", Audience: "agentsql:mcp", ClientID: "orders", KeyID: "k1",
		AgentID: "agent-1", TenantID: rbac.DefaultTenantID, DatasourceID: "ds-allowed",
		PublicKeyPEM: string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})),
		GroupRoleMap: map[string][]string{"sales": {"sales-reader"}},
	}, key
}

func casTestClaims(t *testing.T, c config.MCPCASBridgeConfig, now int64) string {
	t.Helper()
	body, err := json.Marshal(casClaims{
		Issuer: c.Issuer, Audience: c.Audience, ClientID: c.ClientID, AgentID: c.AgentID, TenantID: c.TenantID,
		DatasourceID: c.DatasourceID, Subject: "customer-A", EmployeeID: "staff01", Groups: []string{"sales"},
		IssuedAt: now, NotBefore: now, Expires: now + 90,
	})
	require.NoError(t, err)
	return string(body)
}

func casTestSign(t *testing.T, key *rsa.PrivateKey, header, body string) string {
	t.Helper()
	prefix := base64.RawURLEncoding.EncodeToString([]byte(header)) + "." + base64.RawURLEncoding.EncodeToString([]byte(body))
	hash := sha256.Sum256([]byte(prefix))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, hash[:])
	require.NoError(t, err)
	return prefix + "." + base64.RawURLEncoding.EncodeToString(signature)
}

func TestCASBridgeSignedAssertion(t *testing.T) {
	cfg, key := casTestApplication(t)
	v := &casBridgeVerifier{cfg: cfg, key: &key.PublicKey}
	body := casTestClaims(t, cfg, 100)
	valid := casTestSign(t, key, casTestHeader, body)
	c, err := v.claims(valid, cfg.AgentID, 100)
	require.NoError(t, err)
	require.Equal(t, "staff01", c.EmployeeID)
	user := CASBridgeUserID(c.TenantID, c.Issuer, c.ClientID, c.Subject)
	require.Regexp(t, `^cas_[a-f0-9]{64}$`, user)
	require.Equal(t, user, CASBridgeUserID(c.TenantID, c.Issuer, c.ClientID, c.Subject))
	require.NotEqual(t, user, CASBridgeUserID("other", c.Issuer, c.ClientID, c.Subject))
	require.NotEqual(t, user, CASBridgeUserID(c.TenantID, "https://elsewhere.example.test", c.ClientID, c.Subject))
	require.NotEqual(t, user, CASBridgeUserID(c.TenantID, c.Issuer, "another-client", c.Subject))
	require.NotEqual(t, user, CASBridgeUserID(c.TenantID, c.Issuer, c.ClientID, "customer-a"))
	for _, now := range []int64{99, 190, 200} {
		_, err = v.claims(valid, cfg.AgentID, now)
		require.ErrorIs(t, err, errCASAssertion)
	}
	_, err = v.claims(valid, "other", 100)
	require.ErrorIs(t, err, errCASAssertion)
	_, wrongKey := casTestApplication(t)
	for _, bad := range []string{"", "ST-raw-ticket", valid + "=", valid + ".extra", strings.Repeat("X", 16385), casTestSign(t, wrongKey, casTestHeader, body)} {
		_, err = v.claims(bad, cfg.AgentID, 100)
		require.ErrorIs(t, err, errCASAssertion)
	}
	for _, header := range []string{
		`{"alg":"none","typ":"JWT","kid":"k1"}`,
		`{"alg":"HS256","typ":"JWT","kid":"k1"}`,
		`{"alg":"RS256","typ":"JWT","kid":"other"}`,
		`{"alg":"RS256","typ":"JWT","kid":"k1","jku":"https://other.example.test"}`,
		`{"alg":"RS256","typ":"JWT","kid":"other","kid":"k1"}`,
		`{"alg":"RS256","typ":"JWT","KID":"k1"}`,
		`{"alg":"RS256","typ":"at+jwt","kid":"k1"}`,
	} {
		_, err = v.claims(casTestSign(t, key, header, body), cfg.AgentID, 100)
		require.ErrorIs(t, err, errCASAssertion, header)
	}
	for _, change := range [][2]string{
		{cfg.Issuer, "https://other.example.test"}, {`"aud":"agentsql:mcp"`, `"aud":["agentsql:mcp"]`},
		{cfg.Audience, "other"}, {`"client_id":"orders"`, `"client_id":"some-app"`},
		{cfg.TenantID, "other"}, {cfg.AgentID, "another-agent"}, {cfg.DatasourceID, "another-ds"},
		{`"sub":`, `"sub":"second","s\u0075b":`}, {`"sub":`, `"SUB":`}, {"customer-A", " customer-A"},
		{"staff01", "E 01"}, {"staff01", strings.Repeat("a", 65)},
		{`["sales"]`, `["sales","sales"]`}, {`["sales"]`, `["sales","extra"]`}, {`["sales"]`, `[]`},
		{`"iat":100`, `"iat":99`}, {`"iat":100,`, ""}, {`"nbf":100`, `"nbf":99`}, {`"nbf":100`, `"nbf":101`},
		{`"exp":190`, `"exp":191`}, {`"exp":190`, `"exp":190.0`}, {`"exp":190`, `"exp":"190"`},
		{`"exp":190`, `"exp":100,"exp":190`}, {`"exp":190`, `"role_ids":["admin"],"exp":190`},
	} {
		bad := strings.Replace(body, change[0], change[1], 1)
		require.NotEqual(t, body, bad)
		_, err = v.claims(casTestSign(t, key, casTestHeader, bad), cfg.AgentID, 100)
		require.ErrorIs(t, err, errCASAssertion, change[1])
	}
}

func TestCASBridgeDisabledStillRejectsHeader(t *testing.T) {
	f := newMCPFixture(t, "readonly")
	h, err := NewHTTPHandler(f.runtime, statefulHTTPTestConfig(100), zerolog.Nop())
	require.NoError(t, err)
	req := newMCPRequest(f.handlers.apiKey, http.MethodPost, initializeRequest, "")
	req.Header.Set(casAssertionHeader, "Bearer ST-ticket")
	out := httptest.NewRecorder()
	h.ServeHTTP(out, req)
	require.Equal(t, http.StatusUnauthorized, out.Code)
	require.NotContains(t, out.Body.String(), "ST-ticket")
}

func TestCASBridgeHTTPOnlyQueryAndLiveRevalidation(t *testing.T) {
	ctx := context.Background()
	bridge, key := casTestApplication(t)
	f := newMCPFixtureWithOpener(t, "readonly", func(path string) (*store.Store, error) {
		return store.OpenWithSecret(ctx, path, mcpTestSecret)
	}, pipeline.WithCASBridgeTarget(bridge.AgentID, bridge.TenantID, bridge.DatasourceID))
	roles := f.runtime.Store.RBAC()
	reader, err := roles.CreateRole(ctx, model.Role{ID: "sales-reader", Name: "sales-reader", TenantID: f.agent.TenantID, Permissions: []string{rbac.PermissionQueryExecute}})
	require.NoError(t, err)
	_, err = NewServer(ctx, Options{APIKey: f.handlers.apiKey, Runtime: f.runtime, Logger: zerolog.Nop()})
	require.Error(t, err)
	cfg := statefulHTTPTestConfig(1000)
	cfg.Server.ConsoleEnabled = true
	cfg.MCP.Delegation.RequireHumanToken = true
	cfg.MCP.CASBridge = bridge
	cfg.MCP.OAuth = config.MCPOAuthConfig{
		Enabled: true, IssuerURL: "https://id.example.test", ResourceURL: "http://127.0.0.1:7780/mcp/oauth",
		TenantID: f.agent.TenantID, RequiredScope: "agentsql:mcp",
	}
	cfg.Auth.OIDC = config.OIDCConfig{
		Enabled: true, IssuerURL: cfg.MCP.OAuth.IssuerURL, TenantID: f.agent.TenantID, ClientID: "agentsql-console",
		RedirectURL: "https://mcp.example.test/api/v1/auth/oidc/callback", UsernameClaim: "preferred_username", GroupsClaim: "groups",
		GroupRoleMap: map[string][]string{"operators": {rbac.OperatorRoleID}},
	}
	fallback := &testHumanVerifier{principal: rbac.Principal{UserID: "human-1", TenantID: f.agent.TenantID}}
	handler, err := NewHTTPHandler(f.runtime, cfg, zerolog.Nop(), WithHumanDelegation(fallback), WithOAuthAccessVerifier(fallback),
		WithB5Sessions(B5Options{B5Sessions: true, B5TxPostgres: true, Service: &b5ServiceSpy{}}))
	require.NoError(t, err)
	now := time.Now().Unix()
	claims := casTestClaims(t, bridge, now)
	sign := func(body string) string { return casTestSign(t, key, casTestHeader, body) }
	token := sign(claims)
	request := func(body, session string) *http.Request {
		r := newMCPRequest(f.handlers.apiKey, http.MethodPost, body, session)
		r.Header.Set(casAssertionHeader, "Bearer "+token)
		return r
	}
	serve := func(req *http.Request, status int) *httptest.ResponseRecorder {
		t.Helper()
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, req)
		require.Equal(t, status, out.Code, out.Body.String())
		require.NotContains(t, out.Body.String(), token)
		require.NotContains(t, out.Body.String(), "staff01")
		require.NotContains(t, out.Body.String(), "customer-A")
		return out
	}
	for _, mutate := range []func(*http.Request){
		func(r *http.Request) { r.Header.Del("Authorization") },
		func(r *http.Request) { r.Header.Add("Authorization", r.Header.Get("Authorization")) },
		func(r *http.Request) { r.Header.Del(casAssertionHeader) },
		func(r *http.Request) { r.Header.Set(casAssertionHeader, "Bearer ST-raw-ticket") },
		func(r *http.Request) { r.Header.Add(casAssertionHeader, "Bearer "+token) },
		func(r *http.Request) { r.Header.Set(humanDelegationHeader, "Bearer human-token") },
		func(r *http.Request) {
			r.Header.Del(casAssertionHeader)
			r.Header.Set(humanDelegationHeader, "Bearer human-token")
		},
		func(r *http.Request) { r.Header.Set(oauthAgentHeader, f.handlers.apiKey) },
		func(r *http.Request) { r.Header.Set("X-AgentSQL-Managed-Preview", "preview") },
		func(r *http.Request) { r.URL.RawQuery = "agent_id=agent-1" },
		func(r *http.Request) { r.URL.Path = oauthMCPPath },
		func(r *http.Request) {
			r.URL.Path = oauthMCPPath
			r.Header.Del(casAssertionHeader)
			r.Header.Set("Authorization", "Bearer human-token")
			r.Header.Set(oauthAgentHeader, f.handlers.apiKey)
		},
	} {
		r := request(initializeRequest, "")
		mutate(r)
		serve(r, http.StatusUnauthorized)
	}
	require.Zero(t, fallback.calls)
	otherKey, otherHash, err := store.GenerateAPIKey()
	require.NoError(t, err)
	_, err = f.runtime.Store.Agents().Create(ctx, model.Agent{
		ID: "different-agent", Name: "Other", Status: "active", APIKeyHash: otherHash, Level: "readonly",
	})
	require.NoError(t, err)
	other := request(initializeRequest, "")
	other.Header.Set("Authorization", "Bearer "+otherKey)
	serve(other, http.StatusUnauthorized)
	initialized := serve(request(initializeRequest, ""), http.StatusOK)
	session := initialized.Header().Get(mcpSessionIDHeader)
	require.NotEmpty(t, session)
	serve(request(`{"jsonrpc":"2.0","method":"notifications/initialized"}`, session), http.StatusAccepted)
	listed := serve(request(listToolsRequest, session), http.StatusOK)
	require.Equal(t, []string{"query"}, decodeToolNames(t, listed.Body.Bytes()))
	reissued := request(listToolsRequest, session)
	reissued.Header.Set(casAssertionHeader, "Bearer "+sign(casTestClaims(t, bridge, now-1)))
	serve(reissued, http.StatusOK)
	for _, other := range []string{strings.Replace(claims, "customer-A", "customer-B", 1), strings.Replace(claims, "staff01", "staff02", 1)} {
		r := request(listToolsRequest, session)
		r.Header.Set(casAssertionHeader, "Bearer "+sign(other))
		serve(r, http.StatusForbidden)
	}
	for _, raw := range []string{
		listSourcesRequest, toolCall("execute_write", map[string]any{}), toolCall("list_schema", map[string]any{}), toolCall("open_session", map[string]any{}),
		toolCall("query", map[string]any{"datasource_id": "ds-hidden", "sql": "SELECT 1"}),
		toolCall("query", map[string]any{"datasource_id": "ds-allowed", "sql": "SELECT 1", "employee_id": "other"}),
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"query","arguments":{"datasource_id":"ds-hidden","datasource_id":"ds-allowed","sql":"SELECT 1"}}}`,
		`{"jsonrpc":"2.0","id":1,"method":"tools/list","method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":1,"method":"resources/list"}`, `[` + listToolsRequest + `]`,
	} {
		serve(request(raw, session), http.StatusForbidden)
	}
	replay := request(listToolsRequest, session)
	replay.Header.Set("Last-Event-ID", "1")
	serve(replay, http.StatusForbidden)
	stream := request("", session)
	stream.Method = http.MethodGet
	serve(stream, http.StatusForbidden)
	discover := modernRequest(f.handlers.apiKey, modernDiscoverCall())
	discover.Header.Set("Mcp-Method", "server/discover")
	discover.Header.Del("Mcp-Name")
	discover.Header.Set(casAssertionHeader, "Bearer "+token)
	serve(discover, http.StatusOK)
	write := modernRequest(f.handlers.apiKey, modernToolCall("query", map[string]any{"datasource_id": bridge.DatasourceID, "sql": "DELETE FROM public.customers"}))
	write.Header.Set("Mcp-Name", "query")
	write.Header.Set(casAssertionHeader, "Bearer "+token)
	denied := serve(write, http.StatusOK)
	require.Contains(t, denied.Body.String(), `"decision":"deny"`)
	require.NotContains(t, denied.Body.String(), "execute_write")
	require.Zero(t, f.provider.calls())
	verifier, err := newCASBridgeVerifier(bridge, f.runtime)
	require.NoError(t, err)
	actor, err := verifier.Verify(ctx, token, bridge.AgentID)
	require.NoError(t, err)
	require.Equal(t, CASBridgeUserID(bridge.TenantID, bridge.Issuer, bridge.ClientID, "customer-A"), actor.UserID)
	_, err = roles.GetUser(ctx, bridge.TenantID, actor.UserID)
	require.ErrorIs(t, err, store.ErrNotFound)
	_, err = roles.CreateRole(ctx, model.Role{ID: "new-parent", Name: "new-parent", TenantID: bridge.TenantID, Permissions: []string{rbac.PermissionQueryExecute}})
	require.NoError(t, err)
	reader.ParentIDs = []string{"new-parent"}
	_, err = roles.UpdateRole(ctx, reader)
	require.NoError(t, err)
	changed, err := verifier.Verify(ctx, token, bridge.AgentID)
	require.NoError(t, err)
	require.NotEqual(t, actor.RoleIDs, changed.RoleIDs)
	serve(request(listToolsRequest, session), http.StatusForbidden)
	reader.Permissions = append(reader.Permissions, rbac.PermissionStrategyManage)
	_, err = roles.UpdateRole(ctx, reader)
	require.NoError(t, err)
	_, err = verifier.Verify(ctx, token, bridge.AgentID)
	require.ErrorIs(t, err, errCASAssertion)
	serve(request(listToolsRequest, session), http.StatusUnauthorized)
	require.Zero(t, fallback.calls)
}
