package config

import (
	"errors"
	"path/filepath"
	"strings"
)

// DelegationJWTConfig configures a single MCP resource. Additional public
// keys let operators overlap signing generations without sharing private keys.
type DelegationJWTConfig struct {
	Enabled          bool              `yaml:"enabled"`
	Issuer           string            `yaml:"issuer"`
	Audience         string            `yaml:"audience"`
	KeyID            string            `yaml:"kid"`
	PrivateKeyFile   string            `yaml:"private_key_file"`
	VerificationKeys map[string]string `yaml:"verification_keys"`
}

func (c DelegationJWTConfig) Validate() error {
	for _, id := range []string{c.Issuer, c.Audience} {
		u, err := validateMCPOAuthURL(id)
		if err != nil || u.Scheme != "https" || u.String() != id || strings.Contains(id, "#") {
			return errors.New("fixed HTTPS issuer and audience without query or fragment required")
		}
	}
	if !casIdentifier.MatchString(c.KeyID) || !filepath.IsAbs(c.PrivateKeyFile) || len(c.VerificationKeys) > 4 {
		return errors.New("require a signing kid, absolute private key path and at most four additional public keys")
	}
	for kid, raw := range c.VerificationKeys {
		if !casIdentifier.MatchString(kid) || kid == c.KeyID {
			return errors.New("invalid or duplicate verification kid")
		}
		if _, err := (MCPCASBridgeConfig{PublicKeyPEM: raw}).VerificationKey(); err != nil {
			return err
		}
	}
	return nil
}
