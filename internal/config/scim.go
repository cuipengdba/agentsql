package config

import (
	"errors"
	"regexp"
)

var scimDirectoryID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)
var scimSecretEnv = regexp.MustCompile(`^[A-Z_][A-Z0-9_]{0,127}$`)

// SCIMConfig binds one provisioning connection to an existing login provider.
// The connector cannot change its provider or workspace through a request.
type SCIMConfig struct {
	Enabled   bool                `yaml:"enabled"`
	Directory string              `yaml:"directory"`
	Provider  string              `yaml:"provider"`
	TokenEnv  string              `yaml:"token_env"`
	Groups    map[string][]string `yaml:"groups"`
}

func (auth AuthConfig) validateSCIM() error {
	scim := auth.SCIM
	if !scim.Enabled {
		return nil
	}
	if !scimDirectoryID.MatchString(scim.Directory) || !scimSecretEnv.MatchString(scim.TokenEnv) {
		return errors.New("auth.scim requires a directory ID and token_env")
	}
	if auth.SCIMTenantID() == "" {
		return errors.New("auth.scim requires the selected OIDC or LDAP provider to be enabled")
	}
	if auth.OIDC.Enabled && scim.Provider == "oidc" && auth.OIDC.AutoProvision ||
		auth.LDAP.Enabled && scim.Provider == "ldap" && auth.LDAP.AutoProvision {
		return errors.New("auth.scim requires auto_provision=false for its provider")
	}
	if len(scim.Groups) > 100 {
		return errors.New("auth.scim supports up to 100 configured groups")
	}
	for group, roles := range scim.Groups {
		if !scimDirectoryID.MatchString(group) || len(roles) == 0 || len(roles) > 16 {
			return errors.New("auth.scim groups require a stable group ID and 1 to 16 role IDs")
		}
		for _, role := range roles {
			if !scimDirectoryID.MatchString(role) {
				return errors.New("auth.scim groups contain an invalid role ID")
			}
		}
	}
	return nil
}

// SCIMTenantID returns the workspace of the selected, enabled provider.
func (auth AuthConfig) SCIMTenantID() string {
	switch auth.SCIM.Provider {
	case "oidc":
		if auth.OIDC.Enabled {
			return auth.OIDC.TenantID
		}
	case "ldap":
		if auth.LDAP.Enabled {
			return auth.LDAP.TenantID
		}
	}
	return ""
}
