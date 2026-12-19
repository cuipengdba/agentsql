package chatbi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type knowledgeFixture struct {
	service       *Service
	handler       http.Handler
	admin, member string
	p             Principal
	gateway       *enterpriseFixtureGateway
}

func newKnowledgeFixture(t *testing.T) knowledgeFixture {
	t.Helper()
	s, h, a, u, g := enterpriseFixture(t)
	ctx := t.Context()
	p, err := s.Identity.Verify(ctx, u)
	require.NoError(t, err)
	for i, text := range []string{"redPrivate", "bluePrivate", "publicDefault"} {
		id := int64(101 + i)
		require.NoError(t, s.Store.put(ctx, semanticKey("terminology", "1", id), Terminology{ID: id, Word: "gross", Description: text, Enabled: true}, 0))
		sql := []string{"SELECT amount FROM public.sales", "SELECT region FROM public.sales", "SELECT employee FROM public.sales"}[i]
		require.NoError(t, s.Store.put(ctx, semanticKey("sql-example", "1", id), SQLExample{ID: id, Workspace: 1, Datasource: 10, Question: "gross " + text + "Example", Description: sql, Enabled: true}, 0))
	}
	return knowledgeFixture{s, h, a, u, p, g}
}

func knowledgeLibraries() []knowledgeLibrary {
	return []knowledgeLibrary{
		{"red", "红组", "10", []ID{"2"}, []ID{"101"}, []ID{"101"}},
		{"blue", "蓝组", "10", []ID{"1", "2"}, []ID{"102"}, []ID{"102"}},
	}
}

func (f knowledgeFixture) configure(t *testing.T, revision int64, libs []knowledgeLibrary, want int) {
	t.Helper()
	raw, err := json.Marshal(knowledgeCatalog{revision, libs})
	require.NoError(t, err)
	w := accountRequest(t, f.handler, "POST", "/api/v1/knowledge/catalog", string(raw), f.admin)
	require.Equal(t, want, w.Code, w.Body.String())
	if want == 200 {
		var saved struct {
			Data knowledgeCatalog `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &saved))
		require.Equal(t, knowledgeCatalog{revision + 1, libs}, saved.Data)
	}
}

func (f knowledgeFixture) start(t *testing.T, library string) Chat {
	t.Helper()
	w := accountRequest(t, f.handler, "POST", "/api/v1/chat/start", `{"datasource":"10","question":"gross","knowledge_id":"`+library+`"}`, f.member)
	require.Equal(t, 200, w.Code, w.Body.String())
	var chat struct {
		Data Chat `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &chat))
	require.Equal(t, library, chat.Data.KnowledgeID)
	require.True(t, chat.Data.ID.Valid())
	return chat.Data
}

func (f knowledgeFixture) ask(ctx context.Context, chat Chat) (Record, error) {
	return f.service.Ask(ctx, f.p, chat.ID, "gross", func(ctx context.Context) error { return f.service.live(ctx, f.p) }, nil)
}

func TestKnowledgeScopedOpenAIPromptAndDefault(t *testing.T) {
	f := newKnowledgeFixture(t)
	s := f.service
	ctx := t.Context()
	base, err := s.Vocabulary(ctx, f.p, "10", "gross")
	require.NoError(t, err)
	require.Len(t, base, 3)
	f.configure(t, 0, knowledgeLibraries(), 200)
	prompts := make(chan string, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(500)
			return
		}
		prompts <- string(raw)
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"finish_reason": "stop", "message": map[string]string{"content": `{"sql":"SELECT amount FROM public.sales"}`}}}})
	}))
	defer server.Close()
	s.Model = OpenAIModel{}
	require.NoError(t, s.Store.put(ctx, objectKey{"model", "1", "workspace", "default"}, ModelConfig{ID: "20", Model: "fixture", Endpoint: server.URL + "/v1", AllowHTTP: true}, 1))
	for _, tc := range []struct{ lib, want string }{{"red", "redPrivate"}, {"blue", "bluePrivate"}, {"", "publicDefault"}} {
		chat := f.start(t, tc.lib)
		record, err := f.ask(ctx, chat)
		require.NoError(t, err)
		require.NotNil(t, record.Data)
		require.Len(t, prompts, 1)
		body := <-prompts
		require.Contains(t, body, tc.want+"Example")
		require.Contains(t, body, tc.want+`\"`)
		for _, marker := range []string{"redPrivate", "bluePrivate", "publicDefault"} {
			if marker != tc.want {
				require.NotContains(t, body, marker)
			}
		}
	}
	require.Equal(t, 3, f.gateway.queries)
}

func TestKnowledgeMembershipAndRevisionBoundaries(t *testing.T) {
	f := newKnowledgeFixture(t)
	ctx := t.Context()
	check := func(token, method, path, raw string, expected int) string {
		t.Helper()
		r := accountRequest(t, f.handler, method, "/api/v1/"+path, raw, token)
		require.Equal(t, expected, r.Code, r.Body.String())
		return r.Body.String()
	}
	check(f.member, "GET", "knowledge/catalog", "", 401)
	check(f.member, "POST", "knowledge/catalog", `{"revision":0,"libraries":[]}`, 401)
	require.Contains(t, check(f.admin, "GET", "knowledge/catalog", "", 200), `"libraries":[]`)
	for _, invalid := range []string{`{}`, `{"revision":0}`, `{"revision":0,"libraries":null}`, `{"revision":0,"libraries":[],"owner":1}`} {
		check(f.admin, "POST", "knowledge/catalog", invalid, 422)
	}
	libs := knowledgeLibraries()
	for _, update := range []func(*knowledgeLibrary){
		func(l *knowledgeLibrary) { l.Users = []ID{"99"} },
		func(l *knowledgeLibrary) { l.Users = []ID{"2", "2"} },
		func(l *knowledgeLibrary) { l.Terms = []ID{"999"} },
		func(l *knowledgeLibrary) { l.Datasource = "99" },
		func(l *knowledgeLibrary) { l.Examples = []ID{"999"} },
		func(l *knowledgeLibrary) { l.ID = "blue" },
		func(l *knowledgeLibrary) { l.ID = "red/2" },
		func(l *knowledgeLibrary) { l.Name = strings.Repeat("a", 129) },
		func(l *knowledgeLibrary) { l.Terms = []ID{}; l.Examples = []ID{} },
	} {
		bad := knowledgeLibraries()
		update(&bad[0])
		f.configure(t, 0, bad, 422)
	}
	f.configure(t, 0, libs, 200)
	f.configure(t, 0, []knowledgeLibrary{}, 409)
	for _, test := range []struct {
		token string
		red   bool
	}{{f.member, true}, {f.admin, false}} {
		body := check(test.token, "GET", "knowledge/available/10", "", 200)
		require.Equal(t, test.red, strings.Contains(body, "红组"))
		require.Contains(t, body, "蓝组")
		require.NotContains(t, body, "term_ids")
		require.NotContains(t, body, "user_ids")
		require.NotContains(t, body, "example_ids")
	}
	check(f.admin, "POST", "chat/start", `{"datasource":"10","knowledge_id":"red"}`, 404)
	check(f.member, "POST", "chat/start", `{"datasource":"12","knowledge_id":"red"}`, 404)
	chat := f.start(t, "red")
	check(f.member, "POST", "chat/question", `{"chat_id":"`+string(chat.ID)+`","question":"gross","knowledge_id":"blue"}`, 422)
	record, err := f.ask(ctx, chat)
	require.NoError(t, err)
	require.False(t, f.service.canShareRecord(ctx, f.p, record))
	require.Contains(t, check(f.member, "GET", "chat/list", "", 200), string(chat.ID))
	require.NotContains(t, check(f.member, "GET", "chat/recent_questions/10", "", 200), "gross")
	check(f.member, "GET", "chat/"+string(chat.ID)+"/with_data", "", 200)
	check(f.member, "GET", "agentsql/record/"+string(record.ID)+"/export.csv", "", 200)
	calls := f.gateway.queries
	f.configure(t, 1, []knowledgeLibrary{}, 200)
	require.NotContains(t, check(f.member, "GET", "chat/list", "", 200), string(chat.ID))
	for _, path := range []string{"chat/" + string(chat.ID) + "/with_data", "agentsql/record/" + string(record.ID) + "/export.csv", "chat/record/" + string(record.ID) + "/excel/export/" + string(chat.ID), "chat/record/" + string(record.ID) + "/data"} {
		body := check(f.member, "GET", path, "", 404)
		require.NotContains(t, body, "SELECT")
		require.NotContains(t, body, "123")
	}
	_, err = f.ask(ctx, chat)
	require.ErrorIs(t, err, ErrNotFound)
	terms, err := f.service.Vocabulary(ctx, f.p, "10", "gross")
	require.NoError(t, err)
	require.Len(t, terms, 1)
	require.Equal(t, "publicDefault", terms[0].Description)
	f.configure(t, 2, libs, 200)
	check(f.member, "GET", "chat/"+string(chat.ID), "", 404)
	require.Equal(t, calls, f.gateway.queries)
}

func TestKnowledgeRevocationDuringInferenceAndAfterQuery(t *testing.T) {
	for _, stage := range []string{"model", "query", "replacement", "gateway"} {
		t.Run(stage, func(t *testing.T) {
			f := newKnowledgeFixture(t)
			ctx := t.Context()
			f.configure(t, 0, knowledgeLibraries(), 200)
			chat := f.start(t, "red")
			revoke := func() { f.configure(t, 1, []knowledgeLibrary{}, 200) }
			expected := 0
			switch stage {
			case "model":
				f.service.Model.(*fakeModel).after = revoke
			case "query":
				f.gateway.afterQuery = revoke
				expected = 1
			case "replacement":
				f.service.Model.(*fakeModel).after = func() {
					key := semanticKey("terminology", "1", 101)
					var term Terminology
					rev, err := f.service.Store.get(ctx, key, &term)
					require.NoError(t, err)
					require.NoError(t, f.service.Store.delete(ctx, key, rev))
					require.NoError(t, f.service.Store.put(ctx, key, term, 0))
				}
			case "gateway":
				f.service.Model.(*fakeModel).after = func() { f.gateway.revision++ }
			}
			record, err := f.ask(ctx, chat)
			require.Error(t, err)
			require.Nil(t, record.Data)
			require.Empty(t, record.SQL)
			require.Equal(t, expected, f.gateway.queries)
			_, err = f.service.ReadChat(ctx, f.p, chat.ID, true)
			require.ErrorIs(t, err, ErrNotFound)
		})
	}
}

func TestKnowledgeAccessCannotBeDelegatedOrReassigned(t *testing.T) {
	f := newKnowledgeFixture(t)
	ctx := t.Context()
	f.configure(t, 0, knowledgeLibraries(), 200)
	w := accountRequest(t, f.handler, "POST", "/api/v1/chat/start", `{"datasource":"10","knowledge_id":"blue"}`, f.admin)
	require.Equal(t, 200, w.Code)
	var chat struct {
		Data Chat `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &chat))
	issued := accountRequest(t, f.handler, "POST", "/api/v1/system/apikey", "{}", f.admin)
	require.Equal(t, 200, issued.Code)
	var keyID struct {
		Data ID `json:"data"`
	}
	require.NoError(t, json.Unmarshal(issued.Body.Bytes(), &keyID))
	var key AccountAPIKey
	_, err := f.service.Store.get(ctx, apiKeyObject(keyID.Data, "1"), &key)
	require.NoError(t, err)
	token := signedAskToken(t, key, time.Now().Add(time.Hour).Unix())
	require.NotContains(t, askRequest(f.handler, "/api/v1/chat/list", token, false).Body.String(), string(chat.Data.ID))
	require.Equal(t, 404, askRequest(f.handler, "/api/v1/chat/"+string(chat.Data.ID), token, false).Code)
	memberChat := f.start(t, "red")
	record, err := f.ask(ctx, memberChat)
	require.NoError(t, err)
	seen := f.gateway.queries
	b, revision, _, err := f.service.bindingSnapshot(ctx, f.p, "10")
	require.NoError(t, err)
	local := bindingKey(f.p, "10")
	require.NoError(t, f.service.Store.delete(ctx, local, revision))
	require.NoError(t, f.service.Store.put(ctx, local, b, 0))
	_, err = f.service.Record(ctx, f.p, record.ID, true)
	require.ErrorIs(t, err, ErrNotFound)
	require.Equal(t, seen, f.gateway.queries)
}

func TestKnowledgeMaterialsAreRestrictedBeforeExpansion(t *testing.T) {
	f := newKnowledgeFixture(t)
	ctx := t.Context()
	for i, alias := range []string{"hiddenRed", "hiddenBlue", "sharedDefault"} {
		k := semanticKey("terminology", "1", int64(101+i))
		var term Terminology
		rev, err := f.service.Store.get(ctx, k, &term)
		require.NoError(t, err)
		term.OtherWords = []string{alias}
		require.NoError(t, f.service.Store.put(ctx, k, term, rev))
	}
	for _, value := range []Terminology{
		{ID: 201, Word: "gross", Description: "outside", Enabled: true, SpecificDS: true, DatasourceIDs: []int64{20}},
		{ID: 202, Word: "gross", Description: "off", Enabled: false},
	} {
		require.NoError(t, f.service.Store.put(ctx, semanticKey("terminology", "1", value.ID), value, 0))
		libs := knowledgeLibraries()
		libs[0].Terms = []ID{ID(strconv.FormatInt(value.ID, 10))}
		f.configure(t, 0, libs, 422)
	}
	f.configure(t, 0, knowledgeLibraries(), 200)
	chat := f.start(t, "red")
	scoped, err := f.service.knowledgeContext(ctx, f.p, chat)
	require.NoError(t, err)
	keywords, err := f.service.expandTableKeywords(scoped, f.p, "10", "gross")
	require.NoError(t, err)
	require.Equal(t, "gross,hiddenRed", keywords)
	unscoped, err := f.service.expandTableKeywords(ctx, f.p, "10", "gross")
	require.NoError(t, err)
	require.Equal(t, "gross,sharedDefault", unscoped)
	// A referenced example still requires the visible column list.
	examples, err := f.service.SafeExamples(scoped, f.p, "10", "pg", []Column{{"public", "sales", "region", "text"}}, "gross")
	require.NoError(t, err)
	require.Empty(t, examples)
}

func TestKnowledgeEnrollmentRedactsDefaultHistoryAndDetectsMissingGuard(t *testing.T) {
	f := newKnowledgeFixture(t)
	ctx := t.Context()
	chat := f.start(t, "")
	rec, err := f.ask(ctx, chat)
	require.NoError(t, err)
	require.NotEmpty(t, rec.SQL)
	f.configure(t, 0, knowledgeLibraries(), 200)
	calls := f.gateway.queries
	history, err := f.service.Record(ctx, f.p, rec.ID, true)
	require.NoError(t, err)
	require.Empty(t, history.SQL)
	require.Nil(t, history.Data)
	require.Equal(t, calls, f.gateway.queries)
	require.NoError(t, f.service.Store.delete(ctx, enterpriseKeyFor("1", "knowledge-lock"), 1))
	_, err = f.service.Vocabulary(ctx, f.p, "10", "gross")
	require.Error(t, err)
	_, err = f.ask(ctx, chat)
	require.Error(t, err)
	require.Equal(t, calls, f.gateway.queries)
}
