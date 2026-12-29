package adminapi

import (
	"encoding/json"
	"github.com/cuipengdba/agentsql/internal/accessreport"
	"github.com/cuipengdba/agentsql/internal/model"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/stretchr/testify/require"
)

func TestAccessReviewStrictComparison(t *testing.T) {
	f := newAdminFixture(t)
	limited := taskGrantTestToken(t, f, rbac.DefaultTenantID, "review-limited", []string{rbac.PermissionDatasourceManage})
	actor := taskGrantTestToken(t, f, rbac.DefaultTenantID, "reviewer", []string{rbac.PermissionDatasourceManage, rbac.PermissionStrategyManage, rbac.PermissionRoleManage, rbac.PermissionUserManage})
	send := func(mode, token, body string, code int) string {
		t.Helper()
		req := httptest.NewRequest("POST", "/api/v1/access-reviews/"+mode, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", token)
		resp := httptest.NewRecorder()
		f.handler.ServeHTTP(resp, req)
		require.Equal(t, code, resp.Code, resp.Body.String())
		require.NotContains(t, resp.Body.String(), "private-data")
		return resp.Body.String()
	}
	var records []map[string]any
	for _, ch := range []string{"qa", "mcp", "bi"} {
		for _, phase := range []string{"query", "restricted", "revoked"} {
			records = append(records, map[string]any{"case": 1, "channel": ch, "phase": phase, "outcome": "deny"})
		}
	}
	file := func() string {
		b, err := json.Marshal(map[string]any{"database": "mysql", "records": records})
		require.NoError(t, err)
		return string(b)
	}
	plan := file()
	send("plan", limited, plan, 403)
	send("plan", actor, plan, 200)
	send("plan", actor, strings.Replace(plan, "{", `{"database":"private-data",`, 1), 400)
	send("plan", actor, strings.Replace(plan, "deny", "error", 1), 400)
	for _, r := range records {
		r["at"] = "2026-01-02T00:00:00Z"
		r["audit_id"] = int64(9007199254740993)
	}
	raw := file()
	send("evidence", actor, raw, 403)
	require.Contains(t, send("observations", actor, raw, 200), `"audit_id":"9007199254740993"`)
	compare := func(actual string, code int) string { return send("compare", actor, "["+plan+","+actual+"]", code) }
	require.Contains(t, compare(raw, 200), `"passed":true`)
	require.Contains(t, compare(strings.Replace(raw, "deny", "error", 1), 200), "unverified")
	compare(strings.Replace(raw, "mysql", "postgres", 1), 400)
	records = records[:8]
	send("observations", actor, file(), 200)
	compare(file(), 400)
}

func TestAccessReviewEvidenceBounded(t *testing.T) {
	db, tool, agent, source := "mysql", "query", "agent", "source"
	now := time.Now().UTC()
	row := accessreport.Record{AuditID: 44, At: now, Outcome: "allow"}
	entry := model.AuditLog{ID: 44, TS: now, Decision: "allow", TenantID: "demo", DBType: &db, MCPTool: &tool, AgentID: &agent, DatasourceID: &source}
	require.True(t, reviewCandidate(entry, "demo", "mysql", row))
	require.False(t, reviewCandidate(entry, "other", "mysql", row))
	require.False(t, reviewCandidate(entry, "demo", "postgres", row))
	entry.Decision = "deny"
	require.False(t, reviewCandidate(entry, "demo", "mysql", row))
	entry.Decision = "allow"
	entry.TS = now.Add(-2 * time.Minute)
	require.False(t, reviewCandidate(entry, "demo", "mysql", row))
}
