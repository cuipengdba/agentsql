package pipeline

import (
	"github.com/cuipengdba/agentsql/internal/accessreport"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestSyntheticAuditFullyOptIn(t *testing.T) {
	req := Request{DatasourceID: "db", MCPTool: "query", FixtureChannel: "bi"}
	agent := &model.Agent{ID: "agent", TenantID: "tenant"}
	ds := &model.Datasource{ID: "db", DBType: "mysql", TenantID: "tenant"}
	ast := &model.AST{StmtType: "SELECT", Tables: []model.ObjectRef{{Table: accessreport.FixtureTable}}}
	result := Response{Result: &model.QueryResult{Columns: []string{accessreport.FixtureColumn}, Rows: [][]string{{"102"}}}}
	project := func() *accessreport.AuditFixture { return syntheticAudit(req, agent, ds, ast, result, "allow") }
	t.Setenv("AGENTSQL_SYNTHETIC_REVIEW", "")
	require.Nil(t, project())
	t.Setenv("AGENTSQL_SYNTHETIC_REVIEW", "tenant/agent/db")
	require.Equal(t, "mcp", project().Channel)
	require.Equal(t, accessreport.Scope([]int64{102}), project().Scope)
	req.DelegatedBindingID = "binding"
	require.Equal(t, "bi", project().Channel)
	req.FixtureChannel = "qa"
	ds.DBType = "postgres"
	require.Equal(t, "qa", project().Channel)
	require.Equal(t, "timeout", syntheticAudit(req, agent, ds, ast, Response{ErrorCode: "execution_timeout"}, "error").Detail)
	ast.Tables[0].Table = "real_table"
	require.Nil(t, project())
}
