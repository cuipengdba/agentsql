package adminapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/cuipengdba/agentsql/internal/store"
	"github.com/stretchr/testify/require"
)

const tableReviewPath = "/api/v1/agents/agent-1/effective-access"
const tableReviewRequest = `{"datasource_id":"ds-1","table_target":{"schema":"public","table":"customers"}}`

func TestAgentTableReviewAfterRevocation(t *testing.T) {
	f := newAdminFixture(t)
	ctx := context.Background()
	policies := f.store.Policies()
	add := func(id, typ, name, action string) {
		t.Helper()
		row := model.Policy{ID: id, AgentID: f.agent.ID, DatasourceID: f.datasource.ID, ObjectType: typ, ObjectName: name, Action: action}
		if typ == "column" {
			row.Columns = stringPointerAdmin("id")
		}
		_, err := policies.Create(ctx, row)
		require.NoError(t, err)
	}
	check := func(state string, allows, denies []string) {
		t.Helper()
		status, body := f.request(http.MethodPost, tableReviewPath, f.adminToken, tableReviewRequest)
		require.Equal(t, http.StatusOK, status, body)
		var envelope struct {
			Data agentAccessInventory `json:"data"`
		}
		require.NoError(t, json.Unmarshal([]byte(body), &envelope))
		view := envelope.Data
		require.False(t, view.ReadAt.IsZero())
		require.Empty(t, view.Current.SQLState)
		require.NotNil(t, view.TableMatch)
		require.Equal(t, "public", view.TableMatch.Schema)
		require.Equal(t, "customers", view.TableMatch.Table)
		require.Equal(t, state, view.TableMatch.State)
		require.ElementsMatch(t, allows, view.TableMatch.AllowPolicyIDs)
		require.ElementsMatch(t, denies, view.TableMatch.DenyPolicyIDs)
		require.NotNil(t, view.TableMatch.AllowPolicyIDs)
		require.NotNil(t, view.TableMatch.DenyPolicyIDs)
		require.Zero(t, f.pinger.calls)
	}
	before, err := f.store.AuditLogs().Page(ctx, 1, 1)
	require.NoError(t, err)
	check("candidate", []string{"policy-1"}, nil)
	after, err := f.store.AuditLogs().Page(ctx, 1, 1)
	require.NoError(t, err)
	require.Equal(t, before.Total, after.Total)
	add("schema-allow", "schema", "public.*", "allow")
	add("global-allow", "database", "*", "allow")
	add("column-only", "column", "public.customers", "allow")
	add("unqualified", "table", "customers", "allow")
	add("other-schema", "table", "private.customers", "deny")
	require.NoError(t, policies.Delete(ctx, "policy-1"))
	check("candidate", []string{"schema-allow", "global-allow"}, nil)
	add("deny-exact", "table", "public.customers", "deny")
	add("deny-schema", "schema", "public.*", "deny")
	check("deny", []string{"schema-allow", "global-allow"}, []string{"deny-exact", "deny-schema"})
	require.NoError(t, policies.Delete(ctx, "global-allow"))
	require.NoError(t, policies.Delete(ctx, "schema-allow"))
	check("deny", nil, []string{"deny-exact", "deny-schema"})
	require.NoError(t, policies.Delete(ctx, "deny-exact"))
	require.NoError(t, policies.Delete(ctx, "deny-schema"))
	check("no_allow", nil, nil)
	status, body := f.request(http.MethodPost, tableReviewPath, f.adminToken, `{"datasource_id":"ds-1","sql":"SELECT id FROM public.customers LIMIT 1"}`)
	require.Equal(t, http.StatusOK, status)
	require.Contains(t, body, `"sql_state":"table_blocked"`)
	require.Contains(t, body, `"state":"deny"`)
	require.NotContains(t, body, `"table_match"`)
}

func TestAgentTableReviewScopeAndIdentity(t *testing.T) {
	f := newAdminFixture(t)
	for _, permission := range []string{rbac.PermissionDatasourceManage, rbac.PermissionStrategyManage} {
		token := taskGrantTestToken(t, f, rbac.DefaultTenantID, "review-"+permission, []string{permission})
		status, body := f.request(http.MethodPost, tableReviewPath, token, tableReviewRequest)
		require.Equal(t, http.StatusForbidden, status)
		require.NotContains(t, body, "policy-1")
	}
	permits := []string{rbac.PermissionDatasourceManage, rbac.PermissionStrategyManage}
	foreign := taskGrantTestToken(t, f, "another-workspace", "review-foreign", permits)
	status, body := f.request(http.MethodPost, tableReviewPath, foreign, tableReviewRequest)
	require.Equal(t, http.StatusNotFound, status)
	require.NotContains(t, body, "customers")
	status, _ = f.request(http.MethodPut, "/api/v1/agent-access", f.adminToken, `{"mode":"disabled","revision":0}`)
	require.Equal(t, http.StatusOK, status)
	local := taskGrantTestToken(t, f, rbac.DefaultTenantID, "review-local", permits)
	status, body = f.request(http.MethodPost, tableReviewPath, local, tableReviewRequest)
	require.Equal(t, http.StatusOK, status)
	require.Contains(t, body, `"key_state":"workspace_paused"`)
	require.Contains(t, body, `"allow_policy_ids":["policy-1"]`)
	require.NotContains(t, body, `"task_grants"`)
	require.Zero(t, f.pinger.calls)
}

func TestAgentTableReviewRejectsAmbiguousTargets(t *testing.T) {
	f := newAdminFixture(t)
	for _, value := range []string{"", "*", "public.customers", " customers", "customers ", "Customers", "\"customers\"", "a;SELECT", strings.Repeat("x", 64)} {
		for _, field := range []string{"schema", "table"} {
			input := map[string]string{"schema": "public", "table": "customers"}
			input[field] = value
			raw, err := json.Marshal(map[string]any{"datasource_id": "ds-1", "table_target": input})
			require.NoError(t, err)
			status, body := f.request(http.MethodPost, tableReviewPath, f.adminToken, string(raw))
			require.Equal(t, http.StatusUnprocessableEntity, status, body)
			require.NotContains(t, body, "policy-1")
		}
	}
	status, _ := f.request(http.MethodPost, tableReviewPath, f.adminToken, `{"datasource_id":"ds-1","sql":"SELECT 1","table_target":{"schema":"public","table":"customers"}}`)
	require.Equal(t, http.StatusUnprocessableEntity, status)
	_, err := f.store.Datasources().Create(context.Background(), model.Datasource{
		ID: "ds-mysql", Name: "Other", DBType: "mysql", Host: "db", Port: 3306, Database: "app", Username: "reader", ConnLimit: 1, StmtTimeoutMS: 5000, RowLimit: 100,
	}, "synthetic")
	require.NoError(t, err)
	status, body := f.request(http.MethodPost, tableReviewPath, f.adminToken, strings.Replace(tableReviewRequest, "ds-1", "ds-mysql", 1))
	require.Equal(t, http.StatusUnprocessableEntity, status, body)
	require.NotContains(t, body, "table_match")
	require.Zero(t, f.pinger.calls)
}

func TestAgentTableReviewSnapshotLimit(t *testing.T) {
	f := newAdminFixture(t)
	for i := 1; i <= store.AgentAccessSnapshotLimit; i++ {
		_, err := f.store.Policies().Create(context.Background(), model.Policy{
			ID: fmt.Sprintf("extra-%03d", i), AgentID: f.agent.ID, DatasourceID: f.datasource.ID,
			ObjectType: "table", ObjectName: fmt.Sprintf("public.extra_%03d", i), Action: "allow",
		})
		require.NoError(t, err)
	}
	status, body := f.request(http.MethodPost, tableReviewPath, f.adminToken, tableReviewRequest)
	require.Equal(t, http.StatusUnprocessableEntity, status)
	require.NotContains(t, body, "table_match")
	require.NotContains(t, body, "policy-1")
	require.Zero(t, f.pinger.calls)
}
