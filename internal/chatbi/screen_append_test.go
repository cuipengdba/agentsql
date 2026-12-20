package chatbi

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func (f knowledgeFixture) screenCall(t *testing.T, token, method, path string, value any, want int) json.RawMessage {
	t.Helper()
	body, err := json.Marshal(value)
	require.NoError(t, err)
	r := accountRequest(t, f.handler, method, "/api/v1/agentsql/"+path, string(body), token)
	require.Equal(t, want, r.Code, r.Body.String())
	if want != 200 {
		return nil
	}
	var response struct {
		Data json.RawMessage `json:"data"`
	}
	require.NoError(t, json.Unmarshal(r.Body.Bytes(), &response))
	return response.Data
}

func screenInput(id ID) screenCardInput {
	return screenCardInput{Kind: "table", Title: "Revenue", RecordID: id, Span: 1}
}

func (f knowledgeFixture) firstScreen(t *testing.T, id ID) Dashboard {
	t.Helper()
	out := f.screenCall(t, f.member, "POST", "appendable-dashboards", screenAppendInput{Name: "Sales", Cards: []screenCardInput{screenInput(id)}}, 200)
	require.NotContains(t, string(out), "SELECT")
	require.NotContains(t, string(out), `"results"`)
	var d Dashboard
	require.NoError(t, json.Unmarshal(out, &d))
	require.True(t, mobileScreenLayout(d))
	require.EqualValues(t, 1, d.Revision)
	require.Len(t, d.Cards, 1)
	return d
}

func TestScreenAppendFirstScreenAndRevision(t *testing.T) {
	f := newKnowledgeFixture(t)
	ctx := t.Context()
	only := f.screenCall(t, f.member, "GET", "appendable-dashboards", nil, 200)
	require.JSONEq(t, "[]", string(only))
	chat := f.start(t, "")
	first, err := f.ask(ctx, chat)
	require.NoError(t, err)
	board := f.firstScreen(t, first.ID)
	available := f.screenCall(t, f.member, "GET", "appendable-dashboards", nil, 200)
	require.Contains(t, string(available), board.ID)
	require.NotContains(t, string(available), "SELECT")
	b, err := f.ask(ctx, chat)
	require.NoError(t, err)
	path := "dashboards/" + board.ID + "/append"
	req := screenAppendInput{Revision: 1, Cards: []screenCardInput{screenInput(b.ID)}}
	f.screenCall(t, f.admin, "POST", path, req, 404)
	f.screenCall(t, f.member, "POST", path, map[string]any{"revision": 1, "cards": []any{map[string]any{"sql": "SELECT 1", "record_id": b.ID}}}, 422)
	out := f.screenCall(t, f.member, "POST", path, req, 200)
	var updated Dashboard
	require.NoError(t, json.Unmarshal(out, &updated))
	require.Len(t, updated.Cards, 2)
	require.Equal(t, board.Cards[0], updated.Cards[0])
	require.Equal(t, b.ID, updated.Cards[1].RecordID)
	require.EqualValues(t, 2, updated.Revision)
	f.screenCall(t, f.member, "POST", path, req, 409)
	req.Revision = 2
	f.screenCall(t, f.member, "POST", path, req, 422)
	req.Cards = make([]screenCardInput, 5)
	f.screenCall(t, f.member, "POST", path, req, 422)
	current, err := f.service.Dashboard(ctx, f.p, board.ID, true)
	require.NoError(t, err)
	require.Len(t, current.Results, 2)
	for _, data := range current.Results {
		require.Positive(t, data.AuditID)
	}
}

func TestScreenAppendNoSharedOrStaleResults(t *testing.T) {
	for _, mode := range []string{"shared", "revoked", "truncated", "inflight", "audit"} {
		t.Run(mode, func(t *testing.T) {
			f := newKnowledgeFixture(t)
			ctx := t.Context()
			f.configure(t, 0, knowledgeLibraries(), 200)
			c := f.start(t, "red")
			a, err := f.ask(ctx, c)
			require.NoError(t, err)
			board := f.firstScreen(t, a.ID)
			b, err := f.ask(ctx, c)
			require.NoError(t, err)
			want := 404
			switch mode {
			case "audit":
				_, err = f.service.Store.db.ExecContext(ctx, `CREATE TRIGGER reject_screen_audit BEFORE INSERT ON chatbi_objects WHEN NEW.kind='management-audit' BEGIN SELECT RAISE(ABORT,'synthetic audit failure'); END`)
				require.NoError(t, err)
				want = 503
			case "shared":
				require.NoError(t, f.service.Store.put(ctx, dashboardShareKey(f.p, board.ID), DashboardShare{Owner: f.p.User.ID, Viewers: []ID{"1"}, Dashboard: 1}, 0))
			case "revoked":
				f.configure(t, 1, []knowledgeLibrary{}, 200)
			case "truncated":
				f.gateway.queryData = &QueryData{AuditID: 77, Truncated: true, Fields: []string{"amount"}, Data: []map[string]any{{"amount": "50"}}}
				want = 422
			case "inflight":
				f.gateway.afterQuery = func() { f.gateway.afterQuery = nil; f.configure(t, 1, []knowledgeLibrary{}, 200) }
			}
			path := fmt.Sprintf("dashboards/%s/append", board.ID)
			f.screenCall(t, f.member, "POST", path, screenAppendInput{Revision: 1, Cards: []screenCardInput{screenInput(b.ID)}}, want)
			var original Dashboard
			revision, err := f.service.Store.get(ctx, dashboardKey(f.p, board.ID), &original)
			require.NoError(t, err)
			require.EqualValues(t, 1, revision)
			require.Len(t, original.Cards, 1)
		})
	}
}
