package chatbi

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSupportReferenceLookupAndIsolation(t *testing.T) {
	ctx := context.Background()
	s, p, g, _, token := serviceFixture(t)
	login := func(id, ws string) string {
		u := testUser(t, id, "operator"+id)
		u.Admin = true
		u.Workspace = ID(ws)
		u.Memberships[0].Workspace = ID(ws)
		require.NoError(t, s.Store.CreateUser(ctx, u))
		_, key, err := s.Identity.Login(ctx, u.Account, "Synthetic-password-1")
		require.NoError(t, err)
		return key
	}
	admin := login("2", "1")
	other := login("3", "2")
	h, err := NewHandler(s, "test")
	require.NoError(t, err)
	issue := func(deny bool) string {
		chat, err := s.Start(ctx, p, "10", "secret user input", 0)
		require.NoError(t, err)
		if deny {
			g.schemaErr = ErrGatewaySourceDenied
		}
		r := httptest.NewRequest("POST", "/api/v1/chat/question", strings.NewReader(`{"chat_id":"`+string(chat.ID)+`","question":"sensitive text"}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-SQLBOT-TOKEN", "Bearer "+token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		ref := w.Header().Get("X-AgentSQL-Reference")
		require.NotEmpty(t, ref)
		return `{"reference":"` + ref + `"}`
	}
	lookup := func(key, body string, code int) string {
		return deviceRequest(t, h, key, "POST", "agentsql/support/lookup", body, code)
	}
	first := issue(false)
	require.Equal(t, 1, g.queries)
	second := issue(true)
	require.NotEqual(t, first, second)
	lookup(token, first, 404)
	lookup(other, first, 404)
	lookup(admin, `{"reference":"LOCAL-1234"}`, 422)
	a := lookup(admin, first, 200)
	require.Contains(t, a, `"category":"completed"`)
	require.Contains(t, a, `"stage":"controlled_query"`)
	require.Contains(t, a, `"stage":"model"`)
	require.Contains(t, a, `"stage":"delivery"`)
	require.NotContains(t, a, `"audit_id"`)
	b := lookup(admin, second, 200)
	require.Contains(t, b, `"category":"access_denied"`)
	require.NotContains(t, b, `"stage":"controlled_query"`)
	for _, private := range []string{"sensitive text", "secret user input", "fixture", "http://", "sales", "SELECT", "analyst", token} {
		require.NotContains(t, a+b, private)
	}
	audits, err := s.Store.list(ctx, "management-audit", "system", "system")
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(audits), 3)
	require.Equal(t, 1, g.queries)
	var disabled int
	s.supportDays = &disabled
	lookup(admin, first, 404)
	require.NoError(t, s.Store.pruneSupport(ctx, 0))
	s.supportDays = nil
	lookup(admin, first, 404)
}
func TestSupportRetentionAndReadAudit(t *testing.T) {
	ctx := context.Background()
	s, _, _, _, _ := serviceFixture(t)
	for i, days := range []int{4, 1} {
		summary := supportSummary{Reference: ID([]string{"30", "31"}[i]), Started: time.Now().Add(-time.Duration(days) * 24 * time.Hour)}
		require.NoError(t, s.Store.saveSupport(ctx, "1", summary, 7*24*time.Hour))
	}
	require.NoError(t, s.Store.pruneSupport(ctx, 48*time.Hour))
	var stored supportSummary
	_, err := s.Store.get(ctx, supportObject("1", "30"), &stored)
	require.ErrorIs(t, err, ErrNotFound)
	_, err = s.Store.get(ctx, supportObject("1", "31"), &stored)
	require.NoError(t, err)
	require.Equal(t, ID("31"), stored.Reference)
}
