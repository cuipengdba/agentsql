package adminapi

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/cuipengdba/agentsql/internal/config"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

// TestLDAPServiceE2E is opt-in so CI can point it at either OpenLDAP or AD
// without embedding directory credentials in the repository.
func TestLDAPServiceE2E(t *testing.T) {
	endpoint := os.Getenv("AGENTSQL_LDAP_TEST_URL")
	if endpoint == "" {
		t.Skip("AGENTSQL_LDAP_TEST_URL is not configured")
	}
	bindDN, bindPasswordEnv := os.Getenv("AGENTSQL_LDAP_TEST_BIND_DN"), ""
	if bindDN != "" {
		bindPasswordEnv = "AGENTSQL_LDAP_TEST_BIND_PASSWORD"
	}
	value := config.LDAPConfig{
		Enabled: true, URL: endpoint, StartTLS: os.Getenv("AGENTSQL_LDAP_TEST_STARTTLS") == "1",
		CAFile: os.Getenv("AGENTSQL_LDAP_TEST_CA_FILE"), ServerName: os.Getenv("AGENTSQL_LDAP_TEST_SERVER_NAME"), BindDN: bindDN,
		BindPasswordEnv: bindPasswordEnv, UserBaseDN: os.Getenv("AGENTSQL_LDAP_TEST_USER_BASE_DN"),
		UserFilter: os.Getenv("AGENTSQL_LDAP_TEST_USER_FILTER"), UsernameAttribute: os.Getenv("AGENTSQL_LDAP_TEST_USERNAME_ATTRIBUTE"),
		GroupBaseDN: os.Getenv("AGENTSQL_LDAP_TEST_GROUP_BASE_DN"), GroupFilter: os.Getenv("AGENTSQL_LDAP_TEST_GROUP_FILTER"),
		GroupNameAttribute: os.Getenv("AGENTSQL_LDAP_TEST_GROUP_ATTRIBUTE"), TenantID: "tenant_test",
		GroupRoleMap: map[string][]string{"test": {"role_test"}},
	}
	require.NoError(t, (config.AuthConfig{LDAP: value}).Validate())
	authenticator, err := newLDAPAuthenticator(value)
	require.NoError(t, err)
	identity, err := authenticator.authenticate(context.Background(), os.Getenv("AGENTSQL_LDAP_TEST_USERNAME"), os.Getenv("AGENTSQL_LDAP_TEST_PASSWORD"))
	require.NoError(t, err)
	require.NotEmpty(t, identity.Subject)
	require.NotEmpty(t, identity.Username)
	require.NotEmpty(t, identity.Groups)

	fixture := newAdminFixture(t)
	value.TenantID, value.AutoProvision = rbac.DefaultTenantID, true
	value.GroupRoleMap = map[string][]string{identity.Groups[0]: {rbac.OperatorRoleID}}
	settings := adminTestConfig(filepath.Join(t.TempDir(), "ldap.db"))
	settings.Auth.LDAP = value
	fixture.handler, err = NewHandler(Deps{
		Runtime: fixture.runtime, Config: settings, AdminUsername: "admin", AdminPassword: "password",
		TokenKey: DeriveTokenKey([]byte(adminTestSecret)),
	}, zerolog.Nop())
	require.NoError(t, err)
	credentials := mustJSON(t, map[string]string{
		"username": os.Getenv("AGENTSQL_LDAP_TEST_USERNAME"), "password": os.Getenv("AGENTSQL_LDAP_TEST_PASSWORD"),
	})
	const login = "/api/v1/auth/ldap/login"
	status, raw := fixture.request(http.MethodPost, login, "", credentials)
	require.Equal(t, http.StatusOK, status)
	var session struct {
		Data struct {
			Token        string `json:"token"`
			RefreshToken string `json:"refresh_token"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &session))
	require.NotEmpty(t, session.Data.Token)
	require.NotEmpty(t, session.Data.RefreshToken)
	member, err := fixture.store.HumanAuth().UserByExternalSubject(t.Context(), value.TenantID, "ldap", identity.Subject)
	require.NoError(t, err)
	status, body := fixture.request(http.MethodGet, "/api/v1/auth/me", "Bearer "+session.Data.Token, "")
	require.Equal(t, http.StatusOK, status)
	require.Contains(t, body, rbac.OperatorRoleID)
	status, body = fixture.request(http.MethodPost, "/api/v1/users/"+member.ID+"/offboard", fixture.adminToken, "")
	require.Equal(t, http.StatusOK, status, body)
	status, _ = fixture.request(http.MethodPost, login, "", credentials)
	require.Equal(t, http.StatusUnauthorized, status)
	status, _ = fixture.request(http.MethodPost, "/api/v1/auth/refresh", "", mustJSON(t, map[string]string{"refresh_token": session.Data.RefreshToken}))
	require.Equal(t, http.StatusUnauthorized, status)
	status, _ = fixture.request(http.MethodGet, "/api/v1/auth/me", "Bearer "+session.Data.Token, "")
	require.Equal(t, http.StatusUnauthorized, status)
}
