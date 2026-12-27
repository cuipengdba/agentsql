package chatbi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func webSyntheticValue(v byte) string {
	return base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{v}, 32))
}

type webSyntheticGateway struct {
	t                                *testing.T
	subject, status, proof, returned string
	redirect, offline                bool
	exchanges, tickets, checks       int
	sources                          []string
	afterResolve                     func()
}

func (g *webSyntheticGateway) RoundTrip(r *http.Request) (*http.Response, error) {
	defer r.Body.Close()
	t := g.t
	require.Equal(t, http.MethodPost, r.Method)
	require.Equal(t, "https", r.URL.Scheme)
	require.Equal(t, "gw.example.org", r.URL.Host)
	require.Empty(t, r.URL.RawQuery)
	require.Equal(t, "application/json", r.Header.Get("Content-Type"))
	var fields map[string]string
	require.NoError(t, json.NewDecoder(r.Body).Decode(&fields))
	if g.offline {
		return nil, ErrUnavailable
	}
	out := func(data any) (*http.Response, error) {
		raw, err := json.Marshal(map[string]any{"code": 0, "msg": "ok", "data": data})
		require.NoError(t, err)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(raw)), Header: http.Header{}}, nil
	}
	if r.URL.Path == "/api/v1/auth/oidc/web-qa/exchange" {
		g.exchanges++
		require.Empty(t, r.Header.Get("Authorization"))
		require.Equal(t, map[string]string{"client_id": "qa", "code": webSyntheticValue(1), "code_verifier": webSyntheticValue(2), "state": webSyntheticValue(3)}, fields)
		if g.redirect {
			return &http.Response{StatusCode: 307, Header: http.Header{"Location": []string{"https://other.example.org/ignored"}}, Body: http.NoBody}, nil
		}
		return out(map[string]string{"subject": g.subject, "web_oidc_ticket": webSyntheticValue(4)})
	}
	require.Equal(t, "Bearer "+directoryTestCredential, r.Header.Get("Authorization"))
	require.Equal(t, "28", fields["sqlbot_user_id"])
	require.Equal(t, "1", fields["workspace_id"])
	id := fields["binding_id"]
	if r.URL.Path == "/api/v1/integrations/sqlbot/identity-status" {
		require.Len(t, fields, 5)
		require.Len(t, fields["challenge"], 32)
		return out(directoryStatus{Status: g.status, Subject: g.subject, Revision: 2, Challenge: fields["challenge"]})
	}
	require.Equal(t, "/api/v1/integrations/sqlbot/resolve", r.URL.Path)
	require.Len(t, fields, 6)
	require.Equal(t, g.subject, fields["expected_subject"])
	require.NotContains(t, fields, "mobile_oidc_proof")
	require.NotContains(t, fields, "mobile_oidc_code")
	if _, ok := fields["web_oidc_ticket"]; ok {
		require.Equal(t, webSyntheticValue(4), fields["web_oidc_ticket"])
		require.NotContains(t, fields, "web_oidc_proof")
		require.Equal(t, "28-1", id)
		g.tickets++
	} else {
		g.checks++
		require.Equal(t, g.proof, fields["web_oidc_proof"])
		g.sources = append(g.sources, id)
	}
	if f := g.afterResolve; f != nil {
		g.afterResolve = nil
		f()
	}
	if g.status != "active" {
		return &http.Response{StatusCode: 403, Body: http.NoBody}, nil
	}
	dialect := "pg"
	if id == "28-mysql" {
		dialect = "mysql"
	}
	return out(resolvedBinding{ID: id, WebProof: g.returned, Revision: 2, Agent: "sales", Datasource: "statistics", Schema: "db", Dialect: dialect, Token: "SQB1.synthetic", Expires: time.Now().Add(time.Minute)})
}

func webIdentityFixture(t *testing.T) (*Service, *webSyntheticGateway) {
	t.Helper()
	ctx := t.Context()
	s, _, _, _, _ := serviceFixture(t)
	g := &webSyntheticGateway{t: t, subject: strings.Repeat("b", 64), status: "active", proof: webSyntheticValue(5), returned: webSyntheticValue(5)}
	i := s.Identity
	i.directoryGateway = &ControlledGateway{Endpoint: "https://gw.example.org/mcp", Transport: g}
	i.webOIDCCallback = "https://qa.example.org/sso/callback"
	i.webOIDCClientID = "qa"
	s.Gateway = i.directoryGateway
	u := directoryMember(t, s, "28", "1", "2")
	p := Principal{User: u, Workspace: "1"}
	var extra Binding
	_, err := s.Store.get(ctx, bindingKey(p, "10"), &extra)
	require.NoError(t, err)
	extra.Datasource, extra.Dialect, extra.BindingID = "11", "mysql", "28-mysql"
	require.NoError(t, s.Store.put(ctx, bindingKey(p, "11"), extra, 0))
	extra.Datasource, extra.BindingID = "12", "unreviewed"
	require.NoError(t, s.Store.put(ctx, bindingKey(p, "12"), extra, 0))
	extra.Datasource, extra.Dialect, extra.Type, extra.ManagedFileID = "13", "pg", "excel", "file"
	require.NoError(t, s.Store.put(ctx, bindingKey(p, "13"), extra, 0))
	u.GatewayIdentity = &directoryLink{Subject: g.subject, Anchors: []directoryAnchor{{"2", "10", "28-2"}, {"1", "10", "28-1"}, {"1", "11", "28-mysql"}}}
	u.AuthRevision++
	require.NoError(t, s.Store.put(ctx, userKey(u.ID), u, 1))
	return s, g
}

func webSyntheticLogin(ctx context.Context, i *Identity) (User, string, error) {
	return i.LoginWebOIDC(ctx, "qa", webSyntheticValue(1), webSyntheticValue(2), webSyntheticValue(3))
}

func TestWebOIDCReviewedPersonalConnectionsAndLocalLogout(t *testing.T) {
	s, g := webIdentityFixture(t)
	i, ctx := s.Identity, t.Context()
	user, token, err := webSyntheticLogin(ctx, i)
	require.NoError(t, err)
	require.Equal(t, ID("28"), user.ID)
	require.Len(t, token, 47)
	require.True(t, strings.HasPrefix(token, webSessionPrefix))
	require.NotContains(t, token, g.proof)
	key := webSessionKey(token)
	var ciphertext []byte
	require.NoError(t, s.Store.db.QueryRowContext(ctx, `SELECT body FROM chatbi_objects WHERE kind=? AND id=?`, webSessionKind, key.ID).Scan(&ciphertext))
	for _, sensitive := range []string{token, g.subject, g.proof, webSyntheticValue(4)} {
		require.NotContains(t, string(ciphertext), sensitive)
	}
	// Another identity object can use the same encrypted store and configuration.
	second := testIdentity(t, s.Store)
	second.webOIDCClientID, second.webOIDCCallback, second.directoryGateway = i.webOIDCClientID, i.webOIDCCallback, i.directoryGateway
	p, err := second.Verify(ctx, token)
	require.NoError(t, err)
	require.Equal(t, ID("1"), p.Workspace)
	raw, err := json.Marshal(p)
	require.NoError(t, err)
	require.NotContains(t, string(raw), g.proof)
	require.NotContains(t, string(raw), token)
	for _, source := range []ID{"10", "11"} {
		b, err := s.binding(ctx, p, source)
		require.NoError(t, err)
		_, err = i.directoryGateway.resolve(ctx, p, b)
		require.NoError(t, err)
	}
	require.Contains(t, g.sources, "28-1")
	require.Contains(t, g.sources, "28-mysql")
	for _, source := range []ID{"12", "13"} {
		require.ErrorIs(t, s.embeddedSourceAllowed(ctx, p, source), ErrNotFound)
		_, err = s.binding(ctx, p, source)
		require.ErrorIs(t, err, ErrNotFound)
	}
	require.NotContains(t, g.sources, "unreviewed")
	require.Equal(t, 1, g.exchanges)
	require.Equal(t, 1, g.tickets)
	require.Greater(t, g.checks, 1)
	wrong := p
	wrong.Workspace = "2"
	require.ErrorIs(t, s.live(ctx, wrong), ErrUnauthenticated)
	g.offline = true
	_, err = i.Verify(ctx, token)
	require.ErrorIs(t, err, ErrUnauthenticated)
	require.NoError(t, i.Logout(ctx, token))
	require.NoError(t, i.Logout(ctx, token))
	g.offline = false
	_, err = second.Verify(ctx, token)
	require.ErrorIs(t, err, ErrUnauthenticated)
	require.ErrorIs(t, s.live(ctx, p), ErrUnauthenticated)
	_, err = s.Store.get(ctx, key, &webSession{})
	require.ErrorIs(t, err, ErrNotFound)
}

func TestWebOIDCRequiresUniqueReviewedMember(t *testing.T) {
	for _, mode := range []string{"missing", "ambiguous", "suspended", "membership", "admin", "external", "mobile-only", "different-subject", "disabled", "redirect", "empty-proof", "invalid-proof", "wrong-anchor"} {
		t.Run(mode, func(t *testing.T) {
			s, g := webIdentityFixture(t)
			ctx := t.Context()
			u, rev, err := s.Store.User(ctx, "28")
			require.NoError(t, err)
			switch mode {
			case "missing":
				u.GatewayIdentity = nil
			case "ambiguous":
				other := directoryMember(t, s, "29", "1")
				other.Status = 0
				other.GatewayIdentity = u.GatewayIdentity
				require.NoError(t, s.Store.put(ctx, userKey(other.ID), other, 1))
			case "suspended":
				u.Status = 0
			case "membership":
				u.Memberships = []Membership{{Workspace: "2"}}
			case "admin":
				u.Admin = true
			case "external":
				u.Origin = 1
			case "mobile-only":
				s.Identity.mobileAnchors = map[ID]ID{u.ID: "10"}
			case "different-subject":
				g.subject = strings.Repeat("c", 64)
			case "disabled":
				g.status = "disabled"
			case "redirect":
				g.redirect = true
			case "empty-proof":
				g.returned = ""
			case "invalid-proof":
				g.returned = strings.Repeat("x", 4097)
			case "wrong-anchor":
				u.GatewayIdentity.Anchors = []directoryAnchor{{"1", "10", "stale"}}
			}
			require.NoError(t, s.Store.put(ctx, userKey(u.ID), u, rev))
			_, token, err := webSyntheticLogin(ctx, s.Identity)
			require.Error(t, err)
			require.Empty(t, token)
			require.Equal(t, 1, g.exchanges)
			if mode != "empty-proof" && mode != "invalid-proof" {
				require.Zero(t, g.tickets)
			}
		})
	}
}

func TestWebOIDCRechecksConfigAndRevocation(t *testing.T) {
	s, g := webIdentityFixture(t)
	i, ctx := s.Identity, t.Context()
	now := time.Now()
	i.now = func() time.Time { return now }
	_, token, err := webSyntheticLogin(ctx, i)
	require.NoError(t, err)
	check := func() {
		_, err := i.Verify(ctx, token)
		require.ErrorIs(t, err, ErrUnauthenticated)
	}
	for _, v := range []struct {
		config *string
		to     string
	}{
		{&i.webOIDCClientID, ""}, {&i.webOIDCClientID, "other"}, {&i.webOIDCCallback, "https://qa.other.example.org/sso/callback"}, {&i.directoryGateway.Endpoint, "https://gw2.example.org/mcp"}, {&i.directoryGateway.Endpoint, "http://localhost/mcp"},
	} {
		orig := *v.config
		*v.config = v.to
		check()
		*v.config = orig
	}
	require.Zero(t, g.checks)
	g.returned = webSyntheticValue(9)
	check()
	g.returned = g.proof
	g.status = "disabled"
	check()
	g.status = "active"
	_, err = i.Verify(ctx, token)
	require.NoError(t, err)
	now = now.Add(30 * time.Minute)
	check()
	_, err = s.Store.get(ctx, webSessionKey(token), &webSession{})
	require.ErrorIs(t, err, ErrNotFound)
	_, token, err = webSyntheticLogin(ctx, i)
	require.NoError(t, err)
	require.NoError(t, s.Store.put(ctx, workspaceSelectionKey(token), ID("2"), 0))
	check()
	_, token, err = webSyntheticLogin(ctx, i)
	require.NoError(t, err)
	require.NoError(t, i.revokeDigest(ctx, revokedKey(token).ID))
	check()
}

func TestWebOIDCChangesInFlight(t *testing.T) {
	for _, scenario := range []string{"login-suspension", "logout", "replace-binding", "duplicate", "revoke-membership"} {
		t.Run(scenario, func(t *testing.T) {
			s, g := webIdentityFixture(t)
			i, ctx := s.Identity, t.Context()
			var token string
			var err error
			if scenario != "login-suspension" {
				_, token, err = webSyntheticLogin(ctx, i)
				require.NoError(t, err)
			}
			g.afterResolve = func() {
				u, rev, err := s.Store.User(ctx, "28")
				require.NoError(t, err)
				switch scenario {
				case "logout":
					require.NoError(t, i.Logout(ctx, token))
				case "replace-binding":
					key := bindingKey(Principal{User: u, Workspace: u.Workspace}, "10")
					var b Binding
					v, err := s.Store.get(ctx, key, &b)
					require.NoError(t, err)
					require.NoError(t, s.Store.delete(ctx, key, v))
					require.NoError(t, s.Store.put(ctx, key, b, 0))
				case "duplicate":
					other := directoryMember(t, s, "29", "1")
					other.GatewayIdentity = u.GatewayIdentity
					require.NoError(t, s.Store.put(ctx, userKey(other.ID), other, 1))
				default:
					if scenario == "login-suspension" {
						u.Status = 0
					} else {
						u.Memberships = nil
					}
					require.NoError(t, s.Store.put(ctx, userKey(u.ID), u, rev))
				}
			}
			if scenario == "login-suspension" {
				_, token, err = webSyntheticLogin(ctx, i)
				require.Empty(t, token)
			} else {
				_, err = i.Verify(ctx, token)
			}
			require.ErrorIs(t, err, ErrUnauthenticated)
			require.Nil(t, g.afterResolve)
		})
	}
}
