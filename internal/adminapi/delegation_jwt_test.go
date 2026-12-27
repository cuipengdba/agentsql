package adminapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cuipengdba/agentsql/internal/config"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/golang-jwt/jwt/v5"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

func testJWTConfig(t *testing.T, kid string) config.DelegationJWTConfig {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	raw, err := x509.MarshalPKCS8PrivateKey(k)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "issuer.pem")
	require.NoError(t, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw}), 0600))
	return config.DelegationJWTConfig{Enabled: true, Issuer: "https://identity.example.org", Audience: "https://gateway.example.org/mcp", KeyID: kid, PrivateKeyFile: path}
}

func testJWTKey(t *testing.T, j *DelegationJWT) string {
	raw, err := x509.MarshalPKIXPublicKey(&j.signer.PublicKey)
	require.NoError(t, err)
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: raw}))
}

func TestGatewayJWTDelegation(t *testing.T) {
	f := newAdminFixture(t)
	cfg := adminTestConfig("unused.db")
	cfg.MCP.Delegation.RequireHumanToken = true
	key := DeriveTokenKey([]byte(adminTestSecret))
	cfg.MCP.Delegation.JWT = testJWTConfig(t, "initial")
	j, err := LoadDelegationJWT(cfg.MCP, key)
	require.NoError(t, err)
	f.handler, err = NewHandler(Deps{Runtime: f.runtime, Config: cfg, AdminUsername: "admin", AdminPassword: "password", TokenKey: key, DelegationJWT: j}, zerolog.Nop())
	require.NoError(t, err)
	verifier, err := NewHumanDelegationVerifier(key, f.store.AdminSessions(), rbac.NewService(f.store.RBAC()), j)
	require.NoError(t, err)
	status, keys := f.request(http.MethodGet, delegationJWKSPath, "", "")
	require.Equal(t, 200, status)
	var set struct{ Keys []map[string]string }
	require.NoError(t, json.Unmarshal([]byte(keys), &set))
	require.Len(t, set.Keys, 1)
	require.Len(t, set.Keys[0], 6)
	require.Equal(t, "initial", set.Keys[0]["kid"])
	require.Equal(t, "AQAB", set.Keys[0]["e"])
	getToken := func(path, auth, params string) string {
		status, reply := f.request(http.MethodPost, "/api/v1/auth/"+path, auth, params)
		require.Equal(t, 200, status)
		var resp struct{ Data struct{ Token string } }
		require.NoError(t, json.Unmarshal([]byte(reply), &resp))
		require.NotEmpty(t, resp.Data.Token)
		return resp.Data.Token
	}
	session := "Bearer " + getToken("login", "", `{"username":"admin","password":"password"}`)
	ctx := context.Background()
	for _, req := range []string{`{"agent_id":"agent-1","format":"jwt"}`, `{"agent_id":"agent-1","format":"jwt","audience":"https://other.example.org"}`, `{"agent_id":"agent-1","format":"other"}`, `{"agent_id":"agent-1","audience":"other"}`} {
		code, _ := f.request(http.MethodPost, "/api/v1/auth/delegation-token", session, req)
		require.GreaterOrEqual(t, code, 400)
	}
	legacy := getToken("delegation-token", session, `{"agent_id":"agent-1"}`)
	_, err = verifier.Verify(ctx, legacy, "agent-1")
	require.NoError(t, err)
	issue := func() string {
		return getToken("delegation-token", session, `{"agent_id":"agent-1","format":"jwt","audience":"https://gateway.example.org/mcp"}`)
	}
	signed := issue()
	p, err := j.parse(signed, time.Now())
	require.NoError(t, err)
	require.EqualValues(t, 300, p.Expires-p.IssuedAt)
	payload, err := base64.RawURLEncoding.DecodeString(strings.Split(signed, ".")[1])
	require.NoError(t, err)
	for _, value := range []string{"parent_sid", "parent_jti", "username", p.ParentJTI, p.ParentSID} {
		require.NotContains(t, string(payload), value)
	}
	_, err = verifier.Verify(ctx, signed, "agent-1")
	require.NoError(t, err)
	_, err = verifier.Verify(ctx, signed, "different")
	require.Error(t, err)
	_, err = j.parse(signed, time.Unix(p.Expires, 0))
	require.Error(t, err)
	_, err = j.parse(signed+"x", time.Now())
	require.Error(t, err)
	var claims jwt.MapClaims
	require.NoError(t, json.Unmarshal(payload, &claims))
	for _, field := range []string{"aud", "iss", "sub", "tid", "jti", "agent_id", "binding", "iat", "exp"} {
		orig := claims[field]
		claims[field] = "other"
		token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
		token.Header["typ"] = delegationJWTType
		token.Header["kid"] = j.kid
		raw, err := token.SignedString(j.signer)
		require.NoError(t, err)
		_, err = j.parse(raw, time.Now())
		require.Error(t, err, field)
		claims[field] = orig
	}
	// Each verifier receives only this disposable public test set and signed token via stdin.
	if os.Getenv("AGENTSQL_JWT_INTEROP") == "1" {
		for _, argv := range [][]string{{"node", "testdata/delegation.mjs"}, {"java", "testdata/Delegation.java"}} {
			cmd := exec.Command(argv[0], argv[1])
			cmd.Stdin = bytes.NewBufferString(strings.Join([]string{signed, set.Keys[0]["kid"], set.Keys[0]["n"], set.Keys[0]["e"]}, "\n") + "\n")
			out, err := cmd.Output()
			require.NoError(t, err)
			require.Equal(t, "RS256_OK", strings.TrimSpace(string(out)))
			t.Logf("JWT_INDEPENDENT_%s=PASS", argv[0])
		}
	}
	next := testJWTConfig(t, "next")
	next.VerificationKeys = map[string]string{"initial": testJWTKey(t, j)}
	cfg.MCP.Delegation.JWT = next
	rotated, err := LoadDelegationJWT(cfg.MCP, key)
	require.NoError(t, err)
	_, err = rotated.parse(signed, time.Now())
	require.NoError(t, err)
	cfg.MCP.Delegation.JWT.VerificationKeys = nil
	retired, err := LoadDelegationJWT(cfg.MCP, key)
	require.NoError(t, err)
	_, err = retired.parse(signed, time.Now())
	require.Error(t, err)
	second := issue()
	b, err := json.Marshal(map[string]string{"token": signed})
	require.NoError(t, err)
	code, _ := f.request(http.MethodPost, "/api/v1/auth/delegation-token/revoke", session, string(b))
	require.Equal(t, 200, code)
	_, err = verifier.Verify(ctx, signed, "agent-1")
	require.Error(t, err)
	_, err = verifier.Verify(ctx, second, "agent-1")
	require.NoError(t, err)
	code, _ = f.request(http.MethodPost, "/api/v1/auth/logout", session, "{}")
	require.Equal(t, 200, code)
	_, err = verifier.Verify(ctx, second, "agent-1")
	require.Error(t, err)
}

func TestGatewayJWTRejectsCASRotationKeyOverlap(t *testing.T) {
	m := config.MCPConfig{}
	m.Delegation.RequireHumanToken = true
	key := DeriveTokenKey([]byte(adminTestSecret))
	newIssuer := func(kid string) *DelegationJWT {
		t.Helper()
		m.Delegation.JWT = testJWTConfig(t, kid)
		issuer, err := LoadDelegationJWT(m, key)
		require.NoError(t, err)
		return issuer
	}
	app := newIssuer("app")
	past := newIssuer("past")
	active := newIssuer("active")
	m.Delegation.JWT.VerificationKeys = map[string]string{"past": testJWTKey(t, past)}
	plan := &config.MCPCASKeyRotationConfig{NextKeyID: "second", AcceptFrom: "2020-01-01T00:00:00Z", RetireAt: "2020-01-02T00:00:00Z"}
	m.CASBridges = []config.MCPCASBridgeConfig{{Enabled: false, KeyID: "first", PublicKeyPEM: testJWTKey(t, app), KeyRotation: plan}}
	for _, other := range []*DelegationJWT{active, past} {
		plan.NextPublicKeyPEM = testJWTKey(t, other)
		_, err := LoadDelegationJWT(m, key)
		require.Error(t, err)
		require.NotContains(t, err.Error(), "BEGIN PUBLIC KEY")
	}
	m.Delegation.JWT.VerificationKeys = nil
	_, err := LoadDelegationJWT(m, key)
	require.NoError(t, err)
}

func TestGatewayJWTConfig(t *testing.T) {
	m := config.MCPConfig{}
	key := DeriveTokenKey([]byte(adminTestSecret))
	j, err := LoadDelegationJWT(m, key)
	require.NoError(t, err)
	require.Nil(t, j)
	m.Delegation.JWT = testJWTConfig(t, "first")
	_, err = LoadDelegationJWT(m, key)
	require.Error(t, err)
	m.Delegation.RequireHumanToken = true
	j, err = LoadDelegationJWT(m, key)
	require.NoError(t, err)
	for _, invalid := range []string{"http://localhost/mcp", "https://example.org/mcp?x=1", "https://user@example.org"} {
		other := m
		other.Delegation.JWT.Audience = invalid
		_, err = LoadDelegationJWT(other, key)
		require.Error(t, err)
	}
	m.Delegation.JWT.VerificationKeys = map[string]string{"second": testJWTKey(t, j)}
	_, err = LoadDelegationJWT(m, key)
	require.Error(t, err)
	m.Delegation.JWT.VerificationKeys = nil
	m.CASBridge.Enabled = true
	m.CASBridge.PublicKeyPEM = testJWTKey(t, j)
	_, err = LoadDelegationJWT(m, key)
	require.Error(t, err)
	m.CASBridge.Enabled = false
	previous := m.CASBridge
	m.CASBridge = config.MCPCASBridgeConfig{}
	m.CASBridges = []config.MCPCASBridgeConfig{previous}
	_, err = LoadDelegationJWT(m, key)
	require.Error(t, err)
	m.CASBridges = nil
	require.NoError(t, os.Chmod(m.Delegation.JWT.PrivateKeyFile, 0644))
	_, err = LoadDelegationJWT(m, key)
	require.Error(t, err)
}
