package adminapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/cuipengdba/agentsql/internal/store"
	"github.com/stretchr/testify/require"
)

func TestWebQAOIDCDefaultsOff(t *testing.T) {
	f := newAdminFixture(t)
	status, _ := f.request(http.MethodGet, webQAStartPath, "", "")
	require.Equal(t, http.StatusNotFound, status)
	status, _ = f.request(http.MethodPost, webQAExchangePath, "", "{}")
	require.Equal(t, http.StatusNotFound, status)
}

// A synthetic TLS provider signs the upstream ID token. Neither the username
// nor the group claim controls which previously linked employee is selected.
func TestWebQAOIDCExistingEmployeeAndPersonalConnection(t *testing.T) {
	f := newAdminFixture(t)
	ctx := context.Background()
	person, err := f.store.HumanAuth().CreateExternalIdentity(ctx, model.User{
		ID: "qa-employee-web", TenantID: rbac.DefaultTenantID, Username: "employee-42", DisplayName: "QA employee",
	}, "oidc", "employee-subject")
	require.NoError(t, err)
	require.NoError(t, f.store.RBAC().SetUserRoles(ctx, person.TenantID, person.ID, []string{rbac.OperatorRoleID}))
	f.agent.Level = "readonly"
	_, err = f.store.Agents().Update(ctx, f.agent)
	require.NoError(t, err)
	b, connector, err := f.store.SQLBotBindings().Create(ctx, store.SQLBotBinding{
		WorkspaceID: "1", DatasourceName: "analytics", SQLBotUserID: "42", AgentSQLUserID: person.ID, AgentID: f.agent.ID,
		DatasourceID: f.datasource.ID, SchemaName: "public", Enabled: true,
	}, rbac.BootstrapUserID)
	require.NoError(t, err)

	provider, idp := webQATestProvider(t, ctx, "https://gateway.example.test/api/v1/auth/oidc/callback", "https://qa.example.test/sso/callback")
	defer idp.Close()
	cfg := provider.config
	h := &Handler{deps: Deps{Runtime: f.runtime}, tokenKey: DeriveTokenKey([]byte(adminTestSecret)), oidc: provider, rbac: rbac.NewService(f.store.RBAC())}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+webQAStartPath, h.webQAStart)
	mux.HandleFunc("GET /api/v1/auth/oidc/callback", h.oidcCallback)
	mux.HandleFunc("POST "+webQAExchangePath, h.webQAExchange)
	mux.HandleFunc("POST /api/v1/integrations/sqlbot/resolve", h.sqlbotResolve)
	serve := func(r *http.Request, status int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		h.adminAuth(mux).ServeHTTP(w, r)
		require.Equal(t, status, w.Code)
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		return w
	}
	state, _, err := newOpaqueToken()
	require.NoError(t, err)
	verifier, _, err := newOpaqueToken()
	require.NoError(t, err)
	digest := sha256.Sum256([]byte(verifier))
	params := url.Values{"state": {state}, "client_id": {cfg.WebQAClientID}, "code_challenge_method": {"S256"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(digest[:])}}
	start := serve(httptest.NewRequest(http.MethodGet, webQAStartPath+"?"+params.Encode(), nil), http.StatusFound)
	upstreamURL, err := url.Parse(start.Header().Get("Location"))
	require.NoError(t, err)
	q := upstreamURL.Query()
	require.NotEqual(t, state, q.Get("state"))
	require.NotEqual(t, params.Get("code_challenge"), q.Get("code_challenge"))
	require.Equal(t, cfg.RedirectURL, q.Get("redirect_uri"))
	require.Len(t, start.Result().Cookies(), 1)
	cookie := start.Result().Cookies()[0]
	require.True(t, cookie.HttpOnly && cookie.Secure && cookie.SameSite == http.SameSiteLaxMode)
	issuerResponse := httptest.NewRecorder()
	idp.Config.Handler.ServeHTTP(issuerResponse, httptest.NewRequest(http.MethodGet, upstreamURL.String(), nil))
	require.Equal(t, http.StatusSeeOther, issuerResponse.Code)
	callback := httptest.NewRequest(http.MethodGet, issuerResponse.Header().Get("Location"), nil)
	callback.AddCookie(cookie)
	redirect := serve(callback, http.StatusSeeOther)
	require.Empty(t, redirect.Body.String())
	target, err := url.Parse(redirect.Header().Get("Location"))
	require.NoError(t, err)
	fragment, err := url.ParseQuery(target.Fragment)
	require.NoError(t, err)
	target.Fragment = ""
	require.Equal(t, cfg.WebQACallback, target.String())
	require.Len(t, fragment, 2)
	require.Equal(t, state, fragment.Get("state"))
	require.True(t, webQAValue(fragment.Get("code")))

	post := func(path string, body map[string]string, status int) map[string]any {
		t.Helper()
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		request := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
		request.Header.Set("Content-Type", "application/json")
		if path != webQAExchangePath {
			request.Header.Set("Authorization", "Bearer "+connector)
		}
		reply := serve(request, status)
		if status != http.StatusOK {
			require.NotContains(t, reply.Body.String(), "user_token")
			return nil
		}
		var data struct{ Data map[string]any }
		require.NoError(t, json.Unmarshal(reply.Body.Bytes(), &data))
		return data.Data
	}
	resp := post(webQAExchangePath, map[string]string{"client_id": cfg.WebQAClientID, "state": state, "code": fragment.Get("code"), "code_verifier": verifier}, 200)
	require.Len(t, resp, 2)
	require.Equal(t, sqlbotDirectorySubject(b), resp["subject"])
	ticket := resp["web_oidc_ticket"].(string)
	require.True(t, webQAValue(ticket))
	resolve := func(field, value string, status int) map[string]any {
		t.Helper()
		return post("/api/v1/integrations/sqlbot/resolve", map[string]string{
			"binding_id": b.ID, "workspace_id": b.WorkspaceID, "sqlbot_user_id": b.SQLBotUserID, "datasource_name": b.DatasourceName, "expected_subject": sqlbotDirectorySubject(b), field: value,
		}, status)
	}
	answer := resolve("web_oidc_ticket", ticket, 200)
	require.NotEmpty(t, answer["user_token"])
	require.NotContains(t, answer, "mobile_oidc_proof")
	proof := answer["web_oidc_proof"].(string)
	require.NotEmpty(t, proof)
	require.LessOrEqual(t, len(proof), 4096)
	require.Equal(t, proof, resolve("web_oidc_proof", proof, 200)["web_oidc_proof"])
	status, _ := f.request(http.MethodPost, "/api/v1/users/"+person.ID+"/offboard", f.adminToken, "")
	require.Equal(t, http.StatusOK, status)
	resolve("web_oidc_proof", proof, 403)
}
