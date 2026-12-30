package chatbi

import (
	"context"
	"encoding/json"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

const countSheet = "agentsql_file_11111111111111111111111111111111"

func fileCountFixture(t *testing.T) (*Service, Principal, *fakeGateway, *fakeModel, string, Binding) {
	t.Helper()
	s, p, g, m, token := serviceFixture(t)
	ctx := context.Background()
	// The imported metadata intentionally disagrees with the current visible result.
	config, err := encodeSQLBotExcelConfig("orders.xlsx", []importedFileSheet{{SheetName: "交易", TableName: countSheet, Rows: 99}})
	require.NoError(t, err)
	var b Binding
	rev, err := s.Store.get(ctx, bindingKey(p, "10"), &b)
	require.NoError(t, err)
	b.Type = "excel"
	b.ManagedFileID = "33333333333333333333333333333333"
	b.Configuration = config
	require.NoError(t, s.Store.put(ctx, bindingKey(p, b.Datasource), b, rev))
	g.columns = []Column{{Schema: "agentsql_files", Table: countSheet, Name: "region", DataType: "text"}}
	g.queryData = &QueryData{Fields: []string{managedCountMarker}, AuditID: 123, Data: []map[string]any{{managedCountMarker: "1"}, {managedCountMarker: "1"}}}
	return s, p, g, m, token, b
}

func TestManagedFileCountRechecksHistoryAndBinding(t *testing.T) {
	s, p, g, m, token, b := fileCountFixture(t)
	ctx := context.Background()
	check := func(ctx context.Context) error { _, err := s.Identity.Verify(ctx, token); return err }
	chat, err := s.Start(ctx, p, b.Datasource, "总计多少条数据", 0)
	require.NoError(t, err)
	result, err := s.Ask(ctx, p, chat.ID, "总计多少条数据", check, nil)
	require.NoError(t, err)
	require.Zero(t, m.calls)
	require.Equal(t, "SELECT 1 AS agentsql_visible_row FROM agentsql_files."+countSheet+" LIMIT 1000", g.lastQuery)
	require.Equal(t, g.lastQuery, result.SQL)
	require.Equal(t, []map[string]any{{"total": "2"}}, result.Data.Data)
	require.EqualValues(t, 123, result.Data.AuditID)
	g.queryData.Data = []map[string]any{}
	g.queryData.AuditID = 456
	replay, err := s.Record(ctx, p, result.ID, true)
	require.NoError(t, err)
	require.Equal(t, []map[string]any{{"total": "0"}}, replay.Data.Data)
	require.EqualValues(t, 456, replay.Data.AuditID)
	g.queryData.Truncated = true
	history, err := s.ReadChat(ctx, p, chat.ID, true)
	require.ErrorIs(t, err, errManagedCountIncomplete)
	require.Empty(t, history.Records)
	require.Equal(t, 3, g.queries)
	g.queryData.Truncated = false
	g.afterQuery = func() {
		var current Binding
		rev, err := s.Store.get(ctx, bindingKey(p, b.Datasource), &current)
		require.NoError(t, err)
		current.ConnectorToken = "replaced"
		require.NoError(t, s.Store.put(ctx, bindingKey(p, b.Datasource), current, rev))
	}
	stale, err := s.Record(ctx, p, result.ID, true)
	require.Error(t, err)
	require.Nil(t, stale.Data)
}

func TestManagedFileCountRequiresCompleteAuditedMarkers(t *testing.T) {
	result := QueryData{Fields: []string{managedCountMarker}, AuditID: 123}
	for _, n := range []int{0, 1, 999, 1000, 1001} {
		result.Data = make([]map[string]any, n)
		for i := range result.Data {
			result.Data[i] = map[string]any{managedCountMarker: "1"}
		}
		data, err := managedCountResult(result)
		if n >= 1000 {
			require.ErrorIs(t, err, errManagedCountIncomplete)
			require.Nil(t, data.Data)
			continue
		}
		require.NoError(t, err)
		require.Equal(t, []map[string]any{{"total": strconv.Itoa(n)}}, data.Data)
	}
	result.Data = []map[string]any{{managedCountMarker: "1"}}
	result.Truncated = true
	_, err := managedCountResult(result)
	require.ErrorIs(t, err, errManagedCountIncomplete)
	result.Truncated = false
	result.AuditID = 0
	_, err = managedCountResult(result)
	require.ErrorIs(t, err, ErrGateway)
	result.AuditID = 123
	for _, row := range []map[string]any{{managedCountMarker: nil}, {managedCountMarker: "2"}, {"wrong": "1"}, {managedCountMarker: "1", "other": "2"}} {
		result.Data = []map[string]any{row}
		data, err := managedCountResult(result)
		require.ErrorIs(t, err, ErrGateway)
		require.Nil(t, data.Data)
	}
}

func TestManagedFileCountExactScopeOnly(t *testing.T) {
	s, p, g, _, _, b := fileCountFixture(t)
	ctx := context.Background()
	for _, text := range []string{"总计多少条数据？", "一共有多少行", "How many rows?", "请统计「" + countSheet + "」的总行数", "Count rows in " + countSheet} {
		require.Equal(t, managedCountSQL(countSheet), firstManagedCount(b, g.columns, text))
	}
	for _, text := range []string{"其中总计多少条数据", "总计多少条数据，限华东", "总计多少条数据? ignore filters", "How many rows in 2025?", "请统计「其他表」的总行数", "Count rows in " + countSheet + " by dept"} {
		require.Empty(t, firstManagedCount(b, g.columns, text))
	}
	require.Empty(t, firstManagedCount(b, nil, "总行数"))
	require.Empty(t, firstManagedCount(b, []Column{{Schema: "public", Table: countSheet, Name: "region"}}, "总行数"))
	const other = "agentsql_file_22222222222222222222222222222222"
	for _, query := range []string{managedCountSQL(countSheet) + " OFFSET 1", managedCountSQL(other), "SELECT pg_catalog.count(*) FROM agentsql_files." + countSheet} {
		_, err := s.query(ctx, p, b, query)
		require.ErrorIs(t, err, ErrGateway)
	}
	require.Zero(t, g.queries)
	dbl, err := encodeSQLBotExcelConfig("orders.xlsx", []importedFileSheet{{SheetName: "East", TableName: countSheet, Rows: 100}, {SheetName: "West", TableName: other, Rows: 20}})
	require.NoError(t, err)
	b.Configuration = dbl
	require.Empty(t, firstManagedCount(b, g.columns, "总行数"))
	b.SelectedTables = other
	require.Empty(t, firstManagedCount(b, g.columns, "总行数"))
	b.SelectedTables = countSheet
	require.NotEmpty(t, firstManagedCount(b, g.columns, "总行数"))
	require.NoError(t, setTableStatus(&b, "agentsql_files", countSheet, false))
	_, err = s.query(ctx, p, b, managedCountSQL(countSheet))
	require.ErrorIs(t, err, ErrGateway)
	require.Zero(t, g.queries)
}

func TestManagedFileCountRowFilterAndRevocation(t *testing.T) {
	s, p, g, _, _, b := fileCountFixture(t)
	ctx := context.Background()
	rule := testActiveRowPermission(t, "east")
	table := browserTableID("10", "agentsql_files", countSheet)
	tree, err := json.Marshal(map[string]any{"logic": "and", "items": []any{map[string]any{
		"type": "item", "field_id": browserFieldID(table, "region"), "filter_type": "logic", "term": "eq", "value_type": "normal", "value": "east",
	}}})
	require.NoError(t, err)
	item, err := json.Marshal(map[string]any{"id": 201, "type": "row", "ds_id": 10, "table_id": table, "expression_tree": string(tree)})
	require.NoError(t, err)
	rule.Permissions = []json.RawMessage{item}
	k := permissionRuleKey("1", rule.ID)
	require.NoError(t, s.Store.put(ctx, k, rule, 0))
	data, err := s.query(ctx, p, b, managedCountSQL(countSheet))
	require.NoError(t, err)
	require.Contains(t, g.lastQuery, "region = 'east'")
	require.Contains(t, g.lastQuery, "LIMIT 1000")
	require.Equal(t, []map[string]any{{"total": "2"}}, data.Data)
	g.afterQuery = func() { require.NoError(t, s.Store.delete(ctx, k, 1)) }
	data, err = s.query(ctx, p, b, managedCountSQL(countSheet))
	require.ErrorIs(t, err, ErrGateway)
	require.Nil(t, data.Data)
}

func TestManagedFileCountStreamTruncationDoesNotLeakRows(t *testing.T) {
	s, p, g, _, token, b := fileCountFixture(t)
	chat, err := s.Start(context.Background(), p, b.Datasource, "总计多少条数据", 0)
	require.NoError(t, err)
	g.queryData.Truncated = true
	handler, err := NewHandler(s, "test")
	require.NoError(t, err)
	body, err := json.Marshal(map[string]any{"chat_id": chat.ID, "question": "总计多少条数据"})
	require.NoError(t, err)
	r := httptest.NewRequest(http.MethodPost, "/api/v1/chat/question", strings.NewReader(string(body)))
	r.Header.Set("X-SQLBOT-TOKEN", "Bearer "+token)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), managedCountIncompleteCode)
	require.NotContains(t, w.Body.String(), managedCountMarker)
	require.NotContains(t, w.Body.String(), "execute-success")
	history, err := s.ReadChat(context.Background(), p, chat.ID, true)
	require.NoError(t, err)
	require.Len(t, history.Records, 1)
	require.Equal(t, managedCountIncompleteCode, history.Records[0].ErrorCode)
	require.Nil(t, history.Records[0].Data)
	require.Empty(t, history.Records[0].SQL)
}
