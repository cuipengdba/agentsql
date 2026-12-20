package chatbi

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestExecutionSQLTemplatesSuppressValues(t *testing.T) {
	visible := []Column{{"public", "sales", "amount", "numeric"}, {"public", "sales", "employee", "text"}}
	for _, d := range []string{"pg", "mysql"} {
		t.Run(d, func(t *testing.T) {
			text, ok := executionTemplate(d, "SELECT amount FROM public.sales WHERE employee = 'restrictedRowKey' AND amount > 167891", visible)
			require.True(t, ok)
			require.NotContains(t, text, "restrictedRowKey")
			require.NotContains(t, text, "167891")
			require.Contains(t, text, "employee")
			for _, raw := range []string{"DELETE FROM public.sales", "SELECT * FROM public.sales", "SELECT amount FROM public.hidden", "SELECT secret FROM public.sales", "SELECT amount FROM public.sales -- hiddenRow", "SELECT amount FROM public.sales; SELECT employee FROM public.sales"} {
				text, ok := executionTemplate(d, raw, visible)
				require.False(t, ok, raw)
				require.Empty(t, text)
			}
		})
	}
	count, ok := executionTemplate("pg", "SELECT pg_catalog.count(*) FROM public.sales", visible)
	require.True(t, ok)
	require.Contains(t, count, "count")
}

// Only this synthetic test adapter supplies a receipt. The ordinary fake
// below deliberately returns only an audit number, which is insufficient.
type executionTestGateway struct{ *enterpriseFixtureGateway }

func (g executionTestGateway) Schema(ctx context.Context, p Principal, b Binding) ([]Column, error) {
	r, err := g.resolve(ctx, p, b)
	if err != nil {
		return nil, err
	}
	if target, ok := ctx.Value(executionObservationKey{}).(*enterpriseTarget); ok {
		*target = r.enterpriseTarget()
	}
	if target, ok := ctx.Value(enterpriseTargetKey{}).(enterpriseTarget); ok && target != r.enterpriseTarget() {
		return nil, ErrGateway
	}
	return g.fakeGateway.Schema(ctx, p, b)
}
func (g executionTestGateway) Query(ctx context.Context, p Principal, b Binding, query string) (QueryData, error) {
	data, err := g.fakeGateway.Query(ctx, p, b, query)
	if err == nil {
		if receipt, ok := ctx.Value(executionReceiptKey{}).(*executionSubmission); ok {
			r, _ := g.resolve(ctx, p, b)
			*receipt = executionSubmission{query, r.enterpriseTarget(), data.AuditID}
		}
	}
	return data, err
}

func TestExecutionSQLOriginalReceiptSurvivesReplayAndHonorsSettings(t *testing.T) {
	f := newKnowledgeFixture(t)
	ctx := t.Context()
	f.service.Gateway = executionTestGateway{f.gateway}
	f.gateway.audit = 9007199254740993
	chat := f.start(t, "")
	record, err := f.ask(ctx, chat)
	require.NoError(t, err)
	f.gateway.audit = 12
	reread, err := f.service.Record(ctx, f.p, record.ID, true)
	require.NoError(t, err)
	require.EqualValues(t, 12, reread.Data.AuditID)
	calls := f.gateway.queries
	body := f.execGet(t, record.ID, f.member, "execution-sql", 200)
	require.Contains(t, body, `"audit_id":"9007199254740993"`)
	require.Contains(t, body, `"origin":"model"`)
	require.Contains(t, body, `"rewritten":false`)
	require.NotContains(t, body, "synthetic")
	f.execGet(t, record.ID, f.admin, "execution-sql", 404)
	f.chatDisplay(t, "chat.show_sql", "false")
	f.execGet(t, record.ID, f.member, "execution-sql", 404)
	f.execGet(t, record.ID, f.member, "execution", 200)
	require.Equal(t, calls, f.gateway.queries)
	history := accountRequest(t, f.handler, "GET", "/api/v1/chat/"+string(chat.ID), "", f.member)
	require.Equal(t, http.StatusOK, history.Code)
	require.NotContains(t, history.Body.String(), "SELECT amount")
	sse := accountRequest(t, f.handler, "POST", "/api/v1/chat/question", `{"chat_id":"`+string(chat.ID)+`","question":"gross"}`, f.member)
	require.Equal(t, http.StatusOK, sse.Code)
	require.Contains(t, sse.Body.String(), `"type":"finish"`)
	require.NotContains(t, sse.Body.String(), "SELECT amount")
	f.chatDisplay(t, "chat.show_sql", "true")
	f.chatDisplay(t, "chat.show_log", "false")
	f.execGet(t, record.ID, f.member, "execution-sql", 200)
	f.execGet(t, record.ID, f.member, "execution", 404)
	f.gateway.revision++
	f.execGet(t, record.ID, f.member, "execution-sql", 404)
}

func TestExecutionSQLCannotInferReceiptFromAnAuditNumber(t *testing.T) {
	f := newKnowledgeFixture(t)
	chat := f.start(t, "")
	record, err := f.ask(t.Context(), chat)
	require.NoError(t, err)
	require.Positive(t, record.Data.AuditID)
	f.execGet(t, record.ID, f.member, "execution-sql", 404)
}
