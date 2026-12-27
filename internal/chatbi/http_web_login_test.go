package chatbi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestWebLoginRequiresRegisteredHTTPSConfiguration(t *testing.T) {
	s, _, _, _, _ := serviceFixture(t)
	h, err := NewHandler(s, "test")
	require.NoError(t, err)
	for _, path := range []string{"/sso/start", "/sso/callback", "/ui/web-login.js"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "https://qa.example.org"+path, nil))
		require.Equal(t, 404, w.Code)
	}
	c := Config{Gateway: "https://gateway.example.org/mcp"}
	require.NoError(t, c.validateWebOIDC())
	c.WebOIDCClientID = "qa"
	require.Error(t, c.validateWebOIDC())
	for _, cb := range []string{"http://qa.example.org/sso/callback", "https://qa.example.org/login", "https://qa.example.org/sso/callback?next=/"} {
		c.WebOIDCCallback = cb
		require.Error(t, c.validateWebOIDC())
	}
	c.WebOIDCCallback = "https://qa.example.org/sso/callback"
	require.NoError(t, c.validateWebOIDC())
	c.Gateway = "http://localhost:8080/mcp"
	require.Error(t, c.validateWebOIDC())
}

func TestWebLoginBrowserChallengeIsConsumedBeforeExchange(t *testing.T) {
	s, _, _, _, _ := serviceFixture(t)
	i := s.Identity
	const origin = "https://qa.example.org"
	i.directoryGateway = &ControlledGateway{Endpoint: "https://gateway.example.org/mcp"}
	i.webOIDCClientID = "qa"
	i.webOIDCCallback = origin + "/sso/callback"
	h, err := NewHandler(s, "test")
	require.NoError(t, err)
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", origin+path, nil))
		return w
	}
	require.Equal(t, 404, get("/sso/start?next=/").Code)
	page := get("/sso/callback")
	require.Equal(t, 200, page.Code)
	require.Equal(t, "no-store", page.Header().Get("Cache-Control"))
	require.Equal(t, "no-referrer", page.Header().Get("Referrer-Policy"))
	require.Contains(t, page.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'")
	require.Equal(t, 200, get("/ui/web-login.js").Code)
	start := get("/sso/start")
	require.Equal(t, http.StatusSeeOther, start.Code)
	cookies := start.Result().Cookies()
	require.Len(t, cookies, 1)
	cookie := cookies[0]
	require.True(t, cookie.HttpOnly && cookie.Secure && cookie.SameSite == http.SameSiteLaxMode && cookie.Path == "/")
	require.Equal(t, webLoginCookie, cookie.Name)
	u, err := url.Parse(start.Header().Get("Location"))
	require.NoError(t, err)
	require.Equal(t, "gateway.example.org", u.Host)
	require.Equal(t, "/api/v1/auth/oidc/web-qa/start", u.Path)
	require.Equal(t, "S256", u.Query().Get("code_challenge_method"))
	var txn webLoginAttempt
	key := loginAttemptKey(cookie.Value)
	ctx := t.Context()
	rev, err := s.Store.get(ctx, key, &txn)
	require.NoError(t, err)
	require.Equal(t, u.Query().Get("state"), txn.State)
	require.Equal(t, u.Query().Get("code_challenge"), browserChallenge(txn.Verifier))
	require.NotContains(t, u.String(), txn.Verifier)
	require.NotContains(t, u.String(), cookie.Value)
	require.Greater(t, txn.Expires, time.Now().Unix())
	code, err := newBrowserValue()
	require.NoError(t, err)
	body, err := json.Marshal(map[string]string{"code": code, "state": txn.State})
	require.NoError(t, err)
	post := func(sendCookie bool, from string) int {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", origin+"/sso/callback", strings.NewReader(string(body)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", from)
		if sendCookie {
			r.AddCookie(cookie)
		}
		h.ServeHTTP(w, r)
		return w.Code
	}
	require.Equal(t, 401, post(false, origin))
	require.Equal(t, 401, post(true, "https://different.example.org"))
	// Simulate an unavailable, isolated provider. No external traffic is allowed.
	i.directoryGateway.Transport = webLoginOfflineTransport{}
	require.Equal(t, 401, post(true, origin))
	_, err = s.Store.get(ctx, key, &txn)
	require.ErrorIs(t, err, ErrNotFound)
	require.Error(t, s.Store.delete(ctx, key, rev))
}

type webLoginOfflineTransport struct{}

func (webLoginOfflineTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, ErrUnavailable
}
