package chatbi

import (
	"context"
	"encoding/json"
	"github.com/stretchr/testify/require"
	"net/http"
	"strings"
	"testing"
)

func TestClarifyTopicsOnVisibleFields(t *testing.T) {
	columns := []Column{{"e", "sales", "ordered", "timestamp without time zone"}, {"e", "sales", "paid", "date"}, {"w", "sales", "paid", "datetime/datetime(3)"}, {"e", "sales", "store", "text"}}
	a := questionTopics("sales 上月趋势", columns)
	require.Equal(t, [][]string{{"e.sales", "w.sales"}}, a.Tables)
	require.Equal(t, []string{"e.sales.ordered", "e.sales.paid", "w.sales.paid"}, a.Dates)
	require.Empty(t, questionTopics("e.sales 上月按 paid", columns))
	require.Empty(t, questionTopics("sales 上月趋势", columns[:1]))
	require.Empty(t, questionTopics("总行数", columns))
	s, p, g, m, token := serviceFixture(t)
	g.columns = columns
	h, err := NewHandler(s, "test")
	require.NoError(t, err)
	got := accountRequest(t, h, "POST", "/api/v1/agentsql/question-options/10", `{"question":"e.sales 上月趋势"}`, token)
	require.Equal(t, 200, got.Code)
	require.Contains(t, got.Body.String(), "e.sales.ordered")
	require.NotContains(t, got.Body.String(), "w.sales")
	require.Zero(t, g.queries)
	require.Zero(t, m.calls)
	_ = p
}

func TestAnswerBasisLimits(t *testing.T) {
	for q, want := range map[string]string{"SELECT COUNT(*) FROM orders": "count", "select count(distinct uid) from orders": "count_distinct", "SELECT count(user_id) from users": "count_values", "select count(*),max(a) from sales": "", "select count(*) from users where dept='restricted'": ""} {
		b := currentBasis(&Record{SQL: q})
		require.Equal(t, want, b.Aggregate)
		require.Equal(t, "live", b.Cache)
		raw, _ := json.Marshal(b)
		require.NotContains(t, string(raw), "restricted")
	}
}

func TestCalendarWindowBothEngines(t *testing.T) {
	for _, dialect := range []string{"pg", "mysql"} {
		b := Binding{Type: dialect, Dialect: dialect}
		def := MetricDefinition{Name: "Revenue", Schema: "db", Table: "orders", Aggregate: "count"}
		columns := []Column{{"db", "orders", "ordered", "date"}, {"db", "orders", "region", "varchar"}}
		w := metricWindow{"ordered", "2024-02-01", "2024-03-01"}
		query, err := def.scopedSQL(b, columns, &w)
		require.NoError(t, err)
		require.Contains(t, query, ">= '2024-02-01'")
		require.Contains(t, query, "< '2024-03-01'")
		for _, invalid := range []metricWindow{{"region", w.Start, w.End}, {"ordered", "2024-02-30", w.End}, {"ordered", w.End, w.Start}, {"ordered", w.Start, "2030-03-01"}, {"absent", w.Start, w.End}} {
			_, err := def.scopedSQL(b, columns, &invalid)
			require.Error(t, err)
		}
		_, err = def.scopedSQL(b, columns[1:], &w)
		require.Error(t, err)
	}
}

func TestCardHealthIndependentQueries(t *testing.T) {
	ctx := context.Background()
	s, p, g, _, token := serviceFixture(t)
	chat, e := s.Start(ctx, p, "10", "sales", 0)
	require.NoError(t, e)
	check := func(ctx context.Context) error { _, err := s.Identity.Verify(ctx, token); return err }
	r, e := s.Ask(ctx, p, chat.ID, "show sales", check, nil)
	require.NoError(t, e)
	board := Dashboard{Name: "sales"}
	for _, id := range []string{"1", "2", "3", "4"} {
		board.Cards = append(board.Cards, DashboardCard{ID: strings.Repeat(id, 32), Kind: "table", RecordID: r.ID, Title: "Sales " + id})
	}
	saved, e := s.SaveDashboard(ctx, p, board)
	require.NoError(t, e)
	i := 0
	g.afterQuery = func() { g.queryErr = []error{nil, context.DeadlineExceeded, ErrGatewaySourceDenied, nil}[i]; i++ }
	health, e := s.dashboardHealth(ctx, p, saved.ID)
	require.NoError(t, e)
	require.Len(t, health.Results, 2)
	for i, want := range []string{"ok", "timeout", "restricted", "ok"} {
		id := saved.Cards[i].ID
		require.Equal(t, want, health.Status[id].Status)
		_, found := health.Results[id]
		require.Equal(t, want == "ok", found)
	}
	g.afterQuery = nil
	other := p
	other.User.ID = "789"
	view, e := s.dashboardHealth(ctx, other, saved.ID)
	require.Error(t, e)
	require.Empty(t, view.Cards)
}

func TestCompareMetricCardReauthorizesWithoutQuery(t *testing.T) {
	ctx := context.Background()
	s, p, g, _, token := serviceFixture(t)
	g.columns = []Column{{"public", "sales", "amount", "numeric"}, {"public", "sales", "paid", "date"}}
	user, rev, e := s.Store.User(ctx, p.User.ID)
	require.NoError(t, e)
	user.Admin = true
	require.NoError(t, s.Store.put(ctx, userKey(user.ID), user, rev))
	p.User = user
	draft, n, e := s.saveMetricDraft(ctx, p, "", "10", 0, MetricDefinition{Name: "Revenue", Schema: "public", Table: "sales", Column: "amount", Aggregate: "sum"})
	require.NoError(t, e)
	_, _, e = s.activateMetric(ctx, p, draft.ID, n, 0)
	require.NoError(t, e)
	chat, e := s.Start(ctx, p, "10", "Revenue", 0)
	require.NoError(t, e)
	ask := func(from, to string) Record {
		sel := metricSelection{ID: draft.ID, Version: 1, Window: &metricWindow{"paid", from, to}}
		r, e := s.ask(ctx, p, chat.ID, "Revenue", nil, &sel, func(ctx context.Context) error { _, err := s.Identity.Verify(ctx, token); return err }, nil)
		require.NoError(t, e)
		return r
	}
	a := ask("2025-01-01", "2025-02-01")
	b := ask("2025-02-01", "2025-03-01")
	card := DashboardCard{ID: strings.Repeat("a", 32), RecordID: a.ID, Kind: "table", Title: "Sales"}
	board, e := s.SaveDashboard(ctx, p, Dashboard{Name: "Months", Cards: []DashboardCard{card}})
	require.NoError(t, e)
	h, e := NewHandler(s, "test")
	require.NoError(t, e)
	before := g.queries
	compare := func() (int, string) {
		res := accountRequest(t, h, http.MethodPost, "/api/v1/agentsql/dashboards/"+board.ID+"/compare", `{"card":"`+card.ID+`","revision":1,"answer":"`+string(b.ID)+`"}`, token)
		return res.Code, res.Body.String()
	}
	status, body := compare()
	require.Equal(t, 200, status, body)
	require.Contains(t, body, "2025-01-01")
	require.Contains(t, body, "2025-03-01")
	require.NotContains(t, body, "SELECT")
	g.schemaErr = ErrGatewaySourceDenied
	status, body = compare()
	require.NotEqual(t, 200, status)
	require.NotContains(t, body, "2025-01-01")
	require.Equal(t, before, g.queries)
}
