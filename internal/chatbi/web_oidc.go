package chatbi

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	webSessionPrefix = "WQ1."
	webSessionKind   = "web-oidc-session"
	webSessionTTL    = 30 * time.Minute
)

func validWebProof(s string) bool {
	if len(s) == 0 || len(s) > 4096 {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// Only the gateway's authorization code exchange can supply the subject.
// No user, workspace, connector credential or user-provided endpoint here.
func (g *ControlledGateway) exchangeWebOIDC(ctx context.Context, clientID, code, verifier, state string) (string, string, error) {
	deny := func() (string, string, error) { return "", "", ErrUnauthenticated }
	if g == nil || !webLoginClient.MatchString(clientID) || !validBrowserValue(code) || !validBrowserValue(verifier) || !validBrowserValue(state) {
		return deny()
	}
	u, err := validateEndpoint(g.Endpoint, false)
	if err != nil || u.Scheme != "https" || !strings.HasSuffix(u.Path, "/mcp") || u.RawPath != "" || strings.ContainsAny(g.Endpoint, "?#\\") {
		return deny()
	}
	u.Path = strings.TrimSuffix(u.Path, "/mcp") + "/api/v1/auth/oidc/web-qa/exchange"
	payload, _ := json.Marshal(map[string]string{"client_id": clientID, "code": code, "code_verifier": verifier, "state": state})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(payload))
	if err != nil {
		return deny()
	}
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Transport: g.Transport, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return "", "", ErrUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 500 {
		return "", "", ErrUnavailable
	}
	if resp.StatusCode != http.StatusOK {
		return deny()
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4097))
	if err != nil || len(raw) > 4096 || !unambiguousDirectoryJSON(json.NewDecoder(bytes.NewReader(raw)), 0) {
		return deny()
	}
	var envelope struct {
		Code    *int   `json:"code"`
		Message string `json:"msg"`
		Data    struct {
			Subject string `json:"subject"`
			Ticket  string `json:"web_oidc_ticket"`
		} `json:"data"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&envelope) != nil || decoder.Decode(new(any)) != io.EOF || envelope.Code == nil || *envelope.Code != 0 ||
		!validDirectorySubject(envelope.Data.Subject) || !validBrowserValue(envelope.Data.Ticket) {
		return deny()
	}
	return envelope.Data.Subject, envelope.Data.Ticket, nil
}

// This record is sealed by Store. The browser gets only a reference containing
// a cleanup bucket and 192 unpredictable bits. The complete reference is
// hashed into the lookup key and never written to disk.
type webSession struct {
	User, Workspace, Source   ID
	Subject, Proof, Config    string
	UserDigest, BindingDigest [32]byte
	Issued, Expires           int64
}

func webSessionKey(token string) objectKey {
	value, ok := strings.CutPrefix(token, webSessionPrefix)
	if !ok || !validBrowserValue(value) {
		return objectKey{}
	}
	raw, _ := base64.RawURLEncoding.DecodeString(value)
	return objectKey{webSessionKind, hex.EncodeToString(raw[:8]), "system", revokedKey(token).ID}
}

func webExpiryBucket(t int64) string {
	var raw [8]byte
	binary.BigEndian.PutUint64(raw[:], uint64(t))
	return hex.EncodeToString(raw[:])
}

// Bound abandoned credentials without scanning account or chat records.
// The kind + expiration prefix uses the existing primary-key index.
func (s *Store) pruneWebSessions(ctx context.Context, now int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM chatbi_objects WHERE rowid IN
  (SELECT rowid FROM chatbi_objects WHERE kind=? AND scope<=? ORDER BY scope LIMIT 64)`, webSessionKind, webExpiryBucket(now))
	if err != nil {
		return ErrUnavailable
	}
	return nil
}

func (i *Identity) webConfigDigest() string {
	if i == nil || i.directoryGateway == nil || len(i.signingKey) < 32 || i.webOIDCClientID == "" || len(i.webOIDCCallback) > 1024 {
		return ""
	}
	cfg := Config{Gateway: i.directoryGateway.Endpoint, WebOIDCClientID: i.webOIDCClientID, WebOIDCCallback: i.webOIDCCallback}
	if cfg.validateWebOIDC() != nil {
		return ""
	}
	mac := hmac.New(sha256.New, i.signingKey)
	_ = json.NewEncoder(mac).Encode([]string{"chatbi:web-oidc:v1", i.directoryGateway.Endpoint, i.webOIDCClientID, i.webOIDCCallback})
	return hex.EncodeToString(mac.Sum(nil))
}

// A subject is a gateway identity, never a display name or email. Count all
// linked accounts, including disabled ones. Enrollment separately prevents
// duplicates in the same directory transaction that writes the association.
func (s *Store) webOwner(ctx context.Context, subject string) (ID, error) {
	rows, err := s.list(ctx, "user", "system", "system")
	if err != nil {
		return "", ErrUnavailable
	}
	var owner ID
	for _, raw := range rows {
		var u User
		if json.Unmarshal(raw, &u) != nil || !u.ID.Valid() {
			return "", ErrUnavailable
		}
		if u.GatewayIdentity != nil && u.GatewayIdentity.Subject == subject {
			if owner != "" {
				return "", ErrUnauthenticated
			}
			owner = u.ID
		}
	}
	if !owner.Valid() {
		return "", ErrUnauthenticated
	}
	return owner, nil
}

func (i *Identity) webMember(u User, id ID, subject string) bool {
	return id.Valid() && u.ID == id && u.ID != "1" && !u.Admin && u.Origin == 0 && u.AuthRevision > 0 &&
		i.mobileAnchors[id] == "" && u.canUse(u.Workspace) && u.GatewayIdentity != nil &&
		validDirectorySubject(subject) && u.GatewayIdentity.Subject == subject &&
		len(u.GatewayIdentity.Anchors) > 0 && len(u.GatewayIdentity.Anchors) <= maxDirectoryAnchors
}

func webReviewedBinding(p Principal, b Binding) bool {
	u := p.User
	if u.GatewayIdentity == nil || !validDirectorySubject(u.GatewayIdentity.Subject) || u.Admin || u.ID == "1" || u.Origin != 0 ||
		p.Workspace != u.Workspace || p.EmbeddedApp != "" || p.mobileProof != "" || p.CatalogBridgeKey != "" || p.VisitorScope != "" {
		return false
	}
	for _, a := range u.GatewayIdentity.Anchors {
		if a.Workspace == p.Workspace && a.matches(u, b) {
			return true
		}
	}
	return false
}

// Pick one active, previously confirmed connection in the member's default
// workspace before spending the single-use ticket. Never retry the exchange.
func (i *Identity) webAnchor(ctx context.Context, p Principal) (Binding, [32]byte, error) {
	for _, a := range p.User.GatewayIdentity.Anchors {
		if a.Workspace != p.Workspace {
			continue
		}
		var b Binding
		_, digest, err := i.store.getWithDigest(ctx, bindingKey(p, a.Datasource), &b)
		if err != nil || !a.matches(p.User, b) {
			continue
		}
		status, err := i.directoryGateway.directoryStatus(ctx, b)
		if err != nil {
			continue
		}
		if status.Status != "active" || status.Subject != p.User.GatewayIdentity.Subject {
			break
		}
		return b, digest, nil
	}
	return Binding{}, [32]byte{}, ErrUnauthenticated
}

func (i *Identity) LoginWebOIDC(ctx context.Context, clientID, code, verifier, state string) (User, string, error) {
	deny := func() (User, string, error) { return User{}, "", ErrUnauthenticated }
	config := i.webConfigDigest()
	if config == "" || clientID != i.webOIDCClientID {
		return deny()
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	subject, ticket, err := i.directoryGateway.exchangeWebOIDC(ctx, clientID, code, verifier, state)
	if err != nil {
		return User{}, "", err
	}
	owner, err := i.store.webOwner(ctx, subject)
	if err != nil {
		return User{}, "", err
	}
	var u User
	_, userDigest, err := i.store.getWithDigest(ctx, userKey(owner), &u)
	if err != nil || !i.webMember(u, owner, subject) {
		return deny()
	}
	p := Principal{User: u, Workspace: u.Workspace}
	b, bindingDigest, err := i.webAnchor(ctx, p)
	if err != nil {
		return deny()
	}
	now := i.now().Unix()
	resolved, err := i.directoryGateway.resolveIdentity(ctx, p, b, "", "", ticket)
	if err != nil {
		return deny()
	}
	session := webSession{User: u.ID, Workspace: u.Workspace, Source: b.Datasource, Subject: subject, Proof: resolved.WebProof, Config: config,
		UserDigest: userDigest, BindingDigest: bindingDigest, Issued: now, Expires: now + int64(webSessionTTL/time.Second)}
	var raw [32]byte
	binary.BigEndian.PutUint64(raw[:8], uint64(session.Expires))
	if _, err := rand.Read(raw[8:]); err != nil {
		return deny()
	}
	token := webSessionPrefix + base64.RawURLEncoding.EncodeToString(raw[:])
	key := webSessionKey(token)
	if err := i.store.pruneWebSessions(ctx, now); err != nil {
		return User{}, "", err
	}
	if _, _, err := i.webCurrent(ctx, key, session, true); err != nil {
		return deny()
	}
	if err := i.store.put(ctx, key, session, 0); err != nil {
		return User{}, "", ErrUnavailable
	}
	return u, token, nil
}

// Re-read the *same* local user and encrypted anchor on either side of
// external calls. Recreating the same id does not revive an existing login.
func (i *Identity) webCurrent(ctx context.Context, key objectKey, session webSession, checkOwner bool) (Principal, Binding, error) {
	deny := func() (Principal, Binding, error) { return Principal{}, Binding{}, ErrUnauthenticated }
	now := i.now().Unix()
	if key.Kind != webSessionKind || key.Scope != webExpiryBucket(session.Expires) || session.Issued <= 0 || session.Issued > now || session.Expires <= now ||
		session.Expires-session.Issued != int64(webSessionTTL/time.Second) || !validWebProof(session.Proof) || session.Config == "" || session.Config != i.webConfigDigest() {
		return deny()
	}
	if checkOwner {
		owner, err := i.store.webOwner(ctx, session.Subject)
		if err != nil || owner != session.User {
			return deny()
		}
	}
	var user User
	_, ud, err := i.store.getWithDigest(ctx, userKey(session.User), &user)
	if err != nil || ud != session.UserDigest || !i.webMember(user, session.User, session.Subject) || user.Workspace != session.Workspace {
		return deny()
	}
	p := Principal{User: user, Workspace: user.Workspace, webProof: session.Proof, webSession: key, webEndpoint: i.directoryGateway.Endpoint}
	var b Binding
	_, bd, err := i.store.getWithDigest(ctx, bindingKey(p, session.Source), &b)
	if err != nil || bd != session.BindingDigest || b.Datasource != session.Source || !webReviewedBinding(p, b) {
		return deny()
	}
	var revoked int64
	if _, err := i.store.get(ctx, revokedDigestKey(key.ID), &revoked); !errors.Is(err, ErrNotFound) {
		return deny()
	}
	var selected ID
	if _, err := i.store.get(ctx, objectKey{"token-workspace", "system", "system", key.ID}, &selected); !errors.Is(err, ErrNotFound) {
		return deny()
	}
	return p, b, nil
}

func (i *Identity) verifyWebSession(ctx context.Context, key objectKey, checkOwner bool) (Principal, error) {
	deny := func() (Principal, error) { return Principal{}, ErrUnauthenticated }
	if i == nil || !key.valid() || key.Kind != webSessionKind || key.Owner != "system" {
		return deny()
	}
	var session webSession
	rev, digest, err := i.store.getWithDigest(ctx, key, &session)
	if err != nil || rev != 1 {
		return deny()
	}
	if session.Expires <= i.now().Unix() {
		_ = i.store.delete(ctx, key, rev)
		return deny()
	}
	p, b, err := i.webCurrent(ctx, key, session, false)
	if err != nil {
		return deny()
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if _, err := i.directoryGateway.resolve(ctx, p, b); err != nil {
		return deny()
	}
	p, _, err = i.webCurrent(ctx, key, session, checkOwner)
	if err != nil {
		return deny()
	}
	// Logout, expiry or a concurrent deletion during resolve wins.
	if rev, after, err := i.store.getWithDigest(ctx, key, &session); err != nil || rev != 1 || digest != after || i.now().Unix() >= session.Expires {
		return deny()
	}
	return p, nil
}

// Metadata lists also use this gate. A connection added after directory
// review or an imported file is not a personal, reviewed database source.
func (service *Service) webSourceAllowed(ctx context.Context, p Principal, source ID) error {
	var b Binding
	if _, err := service.Store.get(ctx, bindingKey(p, source), &b); err != nil || b.Datasource != source || !webReviewedBinding(p, b) {
		return ErrNotFound
	}
	if _, err := service.Identity.directoryGateway.resolve(ctx, p, b); err != nil {
		return ErrNotFound
	}
	return nil
}
