package config

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestCASRotationConfiguration(t *testing.T) {
	publicKey := func() string {
		t.Helper()
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		require.NoError(t, err)
		der, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
		require.NoError(t, err)
		return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
	}
	c := MCPCASBridgeConfig{Enabled: true, ClientID: "portal", Issuer: "https://app.example.org", Audience: "https://gw.example.org/mcp",
		TenantID: "orders", AgentID: "orders-reader", DatasourceID: "orders-db", KeyID: "current", PublicKeyPEM: publicKey(),
		GroupRoleMap: map[string][]string{"sales": {"reader"}}}
	start, end, err := c.RotationWindow()
	require.NoError(t, err)
	require.True(t, start.IsZero() && end.IsZero())
	p := MCPCASKeyRotationConfig{NextKeyID: "successor", NextPublicKeyPEM: publicKey(),
		AcceptFrom: "2020-03-01T01:00:00Z", RetireAt: "2020-03-02T01:00:00Z"}
	c.KeyRotation = &p
	start, end, err = c.RotationWindow()
	require.NoError(t, err)
	require.Equal(t, p.AcceptFrom, start.Format(time.RFC3339))
	require.Equal(t, p.RetireAt, end.Format(time.RFC3339))
	keys, err := c.VerificationKeys()
	require.NoError(t, err)
	require.Len(t, keys, 2)
	require.False(t, keys[0].Equal(keys[1]))
	base := fmt.Sprintf(validConfig, "orders-db") + "mcp:\n  delegation:\n    require_human_token: true\n"
	encode := func(field string, apps any) string {
		t.Helper()
		body, err := yaml.Marshal(apps)
		require.NoError(t, err)
		return base + "  " + field + ":\n    " + strings.ReplaceAll(strings.TrimSpace(string(body)), "\n", "\n    ") + "\n"
	}
	// A completed plan is still in force after a cold restart.
	for _, raw := range []string{encode("cas_bridge", c), encode("cas_bridges", []MCPCASBridgeConfig{c})} {
		cfg, err := Parse([]byte(raw))
		require.NoError(t, err)
		require.Equal(t, p, *cfg.EffectiveMCP().CASBindings()[0].KeyRotation)
	}
	for _, change := range []func(*MCPCASKeyRotationConfig){
		func(q *MCPCASKeyRotationConfig) { q.NextKeyID = c.KeyID },
		func(q *MCPCASKeyRotationConfig) { q.NextKeyID = "bad key" },
		func(q *MCPCASKeyRotationConfig) { q.NextPublicKeyPEM = "not-public-sensitive" },
		func(q *MCPCASKeyRotationConfig) { q.NextPublicKeyPEM = "\n" + c.PublicKeyPEM },
		func(q *MCPCASKeyRotationConfig) { q.AcceptFrom = "" },
		func(q *MCPCASKeyRotationConfig) { q.RetireAt = q.AcceptFrom },
		func(q *MCPCASKeyRotationConfig) { q.AcceptFrom, q.RetireAt = q.RetireAt, q.AcceptFrom },
		func(q *MCPCASKeyRotationConfig) { q.AcceptFrom = "2020-03-01T00:00:00+00:00" },
		func(q *MCPCASKeyRotationConfig) { q.AcceptFrom = "2020-03-01T00:00:00.000Z" },
		func(q *MCPCASKeyRotationConfig) { q.RetireAt = "not-public-sensitive" },
	} {
		q, b := p, c
		change(&q)
		b.KeyRotation = &q
		_, err := Parse([]byte(encode("cas_bridge", b)))
		require.Error(t, err)
		require.NotContains(t, err.Error(), "sensitive")
		require.NotContains(t, err.Error(), "BEGIN PUBLIC KEY")
	}
	bare := c
	bare.KeyRotation = nil
	for _, invalid := range []string{"null", "{}", "[]", "{next_kid: only}", "{next_kid: x, next_public_key_pem: y, accept_from: z, typo: value}"} {
		_, err := Parse([]byte(encode("cas_bridge", bare) + "    key_rotation: " + invalid + "\n"))
		require.Error(t, err)
		_, err = Parse([]byte(encode("cas_bridges", []MCPCASBridgeConfig{bare}) + "      key_rotation: " + invalid + "\n"))
		require.Error(t, err)
	}
	disabled := c
	disabled.Enabled = false
	_, err = Parse([]byte(encode("cas_bridge", disabled)))
	require.Error(t, err)
	other := bare
	other.AgentID, other.ClientID = "shop-reader", "shop"
	other.PublicKeyPEM = publicKey()
	other.Enabled = false
	list := func(a, b MCPCASBridgeConfig) error {
		_, err := Parse([]byte(encode("cas_bridges", []MCPCASBridgeConfig{a, b})))
		return err
	}
	require.NoError(t, list(c, other))
	same := other
	same.PublicKeyPEM = p.NextPublicKeyPEM
	require.ErrorContains(t, list(c, same), "repeated application public key")
	require.ErrorContains(t, list(same, c), "repeated application public key")
	other.KeyRotation = &p
	require.ErrorContains(t, list(other, c), "repeated application public key")
}
