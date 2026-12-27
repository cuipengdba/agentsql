package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWebQAOIDCConfiguration(t *testing.T) {
	require.NoError(t, (AuthConfig{}).Validate())
	c := OIDCConfig{Enabled: true, IssuerURL: "https://identity.example.test", ClientID: "gateway",
		RedirectURL: "https://gateway.example.test/api/v1/auth/oidc/callback", TenantID: "tenant_default",
		UsernameClaim: "preferred_username", GroupsClaim: "groups", GroupRoleMap: map[string][]string{"ops": {"role_operator"}},
		WebQA: true, WebQACallback: "https://qa.example.test/sso/callback", WebQAClientID: "chatbi"}
	require.NoError(t, (AuthConfig{OIDC: c}).Validate())
	for _, change := range []func(*OIDCConfig){
		func(c *OIDCConfig) { c.Enabled = false },
		func(c *OIDCConfig) { c.WebQAClientID = "" },
		func(c *OIDCConfig) { c.IssuerURL = "http://localhost:8090" },
		func(c *OIDCConfig) { c.RedirectURL = "http://localhost:8090/callback" },
		func(c *OIDCConfig) { c.WebQACallback = c.RedirectURL },
		func(c *OIDCConfig) { c.WebQACallback = "https://qa.example.test/callback?view=dashboard" },
		func(c *OIDCConfig) { c.WebQACallback = "https://qa.example.test/#login" },
		func(c *OIDCConfig) { c.WebQACallback = "http://localhost:8080/callback" },
	} {
		other := c
		change(&other)
		require.Error(t, (AuthConfig{OIDC: other}).Validate())
	}
}
