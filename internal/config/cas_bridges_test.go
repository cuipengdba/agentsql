package config

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestCASBridgesConfiguration(t *testing.T) {
	application := func(client string) MCPCASBridgeConfig {
		t.Helper()
		key, err := rsa.GenerateKey(rand.Reader, 2048)
		require.NoError(t, err)
		der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
		require.NoError(t, err)
		return MCPCASBridgeConfig{Enabled: true, Issuer: "https://portal.example.org", Audience: "https://gateway.example.org/mcp", ClientID: client,
			KeyID: "current", PublicKeyPEM: string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})),
			TenantID: "default", AgentID: client + "-agent", DatasourceID: "orders", GroupRoleMap: map[string][]string{"sales": {"reader"}}}
	}
	a, b := application("portal"), application("shop")
	base := fmt.Sprintf(validConfig, "multi-db") + "mcp:\n  delegation:\n    require_human_token: true\n"
	encode := func(apps ...MCPCASBridgeConfig) string {
		t.Helper()
		raw, err := yaml.Marshal(apps)
		require.NoError(t, err)
		return base + "  cas_bridges:\n    " + strings.ReplaceAll(strings.TrimSpace(string(raw)), "\n", "\n    ") + "\n"
	}
	cfg, err := Parse([]byte(encode(a, b)))
	require.NoError(t, err)
	m := cfg.EffectiveMCP()
	require.Equal(t, []MCPCASBridgeConfig{a, b}, m.CASBindings())
	binding, reserved := m.CASBindingForAgent(b.AgentID)
	require.True(t, reserved)
	require.Equal(t, b, binding)
	_, reserved = m.CASBindingForAgent("other")
	require.False(t, reserved)
	require.False(t, m.HasCASExchange())
	for _, change := range []func(*MCPCASBridgeConfig){
		func(c *MCPCASBridgeConfig) { c.AgentID = a.AgentID },
		func(c *MCPCASBridgeConfig) { c.ClientID = a.ClientID },
		func(c *MCPCASBridgeConfig) { c.PublicKeyPEM = "\n" + a.PublicKeyPEM },
		func(c *MCPCASBridgeConfig) { c.ExchangeAudience = "https://gateway.example.org/exchange" },
		func(c *MCPCASBridgeConfig) { c.GroupRoleMap = nil },
		func(c *MCPCASBridgeConfig) { c.Enabled = false; c.AgentID = a.AgentID },
		func(c *MCPCASBridgeConfig) { c.Enabled = false; c.TenantID = "" },
	} {
		v := b
		change(&v)
		_, err = Parse([]byte(encode(a, v)))
		require.Error(t, err)
		require.NotContains(t, err.Error(), "BEGIN PUBLIC KEY")
	}
	for _, bad := range []string{
		base + "  cas_bridges: null\n", base + "  cas_bridges: []\n",
		encode(a) + "    - null\n", encode(a, b) + "  cas_bridge: {}\n",
		encode(a, b) + "  cas_bridge: null\n", encode(a, b) + "  cas_bridge:\n    enabled: false\n",
		strings.Replace(encode(a, b), "require_human_token: true", "require_human_token: false", 1),
	} {
		_, err = Parse([]byte(bad))
		require.Error(t, err)
	}
	m.CASBridge = a
	require.Error(t, m.validateCASBindings(false))
	m.CASBridge = MCPCASBridgeConfig{}
	require.Error(t, m.validateCASBindings(true))
	m.CASBridges = make([]MCPCASBridgeConfig, 129)
	require.ErrorContains(t, m.validateCASBindings(false), "128")
	a.ExchangeAudience = "https://gateway.example.org/api/v1/auth/cas-exchange"
	b.ExchangeAudience = a.ExchangeAudience
	b.Enabled = false
	m.CASBridges = []MCPCASBridgeConfig{b, a}
	m.Delegation.JWT.Enabled = true
	m.Delegation.JWT.Audience = a.Audience
	require.True(t, m.HasCASExchange())
	require.NoError(t, m.validateCASBindings(false))
	binding, reserved = m.CASBindingForAgent(b.AgentID)
	require.True(t, reserved)
	require.False(t, binding.Enabled)
	m.CASBridges[1].Enabled = false
	require.False(t, m.HasCASExchange())
	m.CASBridges[0].Enabled = true
	m.CASBridges[0].Audience = "https://wrong.example.org/mcp"
	require.Error(t, m.validateCASBindings(false))
}
