package adminapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/cuipengdba/agentsql/internal/bootstrap"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/cuipengdba/agentsql/internal/store"
	"github.com/stretchr/testify/require"
)

// Both business engines run this against the same two trusted applications
// used by the real CAS fixture. No user, SQL or tenant selector goes into a
// comparison. Actual MCP calls below are independent authorization checks.
type comparisonDatabase struct {
	server                          *httptest.Server
	runtime                         *bootstrap.Runtime
	root, agent, other, ds, dialect string
}

func (f comparisonDatabase) request(t *testing.T, ctx context.Context, agent string, body any, status int) []byte {
	t.Helper()
	method, path := http.MethodGet, "mcp-comparison-options"
	var raw []byte
	if body != nil {
		method, path = http.MethodPost, "mcp-comparison"
		var err error
		raw, err = json.Marshal(body)
		require.NoError(t, err)
	}
	req, err := http.NewRequestWithContext(ctx, method, f.server.URL+"/api/v1/agents/"+agent+"/"+path, bytes.NewReader(raw))
	require.NoError(t, err)
	req.Header.Set("Authorization", f.root)
	req.Header.Set("Content-Type", "application/json")
	res, err := f.server.Client().Do(req)
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, status, res.StatusCode, path)
	require.Equal(t, "no-store", res.Header.Get("Cache-Control"))
	result, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	for _, s := range []string{"EAST", "ACME", "E101", "E102", "sampleAlice", "HIDDEN_NOTE", "mcp_scope_v1:", "tenant_value", "portal.example.org", "BEGIN PUBLIC KEY", "private_note", "api_key", "password"} {
		if bytes.Contains(result, []byte(s)) {
			t.Fatal("comparison returned a fixed value, policy detail, ungranted column or connection detail")
		}
	}
	return result
}

func (f comparisonDatabase) compare(t *testing.T, ctx context.Context, reverse bool, groups, otherGroups []string, review *mcpComparisonReview, status int) mcpComparisonResult {
	t.Helper()
	a, b := f.agent, f.other
	if reverse {
		a, b = b, a
	}
	body := map[string]any{"other_agent_id": b, "datasource_id": f.ds, "groups": groups, "other_groups": otherGroups}
	if review != nil {
		body["review"] = review
	}
	result := f.request(t, ctx, a, body, status)
	if status != http.StatusOK {
		if bytes.Contains(result, []byte(`"row_change"`)) || bytes.Contains(result, []byte(`"digest"`)) {
			t.Fatal("stale review returned prior conclusions")
		}
		return mcpComparisonResult{}
	}
	var reply adminE2EEnvelope[mcpComparisonResult]
	require.NoError(t, json.Unmarshal(result, &reply))
	v := reply.Data
	require.Equal(t, a, v.Left.AgentID)
	require.Equal(t, b, v.Right.AgentID)
	require.ElementsMatch(t, groups, v.Left.Groups)
	require.ElementsMatch(t, otherGroups, v.Right.Groups)
	for _, side := range []mcpComparisonSide{v.Left, v.Right} {
		require.Equal(t, f.ds, side.DatasourceID)
		require.Equal(t, f.dialect, side.Dialect)
		require.NotNil(t, side.References)
		require.NotNil(t, side.Outputs)
		require.NotNil(t, side.Issues)
	}
	require.NotNil(t, v.Reasons)
	require.NotNil(t, v.AddedOutputs)
	require.NotNil(t, v.RemovedOutputs)
	require.Regexp(t, `^[a-f0-9]{64}$`, v.Review.Digest)
	readAt, err := time.Parse(time.RFC3339, v.ReadAt)
	require.NoError(t, err)
	until, err := time.Parse(time.RFC3339, v.Review.ExpiresAt)
	require.NoError(t, err)
	require.True(t, until.After(readAt))
	return v
}

func (f comparisonDatabase) extra() string {
	if f.dialect == "postgres" {
		return "display_label"
	}
	return "status"
}

// Compare full metadata in memory. Never log snapshots on failure.
func (f comparisonDatabase) state(t *testing.T, ctx context.Context) []any {
	t.Helper()
	tenant, err := store.WithTenant(ctx, rbac.DefaultTenantID)
	require.NoError(t, err)
	st := f.runtime.Store
	roles, err := st.RBAC().ListRoles(tenant, rbac.DefaultTenantID)
	require.NoError(t, err)
	tool := "query"
	queries, err := st.AuditLogs().FilteredPage(tenant, model.AuditFilter{MCPTool: &tool}, 1, 1)
	require.NoError(t, err)
	state := []any{roles, queries.Total}
	for _, id := range []string{f.agent, f.other} {
		s, err := st.ReadAgentAccessSnapshot(tenant, id, f.ds, true)
		require.NoError(t, err)
		s.ReadAt = time.Time{}
		state = append(state, s)
	}
	return state
}

func (f comparisonDatabase) exercise(t *testing.T, ctx context.Context, shared bool) mcpComparisonReview {
	t.Helper()
	before := f.state(t, ctx)
	mode := "direct"
	verifyReads := func() {}
	if shared {
		mode = "exchange"
		// Only this extra, opt-in fixture has database-side read counters.
		reads := sessionReadCounter(t, ctx, f.dialect == "postgres")
		n := reads()
		// The paired session test checks that this counter increases on a real query.
		verifyReads = func() { require.Equal(t, n, reads(), "comparison read business data") }
	}
	var options adminE2EEnvelope[mcpComparisonOptionsResult]
	require.NoError(t, json.Unmarshal(f.request(t, ctx, f.agent, nil, 200), &options))
	require.Equal(t, f.agent, options.Data.AgentID)
	require.Len(t, options.Data.Services, 2)
	for i, s := range options.Data.Services {
		require.Equal(t, []string{f.agent, f.other}[i], s.AgentID)
		require.Equal(t, f.ds, s.DatasourceID)
		require.True(t, s.Enabled)
		require.Equal(t, []string{"east", "sales"}, s.Groups)
	}
	sales, east := []string{"sales"}, []string{"east"}
	compare := func(left, right []string) mcpComparisonResult { return f.compare(t, ctx, false, left, right, nil, 200) }
	diff := compare(sales, sales)
	require.Equal(t, mode, diff.Left.Mode)
	require.Equal(t, "direct", diff.Right.Mode)
	require.Equal(t, "conditional", diff.Left.State)
	require.Equal(t, "conditional", diff.Right.State)
	require.Equal(t, "self", diff.Left.Scope)
	require.Equal(t, "fixed", diff.Right.Scope)
	require.Equal(t, "review", diff.RowChange)
	require.Contains(t, diff.Reasons, "different_predicate")
	require.Equal(t, "wider", diff.OutputChange)
	require.Equal(t, []string{f.extra()}, diff.AddedOutputs)
	require.Empty(t, diff.RemovedOutputs)
	require.Contains(t, diff.Left.References, "owner_id")
	if f.dialect == "mysql" {
		require.Equal(t, []string{"order_id"}, diff.Left.Outputs)
		require.Contains(t, diff.Left.References, "status")
		require.NotContains(t, diff.Right.Outputs, "owner_id")
	}
	reverse := f.compare(t, ctx, true, sales, sales, nil, 200)
	require.Equal(t, "narrower", reverse.OutputChange)
	require.Empty(t, reverse.AddedOutputs)
	require.Equal(t, []string{f.extra()}, reverse.RemovedOutputs)
	self := compare(sales, east)
	require.Equal(t, "same", self.RowChange)
	require.Contains(t, self.Reasons, "same_employee_assumption")
	fixed := compare(east, sales)
	require.Equal(t, "same", fixed.RowChange)
	require.Equal(t, "fixed", fixed.Left.Scope)
	require.Equal(t, "fixed", fixed.Right.Scope)
	clash := compare([]string{"sales", "east"}, sales)
	require.Equal(t, "conflict", clash.Left.State)
	require.Contains(t, clash.Left.Issues, "scope_conflict")
	require.Equal(t, "blocked", clash.RowChange)
	require.Equal(t, "blocked", clash.OutputChange)
	missing := compare([]string{"unmapped"}, east)
	require.Equal(t, "missing_mapping", missing.Left.State)
	require.Contains(t, missing.Left.Issues, "group_unmapped")
	require.Contains(t, missing.Reasons, "mapping_missing")
	require.Equal(t, "wider", missing.RowChange)
	require.Equal(t, "narrower", compare(east, []string{"unmapped"}).RowChange)
	checked := f.compare(t, ctx, false, sales, sales, &diff.Review, 200)
	require.Equal(t, diff.Review, checked.Review)
	require.True(t, reflect.DeepEqual(before, f.state(t, ctx)), "comparison changed roles, Agent, policy, grants or MCP query audit count")
	verifyReads()
	t.Logf("MCP_COMPARISON_%s_%s_ROLES_CONFLICT_MAPPING_COLUMNS_READ_ONLY=PASS", f.dialect, mode)
	return diff.Review
}

func (f comparisonDatabase) afterRevocation(t *testing.T, ctx context.Context, review mcpComparisonReview) {
	t.Helper()
	sales := []string{"sales"}
	f.compare(t, ctx, false, sales, sales, &review, http.StatusConflict)
	current := f.compare(t, ctx, false, sales, sales, nil, http.StatusOK)
	require.Equal(t, "blocked", current.Left.State)
	require.Contains(t, current.Left.Issues, "role_unavailable")
	require.Equal(t, "blocked", current.RowChange)
	t.Logf("MCP_COMPARISON_%s_ROLE_REVOKED_RECHECK_CONFLICT=PASS", f.dialect)
}

// On MySQL the extra column was a filter reference on the baseline. On
// PostgreSQL enrollment grants both uses, so a public fixture label is added
// only to the second service. Both requests use the same employee and SQL.
func (f comparisonDatabase) checkColumns(t *testing.T, ctx context.Context, rows, api, proof, otherAPI, otherProof string) {
	t.Helper()
	sql := strings.Replace(rows, "SELECT order_id FROM", "SELECT order_id, "+f.extra()+" FROM", 1)
	require.NotEqual(t, rows, sql)
	call := func(key, assertion string) (string, adminE2EPipelineData) {
		t.Helper()
		reply := queryMCPScopeWithHeader(ctx, f.server, key, assertion, f.ds, sql, false, "X-AgentSQL-CAS-Assertion")
		require.NoError(t, reply.err)
		require.Equal(t, 200, reply.status)
		for _, value := range []string{key, assertion, "sampleAlice", "E101", "ACME", "EAST", "HIDDEN_NOTE"} {
			if bytes.Contains(reply.body, []byte(value)) {
				t.Fatal("MCP query exposed a credential, subject, scope or hidden field")
			}
		}
		var rpc struct {
			Result struct {
				Tool struct {
					Decision string               `json:"decision"`
					Data     adminE2EPipelineData `json:"data"`
				} `json:"structuredContent"`
			} `json:"result"`
		}
		require.NoError(t, json.Unmarshal(reply.body, &rpc))
		return rpc.Result.Tool.Decision, rpc.Result.Tool.Data
	}
	denied, base := call(api, proof)
	require.Contains(t, []string{"deny", "error"}, denied)
	require.Nil(t, base.Result)
	allowed, other := call(otherAPI, otherProof)
	require.Equal(t, "allow", allowed)
	require.NotNil(t, other.Result)
	require.Positive(t, other.AuditID)
	pg := f.dialect == "postgres"
	want := [][]string{{orderID(pg, "101"), "paid"}, {orderID(pg, "103"), "shipped"}}
	require.ElementsMatch(t, want, other.Result.Rows)
	t.Logf("MCP_COMPARISON_%s_MCP_EXTRA_OUTPUT_BASELINE_DENIED_OTHER_ALLOWED=PASS", f.dialect)
}
