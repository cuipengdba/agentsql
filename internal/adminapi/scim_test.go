package adminapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cuipengdba/agentsql/internal/auth"
	"github.com/cuipengdba/agentsql/internal/config"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/cuipengdba/agentsql/internal/store"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

func TestSCIMLifecycle(t *testing.T) {
	const secret = "synthetic-directory-fixture-token-2026"
	fixture := newAdminFixture(t)
	ctx := t.Context()
	cfg := adminTestConfig(t.TempDir())
	cfg.Auth.LDAP = config.LDAPConfig{
		Enabled: true, URL: "ldaps://directory.invalid", TenantID: rbac.DefaultTenantID,
		UserBaseDN: "ou=people,dc=example,dc=invalid", UserFilter: "(uid={username})", UsernameAttribute: "uid",
		GroupBaseDN: "ou=groups,dc=example,dc=invalid", GroupFilter: "(member={user_dn})", GroupNameAttribute: "cn",
		GroupRoleMap: map[string][]string{"legacy": {rbac.OperatorRoleID}},
	}
	cfg.Auth.SCIM = config.SCIMConfig{Enabled: true, Provider: "ldap", Directory: "corp-directory",
		TokenEnv: "AGENTSQL_SCIM_TEST_TOKEN", Groups: map[string][]string{"readers": {rbac.OperatorRoleID}}}
	t.Setenv(cfg.Auth.SCIM.TokenEnv, secret)
	key := DeriveTokenKey([]byte(adminTestSecret))
	first, err := NewHandler(Deps{Runtime: fixture.runtime, Config: cfg, AdminUsername: "admin",
		AdminPassword: "password", TokenKey: key}, zerolog.Nop())
	require.NoError(t, err)
	second, err := NewHandler(Deps{Runtime: fixture.runtime, Config: cfg, AdminUsername: "admin",
		AdminPassword: "password", TokenKey: key}, zerolog.Nop())
	require.NoError(t, err)

	request := func(handler http.Handler, method, path, token, revision, body string, expected int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/scim+json")
		if revision != "" {
			req.Header.Set("If-Match", revision)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		require.Equalf(t, expected, response.Code, "%s %s: %s", method, path, response.Body.String())
		return response
	}
	users := scimPath + "/Users"
	groups := scimPath + "/Groups/readers"
	create := `{"schemas":["` + scimUserSchema + `"],"userName":"analyst","externalId":"uid=analyst,ou=people,dc=example,dc=invalid","active":true}`
	request(first, http.MethodGet, users, strings.TrimPrefix(fixture.adminToken, "Bearer "), "", "", 401)
	request(first, http.MethodGet, "/api/v1/users", secret, "", "", 401)
	request(first, http.MethodPost, users, secret, "", strings.Replace(create, `"active":true`, `"active":true,"tenantId":"other"`, 1), 400)
	created := request(first, http.MethodPost, users, secret, "", create, 201)
	var resource scimUserResource
	require.NoError(t, json.Unmarshal(created.Body.Bytes(), &resource))
	require.NotEmpty(t, resource.ID)
	require.Equal(t, "analyst", resource.Username)
	userURL := users + "/" + resource.ID
	initialTag := created.Header().Get("ETag")
	require.Equal(t, userURL, created.Header().Get("Location"))
	request(second, http.MethodGet, users+"?filter="+url.QueryEscape(`userName eq "analyst"`), secret, "", "", 200)
	request(second, http.MethodPost, users, secret, "", create, 409)

	initial := request(second, http.MethodGet, groups, secret, "", "", 200)
	groupTag := initial.Header().Get("ETag")
	patch := func(op, path, value string) string {
		return `{"schemas":["` + scimPatchSchema + `"],"Operations":[{"op":"` + op + `","path":"` + path + `","value":` + value + `}]}`
	}
	member := `[{"value":"` + resource.ID + `"}]`
	request(first, http.MethodPatch, groups, secret, groupTag, patch("add", "members", `[{"value":"`+rbac.BootstrapUserID+`"}]`), 404)
	added := request(first, http.MethodPatch, groups, secret, groupTag, patch("add", "members", member), 200)
	require.Contains(t, added.Body.String(), resource.ID)
	request(second, http.MethodPatch, groups, secret, groupTag, patch("remove", "members", member), 412)
	roleIDs, err := fixture.store.RBAC().UserRoleIDs(ctx, rbac.DefaultTenantID, resource.ID)
	require.NoError(t, err)
	require.Equal(t, []string{rbac.OperatorRoleID}, roleIDs)
	require.ErrorIs(t, fixture.store.RBAC().SetUserRoles(ctx, rbac.DefaultTenantID, resource.ID, nil), store.ErrNotFound)

	now := time.Now().UTC()
	family := store.AdminRefreshSession{FamilyID: strings.Repeat("a", 32), TokenHash: strings.Repeat("b", 64),
		TenantID: rbac.DefaultTenantID, UserID: resource.ID, Username: resource.Username,
		CreatedAt: now, ExpiresAt: now.Add(time.Hour), RequireActiveUser: true}
	require.NoError(t, fixture.store.AdminSessions().CreateRefreshSession(ctx, family))
	principal, err := rbac.NewService(fixture.store.RBAC()).Principal(ctx, rbac.DefaultTenantID, resource.ID)
	require.NoError(t, err)
	access, _, err := issuePrincipalSessionToken(key, now, strings.Repeat("c", 32), family.FamilyID, principal)
	require.NoError(t, err)
	request(second, http.MethodGet, "/api/v1/auth/me", access, "", "", 200)
	workloadURL := "/api/v1/agents/" + fixture.agent.ID + "/rotate-key"
	lease := `{"revision":` + strconv.FormatInt(fixture.agent.Credential.Revision, 10) + `,"expires_at":"` +
		now.Add(time.Hour).Format(time.RFC3339) + `","owner_user_id":"` + resource.ID + `"}`
	admin := strings.TrimPrefix(fixture.adminToken, "Bearer ")
	request(first, http.MethodPost, workloadURL, admin, "", strings.Replace(lease, resource.ID, rbac.BootstrapUserID, 1), 422)
	issued := request(first, http.MethodPost, workloadURL, admin, "", lease, 200)
	var keyResponse struct {
		Data agentView `json:"data"`
	}
	require.NoError(t, json.Unmarshal(issued.Body.Bytes(), &keyResponse))
	require.NotEmpty(t, keyResponse.Data.APIKey)
	withKey := auth.NewAuthenticator(fixture.store.Agents())
	_, err = withKey.Authenticate(ctx, keyResponse.Data.APIKey)
	require.NoError(t, err)
	request(first, http.MethodPatch, userURL, secret, "", patch("replace", "active", "false"), 428)
	disabled := request(first, http.MethodPatch, userURL, secret, initialTag, patch("replace", "active", "false"), 200)
	request(second, http.MethodGet, "/api/v1/auth/me", access, "", "", 401)
	_, err = withKey.Authenticate(ctx, keyResponse.Data.APIKey)
	require.ErrorIs(t, err, auth.ErrInvalidCredentials)
	request(second, http.MethodPatch, userURL, secret, initialTag, patch("replace", "active", "true"), 412)
	enabled := request(second, http.MethodPatch, userURL, secret, disabled.Header().Get("ETag"), patch("replace", "active", "true"), 200)
	request(first, http.MethodGet, "/api/v1/auth/me", access, "", "", 401)
	removed := request(second, http.MethodPatch, groups, secret, added.Header().Get("ETag"), patch("remove", "members", member), 200)
	require.NotContains(t, removed.Body.String(), resource.ID)
	roleIDs, err = fixture.store.RBAC().UserRoleIDs(ctx, rbac.DefaultTenantID, resource.ID)
	require.NoError(t, err)
	require.Empty(t, roleIDs)
	_, err = fixture.store.OffboardExternalUser(ctx, rbac.DefaultTenantID, resource.ID, rbac.BootstrapUserID)
	require.NoError(t, err)
	request(second, http.MethodPatch, userURL, secret, enabled.Header().Get("ETag"), patch("replace", "active", "true"), 412)
	held := request(first, http.MethodGet, userURL, secret, "", "", 200)
	request(second, http.MethodPatch, userURL, secret, held.Header().Get("ETag"), patch("replace", "active", "true"), 409)
	request(first, http.MethodDelete, userURL, secret, held.Header().Get("ETag"), "", 204)
	request(second, http.MethodGet, userURL, secret, "", "", 404)
	request(second, http.MethodPost, users, secret, "", create, 409)
	require.NotContains(t, fixture.logs.String(), secret)
}
