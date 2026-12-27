package chatbi

import (
	"context"
	"encoding/json"
	"github.com/stretchr/testify/require"
	"net/http"
	"strings"
	"testing"
)

func webDirectory(t *testing.T) (*Service, *directoryServer, http.Handler, string) {
	t.Helper()
	s, server := directoryService(t)
	ctx := context.Background()
	admin, rev, err := s.Store.User(ctx, "1")
	require.NoError(t, err)
	admin.Admin = true
	require.NoError(t, s.Store.put(ctx, userKey(admin.ID), admin, rev))
	_, token, err := s.Identity.Login(ctx, admin.Account, "Synthetic-password-1")
	require.NoError(t, err)
	handler, err := NewHandler(s, "test")
	require.NoError(t, err)
	directoryMember(t, s, "2", "1")
	server.set("2-1", "active", "b")
	return s, server, handler, token
}

type webDirectoryResult struct {
	User    DirectoryUserResult `json:"user"`
	Applied bool                `json:"applied"`
	Review  string              `json:"review"`
	Expires int64               `json:"expires_at"`
}

func webDirectoryCall(t *testing.T, h http.Handler, token, path, body string, want int) webDirectoryResult {
	t.Helper()
	w := accountRequest(t, h, "POST", "/api/v1/agentsql/directory/"+path, body, token)
	require.Equal(t, want, w.Code)
	for _, private := range []string{"member-", "private-agent-key", directoryTestCredential, "gateway-name", strings.Repeat("b", 64), "\"digest\""} {
		require.NotContains(t, w.Body.String(), private)
	}
	var reply struct {
		Data webDirectoryResult `json:"data"`
	}
	if want == 200 {
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &reply))
	}
	return reply.Data
}

func TestDirectoryWebReviewEnrollThenDisable(t *testing.T) {
	s, server, h, token := webDirectory(t)
	ctx := context.Background()
	get := func() User { u, _, err := s.Store.User(ctx, "2"); require.NoError(t, err); return u }
	preview := webDirectoryCall(t, h, token, "2/enroll/preview", "{}", 200)
	require.Equal(t, "enroll", preview.User.Action)
	require.NotEmpty(t, preview.Review)
	require.Positive(t, preview.Expires)
	require.Nil(t, get().GatewayIdentity)
	body := "{\"review\":\"" + preview.Review + "\"}"
	webDirectoryCall(t, h, token, "2/sync/apply", body, 409)
	done := webDirectoryCall(t, h, token, "2/enroll/apply", body, 200)
	require.True(t, done.Applied)
	require.Empty(t, done.Review)
	require.NotNil(t, get().GatewayIdentity)
	webDirectoryCall(t, h, token, "2/enroll/apply", body, 409)
	server.set("2-1", "disabled", "b")
	preview = webDirectoryCall(t, h, token, "2/sync/preview", "{}", 200)
	require.Equal(t, "disable", preview.User.Action)
	body = "{\"review\":\"" + preview.Review + "\"}"
	server.set("2-1", "error", "b")
	webDirectoryCall(t, h, token, "2/sync/apply", body, 409)
	require.Equal(t, 1, get().Status)
	server.set("2-1", "disabled", "b")
	done = webDirectoryCall(t, h, token, "2/sync/apply", body, 200)
	require.True(t, done.Applied)
	require.Zero(t, get().Status)
	server.set("2-1", "active", "b")
	after := webDirectoryCall(t, h, token, "2/enroll/preview", "{}", 200)
	require.Equal(t, "local_disabled", after.User.Action)
	require.Empty(t, after.Review)
	logs, err := s.Store.list(ctx, "management-audit", "system", "system")
	require.NoError(t, err)
	require.Len(t, logs, 2)
	for _, log := range logs {
		require.Contains(t, string(log), "\"actor\":\"1\"")
		require.Contains(t, string(log), "user.directory.")
	}
}

func TestDirectoryWebReviewBoundToActorAndCurrentState(t *testing.T) {
	s, server, h, token := webDirectory(t)
	ctx := context.Background()
	second := testUser(t, "3", "supervisor")
	second.Admin = true
	require.NoError(t, s.Store.CreateUser(ctx, second))
	_, other, err := s.Identity.Login(ctx, second.Account, "Synthetic-password-1")
	require.NoError(t, err)
	_, member, err := s.Identity.Login(ctx, "member-2", "Synthetic-password-1")
	require.NoError(t, err)
	webDirectoryCall(t, h, member, "2/enroll/preview", "{}", 401)
	webDirectoryCall(t, h, token, "2/enroll/apply", "{}", 422)
	webDirectoryCall(t, h, token, "2/enroll/apply", `{"review":"x","review":"y"}`, 422)
	webDirectoryCall(t, h, token, "2/enroll/preview", `{"role":"sales"}`, 422)
	webDirectoryCall(t, h, token, "1/enroll/preview", "{}", 422)
	webDirectoryCall(t, h, token, "3/enroll/preview", "{}", 404)
	p := webDirectoryCall(t, h, token, "2/enroll/preview", "{}", 200)
	body := "{\"review\":\"" + p.Review + "\"}"
	webDirectoryCall(t, h, other, "2/enroll/apply", body, 409)
	_, digest, _ := strings.Cut(p.Review, ".")
	webDirectoryCall(t, h, token, "2/enroll/apply", "{\"review\":\"1."+digest+"\"}", 409)
	_, err = s.SyncUsers(ctx, true, digest, "2")
	require.ErrorIs(t, err, ErrConflict)
	server.mu.Lock()
	server.hook = func() {
		u, r, err := s.Store.User(ctx, "1")
		if err == nil {
			u.Admin = false
			u.AuthRevision++
			err = s.Store.put(ctx, userKey("1"), u, r)
		}
		if err != nil {
			t.Error("cannot update admin")
		}
	}
	server.mu.Unlock()
	webDirectoryCall(t, h, token, "2/enroll/apply", body, 401)
	user, _, err := s.Store.User(ctx, "2")
	require.NoError(t, err)
	require.Nil(t, user.GatewayIdentity)
}

func TestDirectoryWebReviewManualCasesNeverOfferAction(t *testing.T) {
	s, server, h, token := webDirectory(t)
	check := func(reason string) {
		r := webDirectoryCall(t, h, token, "2/enroll/preview", "{}", 200)
		require.Equal(t, "review", r.User.Action)
		require.Equal(t, reason, r.User.Reason)
		require.Empty(t, r.Review)
	}
	server.set("2-1", "error", "b")
	check("source_unavailable")
	server.set("2-1", "active", "b")
	directoryMember(t, s, "3", "1")
	server.set("3-1", "active", "b")
	check("ambiguous_owner")
	server.set("3-1", "error", "b")
	check("source_unavailable")
	server.set("3-1", "active", "b")
	p, err := s.SyncUsers(context.Background(), true, "", "3")
	require.NoError(t, err)
	_, err = s.SyncUsers(context.Background(), true, p.Digest, "3")
	require.NoError(t, err)
	check("ambiguous_owner")
	dupe := testUser(t, "4", "another")
	dupe.Name = " Member-2 "
	require.NoError(t, s.Store.CreateUser(context.Background(), dupe))
	check("duplicate_name")
}
