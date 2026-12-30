package pipeline

import (
	"strings"

	"github.com/cuipengdba/agentsql/internal/accessreport"
	"github.com/cuipengdba/agentsql/internal/model"
)

// No permission, execution or output decision depends on this optional
// audit extension. Never examine business result cells to build a receipt.
func syntheticAudit(req Request, a *model.Agent, ds *model.Datasource, ast *model.AST, response Response, decision string) *accessreport.AuditFixture {
	if req.MCPTool != "query" || a == nil || ds == nil || ds.TenantID != a.TenantID || ds.ID != req.DatasourceID ||
		!accessreport.FixtureEnabled(a.TenantID, a.ID, ds.ID) || (ds.DBType != "postgres" && ds.DBType != "mysql" && ds.DBType != "pg") ||
		ast == nil || ast.StmtType != "SELECT" || ast.IsMulti || len(ast.Tables) != 1 || ast.Tables[0].Table != accessreport.FixtureTable {
		return nil
	}
	f := &accessreport.AuditFixture{Channel: "mcp"}
	if req.DelegatedBindingID != "" {
		if req.FixtureChannel != "qa" && req.FixtureChannel != "bi" {
			return nil
		}
		f.Channel = req.FixtureChannel
	}
	switch decision {
	case "deny":
	case "allow", "warn":
		if response.Result == nil {
			return nil
		}
		f.Summarize(response.Result.Columns, response.Result.Rows, response.Result.Truncated)
	case "error":
		f.Detail = "unavailable"
		if strings.Contains(strings.ToLower(response.ErrorCode), "timeout") {
			f.Detail = "timeout"
		}
	default:
		return nil
	}
	return f
}
