package authorizedexecute

import (
	"fmt"
	"testing"

	"github.com/cuipengdba/agentsql/internal/authorizedexecute/internal/businessdb"
	"github.com/cuipengdba/agentsql/internal/columnauth"
	"github.com/cuipengdba/agentsql/internal/mask"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/parser"
	"github.com/stretchr/testify/require"
)

func TestMySQLColumnJoinBindsAndAuthorizesBothTables(t *testing.T) {
	const query = `SELECT o.id AS order_id, c.phone FROM app.orders o JOIN app.customers c ON o.customer_id=c.id`
	shape, err := parser.ParseMySQLColumnJoinShape(query)
	require.NoError(t, err)
	catalogs := []businessdb.MySQLBoundCatalog{
		{ServerUUID: "instance", TableID: 80, Schema: "app", Table: "orders", Fingerprint: "orders-v1",
			Columns: []businessdb.MySQLBoundColumn{{Ordinal: 1, Name: "id", TypeDigest: "int"}, {Ordinal: 2, Name: "customer_id", TypeDigest: "int"}}},
		{ServerUUID: "instance", TableID: 81, Schema: "app", Table: "customers", Fingerprint: "customers-v1",
			Columns: []businessdb.MySQLBoundColumn{{Ordinal: 1, Name: "id", TypeDigest: "int"}, {Ordinal: 2, Name: "phone", TypeDigest: "varchar"}}},
	}
	request := authorizedSelectRequest{SQL: query, Datasource: model.Datasource{ID: "sales"},
		ColumnAuthorizationRequest: ColumnAuthorizationRequest{Agent: model.Agent{ID: "advisor", Status: "active", Level: "readonly"},
			PreliminaryAllowed: true, ControlRevisionDigest: "control-1"}}
	for index, catalog := range catalogs {
		policyID := fmt.Sprintf("rule-%d", index)
		stable := fmt.Sprintf("mysql:%s:%d", catalog.ServerUUID, catalog.TableID)
		fingerprint := catalog.Fingerprint
		policy := model.Policy{ID: policyID, AgentID: "advisor", DatasourceID: "sales", ObjectType: "column",
			ObjectName: catalog.Schema + "." + catalog.Table, Action: "allow", Revision: 2, RelationBindingID: &policyID,
			RelationBinding: &model.RelationPolicyBinding{ID: policyID, PolicyID: policyID, DatasourceID: "sales",
				SchemaName: catalog.Schema, RelationName: catalog.Table, StableObjectID: &stable,
				CatalogFingerprint: &fingerprint, Status: "healthy", Revision: 1}}
		for _, use := range shape.Relations[index].Uses {
			for _, column := range catalog.Columns {
				if column.Name == use.Name {
					policy.ColumnPermissions = append(policy.ColumnPermissions, model.PolicyColumnPermission{
						PolicyID: policyID, RelationEnrollmentID: policyID, ColumnOrdinal: column.Ordinal,
						ColumnName: column.Name, ColumnTypeDigest: column.TypeDigest, Usage: use.Usage, ParentRevision: 2})
				}
			}
		}
		request.Policies = append(request.Policies, policy)
	}
	nonce := []byte("0123456789abcdef0123456789abcdef")
	input, projections, err := mysqlColumnAuthorizationInput(request, shape.Relations[:], catalogs, shape.Outputs, nonce)
	require.NoError(t, err)
	require.Equal(t, []mask.IdentityRequest{
		{OutputIndex: 0, Sources: []mask.PhysicalColumn{{Schema: "app", Table: "orders", Column: "id", InputType: "int"}}},
		{OutputIndex: 1, Sources: []mask.PhysicalColumn{{Schema: "app", Table: "customers", Column: "phone", InputType: "varchar"}}},
	}, projections)
	allow := columnauth.Authorize(input)
	require.True(t, allow.Allowed(), "%s", allow.Reason())
	require.True(t, allow.Verify(input))

	for index, policy := range input.Policies {
		t.Run(policy.ObjectName+" missing join reference", func(t *testing.T) {
			revoked := input
			revoked.Policies = append([]model.Policy(nil), input.Policies...)
			revoked.Policies[index].ColumnPermissions = nil
			for _, permission := range policy.ColumnPermissions {
				if permission.Usage != string(columnauth.UsageReference) {
					revoked.Policies[index].ColumnPermissions = append(revoked.Policies[index].ColumnPermissions, permission)
				}
			}
			require.Equal(t, columnauth.ReasonColumnGrantMissing, columnauth.Authorize(revoked).Reason())
			require.False(t, allow.Verify(revoked))
		})
	}
	changedCatalogs := append([]businessdb.MySQLBoundCatalog(nil), catalogs...)
	changedCatalogs[1].TableID++
	changedCatalogs[1].Fingerprint = "customers-v2"
	changed, _, err := mysqlColumnAuthorizationInput(request, shape.Relations[:], changedCatalogs, shape.Outputs, nonce)
	require.NoError(t, err)
	require.Equal(t, columnauth.ReasonIdentityUnproven, columnauth.Authorize(changed).Reason())
	require.False(t, allow.Verify(changed))
}
