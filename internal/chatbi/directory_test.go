package chatbi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type directoryServer struct {
	mu     sync.Mutex
	state  map[string]string
	people map[string]string
	hook   func()
}

const directoryTestCredential = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func (server *directoryServer) set(id, status, subject string) {
	server.mu.Lock()
	defer server.mu.Unlock()
	server.state[id] = status
	server.people[id] = strings.Repeat(subject, 64)
}

func directoryService(t *testing.T) (*Service, *directoryServer) {
	t.Helper()
	service, _, _, _, _ := serviceFixture(t)
	server := &directoryServer{state: map[string]string{}, people: map[string]string{}}
	gateway := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var args map[string]string
		if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&args) != nil ||
			r.Header.Get("Authorization") != "Bearer "+directoryTestCredential || args["datasource_name"] != "gateway-name" ||
			args["sqlbot_user_id"] == "1" || args["workspace_id"] == "" {
			w.WriteHeader(403)
			return
		}
		id := args["binding_id"]
		server.mu.Lock()
		status, subject, hook := server.state[id], server.people[id], server.hook
		server.hook = nil
		server.mu.Unlock()
		if hook != nil {
			hook()
		}
		if r.URL.Path == "/api/v1/integrations/sqlbot/resolve" {
			if args["expected_subject"] != subject || status != "active" ||
				(args["mobile_oidc_code"] != strings.Repeat("A", 43) && args["mobile_oidc_proof"] != "proof") {
				w.WriteHeader(403)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": resolvedBinding{ID: id, Revision: 1, Agent: "a", Datasource: "sales", Schema: "public", Dialect: "pg", Token: "SQB1.synthetic", Expires: time.Now().Add(time.Minute), MobileProof: "proof"}})
			return
		}
		if r.URL.Path != "/api/v1/integrations/sqlbot/identity-status" || len(args) != 5 || len(args["challenge"]) != 32 {
			w.WriteHeader(400)
			return
		}
		result := directoryStatus{Subject: subject, Revision: 1, Challenge: args["challenge"], Status: status}
		switch status {
		case "error":
			w.WriteHeader(503)
			return
		case "denied":
			w.WriteHeader(403)
			return
		case "rotated":
			w.WriteHeader(401)
			return
		case "redirect":
			http.Redirect(w, r, "/ignored", http.StatusTemporaryRedirect)
			return
		case "replay":
			result.Status = "disabled"
			result.Challenge = strings.Repeat("0", 32)
		case "malformed":
			_, _ = w.Write([]byte(`{"code":0,"data":{"status":"disabled"}}`))
			return
		case "ambiguous":
			_, _ = w.Write([]byte(`{"code":0,"data":{"status":"active","status":"disabled","revision":3,"challenge":"` + args["challenge"] + `","subject":"` + subject + `"}}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": result})
	}))
	t.Cleanup(gateway.Close)
	g := &ControlledGateway{Endpoint: gateway.URL + "/mcp", Transport: gateway.Client().Transport}
	service.Gateway = g
	service.Identity.directoryGateway = g
	service.Identity.mobileGateway = g
	return service, server
}

func directoryMember(t *testing.T, service *Service, id ID, workspaces ...ID) User {
	t.Helper()
	ctx := context.Background()
	user := testUser(t, string(id), "member-"+string(id))
	user.AllowLegacyTokens = true
	for _, workspace := range workspaces {
		if workspace != "1" {
			user.Memberships = append(user.Memberships, Membership{Workspace: workspace, Name: "Other"})
		}
		binding := Binding{User: id, Workspace: workspace, Datasource: "10", Dialect: "pg", Name: "local-name", ResolveName: "gateway-name",
			BindingID: string(id) + "-" + string(workspace), ConnectorToken: directoryTestCredential, AgentKey: "private-agent-key"}
		require.NoError(t, service.Store.put(ctx, bindingKey(Principal{User: user, Workspace: workspace}, "10"), binding, 0))
	}
	require.NoError(t, service.Store.CreateUser(ctx, user))
	return user
}

func directoryCommit(t *testing.T, s *Service, enroll bool, n int) DirectoryReport {
	t.Helper()
	ctx := context.Background()
	plan, err := s.SyncUsers(ctx, enroll, "")
	require.NoError(t, err)
	require.Equal(t, n, plan.Changes)
	require.Len(t, plan.Digest, 64)
	raw, err := json.Marshal(plan)
	require.NoError(t, err)
	for _, private := range []string{directoryTestCredential, "private-agent-key", "gateway-name", "member-", strings.Repeat("b", 64)} {
		require.NotContains(t, string(raw), private)
	}
	applied, err := s.SyncUsers(ctx, enroll, plan.Digest)
	require.NoError(t, err)
	require.True(t, applied.Applied)
	_, err = s.SyncUsers(ctx, enroll, plan.Digest)
	require.ErrorIs(t, err, ErrConflict)
	return applied
}

func TestDirectoryChecksPasswordSessionAPIKeyEmbeddedAndMobile(t *testing.T) {
	ctx := context.Background()
	s, server := directoryService(t)
	user := directoryMember(t, s, "2", "1")
	server.set("2-1", "active", "b")
	directoryCommit(t, s, true, 1)
	_, token, err := s.Identity.Login(ctx, user.Account, "Synthetic-password-1")
	require.NoError(t, err)
	p, err := s.Identity.Verify(ctx, token)
	require.NoError(t, err)
	require.NoError(t, s.live(ctx, p))
	keyID, err := s.Store.CreateAccountAPIKey(ctx, p)
	require.NoError(t, err)
	var key AccountAPIKey
	_, err = s.Store.get(ctx, apiKeyObject(keyID, user.ID), &key)
	require.NoError(t, err)
	ask := signedAskToken(t, key, time.Now().Add(time.Hour).Unix())
	_, err = s.Identity.VerifyAsk(ctx, ask)
	require.NoError(t, err)
	app := AssistantApplication{ID: "12", Workspace: "1", Type: 4, Enabled: true, AppSecret: strings.Repeat("x", 32)}
	require.NoError(t, s.Store.put(ctx, assistantKey(app.Workspace, app.ID), app, 0))
	embedded := signedEmbeddedFixture(t, app.AppSecret, map[string]any{"account": user.Account, "embeddedId": app.ID, "exp": time.Now().Add(time.Hour).Unix()})
	_, err = s.Identity.VerifyEmbedded(ctx, embedded)
	require.NoError(t, err)
	server.set("2-1", "disabled", "b")
	_, _, err = s.Identity.Login(ctx, user.Account, "Synthetic-password-1")
	require.ErrorIs(t, err, ErrUnauthenticated)
	_, err = s.Identity.Verify(ctx, token)
	require.ErrorIs(t, err, ErrUnauthenticated)
	_, err = s.Identity.VerifyAsk(ctx, ask)
	require.ErrorIs(t, err, ErrUnauthenticated)
	_, err = s.Identity.VerifyEmbedded(ctx, embedded)
	require.ErrorIs(t, err, ErrUnauthenticated)
	require.ErrorIs(t, s.live(ctx, p), ErrUnauthenticated)
	require.ErrorIs(t, s.Identity.ChangePasswordByAccount(ctx, user.Account, "Synthetic-password-1", "Synthetic-replacement-2", ""), ErrUnauthenticated)
	server.set("2-1", "active", "b")
	// Key and app checks must remain valid through the online call.
	server.mu.Lock()
	server.hook = func() {
		disabled := false
		if err := s.Store.ChangeAccountAPIKey(ctx, p, keyID, &disabled); err != nil {
			t.Error(err)
		}
	}
	server.mu.Unlock()
	_, err = s.Identity.VerifyAsk(ctx, ask)
	require.ErrorIs(t, err, ErrUnauthenticated)
	server.mu.Lock()
	server.hook = func() {
		app.Enabled = false
		if err := s.Store.put(ctx, assistantKey(app.Workspace, app.ID), app, 1); err != nil {
			t.Error(err)
		}
	}
	server.mu.Unlock()
	_, err = s.Identity.VerifyEmbedded(ctx, embedded)
	require.ErrorIs(t, err, ErrUnauthenticated)
	s.Identity.mobileAnchors = map[ID]ID{user.ID: "10"}
	_, _, err = s.Identity.Login(ctx, user.Account, "Synthetic-password-1")
	require.ErrorIs(t, err, ErrUnauthenticated)
	_, mobile, err := s.Identity.loginMobile(ctx, user.Account, strings.Repeat("A", 43))
	require.NoError(t, err)
	_, err = s.Identity.Verify(ctx, mobile)
	require.NoError(t, err)
	server.set("2-1", "disabled", "b")
	_, err = s.Identity.Verify(ctx, mobile)
	require.ErrorIs(t, err, ErrUnauthenticated)
}

func TestDirectoryNeverConvertsErrorsOrRetargetingIntoSuspensions(t *testing.T) {
	ctx := context.Background()
	s, server := directoryService(t)
	u := directoryMember(t, s, "2", "1")
	server.set("2-1", "active", "a")
	directoryCommit(t, s, true, 1)
	_, token, err := s.Identity.Login(ctx, u.Account, "Synthetic-password-1")
	require.NoError(t, err)
	for _, state := range []string{"error", "denied", "rotated", "redirect", "malformed", "ambiguous", "replay", "inconsistent", "active", "disabled"} {
		subject := "a"
		if state == "active" || state == "disabled" {
			subject = "b"
		}
		server.set("2-1", state, subject)
		_, err = s.Identity.Verify(ctx, token)
		require.ErrorIs(t, err, ErrUnauthenticated, state)
		for _, enroll := range []bool{true, false} {
			report, err := s.SyncUsers(ctx, enroll, "")
			require.NoError(t, err)
			require.Equal(t, 1, report.Review, state)
			require.Zero(t, report.Changes)
			require.Empty(t, report.Digest)
		}
	}
	current, _, err := s.Store.User(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, 1, current.Status)
	require.Equal(t, strings.Repeat("a", 64), current.GatewayIdentity.Subject)
	s.Identity.directoryGateway.Endpoint = "http://127.0.0.1/mcp"
	_, err = s.SyncUsers(ctx, false, "")
	require.Error(t, err)
	_, err = s.Identity.Verify(ctx, token)
	require.ErrorIs(t, err, ErrUnauthenticated)
}

func TestDirectoryMultipleWorkspacesDuplicateOwnersAndProtectedAccounts(t *testing.T) {
	ctx := context.Background()
	s, server := directoryService(t)
	a := testUser(t, "12", "operator")
	a.Admin = true
	require.NoError(t, s.Store.CreateUser(ctx, a))
	u := directoryMember(t, s, "2", "1", "2")
	directoryMember(t, s, "3", "1")
	directoryMember(t, s, "4", "1")
	directoryMember(t, s, "5", "1", "2")
	for _, id := range []string{"2-1", "2-2"} {
		server.set(id, "active", "a")
	}
	for _, id := range []string{"3-1", "4-1"} {
		server.set(id, "active", "b")
	}
	server.set("5-1", "active", "c")
	server.set("5-2", "active", "d")
	plan := directoryCommit(t, s, true, 1)
	require.Equal(t, 3, plan.Review)
	require.Len(t, plan.Users, 4)
	server.set("2-1", "denied", "a")
	_, token, err := s.Identity.Login(ctx, u.Account, "Synthetic-password-1")
	require.NoError(t, err)
	_, err = s.Identity.Verify(ctx, token)
	require.NoError(t, err)
	server.set("2-2", "disabled", "a")
	review, err := s.SyncUsers(ctx, false, "")
	require.NoError(t, err)
	require.Equal(t, 1, review.Review)
	require.Zero(t, review.Changes)
	server.set("2-1", "active", "a")
	review, err = s.SyncUsers(ctx, false, "")
	require.NoError(t, err)
	require.Equal(t, 1, review.Review)
	require.NoError(t, s.Store.RevokeBinding(ctx, "1", u.ID, "10", "2-1"))
	review, err = s.SyncUsers(ctx, false, "")
	require.NoError(t, err)
	require.Zero(t, review.Changes)
	user, _, err := s.Store.User(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, 1, user.Status)
	server.set("2-2", "active", "a")
	directoryCommit(t, s, true, 1)
	_, err = s.Identity.Verify(ctx, token)
	require.ErrorIs(t, err, ErrUnauthenticated)
}

func TestDirectoryConfirmationRaceAndAtomicAudit(t *testing.T) {
	ctx := context.Background()
	s, server := directoryService(t)
	u := directoryMember(t, s, "2", "1")
	directoryMember(t, s, "3", "1")
	server.set("2-1", "active", "a")
	server.set("3-1", "active", "b")
	directoryCommit(t, s, true, 2)
	_, old, err := s.Identity.Login(ctx, u.Account, "Synthetic-password-1")
	require.NoError(t, err)
	server.set("2-1", "disabled", "a")
	server.set("3-1", "disabled", "b")
	plan, err := s.SyncUsers(ctx, false, "")
	require.NoError(t, err)
	server.set("3-1", "active", "b")
	_, err = s.SyncUsers(ctx, false, plan.Digest)
	require.ErrorIs(t, err, ErrConflict)
	server.set("3-1", "disabled", "b")
	server.mu.Lock()
	server.hook = func() {
		user, rev, err := s.Store.User(ctx, u.ID)
		if err != nil {
			t.Error(err)
			return
		}
		user.Name = "edited"
		if err := s.Store.put(ctx, userKey(u.ID), user, rev); err != nil {
			t.Error(err)
		}
	}
	server.mu.Unlock()
	_, err = s.SyncUsers(ctx, false, plan.Digest)
	require.ErrorIs(t, err, ErrConflict)
	plan, err = s.SyncUsers(ctx, false, "")
	require.NoError(t, err)
	_, err = s.Store.db.ExecContext(ctx, `CREATE TRIGGER fail_directory_audit BEFORE INSERT ON chatbi_objects WHEN NEW.kind='management-audit' BEGIN SELECT RAISE(ABORT,'test'); END`)
	require.NoError(t, err)
	_, err = s.SyncUsers(ctx, false, plan.Digest)
	require.ErrorIs(t, err, ErrUnavailable)
	for _, id := range []ID{"2", "3"} {
		current, _, err := s.Store.User(ctx, id)
		require.NoError(t, err)
		require.Equal(t, 1, current.Status)
	}
	_, err = s.Store.db.ExecContext(ctx, "DROP TRIGGER fail_directory_audit")
	require.NoError(t, err)
	directoryCommit(t, s, false, 2)
	events, err := s.Store.list(ctx, "management-audit", "system", "system")
	require.NoError(t, err)
	require.Len(t, events, 4)
	for _, raw := range events {
		require.Contains(t, string(raw), "user.directory.")
		require.NotContains(t, string(raw), directoryTestCredential)
	}
	server.set("2-1", "active", "a")
	_, err = s.Identity.Verify(ctx, old)
	require.ErrorIs(t, err, ErrUnauthenticated)
	user, _, err := s.Store.User(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, 0, user.Status)
	require.Equal(t, "edited", user.Name)
}
