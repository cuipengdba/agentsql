package adminapi

import (
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/cuipengdba/agentsql/internal/accessreport"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/stretchr/testify/require"
)

func TestAccessBatchExactLookupBeyondPageAndScopedCapture(t *testing.T) {
	f := newAdminFixture(t)
	actor := taskGrantTestToken(t, f, rbac.DefaultTenantID, "fixture-reviewer", []string{rbac.PermissionDatasourceManage, rbac.PermissionStrategyManage, rbac.PermissionRoleManage, rbac.PermissionUserManage, rbac.PermissionAuditView})
	user := taskGrantTestToken(t, f, rbac.DefaultTenantID, "fixture-noaudit", []string{rbac.PermissionDatasourceManage, rbac.PermissionStrategyManage, rbac.PermissionRoleManage, rbac.PermissionUserManage})
	db, tool, agent, source := "mysql", "query", "fixture-agent", "fixture-db"
	digest := accessreport.Scope(nil)
	private := "private-data"
	details := `{"fixture_review":{"channel":"bi","scope":"` + digest + `"}}`
	var first model.AuditLog
	for i := 0; i < 105; i++ {
		entry, e := f.store.AuditLogs().Insert(t.Context(), model.AuditLog{AgentID: &agent, DatasourceID: &source, MCPTool: &tool, DBType: &db, Decision: "allow", SQLRaw: &private, DetailsJSON: &details})
		require.NoError(t, e)
		if i == 0 {
			first = entry
		}
	}
	body := `{"audit_id":"` + strconv.FormatInt(first.ID, 10) + `","case":1,"phase":"query","plan_sha256":"` + strings.Repeat("a", 64) + `","round":"day","baseline":"v1"}`
	send := func(token string, code int) string {
		req := httptest.NewRequest("POST", "/api/v1/access-reviews/capture", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", token)
		res := httptest.NewRecorder()
		f.handler.ServeHTTP(res, req)
		require.Equal(t, code, res.Code, res.Body.String())
		require.NotContains(t, res.Body.String(), private)
		return res.Body.String()
	}
	t.Setenv("AGENTSQL_SYNTHETIC_REVIEW", "")
	send(user, 403)
	send(actor, 404)
	t.Setenv("AGENTSQL_SYNTHETIC_REVIEW", rbac.DefaultTenantID+"/"+agent+"/"+source)
	raw := send(actor, 200)
	require.Contains(t, raw, digest)
	var rec struct {
		Data accessreport.Receipt `json:"data"`
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &rec))
	require.Len(t, rec.Data.Records, 1)
	row := rec.Data.Records[0]
	require.Equal(t, "matched", validateReviewEvent(first, first.TenantID, db, row))
	require.Equal(t, "missing", validateReviewEvent(first, "other", db, row))
	row.Channel = "mcp"
	require.Equal(t, "conflict", validateReviewEvent(first, first.TenantID, db, row))
	first.DetailsJSON = nil
	require.Equal(t, "query_only", validateReviewEvent(first, first.TenantID, db, row))
}
