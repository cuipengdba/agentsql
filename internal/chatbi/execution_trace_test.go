package chatbi

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func (f knowledgeFixture) execGet(t *testing.T, recordID ID, token, suffix string, want int) string {
	t.Helper()
	r := accountRequest(t, f.handler, http.MethodGet, "/api/v1/agentsql/record/"+string(recordID)+"/"+suffix, "", token)
	require.Equal(t, want, r.Code, r.Body.String())
	require.Contains(t, r.Header().Get("Cache-Control"), "no-store")
	return r.Body.String()
}

func (f knowledgeFixture) chatDisplay(t *testing.T, key, value string) {
	t.Helper()
	p, err := f.service.Identity.Verify(t.Context(), f.admin)
	require.NoError(t, err)
	require.NoError(t, f.service.Store.UpdateChatSettings(t.Context(), p, map[string]string{key: value}))
}

func TestExecutionTraceIsMeasuredProtectedAndNeverReplays(t *testing.T) {
	f := newKnowledgeFixture(t)
	ctx := t.Context()
	chat := f.start(t, "")
	f.service.Model.(*fakeModel).after = func() { time.Sleep(9 * time.Millisecond) }
	record, err := f.ask(ctx, chat)
	require.NoError(t, err)
	body := f.execGet(t, record.ID, f.member, "execution", 200)
	for _, s := range []string{"SELECT", "sales", "gross", "question", "agent_key", "digest", "fingerprint", "synthetic-connector", "sql_answer", "audit_id"} {
		require.NotContains(t, body, s)
	}
	var out struct {
		Data executionSummary `json:"data"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &out))
	summary := out.Data
	require.Equal(t, record.ID, summary.RecordID)
	require.Equal(t, "success", summary.Status)
	require.Equal(t, 12, summary.Tokens)
	require.Equal(t, record.Duration, summary.Duration)
	require.Len(t, summary.Steps, 5)
	for i, name := range []string{"metadata", "grounding", "model", "controlled_query", "result_check"} {
		step := summary.Steps[i]
		require.Equal(t, name, step.Stage)
		require.Equal(t, "success", step.Status)
		require.GreaterOrEqual(t, step.DurationMS, int64(0))
	}
	require.GreaterOrEqual(t, summary.Steps[2].DurationMS, int64(8))
	f.execGet(t, record.ID, f.admin, "execution", 404)
	f.chatDisplay(t, "chat.show_log", "false")
	f.execGet(t, record.ID, f.member, "execution", 404)
	for _, route := range []string{"log", "usage"} {
		require.Equal(t, 404, accountRequest(t, f.handler, "GET", "/api/v1/chat/record/"+string(record.ID)+"/"+route, "", f.member).Code)
	}
	f.chatDisplay(t, "chat.show_log", "true")
	f.execGet(t, record.ID, f.member, "execution", 200)
	f.gateway.columns = f.gateway.columns[1:]
	f.execGet(t, record.ID, f.member, "execution", 404)
	require.Equal(t, 1, f.gateway.queries)
}

func TestExecutionTraceRetainsOnlySafeFailureStages(t *testing.T) {
	for _, stage := range []string{"model", "controlled_query"} {
		t.Run(stage, func(t *testing.T) {
			f := newKnowledgeFixture(t)
			ctx := t.Context()
			f.configure(t, 0, knowledgeLibraries(), 200)
			chat := f.start(t, "red")
			detail := errors.New("hidden-failure-details token secret SQL")
			if stage == "model" {
				f.service.Model.(*fakeModel).err = detail
			} else {
				f.gateway.queryErr = detail
			}
			record, err := f.ask(ctx, chat)
			require.Error(t, err)
			calls := f.gateway.queries
			body := f.execGet(t, record.ID, f.member, "execution", 200)
			var out struct {
				Data executionSummary `json:"data"`
			}
			require.NoError(t, json.Unmarshal([]byte(body), &out))
			require.NotEmpty(t, out.Data.Steps)
			last := out.Data.Steps[len(out.Data.Steps)-1]
			require.Equal(t, stage, last.Stage)
			require.Equal(t, "failed", last.Status)
			require.Equal(t, "failed", out.Data.Status)
			require.NotContains(t, body, "hidden-failure")
			require.NotContains(t, body, "SQL")
			f.configure(t, 1, []knowledgeLibrary{}, 200)
			f.execGet(t, record.ID, f.member, "execution", 404)
			require.Equal(t, calls, f.gateway.queries)
		})
	}
}

func TestExecutionTraceAbsentEvidenceOrChangedBindingIsNotReconstructed(t *testing.T) {
	f := newKnowledgeFixture(t)
	ctx := t.Context()
	chat := f.start(t, "")
	record, err := f.ask(ctx, chat)
	require.NoError(t, err)
	require.NoError(t, f.service.Store.delete(ctx, executionKey(f.p, record.ID), 1))
	f.execGet(t, record.ID, f.member, "execution", 404)
	next, err := f.ask(ctx, chat)
	require.NoError(t, err)
	binding, rev, _, err := f.service.bindingSnapshot(ctx, f.p, "10")
	require.NoError(t, err)
	require.NoError(t, f.service.Store.put(ctx, bindingKey(f.p, "10"), binding, rev))
	f.execGet(t, next.ID, f.member, "execution", 404)
	require.Equal(t, 2, f.gateway.queries)
}
