package adminapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cuipengdba/agentsql/internal/bootstrap"
	"github.com/cuipengdba/agentsql/internal/chatbi"
	"github.com/cuipengdba/agentsql/internal/config"
	"github.com/cuipengdba/agentsql/internal/mcpserver"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/cuipengdba/agentsql/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

// Dedicated PostgreSQL fixture with real ChatBI, delegated MCP and gateway execution.
func TestEnterpriseAccessPostgres(t *testing.T) {
	dsn := os.Getenv("AGENTSQL_ENTERPRISE_PG_URL")
	if dsn == "" {
		t.Skip("set AGENTSQL_ENTERPRISE_PG_URL to a disposable PostgreSQL database")
	}
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1", u.Hostname())
	require.Equal(t, "/fixture", u.Path)
	port, err := strconv.Atoi(u.Port())
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()
	admin, err := pgx.Connect(ctx, dsn)
	require.NoError(t, err)
	defer admin.Close(context.Background())
	tx, err := admin.Begin(ctx)
	require.NoError(t, err)
	defer tx.Rollback(context.Background())
	_, err = tx.Exec(ctx, `CREATE ROLE ent_reader LOGIN PASSWORD 'reader-password' NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS;
 CREATE SCHEMA ent_fixture;
 CREATE TABLE ent_fixture.sales(employee text,region text,amount integer);
 INSERT INTO ent_fixture.sales VALUES ('A','east',10),('B','east',20),('C','child',40),('D','west',80),('E','outside',160);
 GRANT USAGE ON SCHEMA ent_fixture TO ent_reader;
 GRANT SELECT ON ent_fixture.sales TO ent_reader;`)
	require.NoError(t, err)
	require.NoError(t, tx.Commit(ctx))
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		_, err := admin.Exec(cleanup, "DROP SCHEMA ent_fixture CASCADE; DROP ROLE ent_reader")
		require.NoError(t, err)
	}()
	cfg := adminTestConfig(filepath.Join(t.TempDir(), "enterprise.db"))
	cfg.ColumnAuthorization = config.ColumnAuthorizationConfig{Enabled: true, InstanceID: "enterprise-test"}
	runtime, err := bootstrap.Assemble(ctx, cfg, []byte(adminTestSecret))
	require.NoError(t, err)
	defer func() { require.NoError(t, runtime.Close()) }()
	apiKey, apiHash, err := store.GenerateAPIKey()
	require.NoError(t, err)
	agent, err := runtime.Store.Agents().Create(ctx, model.Agent{ID: "enterprise-agent", Name: "enterprise-agent",
		Status: "active", Level: "readonly", APIKeyHash: apiHash})
	require.NoError(t, err)
	reader, err := runtime.Store.Datasources().Create(ctx, model.Datasource{ID: "enterprise-read", Name: "enterprise-read",
		DBType: "postgres", Host: u.Hostname(), Port: port, Database: strings.TrimPrefix(u.Path, "/"),
		Username: "ent_reader", TLSMode: "disable", ConnLimit: 2, StmtTimeoutMS: 10000, RowLimit: 100}, "reader-password")
	require.NoError(t, err)
	_, err = runtime.Store.Policies().Create(ctx, model.Policy{ID: "sales-table", AgentID: agent.ID, DatasourceID: reader.ID, ObjectType: "table", ObjectName: "ent_fixture.sales", Action: "allow"})
	require.NoError(t, err)
	columns := "employee,region,amount"
	grant, err := runtime.Store.Policies().Create(ctx, model.Policy{ID: "allow-sales", AgentID: agent.ID, DatasourceID: reader.ID, ObjectType: "column", ObjectName: "ent_fixture.sales", Action: "allow", Columns: &columns})
	require.NoError(t, err)
	_, err = runtime.BindPostgresColumnPolicy(ctx, grant.ID, grant.Revision, "SELECT employee, region, amount FROM ent_fixture.sales")
	require.NoError(t, err)
	// B2 enrolls data sources on startup. Reload after creating the fixture,
	// just as a cold service would see the existing persisted datasource.
	require.NoError(t, runtime.Close())
	runtime, err = bootstrap.Assemble(ctx, cfg, []byte(adminTestSecret))
	require.NoError(t, err)
	require.True(t, runtime.B2Ready())
	key := DeriveTokenKey([]byte(adminTestSecret))
	newHandler := func() http.Handler {
		handler, handlerErr := NewHandler(Deps{Runtime: runtime, Config: cfg,
			AdminUsername: "admin", AdminPassword: "password", TokenKey: key}, zerolog.Nop())
		require.NoError(t, handlerErr)
		return handler
	}
	handler := newHandler()
	base, baseToken, err := runtime.Store.SQLBotBindings().Create(ctx, store.SQLBotBinding{
		WorkspaceID: "1", DatasourceName: "managed-http-root", SQLBotUserID: "2",
		AgentSQLUserID: rbac.BootstrapUserID, AgentID: agent.ID, DatasourceID: reader.ID,
		SchemaName: "ent_fixture", Enabled: true}, rbac.BootstrapUserID)
	require.NoError(t, err)
	root, rootToken, err := runtime.Store.SQLBotBindings().Create(ctx, store.SQLBotBinding{
		WorkspaceID: "1", DatasourceName: "managed-admin-root", SQLBotUserID: "1",
		AgentSQLUserID: rbac.BootstrapUserID, AgentID: agent.ID, DatasourceID: reader.ID,
		SchemaName: "ent_fixture", Enabled: true}, rbac.BootstrapUserID)
	require.NoError(t, err)
	verifier := NewSQLBotDelegationVerifier(DeriveTokenKey([]byte(adminTestSecret)), runtime.Store,
		rbac.NewService(runtime.Store.RBAC()))
	mcpHandler, err := mcpserver.NewHTTPHandler(runtime, cfg, zerolog.Nop(),
		mcpserver.WithAdminAPI(handler), mcpserver.WithSQLBotDelegation(verifier))
	require.NoError(t, err)
	gateway := httptest.NewServer(mcpHandler)
	defer gateway.Close()
	chatPath := filepath.Join(t.TempDir(), "sqlbot-client.db")
	chatStore, err := chatbi.OpenStore(ctx, chatPath, []byte(adminTestSecret))
	require.NoError(t, err)
	installation, err := chatbi.NewInstallation("sqlbot-admin", "Synthetic-SQLBot-password-42")
	require.NoError(t, err)
	member := installation.Users[0]
	member.ID = "2"
	member.Account = "analyst"
	member.Name = "Analyst"
	member.Admin = false
	member.Memberships = []chatbi.Membership{{Workspace: "1", Name: "Default", Weight: 0}}
	installation.Users = append(installation.Users, member)
	require.NoError(t, chatStore.ImportSnapshot(ctx, installation))
	// Record the actual OpenAI-compatible request before returning a synthetic
	// model response. SQL execution and the data authorization path are real.
	prompts := make(chan string, 4)
	modelServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(500)
			return
		}
		prompts <- string(raw)
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"finish_reason": "stop", "message": map[string]string{"content": `{"sql":"SELECT employee, amount FROM ent_fixture.sales"}`}}}})
	}))
	defer modelServer.Close()
	require.NoError(t, chatStore.ConfigureConnections(ctx, chatbi.ConnectionConfig{Models: []chatbi.WorkspaceModel{{Workspace: "1", Model: chatbi.ModelConfig{ID: "20", Model: "test", Endpoint: modelServer.URL + "/v1", AllowHTTP: true}}}, Bindings: []chatbi.Binding{{
		Datasource: "10", Workspace: "1", User: "1", Name: root.DatasourceName, Dialect: "pg",
		BindingID: root.ID, ConnectorToken: rootToken, AgentKey: apiKey,
	}, {
		Datasource: "10", Workspace: "1", User: "2", Name: base.DatasourceName, Dialect: "pg",
		BindingID: base.ID, ConnectorToken: baseToken, AgentKey: apiKey,
	}}}))
	require.NoError(t, chatStore.Close())
	t.Setenv("AGENTSQL_TEST_CHATBI_SECRET", adminTestSecret)
	service, err := chatbi.Assemble(ctx, chatbi.Config{StorePath: chatPath, SecretEnv: "AGENTSQL_TEST_CHATBI_SECRET",
		Gateway: gateway.URL + "/mcp", AllowGatewayHTTP: true})
	require.NoError(t, err)
	defer func() { require.NoError(t, service.Store.Close()) }()
	clientHandler, err := chatbi.NewHandler(service, "test")
	require.NoError(t, err)
	_, managerToken, err := service.Identity.Login(ctx, "sqlbot-admin", "Synthetic-SQLBot-password-42")
	require.NoError(t, err)
	_, userToken, err := service.Identity.Login(ctx, "analyst", "Synthetic-SQLBot-password-42")
	require.NoError(t, err)
	post := func(token, path string, body any, want int) json.RawMessage {
		t.Helper()
		payload, err := json.Marshal(body)
		require.NoError(t, err)
		request := httptest.NewRequest(http.MethodPost, "/api/v1/"+path, bytes.NewReader(payload))
		request.Header.Set("X-SQLBOT-TOKEN", "Bearer "+token)
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		clientHandler.ServeHTTP(response, request)
		require.Equal(t, want, response.Code, "%s: %s", path, response.Body.String())
		var reply struct {
			Data json.RawMessage `json:"data"`
		}
		if want == 200 {
			require.NoError(t, json.Unmarshal(response.Body.Bytes(), &reply))
		}
		return reply.Data
	}
	manager, err := service.Identity.Verify(ctx, managerToken)
	require.NoError(t, err)
	salesTerm, err := service.SaveTerminology(ctx, manager, chatbi.Terminology{Word: "turnover", Description: "salesScopeOnly", Enabled: true})
	require.NoError(t, err)
	otherTerm, err := service.SaveTerminology(ctx, manager, chatbi.Terminology{Word: "turnover", Description: "otherScopeOnly", Enabled: true})
	require.NoError(t, err)
	post(managerToken, "knowledge/catalog", map[string]any{"revision": 0, "libraries": []any{
		map[string]any{"id": "sales", "name": "Sales", "datasource_id": "10", "user_ids": []string{"2"}, "term_ids": []int64{salesTerm}, "example_ids": []string{}},
		map[string]any{"id": "other", "name": "Other", "datasource_id": "10", "user_ids": []string{"1"}, "term_ids": []int64{otherTerm}, "example_ids": []string{}},
	}}, 200)
	var policy map[string]any
	require.NoError(t, json.Unmarshal([]byte(`{
 "departments":[{"id":"east","name":"East","parent_id":""},{"id":"child","name":"Child","parent_id":"east"},{"id":"west","name":"West","parent_id":""}],
 "roles":[{"id":"lead","name":"Lead"}],
 "members":[{"user_id":"2","department_id":"east","person_key":"B","role_ids":["lead"]}],
 "resources":[{"id":"sales","datasource_id":"10","schema":"ent_fixture","table":"sales","owner_column":"employee","department_column":"region"}]}`), &policy))
	var tableID string
	for index, tc := range []struct{ subject, id, scope, want string }{
		{"user", "2", "self", "B"}, {"department", "east", "department", "AB"}, {"role", "lead", "subtree", "ABC"}, {"subtree", "east", "self", "B"}, {"", "", "", ""},
	} {
		policy["grants"] = []any{}
		if tc.subject != "" {
			policy["templates"] = []any{map[string]any{"id": "sales-scope", "name": "Sales scope", "scope": tc.scope, "resource_ids": []string{"sales"}}}
			policy["grants"] = []any{map[string]any{"subject_type": tc.subject, "subject_id": tc.id, "template_id": "sales-scope"}}
		}
		req := map[string]any{"revision": index, "policy": policy}
		var preview struct {
			Digest   string `json:"digest"`
			Affected int    `json:"affected_users"`
		}
		require.NoError(t, json.Unmarshal(post(managerToken, "enterprise/access/preview", req, 200), &preview))
		require.Equal(t, 1, preview.Affected)
		req["confirm_workspace_lock"], req["digest"] = true, preview.Digest
		post(managerToken, "enterprise/access/commit", req, 200)
		if index == 0 {
			var chat chatbi.Chat
			require.NoError(t, json.Unmarshal(post(userToken, "chat/start", map[string]any{"datasource": "10", "question": "turnover", "knowledge_id": "sales"}, 200), &chat))
			require.Equal(t, "sales", chat.KnowledgeID)
			consumer, err := service.Identity.Verify(ctx, userToken)
			require.NoError(t, err)
			record, err := service.Ask(ctx, consumer, chat.ID, "turnover", func(c context.Context) error { _, err := service.Identity.Verify(c, userToken); return err }, nil)
			require.NoError(t, err)
			require.NotNil(t, record.Data)
			require.Len(t, record.Data.Data, 1)
			require.Equal(t, "B", record.Data.Data[0]["employee"])
			require.Positive(t, record.Data.AuditID)
			require.Len(t, prompts, 1)
			raw := <-prompts
			require.Contains(t, raw, "salesScopeOnly")
			require.NotContains(t, raw, "otherScopeOnly")
			detailPath := "/api/v1/agentsql/record/" + string(record.ID) + "/"
			readDetail := func(kind string, want int) string {
				t.Helper()
				r := httptest.NewRequest("GET", detailPath+kind, nil)
				r.Header.Set("X-SQLBOT-TOKEN", "Bearer "+userToken)
				response := httptest.NewRecorder()
				clientHandler.ServeHTTP(response, r)
				require.Equal(t, want, response.Code, response.Body.String())
				return response.Body.String()
			}
			require.Contains(t, readDetail("execution", 200), "result_check")
			var evidence struct {
				Data struct {
					AuditID    string `json:"audit_id"`
					Proposed   string `json:"submitted_sql"`
					Controlled string `json:"gateway_sql"`
					Rewritten  bool   `json:"rewritten"`
				} `json:"data"`
			}
			detail := readDetail("execution-sql", 200)
			require.NoError(t, json.Unmarshal([]byte(detail), &evidence))
			require.True(t, evidence.Data.Rewritten)
			require.Equal(t, strconv.FormatInt(record.Data.AuditID, 10), evidence.Data.AuditID)
			require.NotContains(t, strings.ToUpper(evidence.Data.Proposed), "WHERE")
			require.Contains(t, strings.ToUpper(evidence.Data.Controlled), "WHERE")
			require.NotContains(t, evidence.Data.Controlled, "'B'")
			require.NotContains(t, evidence.Data.Controlled, baseToken)
			t.Log("controlled SQL receipt matches original gateway audit, row literal suppressed")
			post(managerToken, "knowledge/catalog", map[string]any{"revision": 1, "libraries": []any{}}, 200)
			_, err = service.Record(ctx, consumer, record.ID, true)
			require.ErrorIs(t, err, chatbi.ErrNotFound)
			readDetail("execution", 404)
			readDetail("execution-sql", 404)
			t.Log("selected knowledge reached provider, existing enterprise self filter returned one row, withdrawal denied record")
		}
		if tableID == "" {
			var tables []struct {
				ID int64 `json:"id"`
			}
			require.NoError(t, json.Unmarshal(post(userToken, "datasource/tableList/10", map[string]any{}, 200), &tables))
			require.Len(t, tables, 1)
			tableID = strconv.FormatInt(tables[0].ID, 10)
		}
		body := map[string]any{"table": map[string]string{"id": tableID, "table_name": "sales"}}
		if tc.want == "" {
			post(userToken, "datasource/previewData/10", body, 403)
			t.Log("last grant revoked, preview denied")
			continue
		}
		var rows struct {
			Data []struct {
				Employee string `json:"employee"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(post(userToken, "datasource/previewData/10", body, 200), &rows))
		got := []string{}
		for _, r := range rows.Data {
			got = append(got, r.Employee)
		}
		require.ElementsMatch(t, strings.Split(tc.want, ""), got)
		t.Logf("%s -> %s: %d rows", tc.subject, tc.scope, len(got))
	}
	// Two independently authorized people can share a screen without ever
	// replaying the owner's rows. Each read remains a fresh delegated query.
	policy["members"] = []any{
		map[string]any{"user_id": "2", "department_id": "east", "person_key": "B", "role_ids": []string{"lead"}},
		map[string]any{"user_id": "1", "department_id": "east", "person_key": "A", "role_ids": []string{}},
	}
	policy["grants"] = []any{
		map[string]any{"subject_type": "user", "subject_id": "2", "template_id": "sales-scope"},
		map[string]any{"subject_type": "user", "subject_id": "1", "template_id": "sales-scope"},
	}
	managed := map[string]any{"revision": 5, "policy": policy}
	var digest struct {
		Digest string `json:"digest"`
	}
	require.NoError(t, json.Unmarshal(post(managerToken, "enterprise/access/preview", managed, 200), &digest))
	managed["confirm_workspace_lock"], managed["digest"] = true, digest.Digest
	post(managerToken, "enterprise/access/commit", managed, 200)
	consumer, err := service.Identity.Verify(ctx, userToken)
	require.NoError(t, err)
	sourceChat, err := service.Start(ctx, consumer, "10", "turnover", 0)
	require.NoError(t, err)
	record, err := service.Ask(ctx, consumer, sourceChat.ID, "turnover", func(c context.Context) error { _, e := service.Identity.Verify(c, userToken); return e }, nil)
	require.NoError(t, err)
	require.Len(t, record.Data.Data, 1)
	require.Equal(t, "B", record.Data.Data[0]["employee"])
	var board chatbi.Dashboard
	require.NoError(t, json.Unmarshal(post(userToken, "agentsql/appendable-dashboards", map[string]any{"name": "Sales", "cards": []any{map[string]any{"kind": "table", "title": "Revenue", "record_id": record.ID, "span": 1}}}, 200), &board))
	var issued struct {
		ID string `json:"link_id"`
	}
	path := "agentsql/dashboards/" + board.ID
	require.NoError(t, json.Unmarshal(post(userToken, path+"/link", map[string]any{"revision": 0, "dashboard_revision": 1, "ttl_hours": 1, "viewers": []string{"1"}}, 200), &issued))
	getView := func(method, token, path string, want int) json.RawMessage {
		t.Helper()
		r := httptest.NewRequest(method, "/api/v1/"+path, nil)
		r.Header.Set("X-SQLBOT-TOKEN", "Bearer "+token)
		response := httptest.NewRecorder()
		clientHandler.ServeHTTP(response, r)
		require.Equal(t, want, response.Code, response.Body.String())
		if want != 200 {
			return nil
		}
		var envelope struct {
			Data json.RawMessage `json:"data"`
		}
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &envelope))
		return envelope.Data
	}
	verifyRecipient := func(data json.RawMessage) {
		t.Helper()
		require.NotContains(t, string(data), "record_id")
		require.NotContains(t, string(data), "SELECT")
		var view chatbi.SharedDashboardView
		require.NoError(t, json.Unmarshal(data, &view))
		result := view.Results[board.Cards[0].ID]
		require.Len(t, result.Data, 1)
		require.Equal(t, "A", result.Data[0]["employee"])
		require.Positive(t, result.AuditID)
		require.NotEqual(t, record.Data.AuditID, result.AuditID)
	}
	linkPath := "agentsql/shared-links/" + issued.ID
	getView("GET", userToken, linkPath, 404)
	verifyRecipient(getView("GET", managerToken, linkPath, 200))
	t.Log("shared screen executed with recipient's own identity and row filter")
	getView("DELETE", userToken, path+"/link?revision=1", 200)
	getView("GET", managerToken, linkPath, 404)
	require.NoError(t, json.Unmarshal(post(userToken, path+"/link", map[string]any{"revision": 2, "dashboard_revision": 1, "ttl_hours": 1, "viewers": []string{"1"}}, 200), &issued))
	post(userToken, path+"/publication", map[string]any{"action": "submit", "reason": "Reviewed dashboard", "revision": 0, "dashboard_revision": 1, "link_revision": 3}, 200)
	reviewPath := "agentsql/screen-reviews/" + board.ID
	post(managerToken, reviewPath, map[string]any{"action": "approve", "reason": "Confirmed", "revision": 1}, 200)
	require.Contains(t, string(getView("GET", managerToken, "agentsql/screen-menu", 200)), board.ID)
	menuPath := "agentsql/screen-menu/" + board.ID
	verifyRecipient(getView("GET", managerToken, menuPath, 200))
	post(managerToken, reviewPath, map[string]any{"action": "offline", "reason": "Retired", "revision": 2}, 200)
	getView("GET", managerToken, "agentsql/shared-links/"+issued.ID, 404)
	getView("GET", managerToken, menuPath, 404)
	t.Log("published recipient menu used row-filtered live data, offline invalidated both link and menu")
}
