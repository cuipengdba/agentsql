package chatbi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const webLoginCookie = "__Host-agentsql-qa-login"
const webLoginSeconds int64 = 300

func (i *Identity) endLocalWebSession(ctx context.Context, token string) {
	key := webSessionKey(token)
	if !key.valid() || key.Kind != webSessionKind {
		return
	}
	var local webSession
	if rev, err := i.store.get(ctx, key, &local); err == nil && rev == 1 && webExpiryBucket(local.Expires) == key.Scope {
		_ = i.Logout(ctx, token)
	}
}

var webLoginClient = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,64}$`)

func (c Config) validateWebOIDC() error {
	if c.WebOIDCCallback == "" && c.WebOIDCClientID == "" {
		return nil
	}
	secure := func(raw, path string) bool {
		u, err := validateEndpoint(raw, false)
		return err == nil && u.Scheme == "https" && u.Host != "" && u.Port() != "0" && raw == "https://"+u.Host+path && u.Path == path
	}
	if !webLoginClient.MatchString(c.WebOIDCClientID) || !secure(c.WebOIDCCallback, "/sso/callback") || !secure(c.Gateway, "/mcp") {
		return errors.New("Q&A web sign-in requires an application ID, a fixed HTTPS /sso/callback and an HTTPS /mcp gateway")
	}
	return nil
}

func webLoginRouteAllowed(r *http.Request) bool {
	// The browser handoff must never mint independent credentials or change
	// accounts and workspaces. Use the matched pattern, even for escaped paths.
	for _, prefix := range []string{"/api/v1/system/apikey", "/api/v1/user/pwd", "/api/v1/user/ws/", "/api/v1/agentsql/me/devices", "/api/v1/agentsql/mobile/", "/api/v1/agentsql/directory/"} {
		if strings.HasPrefix(r.URL.Path, prefix) || strings.Contains(r.Pattern, " "+prefix) {
			return false
		}
	}
	return true
}

type webLoginAttempt struct {
	State, Verifier, Gateway, ClientID, Callback string
	Expires                                      int64
}

func newBrowserValue() (string, error) {
	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", ErrUnavailable
	}
	return base64.RawURLEncoding.EncodeToString(buf[:]), nil
}
func browserChallenge(text string) string {
	digest := sha256.Sum256([]byte(text))
	return base64.RawURLEncoding.EncodeToString(digest[:])
}
func validBrowserValue(v string) bool {
	if len(v) != 43 {
		return false
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(v)
	return err == nil && len(b) == 32
}

func (h *Handler) webLoginTarget(r *http.Request) bool {
	id := h.service.Identity
	return id.webOIDCClientID != "" && id.directoryGateway != nil &&
		r.URL.RawQuery == "" && !r.URL.ForceQuery && r.URL.RawPath == "" &&
		strings.EqualFold("https://"+r.Host+"/sso/callback", id.webOIDCCallback)
}

func sendLoginCookie(w http.ResponseWriter, value string, age int) {
	http.SetCookie(w, &http.Cookie{Name: webLoginCookie, Value: value, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: age})
}

func (h *Handler) startWebLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || !h.webLoginTarget(r) {
		http.NotFound(w, r)
		return
	}
	if !h.loginLimit.Allow() {
		writeJSON(w, 429, "Try again later")
		return
	}
	identity := h.service.Identity
	browser, e1 := newBrowserValue()
	state, e2 := newBrowserValue()
	verifier, e3 := newBrowserValue()
	if e1 != nil || e2 != nil || e3 != nil {
		failure(w, ErrUnavailable)
		return
	}
	now := time.Now().Unix()
	attempt := webLoginAttempt{State: state, Verifier: verifier, Gateway: identity.directoryGateway.Endpoint, ClientID: identity.webOIDCClientID, Callback: identity.webOIDCCallback, Expires: now + webLoginSeconds}
	if err := h.service.Store.saveLoginAttempt(r.Context(), browser, attempt, now); err != nil {
		failure(w, ErrUnavailable)
		return
	}
	sendLoginCookie(w, browser, int(webLoginSeconds))
	args := url.Values{"state": {state}, "client_id": {attempt.ClientID}, "code_challenge": {browserChallenge(verifier)}, "code_challenge_method": {"S256"}}
	w.Header().Set("Location", strings.TrimSuffix(attempt.Gateway, "/mcp")+"/api/v1/auth/oidc/web-qa/start?"+args.Encode())
	w.WriteHeader(http.StatusSeeOther)
}

func (h *Handler) webLoginPage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || !h.webLoginTarget(r) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>AgentSQL · 统一登录</title><script type="module" src="/ui/web-login.js"></script></head><body><main><h1>AgentSQL</h1><p role="status" id="status">正在核对登录与问数账号…</p><a href="/">返回问数登录页</a></main></body></html>`)
}

func (h *Handler) finishWebLogin(w http.ResponseWriter, r *http.Request) {
	deny := func() { failure(w, ErrUnauthenticated) }
	if !h.webLoginTarget(r) || len(r.Header.Values("Origin")) != 1 || r.Header.Get("Origin") != "https://"+r.Host || r.Header.Get("Content-Type") != "application/json" {
		deny()
		return
	}
	cookies := r.CookiesNamed(webLoginCookie)
	if len(cookies) != 1 || !validBrowserValue(cookies[0].Value) {
		deny()
		return
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256))
	start, err := d.Token()
	if err != nil || start != json.Delim('{') {
		deny()
		return
	}
	values := map[string]string{}
	for d.More() {
		k, err := d.Token()
		key, ok := k.(string)
		var value string
		if err != nil || !ok || (key != "code" && key != "state") || values[key] != "" || d.Decode(&value) != nil || !validBrowserValue(value) {
			deny()
			return
		}
		values[key] = value
	}
	if end, err := d.Token(); err != nil || end != json.Delim('}') || d.Decode(new(any)) != io.EOF || len(values) != 2 {
		deny()
		return
	}
	identity := h.service.Identity
	browser := cookies[0].Value
	key := loginAttemptKey(browser)
	var pending webLoginAttempt
	rev, err := h.service.Store.get(r.Context(), key, &pending)
	if err != nil || pending.Expires <= time.Now().Unix() || pending.ClientID != identity.webOIDCClientID || pending.Callback != identity.webOIDCCallback || pending.Gateway != identity.directoryGateway.Endpoint ||
		subtle.ConstantTimeCompare([]byte(pending.State), []byte(values["state"])) != 1 || h.service.Store.delete(r.Context(), key, rev) != nil {
		deny()
		return
	}
	sendLoginCookie(w, "", -1)
	user, token, err := identity.LoginWebOIDC(r.Context(), pending.ClientID, values["code"], pending.Verifier, pending.State)
	if err != nil {
		deny()
		return
	}
	h.loginReply(w, r, user, token, "")
}

func loginAttemptKey(browser string) objectKey {
	return objectKey{"web-login-attempt", "system", "system", browserChallenge(browser)}
}

// Each attempt is sealed. The revision timestamp below is for cleanup
// only. The encrypted expiry governs authorization.
func (s *Store) saveLoginAttempt(ctx context.Context, browser string, attempt webLoginAttempt, now int64) error {
	key := loginAttemptKey(browser)
	raw, err := s.seal(key, attempt)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ErrUnavailable
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM chatbi_objects WHERE kind='web-login-attempt' AND scope='system' AND owner='system' AND revision<=?`, now); err != nil {
		return ErrUnavailable
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO chatbi_objects(kind,scope,owner,id,revision,body) VALUES(?,?,?,?,?,?)`, key.Kind, key.Scope, key.Owner, key.ID, attempt.Expires, raw); err != nil {
		return ErrUnavailable
	}
	return tx.Commit()
}
