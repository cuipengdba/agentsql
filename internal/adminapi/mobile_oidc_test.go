package adminapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cuipengdba/agentsql/internal/config"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/cuipengdba/agentsql/internal/store"
	"github.com/stretchr/testify/require"
)

func TestMobileOIDCUsesAnExistingSubjectOnce(t *testing.T) {
	f := newAdminFixture(t)
	ctx := context.Background()
	const subject = "synthetic-sso-1"
	u, err := f.store.HumanAuth().CreateExternalIdentity(ctx, model.User{ID: "mobile-person", TenantID: rbac.DefaultTenantID, Username: "an-account", DisplayName: "Example"}, "oidc", subject)
	require.NoError(t, err)
	h := &Handler{deps: Deps{Runtime: f.runtime}, tokenKey: DeriveTokenKey([]byte(adminTestSecret)), oidc: &oidcProvider{config: config.OIDCConfig{IssuerURL: "https://id.example.invalid", RedirectURL: "https://console.example.invalid/callback", TenantID: u.TenantID}}}
	_, err = h.newMobileTicket(ctx, subject)
	require.Error(t, err)
	h.oidc.config.MobileQA = true
	_, err = h.newMobileTicket(ctx, u.Username)
	require.Error(t, err)
	b := store.SQLBotBinding{ID: "anchor", Revision: 7, WorkspaceID: "1", SQLBotUserID: "42", AgentSQLUserID: u.ID, TenantID: u.TenantID}
	page := httptest.NewRecorder()
	h.mobileOIDCPage(page, httptest.NewRequest(http.MethodGet, "/", nil), subject)
	require.Equal(t, 200, page.Code)
	require.Equal(t, "no-store", page.Header().Get("Cache-Control"))
	fields := strings.Fields(page.Body.String())
	code := fields[len(fields)-1]
	require.Len(t, code, 43)
	proof, err := h.resolveMobile(ctx, b, code, "")
	require.NoError(t, err)
	require.NotContains(t, proof, subject)
	_, err = h.resolveMobile(ctx, b, code, "")
	require.Error(t, err)
	_, err = h.resolveMobile(ctx, b, proof, "")
	require.Error(t, err)
	_, err = h.resolveMobile(ctx, b, "", proof)
	require.NoError(t, err)
	for _, change := range []func(*store.SQLBotBinding){func(b *store.SQLBotBinding) { b.AgentSQLUserID = "same-name" }, func(b *store.SQLBotBinding) { b.Revision++ }, func(b *store.SQLBotBinding) { b.TenantID = "foreign" }, func(b *store.SQLBotBinding) { b.SQLBotUserID = "43" }, func(b *store.SQLBotBinding) { b.WorkspaceID = "7" }} {
		other := b
		change(&other)
		_, err = h.resolveMobile(ctx, other, "", proof)
		require.Error(t, err)
	}
	h.oidc.config.IssuerURL = "https://other.example.invalid"
	_, err = h.resolveMobile(ctx, b, "", proof)
	require.Error(t, err)
	h.oidc.config.MobileQA = false
	_, err = h.resolveMobile(ctx, b, "", proof)
	require.Error(t, err)
}

// Reuse the verified TLS provider to exercise callback state consumption
// and the distinct, single-use mobile handoff without console credentials.
func exerciseMobileCallback(t *testing.T, provider *oidcProvider, nonce string) {
	t.Helper()
	f := newAdminFixture(t)
	ctx := context.Background()
	const subject = "subject-1"
	person, err := f.store.HumanAuth().CreateExternalIdentity(ctx, model.User{ID: "employee-77", TenantID: rbac.DefaultTenantID, Username: "different-from-provider", DisplayName: "Test OIDC employee"}, "oidc", subject)
	require.NoError(t, err)
	provider.config.MobileQA = true
	provider.config.TenantID = person.TenantID
	h := &Handler{deps: Deps{Runtime: f.runtime}, tokenKey: DeriveTokenKey([]byte(adminTestSecret)), oidc: provider, rbac: rbac.NewService(f.store.RBAC())}
	state, digest, err := newOpaqueToken()
	require.NoError(t, err)
	sealed, err := encryptMFASecret(h.tokenKey, "test-verifier")
	require.NoError(t, err)
	require.NoError(t, f.store.HumanAuth().CreateOIDCRequest(ctx, store.OIDCAuthRequest{StateHash: digest, PKCEVerifier: sealed, Nonce: nonce, ReturnTo: mobileReturn, ExpiresAt: time.Now().Add(time.Minute)}))
	callback := func() *httptest.ResponseRecorder {
		out := httptest.NewRecorder()
		h.oidcCallback(out, httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/callback?code=test-code&state="+state, nil))
		return out
	}
	page := callback()
	require.Equal(t, 200, page.Code)
	require.Empty(t, page.Header().Get("Set-Cookie"))
	for _, s := range []string{"access_token", "refresh_token", subject, "test-verifier", "alice"} {
		require.NotContains(t, page.Body.String(), s)
	}
	require.Equal(t, 401, callback().Code)
	fields := strings.Fields(page.Body.String())
	code := fields[len(fields)-1]
	f.agent.Level = "readonly"
	_, err = f.store.Agents().Update(ctx, f.agent)
	require.NoError(t, err)
	require.NoError(t, f.store.RBAC().SetUserRoles(ctx, person.TenantID, person.ID, []string{rbac.OperatorRoleID}))
	b, secret, err := f.store.SQLBotBindings().Create(ctx, store.SQLBotBinding{WorkspaceID: "1", DatasourceName: "analytics", SQLBotUserID: "42", AgentSQLUserID: person.ID, AgentID: f.agent.ID, DatasourceID: f.datasource.ID, SchemaName: "public", Enabled: true}, rbac.BootstrapUserID)
	require.NoError(t, err)
	call := func(field, value string, status int) string {
		body, _ := json.Marshal(map[string]string{"binding_id": b.ID, "workspace_id": b.WorkspaceID, "datasource_name": b.DatasourceName, "sqlbot_user_id": b.SQLBotUserID, field: value})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/integrations/sqlbot/resolve", strings.NewReader(string(body)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+secret)
		resp := httptest.NewRecorder()
		h.sqlbotResolve(resp, req)
		require.Equal(t, status, resp.Code)
		if status != 200 {
			require.NotContains(t, resp.Body.String(), "user_token")
			return ""
		}
		var reply struct{ Data map[string]any }
		require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &reply))
		require.NotEmpty(t, reply.Data["mobile_oidc_proof"])
		return reply.Data["mobile_oidc_proof"].(string)
	}
	proof := call("mobile_oidc_code", code, 200)
	call("mobile_oidc_code", code, 403)
	require.Equal(t, proof, call("mobile_oidc_proof", proof, 200))
	status, _ := f.request(http.MethodPost, "/api/v1/users/"+person.ID+"/offboard", f.adminToken, "")
	require.Equal(t, 200, status)
	call("mobile_oidc_proof", proof, 403)
	_, err = h.newMobileTicket(ctx, subject)
	require.Error(t, err)
}

func TestMobileOIDCNoFallbackToNormalResolution(t *testing.T) {
	f, b, credential, _ := sqlbotIdentityFixture(t)
	input := map[string]string{"binding_id": b.ID, "workspace_id": b.WorkspaceID, "datasource_name": b.DatasourceName, "sqlbot_user_id": b.SQLBotUserID, "mobile_oidc_code": strings.Repeat("X", 43)}
	body, _ := json.Marshal(input)
	status, resp := f.request(http.MethodPost, "/api/v1/integrations/sqlbot/resolve", "Bearer "+credential, string(body))
	require.Equal(t, 403, status)
	require.NotContains(t, resp, "user_token")
}
