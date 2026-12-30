package adminapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cuipengdba/agentsql/internal/accessreport"
	"github.com/cuipengdba/agentsql/internal/bootstrap"
	"github.com/cuipengdba/agentsql/internal/chatbi"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/cuipengdba/agentsql/internal/store"
	"github.com/stretchr/testify/require"
)

// Only an authenticated query closure crosses into the comparison. The
// employee signs in to the gateway independently of their browser QA login.
type crossChannelMCP func(string) scopeMCPReply

func loginCrossChannelMCP(t *testing.T, ctx context.Context, gateway, issuer *httptest.Server, identity *oidcProvider, human *HumanDelegationVerifier, agentKey string, binding store.SQLBotBinding, call func(string, string, string, any, int) (string, []byte)) crossChannelMCP {
	t.Helper()
	next, _ := call("GET", gateway.URL+"/api/v1/auth/oidc/start", "", nil, 302)
	require.True(t, strings.HasPrefix(next, issuer.URL+"/authorize?"))
	next, _ = call("GET", next, "", nil, 303)
	require.True(t, strings.HasPrefix(next, identity.config.RedirectURL+"?"))
	_, raw := call("GET", next, "", nil, 200)
	var login, delegation struct{ Data struct{ Token string } }
	require.NoError(t, json.Unmarshal(raw, &login))
	require.NotEmpty(t, login.Data.Token)
	payload, err := json.Marshal(map[string]string{"agent_id": binding.AgentID})
	require.NoError(t, err)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, gateway.URL+"/api/v1/auth/delegation-token", bytes.NewReader(payload))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+login.Data.Token)
	reply, err := gateway.Client().Do(req)
	require.NoError(t, err)
	defer reply.Body.Close()
	require.Equal(t, http.StatusOK, reply.StatusCode)
	require.NoError(t, json.NewDecoder(io.LimitReader(reply.Body, 65536)).Decode(&delegation))
	credential := delegation.Data.Token
	require.NotEmpty(t, credential)
	principal, err := human.Verify(ctx, credential, binding.AgentID)
	require.NoError(t, err)
	require.Equal(t, binding.AgentSQLUserID, principal.UserID)
	require.Equal(t, binding.TenantID, principal.TenantID)
	return func(query string) scopeMCPReply {
		return queryMCPScope(ctx, gateway, agentKey, credential, binding.DatasourceID, query, false)
	}
}

func (m crossChannelMCP) read(t *testing.T, query, decision string) adminE2EPipelineData {
	t.Helper()
	reply := m(query)
	require.NoError(t, reply.err)
	require.Equal(t, 200, reply.status)
	var rpc struct {
		Result struct {
			Tool struct {
				Decision string
				Code     string `json:"error_code"`
				Data     adminE2EPipelineData
			} `json:"structuredContent"`
		}
	}
	require.NoError(t, json.Unmarshal(reply.body, &rpc))
	tool := rpc.Result.Tool
	require.Equal(t, decision, tool.Decision, tool.Code)
	if decision == "allow" {
		require.NotNil(t, tool.Data.Result)
		require.False(t, tool.Data.Result.Truncated)
		require.Positive(t, tool.Data.AuditID)
	} else {
		require.Nil(t, tool.Data.Result)
		// A projection can be refused by preliminary policy or column
		// binding. No transport, database or metadata error counts as denial.
		require.Contains(t, []string{"AUTH_AGENT_DENIED", "AUTH_COLUMN_GRANT_MISSING"}, tool.Code)
		t.Logf("CROSS_CHANNEL_MCP_RESTRICTION code=%s", tool.Code)
	}
	return tool.Data
}

// Restrict the existing relation to a different, legitimate output. Keep
// table access intact and complete the live object binding on both engines.
func (s webQATestSession) setCrossChannelColumn(t *testing.T, ctx context.Context, database, column string) {
	t.Helper()
	repo := s.runtime.Store.Policies()
	policy, err := repo.Get(ctx, "web-columns")
	require.NoError(t, err)
	policy.Columns = &column
	policy.ColumnPermissions = nil
	policy.ColumnStaging = nil
	staged, err := repo.UpdateIfRevision(ctx, policy, policy.Revision)
	require.NoError(t, err)
	switch database {
	case "mysql":
		schema, table, ok := strings.Cut(s.table, ".")
		require.True(t, ok)
		_, err = s.runtime.BindMySQLColumnPolicy(ctx, staged.ID, staged.Revision, schema, table, []bootstrap.MySQLColumnGrant{{Column: column, Usage: "output"}, {Column: column, Usage: "reference"}})
	case "postgres":
		_, err = s.runtime.BindPostgresColumnPolicy(ctx, staged.ID, staged.Revision, "SELECT "+column+" FROM "+s.table)
	default:
		t.Fatal("unknown business engine")
	}
	require.NoError(t, err)
}

func (s webQATestSession) channelAudits(t *testing.T, ctx context.Context) map[int64]model.AuditLog {
	t.Helper()
	tool := "query"
	page, err := s.runtime.Store.AuditLogs().FilteredPage(ctx, model.AuditFilter{AgentID: &s.binding.AgentID, DatasourceID: &s.binding.DatasourceID, MCPTool: &tool}, 1, 100)
	require.NoError(t, err)
	require.Less(t, len(page.List), 100, "unbounded number of fixture queries")
	events := map[int64]model.AuditLog{}
	for _, entry := range page.List {
		require.Positive(t, entry.ID)
		require.Equal(t, s.binding.TenantID, entry.TenantID)
		require.NotNil(t, entry.DetailsJSON)
		var details struct {
			UserID string `json:"delegated_user_id"`
		}
		require.NoError(t, json.Unmarshal([]byte(*entry.DetailsJSON), &details))
		require.Equal(t, s.binding.AgentSQLUserID, details.UserID)
		events[entry.ID] = entry
	}
	return events
}

func (s webQATestSession) checkChannels(t *testing.T, ctx context.Context, database string, rowCount int, mcp crossChannelMCP, record chatbi.Record, reopened chatbi.QueryData, privateBI bool) {
	t.Helper()
	// Expectations come solely from the two fixture seed scripts, independent
	// of the order, count or contents returned through any of the channels.
	want := make([]int64, rowCount)
	for i := range want {
		want[i] = 101 + int64(i)
	}
	scope := accessreport.Scope(want)
	require.NotEmpty(t, scope)
	var expected, observed []accessreport.Record
	for _, channel := range []string{"qa", "bi", "mcp"} {
		for _, phase := range []string{"query", "restricted", "reopen", "revoked", "revoked_reopen"} {
			if (channel == "mcp" || channel == "bi" && privateBI) && strings.HasSuffix(phase, "reopen") {
				continue
			}
			item := accessreport.Record{Case: 1, Channel: channel, Phase: phase, Outcome: "deny"}
			if (phase == "query" || phase == "reopen") && !(channel == "bi" && privateBI) {
				item.Outcome = "allow"
				item.Scope = scope
			}
			expected = append(expected, item)
		}
	}
	used := map[int64]bool{}
	allow := func(channel, phase string, id int64, ids []int64) {
		t.Helper()
		require.Positive(t, id)
		require.False(t, used[id], "each refreshed result must use its own query audit")
		used[id] = true
		event, ok := s.channelAudits(t, ctx)[id]
		require.True(t, ok)
		require.Equal(t, "allow", event.Decision)
		require.True(t, reviewCandidate(event, s.binding.TenantID, database, accessreport.Record{At: time.Now().UTC(), AuditID: id, Outcome: "allow"}))
		require.Equal(t, &rowCount, event.RowsReturned)
		require.ElementsMatch(t, want, ids)
		observed = append(observed, accessreport.Record{Case: 1, Channel: channel, Phase: phase, Outcome: "allow", AuditID: id, Scope: accessreport.Scope(ids), At: time.Now().UTC()})
		t.Logf("CROSS_CHANNEL_EVENT database=%s channel=%s phase=%s outcome=allow rows=%d audit_id=%d", database, channel, phase, len(ids), id)
	}
	allowWeb := func(channel, phase string, data chatbi.QueryData) {
		t.Helper()
		require.Equal(t, []string{s.column}, data.Fields)
		require.False(t, data.Truncated)
		ids := make([]int64, 0, len(data.Data))
		for _, row := range data.Data {
			require.Len(t, row, 1)
			id, err := strconv.ParseInt(fmt.Sprint(row[s.column]), 10, 64)
			require.NoError(t, err)
			ids = append(ids, id)
		}
		allow(channel, phase, data.AuditID, ids)
	}
	allowWeb("qa", "query", *record.Data)
	allowWeb("qa", "reopen", reopened)
	const cardID = "11111111111111111111111111111111"
	board := chatbi.Dashboard{Name: "Orders", Cards: []chatbi.DashboardCard{{ID: cardID, Kind: "table", Title: "Orders", RecordID: record.ID}}}
	var saved struct{ Data chatbi.Dashboard }
	require.NoError(t, json.Unmarshal(s.api("POST", "agentsql/dashboards", board, 200), &saved))
	require.NotEmpty(t, saved.Data.ID)
	boardPath := "agentsql/dashboards/" + saved.Data.ID
	if privateBI {
		// Verify the owner can open a real, unshared dashboard before testing
		// that the independently authenticated employee cannot see it.
		_, ownerToken, err := s.service.Identity.Login(ctx, "qa-admin", "Synthetic-QA-password-42")
		require.NoError(t, err)
		owner, err := s.service.Identity.Verify(ctx, ownerToken)
		require.NoError(t, err)
		require.NotEqual(t, s.person.User.ID, owner.User.ID)
		private, err := s.service.SaveDashboard(ctx, owner, chatbi.Dashboard{Name: "Finance private", Cards: []chatbi.DashboardCard{{ID: "1", Kind: "text", Text: "HIDDEN_NOTE"}}})
		require.NoError(t, err)
		owned, err := s.service.Dashboard(ctx, owner, private.ID, true)
		require.NoError(t, err)
		require.Equal(t, "HIDDEN_NOTE", owned.Cards[0].Text)
		boardPath = "agentsql/dashboards/" + private.ID
		before := len(s.channelAudits(t, ctx))
		refused := s.api("GET", boardPath, nil, 404)
		require.NotContains(t, string(refused), "HIDDEN_NOTE")
		require.Equal(t, before, len(s.channelAudits(t, ctx)))
		observed = append(observed, accessreport.Record{Case: 1, Channel: "bi", Phase: "query", Outcome: "deny", At: time.Now().UTC()})
	} else {
		for _, phase := range []string{"query", "reopen"} {
			var opened struct{ Data chatbi.DashboardView }
			raw := s.api("GET", boardPath, nil, 200)
			require.NoError(t, json.Unmarshal(raw, &opened))
			require.Equal(t, saved.Data.ID, opened.Data.ID)
			require.Len(t, opened.Data.Results, 1)
			allowWeb("bi", phase, opened.Data.Results[cardID])
		}
	}
	sql := "SELECT " + s.column + " FROM " + s.table
	orders := mcp.read(t, sql, "allow")
	require.Equal(t, []string{s.column}, orders.Result.Columns)
	ids := make([]int64, 0, len(orders.Result.Rows))
	for _, row := range orders.Result.Rows {
		require.Len(t, row, 1)
		id, err := strconv.ParseInt(row[0], 10, 64)
		require.NoError(t, err)
		ids = append(ids, id)
	}
	allow("mcp", "query", orders.AuditID, ids)

	// A service may reject a stale record before the query tool is reached.
	// Only associate real query audits observed during that isolated request.
	deny := func(channel, phase string, run func() int64) {
		t.Helper()
		before := s.channelAudits(t, ctx)
		reported := run()
		var audit int64
		for id, entry := range s.channelAudits(t, ctx) {
			if _, ok := before[id]; ok {
				continue
			}
			require.Equal(t, "restricted", phase, "offboarding must prevent execution")
			require.Equal(t, "deny", entry.Decision)
			require.Zero(t, audit, "unexpected retries in an isolated request")
			audit = id
		}
		if reported > 0 {
			require.Equal(t, reported, audit)
		}
		if channel == "mcp" && phase == "restricted" {
			require.Positive(t, audit)
		}
		observed = append(observed, accessreport.Record{Case: 1, Channel: channel, Phase: phase, Outcome: "deny", At: time.Now().UTC(), AuditID: audit})
		t.Logf("CROSS_CHANNEL_EVENT database=%s channel=%s phase=%s outcome=deny query_audit_id=%d", database, channel, phase, audit)
	}
	input := map[string]any{"chat_id": record.Chat, "question": "List order IDs"}
	deniedWeb := func(method, path string, body any, code int) func() int64 {
		return func() int64 {
			raw := s.api(method, path, body, code)
			require.False(t, bytes.Contains(raw, []byte("order_id")))
			require.False(t, bytes.Contains(raw, []byte("HIDDEN_NOTE")))
			require.False(t, bytes.Contains(raw, []byte(`"results"`)))
			return 0
		}
	}
	s.setCrossChannelColumn(t, ctx, database, "status")
	control := mcp.read(t, "SELECT status FROM "+s.table, "allow")
	require.Equal(t, []string{"status"}, control.Result.Columns)
	require.Len(t, control.Result.Rows, rowCount)
	deny("qa", "restricted", deniedWeb("POST", "agentsql/chat/ask", input, 403))
	if privateBI {
		deny("bi", "restricted", deniedWeb("GET", boardPath, nil, 404))
	} else {
		deny("bi", "restricted", deniedWeb("GET", boardPath, nil, 403))
	}
	deny("mcp", "restricted", func() int64 { return mcp.read(t, sql, "deny").AuditID })

	// Restore the column before offboarding. A denial must not simply be
	// caused by the previous restriction still being in force.
	s.setCrossChannelColumn(t, ctx, database, s.column)
	restored := mcp.read(t, sql, "allow")
	require.ElementsMatch(t, orders.Result.Rows, restored.Result.Rows)
	_, err := s.runtime.Store.OffboardExternalUser(ctx, s.binding.TenantID, s.binding.AgentSQLUserID, rbac.BootstrapUserID)
	require.NoError(t, err)
	deny("qa", "revoked", deniedWeb("POST", "agentsql/chat/ask", input, 401))
	deny("qa", "revoked_reopen", deniedWeb("GET", "chat/"+string(record.Chat)+"/with_data", nil, 401))
	deny("bi", "revoked", deniedWeb("GET", boardPath, nil, 401))
	if !privateBI {
		deny("bi", "revoked_reopen", deniedWeb("GET", boardPath, nil, 401))
	}
	deny("mcp", "revoked", func() int64 {
		reply := mcp(sql)
		require.NoError(t, reply.err)
		require.Equal(t, 401, reply.status)
		require.False(t, bytes.Contains(reply.body, []byte("order_id")))
		return 0
	})
	if s.column == accessreport.FixtureColumn {
		s.checkSyntheticEvidence(t, ctx, database, expected, observed, privateBI)
	}
	result, err := accessreport.Compare(database, expected, observed)
	require.NoError(t, err)
	require.True(t, result.Passed)
	// Send the same measured records through the operator's strict intake.
	f := newAdminFixture(t)
	token := taskGrantTestToken(t, f, rbac.DefaultTenantID, "isolated-review", []string{rbac.PermissionDatasourceManage, rbac.PermissionStrategyManage, rbac.PermissionRoleManage, rbac.PermissionUserManage})
	files, err := json.Marshal([]any{map[string]any{"database": database, "records": expected}, map[string]any{"database": database, "records": observed}})
	require.NoError(t, err)
	status, body := f.request("POST", "/api/v1/access-reviews/compare", token, string(files))
	require.Equal(t, 200, status)
	var reply struct {
		Data struct {
			Passed  bool
			Records []reviewRow
		}
	}
	require.NoError(t, json.Unmarshal([]byte(body), &reply))
	require.True(t, reply.Data.Passed)
	require.Len(t, reply.Data.Records, len(observed))
	for i, r := range reply.Data.Records {
		got := r.Check
		got.Record.AuditID = r.AuditID
		require.Equal(t, result.Checks[i], got)
	}
	t.Logf("ACCESS_REVIEW_HTTP=PASS database=%s observations=%d preflight_model_calls=0", database, len(observed))
	t.Logf("CROSS_CHANNEL=PASS database=%s records=%d distinct_allow_audits=%d same_employee=true", database, len(observed), len(used))
}

// Use actual audit events emitted by the three entry points. Revocation
// before a query has no query audit and must stay unverified.
func (s webQATestSession) checkSyntheticEvidence(t *testing.T, ctx context.Context, db string, expected, observed []accessreport.Record, privateBI bool) {
	t.Helper()
	h := Handler{deps: Deps{Runtime: s.runtime}}
	actor := rbac.Principal{TenantID: s.binding.TenantID, Permissions: []string{rbac.PermissionAuditView}}
	plan, err := json.Marshal(map[string]any{"database": db, "records": expected})
	require.NoError(t, err)
	batch := accessreport.Batch{Plan: plan, Round: "initial", Baseline: "isolated"}
	digest := accessreport.PlanDigest(db, expected)
	req := httptest.NewRequestWithContext(ctx, "POST", "/api/v1/access-reviews/capture", nil)
	captured := map[string]bool{}
	for _, o := range observed {
		if o.AuditID <= 0 {
			continue
		}
		body, err := json.Marshal(map[string]any{"plan_sha256": digest, "round": batch.Round, "baseline": batch.Baseline, "audit_id": strconv.FormatInt(o.AuditID, 10), "case": o.Case, "phase": o.Phase})
		require.NoError(t, err)
		w := httptest.NewRecorder()
		h.captureReview(w, req, actor, body)
		require.Equalf(t, 200, w.Code, "capture %s/%s audit %d", o.Channel, o.Phase, o.AuditID)
		var reply struct{ Data accessreport.Receipt }
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &reply))
		require.True(t, reply.Data.ValidateCapture())
		r := reply.Data.Records[0]
		require.Equal(t, o.Channel, r.Channel)
		require.Equal(t, o.Scope, r.Scope)
		require.Equal(t, o.Outcome, r.Outcome)
		require.Equal(t, o.AuditID, r.AuditID)
		require.NotContains(t, w.Body.String(), "HIDDEN_NOTE")
		require.NotContains(t, w.Body.String(), "SELECT ")
		raw, err := json.Marshal(reply.Data)
		require.NoError(t, err)
		batch.Files = append(batch.Files, raw)
		captured[o.Channel+"/"+o.Phase] = true
	}
	require.Equal(t, !privateBI, captured["bi/query"])
	require.Equal(t, map[bool]int{true: 11, false: 13}[privateBI], len(observed))
	for _, step := range []string{"qa/query", "mcp/query", "mcp/restricted"} {
		require.True(t, captured[step], step)
	}
	payload, err := json.Marshal(batch)
	require.NoError(t, err)
	w := httptest.NewRecorder()
	h.batchReview(w, req, actor, payload)
	require.Equal(t, 200, w.Code)
	var report struct{ Data accessreport.BatchReport }
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &report))
	require.Equal(t, len(batch.Files), report.Data.Matched)
	require.False(t, report.Data.Passed)
	for _, r := range report.Data.Findings {
		if r.Sample == nil {
			require.Equal(t, "missing", r.Audit)
			continue
		}
		require.Equal(t, "matched", r.Audit)
	}
	t.Logf("SYNTHETIC_RECEIPTS=PASS database=%s collected=%d missing=%d checks=%d private_bi=%v partial_pass=false", db, len(batch.Files), len(expected)-len(batch.Files), len(expected), privateBI)
}
