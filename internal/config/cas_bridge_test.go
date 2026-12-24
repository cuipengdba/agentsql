package config

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCASBridgeConfiguration(t *testing.T) {
	base := fmt.Sprintf(validConfig, "bridge.db")
	defaults, err := Parse([]byte(base))
	require.NoError(t, err)
	require.False(t, defaults.EffectiveMCP().CASBridge.Enabled)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	require.NoError(t, err)
	public := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
	yaml := base + `mcp:
  delegation:
    require_human_token: true
  cas_bridge:
    enabled: true
    issuer: https://orders.example.test
    audience: https://gateway.example.test/mcp
    client_id: orders-app
    kid: signing-key-v1
    tenant_id: default
    agent_id: orders-reader
    datasource_id: ds-orders
    group_role_map:
      sales: [role-sales]
    public_key_pem: |
      ` + strings.ReplaceAll(strings.TrimSpace(public), "\n", "\n      ") + "\n"
	cfg, err := Parse([]byte(yaml))
	require.NoError(t, err)
	bridge := cfg.EffectiveMCP().CASBridge
	require.True(t, bridge.Enabled)
	require.Equal(t, []string{"role-sales"}, bridge.GroupRoleMap["sales"])
	matched, err := bridge.VerificationKey()
	require.NoError(t, err)
	require.True(t, matched.Equal(&key.PublicKey))
	require.Empty(t, bridge.ExchangeAudience)
	const endpoint = "https://gateway.example.test/api/v1/auth/cas-exchange"
	exchange := strings.Replace(yaml, "  cas_bridge:", "  cas_bridge:\n    exchange_audience: "+endpoint, 1)
	bound := strings.Replace(exchange, "  cas_bridge:", `
    jwt:
      enabled: true
      issuer: https://gateway.example.test
      audience: https://gateway.example.test/mcp
      kid: gateway
      private_key_file: `+filepath.ToSlash(filepath.Join(t.TempDir(), "gateway.pem"))+"\n  cas_bridge:", 1)
	cfg, err = Parse([]byte(bound))
	require.NoError(t, err)
	require.Equal(t, endpoint, cfg.EffectiveMCP().CASBridge.ExchangeAudience)
	for _, bad := range []string{exchange, strings.Replace(bound, endpoint, bridge.Audience, 1), strings.Replace(bound, endpoint, "http://127.0.0.1/exchange", 1),
		strings.Replace(bound, "https://gateway.example.test/mcp", "https://second.example.test/mcp", 1),
		strings.Replace(bound, endpoint, endpoint+"?redirect=other", 1),
		strings.Replace(bound, "  cas_bridge:\n    exchange_audience: "+endpoint+"\n    enabled: true", "  cas_bridge:\n    exchange_audience: "+endpoint+"\n    enabled: false", 1)} {
		_, err = Parse([]byte(bad))
		require.Error(t, err)
	}
	for _, bad := range []string{
		strings.Replace(yaml, "require_human_token: true", "require_human_token: false", 1),
		strings.Replace(yaml, "https://orders.example.test", "http://orders.example.test", 1),
		strings.Replace(yaml, "client_id: orders-app", "client_id: ''", 1),
		strings.Replace(yaml, "tenant_id: default", "tenant_id: '*'", 1),
		strings.Replace(yaml, "datasource_id: ds-orders", "datasource_id: ''", 1),
		strings.Replace(yaml, "kid: signing-key-v1", "kid: ' spaced'", 1),
		strings.Replace(yaml, "[role-sales]", "[role-sales,role-sales]", 1),
		strings.Replace(yaml, "[role-sales]", "[]", 1),
		strings.Replace(yaml, "sales: [role-sales]", "sales: [role-sales]\n      sales: [role-admin]", 1),
		strings.Replace(yaml, "cas_bridge:", "cas_bridge:\n    allow_unsigned: true", 1),
	} {
		_, err = Parse([]byte(bad))
		require.Error(t, err)
	}
	for _, bad := range []string{"", "ST-a-ticket", public + public, "junk\n" + public, public + "junk", strings.ReplaceAll(public, "PUBLIC KEY", "PRIVATE KEY")} {
		bridge.PublicKeyPEM = bad
		require.Error(t, bridge.Validate())
	}
}
