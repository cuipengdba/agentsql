package authorizedexecute

import (
	"context"
	"errors"
	"testing"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/parser"
	"github.com/stretchr/testify/require"
)

func TestMySQLScopeVerifiesPrincipalAndCurrentGrant(t *testing.T) {
	template := `mcp_scope_v1:{"tenant_column":"tenant","tenant_value":"ACME","owner_column":"owner","roles":[{"role_id":"staff","scope":"self"}],"users":[{"user_id":"a","value":"E101"}]}`
	fresh := func() authorizedSelectRequest {
		table := model.Policy{ID: "scope", TenantID: "t", AgentID: "agent", DatasourceID: "ds", Revision: 3, ObjectType: "table", ObjectName: "orders", Action: "allow", RowFilter: &template}
		grants := table
		grants.ID, grants.ObjectType, grants.ObjectName, grants.RowFilter = "grant", "column", "app.orders", nil
		return authorizedSelectRequest{SQL: "SELECT id FROM app.orders", Datasource: model.Datasource{ID: "ds", TenantID: "t", DBType: "mysql", Database: "app"},
			ColumnAuthorizationRequest: ColumnAuthorizationRequest{Agent: model.Agent{ID: "agent", TenantID: "t", Level: "readonly"},
				Policies: []model.Policy{table, grants}, ControlRevisionDigest: "scope:1", MySQLScopeUser: "a", MySQLScopeRoles: []string{"staff"}, CheckMCPScope: func(context.Context) error { return nil }}}
	}
	resolve := func(req *authorizedSelectRequest) (mysqlScopePlan, error) {
		shape, err := parser.ParseMySQLColumnSelectShape(req.SQL)
		require.NoError(t, err)
		return resolveMySQLScope(context.Background(), req, &shape)
	}
	request := fresh()
	original := request.Policies
	plan, err := resolve(&request)
	require.NoError(t, err)
	require.Equal(t, []string{"ACME", "E101"}, plan.values)
	require.NotContains(t, request.SQL, "E101")
	require.Equal(t, "orders", original[0].ObjectName)
	require.Equal(t, "app.orders", request.Policies[0].ObjectName)
	raw := "owner = 'E101'"
	for _, change := range []func(*authorizedSelectRequest){
		func(r *authorizedSelectRequest) { r.MySQLScopeUser = "missing" },
		func(r *authorizedSelectRequest) { r.MySQLScopeRoles = []string{"other"} },
		func(r *authorizedSelectRequest) { r.Agent.TaskGrantID = "task" },
		func(r *authorizedSelectRequest) { r.Agent.Level = "ddl" },
		func(r *authorizedSelectRequest) { r.Datasource.TenantID = "another" },
		func(r *authorizedSelectRequest) { r.Policies[0].ObjectName = "another.orders" },
		func(r *authorizedSelectRequest) { r.Policies[0].RowFilter = &raw },
		func(r *authorizedSelectRequest) { r.Policies[1].ObjectName = "app.other" },
		func(r *authorizedSelectRequest) { r.Policies = r.Policies[:1] },
		func(r *authorizedSelectRequest) { r.Policies = append(r.Policies, r.Policies[1]) },
		func(r *authorizedSelectRequest) { r.CheckMCPScope = nil },
		func(r *authorizedSelectRequest) {
			r.CheckMCPScope = func(context.Context) error { return errors.New("revoked") }
		},
	} {
		r := fresh()
		change(&r)
		_, err := resolve(&r)
		require.Error(t, err)
		require.Equal(t, "SELECT id FROM app.orders", r.SQL)
	}
}
