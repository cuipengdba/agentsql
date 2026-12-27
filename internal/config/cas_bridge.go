package config

import (
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"regexp"
	"strings"
)

// MCPCASSessionEventsConfig enables source-managed sign-in state. The
// audience is dedicated to signed events, never to MCP or token exchange.
type MCPCASSessionEventsConfig struct {
	Audience string `yaml:"audience"`
}

// MCPCASBridgeConfig pins one trusted application, signing keys and read-only
// Agent. No CAS service ticket, private key or signing-key URL is accepted.
type MCPCASBridgeConfig struct {
	Enabled          bool                       `yaml:"enabled"`
	Issuer           string                     `yaml:"issuer"`
	Audience         string                     `yaml:"audience"`
	ExchangeAudience string                     `yaml:"exchange_audience"`
	ClientID         string                     `yaml:"client_id"`
	KeyID            string                     `yaml:"kid"`
	PublicKeyPEM     string                     `yaml:"public_key_pem"`
	KeyRotation      *MCPCASKeyRotationConfig   `yaml:"key_rotation,omitempty"`
	SessionEvents    *MCPCASSessionEventsConfig `yaml:"session_events,omitempty"`
	TenantID         string                     `yaml:"tenant_id"`
	AgentID          string                     `yaml:"agent_id"`
	DatasourceID     string                     `yaml:"datasource_id"`
	GroupRoleMap     map[string][]string        `yaml:"group_role_map"`
}

var casIdentifier = regexp.MustCompile(`^[A-Za-z0-9_.:@-]{1,128}$`)
var casAudience = regexp.MustCompile(`^[A-Za-z0-9_.:/@-]{1,256}$`)

func (c MCPCASBridgeConfig) Validate() error {
	if !c.Enabled {
		return nil
	}
	issuer, err := validateMCPOAuthURL(c.Issuer)
	if err != nil || issuer.Scheme != "https" || !casAudience.MatchString(c.Audience) {
		return errors.New("a fixed HTTPS issuer and audience are required")
	}
	if c.ExchangeAudience != "" {
		u, err := validateMCPOAuthURL(c.ExchangeAudience)
		if err != nil || u.Scheme != "https" || c.ExchangeAudience == c.Audience || !casAudience.MatchString(c.ExchangeAudience) {
			return errors.New("exchange_audience must be a separate HTTPS audience")
		}
	}
	if events := c.SessionEvents; events != nil {
		u, err := validateMCPOAuthURL(events.Audience)
		if err != nil || u.Scheme != "https" || !casAudience.MatchString(events.Audience) ||
			events.Audience == c.Audience || events.Audience == c.ExchangeAudience {
			return errors.New("session_events requires a separate HTTPS audience")
		}
	}
	for _, id := range []string{c.ClientID, c.KeyID, c.TenantID, c.AgentID, c.DatasourceID} {
		if !casIdentifier.MatchString(id) {
			return errors.New("invalid cas_bridge binding identifier")
		}
	}
	if len(c.GroupRoleMap) == 0 || len(c.GroupRoleMap) > 128 {
		return errors.New("group_role_map must have 1 to 128 groups")
	}
	for group, ids := range c.GroupRoleMap {
		if !casIdentifier.MatchString(group) || len(ids) == 0 || len(ids) > 32 {
			return errors.New("invalid cas_bridge group mapping")
		}
		seen := make(map[string]bool)
		for _, id := range ids {
			if !casIdentifier.MatchString(id) || seen[id] {
				return errors.New("invalid or repeated cas_bridge role identifier")
			}
			seen[id] = true
		}
	}
	_, err = c.VerificationKeys()
	return err
}

// VerificationKey accepts exactly one static SubjectPublicKeyInfo key.
func (c MCPCASBridgeConfig) VerificationKey() (*rsa.PublicKey, error) {
	invalid := errors.New("public_key_pem must be a single 2048-4096 bit RSA PUBLIC KEY")
	raw := strings.TrimSpace(c.PublicKeyPEM)
	if len(raw) > 4096 || !strings.HasPrefix(raw, "-----BEGIN PUBLIC KEY-----") || strings.Count(raw, "-----BEGIN") != 1 {
		return nil, invalid
	}
	block, rest := pem.Decode([]byte(raw))
	if block == nil || block.Type != "PUBLIC KEY" || len(block.Headers) != 0 || len(rest) != 0 {
		return nil, invalid
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	key, ok := parsed.(*rsa.PublicKey)
	if err != nil || !ok || key.N.BitLen() < 2048 || key.N.BitLen() > 4096 || key.E != 65537 {
		return nil, invalid
	}
	return key, nil
}
