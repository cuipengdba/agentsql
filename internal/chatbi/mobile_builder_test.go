package chatbi

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMobileBuilderOwnAuditedReferences(t *testing.T) {
	ctx := context.Background()
	s, p, g, _, tok := serviceFixture(t)
	h, err := NewHandler(s, "test")
	require.NoError(t, err)
	ch, err := s.Start(ctx, p, "10", "sales", 0)
	require.NoError(t, err)
	ask := func(q string) Record {
		a, e := s.Ask(ctx, p, ch.ID, q, func(ctx context.Context) error { return s.live(ctx, p) }, nil)
		require.NoError(t, e)
		return a
	}
	a, b := ask("sales"), ask("monthly sales")
	before := g.queries
	const target = "agentsql/mobile/screens"
	path := "agentsql/mobile/screen-sources/" + string(ch.ID)
	read := func() mobileSourceList {
		raw := deviceRequest(t, h, tok, "GET", path, "", 200)
		require.NotContains(t, raw, "SELECT")
		require.NotContains(t, raw, "fields")
		var v struct {
			Data mobileSourceList `json:"data"`
		}
		require.NoError(t, json.Unmarshal([]byte(raw), &v))
		return v.Data
	}
	list := read()
	require.Len(t, list.Items, 2)
	require.Equal(t, b.ID, list.Items[0].ID)
	key := strings.Repeat("d", 32)
	post := func(rev int64, id ID) string {
		data, e := json.Marshal(map[string]any{"name": "经营分析", "chat_id": ch.ID, "revision": rev, "request_id": key, "cards": []map[string]any{{"record_id": b.ID, "title": "月报"}, {"record_id": id, "title": "销售"}}})
		require.NoError(t, e)
		return string(data)
	}
	body := post(list.Revision, a.ID)
	require.NoError(t, s.Store.CreateUser(ctx, testUser(t, "2", "bob")))
	_, other, err := s.Identity.Login(ctx, "bob", "Synthetic-password-1")
	require.NoError(t, err)
	deviceRequest(t, h, other, "GET", path, "", 404)
	deviceRequest(t, h, other, "POST", target, body, 404)
	deviceRequest(t, h, tok, "POST", target, post(list.Revision, b.ID), 422)
	deviceRequest(t, h, tok, "POST", target, post(list.Revision, "29999"), 422)
	deviceRequest(t, h, tok, "POST", target, post(list.Revision-1, a.ID), 409)
	deviceRequest(t, h, tok, "POST", target, body, 200)
	deviceRequest(t, h, tok, "POST", target, body, 409)
	ds, err := s.Dashboards(ctx, p)
	require.NoError(t, err)
	require.Len(t, ds, 1)
	var item Dashboard
	_, err = s.Store.get(ctx, dashboardKey(p, ds[0].ID), &item)
	require.NoError(t, err)
	require.Equal(t, b.ID, item.Cards[0].RecordID)
	require.Equal(t, "销售", item.Cards[1].Title)
	blob, err := json.Marshal(item)
	require.NoError(t, err)
	for _, v := range []string{"SELECT", "audit_id", "fields", "\"data\"", "monthly sales"} {
		require.NotContains(t, string(blob), v)
	}
	require.Equal(t, before, g.queries)
	view, err := s.Dashboard(ctx, p, item.ID, true)
	require.NoError(t, err)
	require.Len(t, view.Results, 2)
	require.Equal(t, before+2, g.queries)
	raw, rev, err := s.chat(ctx, p, ch.ID)
	require.NoError(t, err)
	raw.Records[0].Data.AuditID = 0
	raw.Records[1].Data.Truncated = true
	require.NoError(t, s.Store.put(ctx, chatKey(p, ch.ID), raw, rev))
	require.Empty(t, read().Items)
	deviceRequest(t, h, tok, "POST", target, post(rev+1, a.ID), 422)
	item.ID = strings.Repeat("c", 32)
	require.ErrorIs(t, s.Store.insertMobileScreen(ctx, p, item, ch.ID, rev), ErrConflict)
	require.Equal(t, before+2, g.queries)
}
