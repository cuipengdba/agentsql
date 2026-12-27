package adminapi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"mime"
	"net/http"
	"net/url"
	"time"

	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/cuipengdba/agentsql/internal/store"
)

const (
	webQAStartPath    = "/api/v1/auth/oidc/web-qa/start"
	webQAExchangePath = "/api/v1/auth/oidc/web-qa/exchange"
	webQACookie       = "__Host-agentsql-web-qa"
	// Console return paths always start with a slash. Only the dedicated
	// start handler can select this transaction type.
	webQAPurpose = "agentsql:web-qa:v1"
	webQAFlow    = webQAPurpose + ":flow"
	webQACode    = webQAPurpose + ":code"
	webQATicket  = webQAPurpose + ":ticket"
	webQAProof   = webQAPurpose + ":proof"
)

// Downstream state and PKCE are independent of the upstream provider's
// state, nonce and verifier. Only the server holds the sealed transaction.
type webQARequest struct {
	State, Challenge      string
	Verifier, BrowserHash string
}

type webQAAssertion struct {
	Subject, Person                  string
	State, Challenge                 string
	Member, Workspace, Anchor, Agent string
	Revision, Until                  int64
}

func (h *Handler) webQAEnabled() bool {
	return h.oidc != nil && h.oidc.config.WebQA && h.oidc.config.ValidateWebQA() == nil &&
		h.oidc.metadata.Issuer == h.oidc.config.IssuerURL && len(h.tokenKey) >= 32
}

// Bind every stage, including proofs on other replicas, to the configured
// provider, tenant and registered client. Reconfiguration requires a new login.
func (h *Handler) webQAKey(stage string) []byte {
	c := h.oidc.config
	mac := hmac.New(sha256.New, h.tokenKey)
	_ = json.NewEncoder(mac).Encode([]string{stage, c.TenantID, c.IssuerURL, c.ClientID, c.RedirectURL, c.WebQAClientID, c.WebQACallback})
	return mac.Sum(nil)
}

func webQAHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
}

func webQAValue(value string) bool {
	_, ok := opaqueTokenHash(value)
	return ok
}

func (h *Handler) webQAStart(w http.ResponseWriter, r *http.Request) {
	webQAHeaders(w)
	if !h.webQAEnabled() {
		h.fail(w, 404, "not found")
		return
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q) != 4 || len(q["client_id"]) != 1 || q.Get("client_id") != h.oidc.config.WebQAClientID ||
		len(q["state"]) != 1 || !webQAValue(q.Get("state")) || len(q["code_challenge_method"]) != 1 ||
		q.Get("code_challenge_method") != "S256" || len(q["code_challenge"]) != 1 || !webQAValue(q.Get("code_challenge")) {
		h.fail(w, 400, "invalid Web sign-in request")
		return
	}
	browser, digest, err := newOpaqueToken()
	if err != nil {
		h.internal(w, err)
		return
	}
	http.SetCookie(w, webQACorrelation(browser, 600))
	h.startOIDC(w, r, &webQARequest{State: q.Get("state"), Challenge: q.Get("code_challenge"), BrowserHash: digest})
}

func webQACorrelation(value string, age int) *http.Cookie {
	return &http.Cookie{Name: webQACookie, Value: value, Path: "/", HttpOnly: true, Secure: true, MaxAge: age, SameSite: http.SameSiteLaxMode}
}

func (h *Handler) webQAOpenFlow(w http.ResponseWriter, r *http.Request, sealed string) (*webQARequest, error) {
	webQAHeaders(w)
	var flow webQARequest
	if !h.webQAEnabled() || len(r.CookiesNamed(webQACookie)) != 1 {
		return nil, store.ErrNotFound
	}
	browser, _ := r.Cookie(webQACookie)
	hash, ok := opaqueTokenHash(browser.Value)
	raw, err := decryptMFASecret(h.webQAKey(webQAFlow), sealed)
	if !ok || err != nil || json.Unmarshal([]byte(raw), &flow) != nil || !webQAValue(flow.Verifier) ||
		!hmac.Equal([]byte(hash), []byte(flow.BrowserHash)) {
		return nil, store.ErrNotFound
	}
	http.SetCookie(w, webQACorrelation("", -1))
	return &flow, nil
}

// Store only an authenticated ciphertext and an opaque lookup key. Each
// consumption is atomic across replicas sharing the metadata database.
func (h *Handler) webQAHash(stage, value string) string {
	mac := hmac.New(sha256.New, h.webQAKey(stage))
	_, _ = mac.Write([]byte(value))
	return hex.EncodeToString(mac.Sum(nil))
}

func (h *Handler) webQASave(ctx context.Context, stage string, a webQAAssertion) (string, error) {
	value, _, err := newOpaqueToken()
	if err != nil {
		return "", err
	}
	body, err := json.Marshal(a)
	if err != nil {
		return "", err
	}
	sealed, err := encryptMFASecret(h.webQAKey(stage), string(body))
	if err != nil {
		return "", err
	}
	err = h.deps.Runtime.Store.HumanAuth().CreateOIDCRequest(ctx, store.OIDCAuthRequest{
		StateHash: h.webQAHash(stage, value), Nonce: stage, PKCEVerifier: sealed, ReturnTo: webQAPurpose, ExpiresAt: time.Now().UTC().Add(90 * time.Second),
	})
	if err != nil {
		return "", err
	}
	return value, nil
}

func (h *Handler) webQALoad(ctx context.Context, stage, value string) (webQAAssertion, error) {
	var a webQAAssertion
	if !h.webQAEnabled() || value == "" || len(value) > 4096 {
		return a, store.ErrNotFound
	}
	if stage != webQAProof {
		if !webQAValue(value) {
			return a, store.ErrNotFound
		}
		entry, err := h.deps.Runtime.Store.HumanAuth().ConsumeOIDCRequest(ctx, h.webQAHash(stage, value), time.Now().UTC())
		if err != nil || entry.Nonce != stage || entry.ReturnTo != webQAPurpose {
			return a, store.ErrNotFound
		}
		value = entry.PKCEVerifier
	}
	raw, err := decryptMFASecret(h.webQAKey(stage), value)
	if err != nil || json.Unmarshal([]byte(raw), &a) != nil || a.Person == "" || h.webQAPerson(ctx, a.Subject) != a.Person {
		return webQAAssertion{}, store.ErrNotFound
	}
	return a, nil
}

// Authentication is not provisioning. Never call externalPrincipal, merge
// by name, apply IdP group roles or issue a console session in this flow.
func (h *Handler) webQAPerson(ctx context.Context, subject string) string {
	if subject == "" || len(subject) > 255 || !h.webQAEnabled() {
		return ""
	}
	tenant := h.oidc.config.TenantID
	user, err := h.deps.Runtime.Store.HumanAuth().UserByExternalSubject(ctx, tenant, "oidc", subject)
	if err != nil || user.ID == "" || user.ID == rbac.BootstrapUserID || user.TenantID != tenant || user.Status != "active" {
		return ""
	}
	if _, err = h.rbac.Authorize(ctx, tenant, user.ID, rbac.PermissionQueryExecute); err != nil {
		return ""
	}
	return user.ID
}

func (h *Handler) webQACallback(w http.ResponseWriter, r *http.Request, flow *webQARequest, subject string) {
	person := h.webQAPerson(r.Context(), subject)
	if person == "" {
		h.fail(w, 403, "Web sign-in unavailable")
		return
	}
	code, err := h.webQASave(r.Context(), webQACode, webQAAssertion{Subject: subject, Person: person, State: flow.State, Challenge: flow.Challenge})
	if err != nil {
		h.fail(w, 503, "Web sign-in unavailable")
		return
	}
	// Do not render the Location in the HTTP body or put the code in a query.
	w.Header().Set("Location", h.oidc.config.WebQACallback+"#code="+code+"&state="+flow.State)
	w.WriteHeader(http.StatusSeeOther)
}

func (h *Handler) webQAExchange(w http.ResponseWriter, r *http.Request) {
	webQAHeaders(w)
	if !h.webQAEnabled() {
		h.fail(w, 404, "not found")
		return
	}
	var input struct {
		Client   string `json:"client_id"`
		Code     string `json:"code"`
		Verifier string `json:"code_verifier"`
		State    string `json:"state"`
	}
	content, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || content != "application/json" || r.URL.RawQuery != "" || decodeJSON(w, r, &input) != nil ||
		input.Client != h.oidc.config.WebQAClientID || !webQAValue(input.State) || !webQAValue(input.Verifier) {
		h.fail(w, 403, "Web sign-in unavailable")
		return
	}
	a, err := h.webQALoad(r.Context(), webQACode, input.Code)
	digest := sha256.Sum256([]byte(input.Verifier))
	if err != nil || a.State != input.State || !hmac.Equal([]byte(a.Challenge), []byte(base64.RawURLEncoding.EncodeToString(digest[:]))) {
		h.fail(w, 403, "Web sign-in unavailable")
		return
	}
	ticket, err := h.webQASave(r.Context(), webQATicket, webQAAssertion{Subject: a.Subject, Person: a.Person})
	if err != nil {
		h.fail(w, 503, "Web sign-in unavailable")
		return
	}
	subject := sqlbotDirectorySubject(store.SQLBotBinding{TenantID: h.oidc.config.TenantID, AgentSQLUserID: a.Person})
	h.ok(w, map[string]string{"subject": subject, "web_oidc_ticket": ticket})
}

// resolveWebQA runs only after the connector has authenticated a current
// personal binding. A session may use another source only for the same
// workspace and member, while its original binding must still be live.
func (h *Handler) resolveWebQA(ctx context.Context, b store.SQLBotBinding, ticket, proof *string) (string, error) {
	if (ticket == nil) == (proof == nil) || b.ParentBindingID != "" || !h.webQAEnabled() || b.TenantID != h.oidc.config.TenantID {
		return "", store.ErrNotFound
	}
	stage := webQATicket
	value := ticket
	if proof != nil {
		stage, value = webQAProof, proof
	}
	a, err := h.webQALoad(ctx, stage, *value)
	if err != nil || a.Person != b.AgentSQLUserID {
		return "", store.ErrNotFound
	}
	repo := h.deps.Runtime.Store.SQLBotBindings()
	status, err := repo.SQLBotIdentityStatus(ctx, b)
	if err != nil || status != "active" {
		return "", store.ErrNotFound
	}
	if proof != nil {
		if a.Workspace != b.WorkspaceID || a.Member != b.SQLBotUserID || a.Anchor == "" || a.Until <= time.Now().Unix() {
			return "", store.ErrNotFound
		}
		if a.Anchor == b.ID {
			if a.Revision != b.Revision || a.Agent != b.AgentID {
				return "", store.ErrNotFound
			}
		} else {
			anchor, err := repo.ValidateRuntime(ctx, a.Anchor, a.Revision, a.Agent, a.Person)
			if err != nil || anchor.WorkspaceID != a.Workspace || anchor.SQLBotUserID != a.Member || anchor.ParentBindingID != "" {
				return "", store.ErrNotFound
			}
			status, err := repo.SQLBotIdentityStatus(ctx, anchor)
			if err != nil || status != "active" {
				return "", store.ErrNotFound
			}
		}
		return *proof, nil
	}
	a.Member, a.Workspace, a.Anchor, a.Agent, a.Revision = b.SQLBotUserID, b.WorkspaceID, b.ID, b.AgentID, b.Revision
	a.Until = time.Now().Add(30 * time.Minute).Unix()
	body, err := json.Marshal(a)
	if err != nil {
		return "", err
	}
	sealed, err := encryptMFASecret(h.webQAKey(webQAProof), string(body))
	if err != nil || len(sealed) > 4096 {
		return "", store.ErrNotFound
	}
	return sealed, nil
}
