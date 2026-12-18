package chatbi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func deviceRequest(t *testing.T, h http.Handler, token, method, path, body string, status int) string {
	t.Helper()
	r := httptest.NewRequest(method, "/api/v1/"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if token != "" {
		r.Header.Set("X-SQLBOT-TOKEN", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s %s status=%d want=%d", method, path, w.Code, status)
	}
	return w.Body.String()
}

func TestAndroidOnlyOwnSessionCanBeReportedLost(t *testing.T) {
	s, _, g, _, web := serviceFixture(t)
	h, err := NewHandler(s, "test")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	second := testUser(t, "2", "bob")
	if err := s.Store.CreateUser(ctx, second); err != nil {
		t.Fatal(err)
	}
	_, other, err := s.Identity.Login(ctx, "bob", "Synthetic-password-1")
	if err != nil {
		t.Fatal(err)
	}
	login := func(platform string) (string, string) {
		raw := deviceRequest(t, h, "", "POST", "agentsql/login", `{"username":"analyst","password":"Synthetic-password-1","device":"`+platform+`"}`, 200)
		var e struct {
			Data struct {
				Token string `json:"access_token"`
				ID    string `json:"device_session"`
			}
		}
		if json.Unmarshal([]byte(raw), &e) != nil || e.Data.Token == "" || len(e.Data.ID) != 32 {
			t.Fatal("expected mobile login receipt")
		}
		return e.Data.Token, e.Data.ID
	}
	deviceRequest(t, h, "", "POST", "agentsql/login", `{"username":"analyst","password":"Synthetic-password-1","device":"ios-test"}`, 422)
	a, id := login("ios")
	b, id2 := login("android")
	const path = "agentsql/me/devices"
	list := deviceRequest(t, h, web, "GET", path, "", 200)
	if !strings.Contains(list, `"platform":"ios"`) || !strings.Contains(list, `"platform":"android"`) || !strings.Contains(list, id) || !strings.Contains(list, id2) || strings.Contains(list, a) || strings.Contains(list, revokedKey(a).ID) || strings.Contains(list, "analyst") {
		t.Fatal("incomplete or over-broad device listing")
	}
	if strings.Contains(deviceRequest(t, h, other, "GET", path, "", 200), id) {
		t.Fatal("foreign device visible")
	}
	deviceRequest(t, h, other, "DELETE", path+"/"+id, "", 404)
	deviceRequest(t, h, a, "GET", "user/info", "", 200)
	deviceRequest(t, h, web, "DELETE", path+"/"+id, "", 200)
	deviceRequest(t, h, a, "GET", "user/info", "", 401)
	deviceRequest(t, h, web, "DELETE", path+"/"+id, "", 404)
	deviceRequest(t, h, b, "GET", "user/info", "", 200)
	deviceRequest(t, h, b, "POST", "login/logout", "{}", 200)
	list = deviceRequest(t, h, web, "GET", path, "", 200)
	if strings.Contains(list, id) || strings.Contains(list, id2) || g.queries != 0 {
		t.Fatal("stale device list or unexpected query")
	}
	deviceRequest(t, h, "", "POST", "agentsql/login", `{"device":"other"}`, 422)
}

func TestMobileAccessCheckIsBoundedAndRevalidates(t *testing.T) {
	s, p, g, _, token := serviceFixture(t)
	h, err := NewHandler(s, "test")
	if err != nil {
		t.Fatal(err)
	}
	const path = "agentsql/access-status/"
	for _, tc := range []struct {
		source string
		err    error
		state  string
	}{
		{"11", nil, "unbound"}, {"10", nil, "ready"}, {"10", ErrGatewaySourceDenied, "denied"},
		{"10", ErrGatewayIdentityUnavailable, "unavailable"}, {"10", errors.New("private-diagnostic"), "unavailable"},
	} {
		g.schemaErr = tc.err
		body := deviceRequest(t, h, token, "GET", path+tc.source, "", 200)
		if !strings.Contains(body, `"state":"`+tc.state+`"`) || strings.Contains(body, "fixture") || strings.Contains(body, "private") || strings.Contains(body, "orders") {
			t.Fatalf("unexpected projection %s", body)
		}
	}
	if g.queries != 0 || g.schemaCalls != 4 {
		t.Fatalf("queries=%d schema=%d", g.queries, g.schemaCalls)
	}
	g.schemaErr = nil
	g.afterSchema = func() {
		ctx := context.Background()
		var b Binding
		key := bindingKey(p, "10")
		rev, err := s.Store.get(ctx, key, &b)
		if err != nil {
			t.Fatal(err)
		}
		b.Name = "Changed"
		if err = s.Store.put(ctx, key, b, rev); err != nil {
			t.Fatal(err)
		}
	}
	deviceRequest(t, h, token, "GET", path+"10", "", 403)
	g.afterSchema = func() {
		if err := s.Identity.Logout(context.Background(), token); err != nil {
			t.Fatal(err)
		}
	}
	deviceRequest(t, h, token, "GET", path+"10", "", 401)
}
