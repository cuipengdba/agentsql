package mcpserver

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cuipengdba/agentsql/internal/audit"
	"github.com/cuipengdba/agentsql/internal/auth"
	executor "github.com/cuipengdba/agentsql/internal/authorizedexecute"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/pipeline"
	"github.com/cuipengdba/agentsql/internal/repair"
	"github.com/cuipengdba/agentsql/internal/store"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

// TestPostgresApprovedWriteRealE2E requires a disposable PostgreSQL instance
// with public.customers(id, phone) and a user limited to SELECT/UPDATE on it.
func TestPostgresApprovedWriteRealE2E(t *testing.T) {
	host := os.Getenv("AGENTSQL_TEST_APPROVAL_PG_HOST")
	if host == "" {
		t.Skip("set AGENTSQL_TEST_APPROVAL_PG_HOST for real approved-write testing")
	}
	password := os.Getenv("AGENTSQL_TEST_APPROVAL_PG_PASSWORD")
	require.NotEmpty(t, password)
	port := 5432
	if raw := os.Getenv("AGENTSQL_TEST_APPROVAL_PG_PORT"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		require.NoError(t, err)
		port = parsed
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	fixture := newMCPFixture(t, "dml")
	datasource, err := fixture.runtime.Store.Datasources().Get(ctx, "ds-allowed")
	require.NoError(t, err)
	datasource.Host, datasource.Port, datasource.Database = host, port, "agentsqltest"
	datasource.Username = "agentsql_rw"
	_, err = fixture.runtime.Store.Datasources().Update(ctx, datasource, password)
	require.NoError(t, err)
	gateway := executor.NewGateway(false)
	t.Cleanup(func() { require.NoError(t, gateway.CloseAll()) })
	fixture.runtime.Pipeline, err = pipeline.New(pipeline.Ports{
		Authenticator:  auth.NewAuthenticator(fixture.runtime.Store.Agents()),
		Datasources:    fixture.runtime.Store.Datasources(),
		Policies:       fixture.runtime.Store.Policies(),
		Executors:      gateway,
		Approvals:      fixture.runtime.Store.Approvals(),
		TaskReadGrants: fixture.runtime.Store.TaskReadGrants(),
		Audit:          audit.NewRecorder(fixture.runtime.Store.AuditLogs()),
		Redactors:      fixture.redactors,
	}, mcpTestSecret)
	require.NoError(t, err)
	address := &url.URL{Scheme: "postgres", Host: host + ":" + strconv.Itoa(port), Path: "/agentsqltest"}
	address.User = url.UserPassword("agentsql_rw", password)
	query := address.Query()
	query.Set("sslmode", "disable")
	address.RawQuery = query.Encode()
	business, err := sql.Open("pgx", address.String())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, business.Close()) })
	readPhone := func() string {
		t.Helper()
		var phone string
		require.NoError(t, business.QueryRowContext(ctx, "SELECT phone FROM public.customers WHERE id=1").Scan(&phone))
		return phone
	}
	require.Equal(t, "before", readPhone())
	server, err := NewServer(ctx, Options{APIKey: fixture.handlers.apiKey, Runtime: fixture.runtime, Logger: zerolog.Nop()})
	require.NoError(t, err)
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	serverErrors := make(chan error, 1)
	go func() { serverErrors <- server.sdk.Run(ctx, serverTransport) }()
	client := mcp.NewClient(&mcp.Implementation{Name: "approved-write-e2e", Version: "test"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = session.Close()
		cancel()
		select {
		case <-serverErrors:
		case <-time.After(time.Second):
		}
	})
	call := func(name string, arguments map[string]any) string {
		t.Helper()
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: arguments})
		require.NoError(t, err)
		encoded, err := json.Marshal(result)
		require.NoError(t, err)
		return string(encoded)
	}
	t.Run("customer tier repair and compensation", func(t *testing.T) {
		if os.Getenv("AGENTSQL_TEST_REPAIR") != "1" {
			t.Skip("requires the customer tier fixture")
		}
		plan, err := repair.CustomerTier("ds-allowed", 1, 4, 0, 2)
		require.NoError(t, err)
		read := func(sql string) {
			t.Helper()
			var id, tier, rev int
			require.NoError(t, business.QueryRowContext(ctx, sql).Scan(&id, &tier, &rev))
			require.Equal(t, 1, id)
		}
		read(plan.Preview)
		approve := func(r repair.Request) map[string]any {
			t.Helper()
			require.Contains(t, call("request_approval", map[string]any{"datasource_id": r.DatasourceID, "sql": r.SQL, "reason": r.Reason}), `"decision":"approve"`)
			page, err := fixture.runtime.Store.Approvals().ListPage(ctx, "pending", 1, 10)
			require.NoError(t, err)
			require.Len(t, page.List, 1)
			id := page.List[0].ID
			_, err = fixture.runtime.Store.Approvals().DecidePending(ctx, id, "approved", "test-dba", nil, time.Now().UTC())
			require.NoError(t, err)
			return map[string]any{"approval_id": id}
		}
		apply := approve(plan.Apply)
		read(plan.Preview)
		require.Contains(t, call("execute_approved", apply), `"decision":"allow"`)
		read(plan.Verify)
		require.Contains(t, call("execute_approved", apply), `"decision":"deny"`)
		undo := approve(plan.Compensate)
		read(plan.Verify)
		require.NotEqual(t, apply, undo)
		require.Contains(t, call("execute_approved", undo), `"decision":"allow"`)
		const restored = "SELECT id,support_tier,revision FROM public.customers WHERE id=1 AND support_tier=0 AND revision=6"
		read(restored)
		stale := approve(plan.Apply)
		result := call("execute_approved", stale)
		require.Contains(t, result, `"decision":"allow"`)
		read(restored)
	})
	requested := call("request_approval", map[string]any{
		"datasource_id": "ds-allowed", "sql": "UPDATE public.customers SET phone='after' WHERE id=1",
		"reason": "approved-write integration test",
	})
	require.Contains(t, requested, `"decision":"approve"`)
	require.Equal(t, "before", readPhone(), "requesting approval must not execute SQL")
	pending, err := fixture.runtime.Store.Approvals().ListPage(ctx, "pending", 1, 10)
	require.NoError(t, err)
	require.Len(t, pending.List, 1)
	approval := pending.List[0]
	_, err = fixture.runtime.Store.Approvals().DecidePending(ctx, approval.ID, "approved", "test-dba", nil, time.Now().UTC())
	require.NoError(t, err)
	executeArgs := map[string]any{"approval_id": approval.ID}
	require.Contains(t, call("execute_approved", executeArgs), `"decision":"allow"`)
	require.Equal(t, "after", readPhone())
	completed, err := fixture.runtime.Store.Approvals().Get(ctx, approval.ID)
	require.NoError(t, err)
	require.Equal(t, "completed", completed.Status)
	require.NotNil(t, completed.ExecutionAuditID)
	require.Contains(t, call("execute_approved", executeArgs), `"decision":"deny"`)
	require.Equal(t, "after", readPhone())

	_, err = business.ExecContext(ctx, "UPDATE public.customers SET phone='before-delegated' WHERE id=1")
	require.NoError(t, err)
	delegatedContext := func(userID string) context.Context {
		return context.WithValue(ctx, delegatedHumanContextKey{}, delegatedHuman{
			userID: userID, tenantID: fixture.handlers.agent.TenantID,
		})
	}
	owner := delegatedContext("approval-user-a")
	other := delegatedContext("approval-user-b")
	requestResult := fixture.handlers.requestApproval(owner, "ds-allowed",
		"UPDATE public.customers SET phone='delegated-after' WHERE id=1", "delegated approved-write integration test")
	require.Equal(t, "approve", requestResult.Decision)
	require.Equal(t, "before-delegated", readPhone(), "requesting delegated approval must not write")
	pending, err = fixture.runtime.Store.Approvals().ListPage(ctx, "pending", 1, 10)
	require.NoError(t, err)
	require.Len(t, pending.List, 1)
	delegatedApproval := pending.List[0]
	require.NotNil(t, delegatedApproval.RequesterUserID)
	require.Equal(t, "approval-user-a", *delegatedApproval.RequesterUserID)
	_, err = fixture.runtime.Store.Approvals().DecidePending(ctx, delegatedApproval.ID, "approved", "test-dba", nil, time.Now().UTC())
	require.NoError(t, err)
	require.Equal(t, "deny", fixture.handlers.getApprovalResult(other, delegatedApproval.ID).Decision)
	require.Equal(t, "deny", fixture.handlers.executeApproved(other, delegatedApproval.ID).Decision)
	require.Equal(t, "deny", fixture.handlers.executeApproved(ctx, delegatedApproval.ID).Decision)
	require.Equal(t, "before-delegated", readPhone(), "wrong identity must fail before a business write")
	stillApproved, err := fixture.runtime.Store.Approvals().Get(ctx, delegatedApproval.ID)
	require.NoError(t, err)
	require.Equal(t, "approved", stillApproved.Status, "wrong identity must not consume approval")
	require.Equal(t, "allow", fixture.handlers.executeApproved(owner, delegatedApproval.ID).Decision)
	require.Equal(t, "delegated-after", readPhone())
	completed, err = fixture.runtime.Store.Approvals().Get(ctx, delegatedApproval.ID)
	require.NoError(t, err)
	require.Equal(t, "completed", completed.Status)
	require.NotNil(t, completed.ExecutionAuditID)
	auditPage, err := fixture.runtime.Store.AuditLogs().Page(ctx, 1, 100)
	require.NoError(t, err)
	var delegatedAuditFound bool
	for _, row := range auditPage.List {
		if row.ID == *completed.ExecutionAuditID {
			require.NotNil(t, row.DetailsJSON)
			require.Contains(t, *row.DetailsJSON, `"delegated_user_id":"approval-user-a"`)
			delegatedAuditFound = true
		}
	}
	require.True(t, delegatedAuditFound, "executed write must have a durable human-bound audit row")
	require.Equal(t, "deny", fixture.handlers.executeApproved(owner, delegatedApproval.ID).Decision)

	require.Contains(t, call("request_approval", map[string]any{
		"datasource_id": "ds-allowed", "sql": "UPDATE public.customers SET phone='ceiling-test' WHERE id=1",
		"reason": "workspace ceiling integration test",
	}), `"decision":"approve"`)
	pending, err = fixture.runtime.Store.Approvals().ListPage(ctx, "pending", 1, 10)
	require.NoError(t, err)
	require.Len(t, pending.List, 1)
	_, err = fixture.runtime.Store.Approvals().DecidePending(ctx, pending.List[0].ID, "approved", "test-dba", nil, time.Now().UTC())
	require.NoError(t, err)
	_, err = fixture.runtime.Store.UpdateAgentAccess(ctx, model.AgentAccessReadOnly, 0, "test-dba")
	require.NoError(t, err)
	require.Contains(t, call("execute_approved", map[string]any{"approval_id": pending.List[0].ID}), `"decision":"deny"`)
	require.Equal(t, "delegated-after", readPhone())

	queryArgs := map[string]any{"datasource_id": "ds-allowed", "sql": "SELECT id FROM public.customers WHERE id=1"}
	require.Contains(t, call("query", queryArgs), `"decision":"allow"`)
	_, err = fixture.runtime.Store.UpdateAgentAccess(ctx, model.AgentAccessDisabled, 1, "test-dba")
	require.NoError(t, err)
	require.Contains(t, call("query", queryArgs), "AGENT_ACCESS_DENIED")
	_, err = fixture.runtime.Store.UpdateAgentAccess(ctx, model.AgentAccessPolicy, 2, "test-dba")
	require.NoError(t, err)
	require.Contains(t, call("query", queryArgs), `"decision":"allow"`)

	t.Run("temporary grant inventory and paused revocation", func(t *testing.T) {
		database := fixture.runtime.Store
		const issuerID = "live-test-issuer"
		_, err := database.RBAC().CreateUser(ctx, model.User{
			ID: issuerID, TenantID: store.DefaultTenantID, Username: issuerID,
			PasswordHash: "integration-fixture", Status: "active",
		})
		require.NoError(t, err)
		taskKey, taskHash, err := store.GenerateAPIKey()
		require.NoError(t, err)
		const statement = "SELECT phone FROM public.customers WHERE id=1"
		digest := sha256.Sum256([]byte(statement))
		limit := int64(2)
		grant, err := database.TaskReadGrants().Create(ctx, model.TaskReadGrant{
			ID: "task-live-postgres", TenantID: store.DefaultTenantID, IssuerUserID: issuerID,
			AgentID: fixture.agent.ID, DatasourceID: "ds-allowed",
			SQLSHA256: hex.EncodeToString(digest[:]), KeyHash: taskHash,
			ExpiresAt: time.Now().Add(time.Hour), MaxUses: &limit,
		})
		require.NoError(t, err)
		assertInventory := func(status string, usedCount int64) {
			t.Helper()
			entries, err := database.TaskReadGrants().ListByAgent(ctx, fixture.agent.ID)
			require.NoError(t, err)
			require.Len(t, entries, 1)
			require.Equal(t, grant.ID, entries[0].ID)
			require.Equal(t, status, entries[0].InventoryStatus)
			require.EqualValues(t, usedCount, entries[0].UsedCount)
		}
		assertInventory("conditions_met", 0)
		taskOptions := Options{APIKey: taskKey, Runtime: fixture.runtime, Logger: zerolog.Nop()}
		taskServer, err := NewServer(ctx, taskOptions)
		require.NoError(t, err)
		clientSide, serverSide := mcp.NewInMemoryTransports()
		go func() { _ = taskServer.sdk.Run(ctx, serverSide) }()
		taskSession, err := client.Connect(ctx, clientSide, nil)
		require.NoError(t, err)
		defer taskSession.Close()
		queryWithGrant := func() string {
			t.Helper()
			result, err := taskSession.CallTool(ctx, &mcp.CallToolParams{Name: "query", Arguments: map[string]any{
				"datasource_id": "ds-allowed", "sql": statement,
			}})
			require.NoError(t, err)
			encoded, err := json.Marshal(result.StructuredContent)
			require.NoError(t, err)
			return string(encoded)
		}
		catalog := func() string {
			t.Helper()
			result, err := taskSession.CallTool(ctx, &mcp.CallToolParams{Name: "list_data_tools", Arguments: map[string]any{}})
			require.NoError(t, err)
			data, err := json.Marshal(result.StructuredContent)
			require.NoError(t, err)
			return string(data)
		}
		require.Contains(t, catalog(), `"remaining_uses":2`)
		assertInventory("conditions_met", 0)
		allowed := queryWithGrant()
		require.Contains(t, allowed, `"decision":"allow"`)
		require.Contains(t, allowed, "delegated-after")
		assertInventory("conditions_met", 1)
		require.Contains(t, catalog(), `"remaining_uses":1`)
		_, err = database.UpdateAgentAccess(ctx, model.AgentAccessDisabled, 3, "test-dba")
		require.NoError(t, err)
		assertInventory("workspace_paused", 1)
		require.NotContains(t, catalog(), "ds-allowed")
		paused := queryWithGrant()
		require.Contains(t, paused, `"decision":"deny"`)
		require.NotContains(t, paused, "delegated-after")
		_, err = database.RevokeTaskReadGrant(ctx, grant.ID, "test-dba")
		require.NoError(t, err)
		_, err = database.UpdateAgentAccess(ctx, model.AgentAccessPolicy, 4, "test-dba")
		require.NoError(t, err)
		assertInventory("revoked", 1)
		require.NotContains(t, catalog(), "ds-allowed")
		revoked := queryWithGrant()
		require.Contains(t, revoked, `"decision":"deny"`)
		require.NotContains(t, revoked, "delegated-after")
		_, err = NewServer(ctx, taskOptions)
		require.Error(t, err)
		require.Contains(t, call("query", queryArgs), `"decision":"allow"`)
		recorded, err := database.AuditLogs().Page(ctx, 1, 100)
		require.NoError(t, err)
		var grantQueryAudited, grantRevocationAudited bool
		for _, entry := range recorded.List {
			if entry.DetailsJSON == nil {
				continue
			}
			if entry.Decision == "allow" && entry.MCPTool != nil && *entry.MCPTool == "query" {
				grantQueryAudited = grantQueryAudited || strings.Contains(*entry.DetailsJSON, `"task_grant_id":"task-live-postgres"`)
			}
			if entry.Action != nil && *entry.Action == "task_read_grant_revoke" {
				grantRevocationAudited = grantRevocationAudited || strings.Contains(*entry.DetailsJSON, `"grant_id":"task-live-postgres"`)
			}
		}
		require.True(t, grantQueryAudited, "query audit must include the temporary grant ID")
		require.True(t, grantRevocationAudited, "revocation audit must include the same grant ID")
	})
}
