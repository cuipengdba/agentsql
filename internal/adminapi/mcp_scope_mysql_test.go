package adminapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cuipengdba/agentsql/internal/bootstrap"
	"github.com/cuipengdba/agentsql/internal/config"
	"github.com/cuipengdba/agentsql/internal/mcpserver"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/cuipengdba/agentsql/internal/store"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

// scripts/test-mysql-column-join.sh provisions a disposable MySQL instance,
// SELECT-only reader, PROCESS-only inspector and a case-insensitive table.
// Enroll the columns via HTTP, then check the rows delivered by the MCP server.
func TestMySQLMCPScopeRealServer(t *testing.T) {
	if os.Getenv("AGENTSQL_MYSQL_SCOPE_E2E") != "1" {
		t.Skip("run scripts/test-mysql-column-join.sh for the isolated MySQL scope fixture")
	}
	const ds, agent = "mysql-scope", "mysql-orders-read"
	const table, columnsID, tableID = "scope_orders", "scope-columns", "scope-table"
	const identityEnv = "AGENTSQL_TEST_MYSQL_IDENTITY_PASSWORD"
	reader, inspector := os.Getenv("AGENTSQL_TEST_MYSQL_READER_PASSWORD"), os.Getenv(identityEnv)
	require.NotEmpty(t, reader)
	require.NotEmpty(t, inspector)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	secret := []byte(adminTestSecret)
	cfg := adminTestConfig(filepath.Join(t.TempDir(), "mysql-scope.db"))
	cfg.Defaults.QPSPerAgent = 100
	cfg.MCP.Delegation.RequireHumanToken = true
	cfg.ColumnAuthorization = config.ColumnAuthorizationConfig{Enabled: true, MySQLSingleTableEnabled: true, MySQLTwoTableEnabled: true,
		MySQLMetadataAccounts: map[string]config.MySQLMetadataAccount{ds: {Username: "identity", PasswordEnv: identityEnv}},
		InstanceID:            "mysql-person-scope"}
	seed, err := store.OpenWithSecret(ctx, cfg.Store.SQLitePath, secret)
	require.NoError(t, err)
	_, err = seed.Datasources().Create(ctx, model.Datasource{ID: ds, Name: ds, DBType: "mysql",
		Host: "127.0.0.1", Port: 3306, Database: "app", Username: "reader", ConnLimit: 4, StmtTimeoutMS: 15000, RowLimit: 100}, reader)
	require.NoError(t, seed.Close())
	require.NoError(t, err)
	runtime, err := bootstrap.Assemble(ctx, cfg, secret)
	require.NoError(t, err)
	defer func() { require.NoError(t, runtime.Close()) }()
	require.True(t, runtime.B2Ready())
	require.Equal(t, "mysql-single-and-two-table", runtime.B2Status().DatasourceModes[ds])
	key := DeriveTokenKey(secret)
	cfg.MCP.Delegation.JWT = testJWTConfig(t, "scope-key")
	jwtIssuer, err := LoadDelegationJWT(cfg.MCP, key)
	require.NoError(t, err)
	admin, err := NewHandler(Deps{Runtime: runtime, Config: cfg, DelegationJWT: jwtIssuer, AdminUsername: "admin", AdminPassword: "password", TokenKey: key}, zerolog.Nop())
	require.NoError(t, err)
	verifier, err := NewHumanDelegationVerifier(key, runtime.Store.AdminSessions(), rbac.NewService(runtime.Store.RBAC()), jwtIssuer)
	require.NoError(t, err)
	handler, err := mcpserver.NewHTTPHandler(runtime, cfg, zerolog.Nop(), mcpserver.WithAdminAPI(admin), mcpserver.WithHumanDelegation(verifier))
	require.NoError(t, err)
	server := httptest.NewServer(handler)
	defer server.Close()
	post := func(path, auth string, payload any, field string) string {
		t.Helper()
		raw := adminE2ERequest(t, ctx, server.Client(), server.URL, http.MethodPost, "/api/v1/"+path, auth, payload)
		var reply adminE2EEnvelope[map[string]any]
		require.NoError(t, json.Unmarshal(raw, &reply))
		value, _ := reply.Data[field].(string)
		require.NotEmpty(t, value, path)
		return value
	}
	login := func(name, pw string) string {
		return "Bearer " + post("auth/login", "", map[string]string{"username": name, "password": pw}, "token")
	}
	root := login("admin", "password")
	apiKey := post("agents", root, map[string]string{"id": agent, "name": agent, "level": "readonly"}, "api_key")
	role := func(name string, parents ...string) string {
		return post("roles", root, roleInput{Name: name, Permissions: []string{rbac.PermissionQueryExecute}, ParentIDs: parents}, "id")
	}
	sales, east, other := role("sales"), role("east-manager"), role("other")
	type person struct{ id, session, token string }
	delegate := func(session string) string {
		tok := post("auth/delegation-token", session, map[string]string{"agent_id": agent, "format": "jwt", "audience": jwtIssuer.resource}, "token")
		require.Equal(t, 2, strings.Count(tok, "."))
		return tok
	}
	user := func(name, role string) person {
		pw := rand.Text()
		id := post("users", root, map[string]any{"username": name, "display_name": name, "password": pw, "role_ids": []string{role}}, "id")
		session := login(name, pw)
		return person{id, session, delegate(session)}
	}
	alice, bob := user("alice", sales), user("bob", role("junior", sales))
	manager, unmapped := user("carol", east), user("other", other)
	setRoles := func(p person, roles ...string) {
		t.Helper()
		adminE2ERequest(t, ctx, server.Client(), server.URL, http.MethodPut, "/api/v1/users/"+p.id+"/roles", root, map[string]any{"role_ids": roles})
	}
	policyRequest := func(method, suffix, etag string, body any, want int) []byte {
		t.Helper()
		payload, err := json.Marshal(body)
		require.NoError(t, err)
		req, err := http.NewRequestWithContext(ctx, method, server.URL+"/api/v1/policies"+suffix, bytes.NewReader(payload))
		require.NoError(t, err)
		req.Header.Set("Authorization", root)
		req.Header.Set("Content-Type", "application/json")
		if etag != "" {
			req.Header.Set("If-Match", etag)
		}
		res, err := server.Client().Do(req)
		require.NoError(t, err)
		defer res.Body.Close()
		raw, err := io.ReadAll(res.Body)
		require.NoError(t, err)
		require.Equal(t, want, res.StatusCode, "%s %s", method, suffix)
		if strings.HasSuffix(suffix, "/mcp-migration") {
			require.Equal(t, "no-store", res.Header.Get("Cache-Control"))
		}
		return raw
	}
	etag := func(id string) string {
		t.Helper()
		p, err := runtime.Store.Policies().Get(ctx, id)
		require.NoError(t, err)
		return policyETag(id, p.Revision)
	}
	mapping, err := json.Marshal(map[string]any{
		"tenant_column": "tenant_code", "tenant_value": "ACME", "owner_column": "owner_id",
		"roles": []map[string]string{{"role_id": sales, "scope": "self"}, {"role_id": east, "scope": "fixed", "column": "region", "value": "EAST"}},
		"users": []map[string]any{{"user_id": alice.id, "value": "E101", "restrict": false}, {"user_id": bob.id, "value": "E102", "restrict": false}},
	})
	require.NoError(t, err)
	filter := "mcp_scope_v1:" + string(mapping)
	scoped := policyInput{ID: tableID, AgentID: agent, DatasourceID: ds, ObjectType: "table", ObjectName: table, Action: "allow", RowFilter: &filter}
	policyRequest(http.MethodPost, "", "", scoped, 422) // no enrolled columns
	columns := "order_id,tenant_code,owner_id,region,status,unsafe_code"
	post("policies", root, policyInput{ID: columnsID, AgentID: agent, DatasourceID: ds, ObjectType: "column", ObjectName: "app." + table, Columns: &columns, Action: "allow"}, "id")
	bind := func(refs ...string) {
		t.Helper()
		grants := []bootstrap.MySQLColumnGrant{{Column: "order_id", Usage: "output"}}
		for _, col := range refs {
			grants = append(grants, bootstrap.MySQLColumnGrant{Column: col, Usage: "reference"})
		}
		policyRequest(http.MethodPost, "/"+columnsID+"/bind-mysql", etag(columnsID), mysqlColumnBindingInput{Schema: "app", Table: table, Grants: grants}, 200)
	}
	bind("order_id", "tenant_code", "owner_id", "region", "status", "unsafe_code")
	for _, invalid := range []string{"other." + table, "app.*", "Scope_Orders", "app.customers"} {
		bad := scoped
		bad.ObjectName = invalid
		policyRequest(http.MethodPost, "", "", bad, 422)
	}
	for _, invalid := range []string{"tenant_code = 'ACME'", strings.Replace(filter, "owner_id", "unsafe_code", 1),
		strings.Replace(filter, "E102", strings.Repeat("X", 33), 1), strings.Replace(filter, "owner_id", "order_id", 1)} {
		bad := scoped
		bad.RowFilter = &invalid
		policyRequest(http.MethodPost, "", "", bad, 422)
	}
	post("policies", root, scoped, "id")
	requireHubIdentitySnapshot(t, ctx, server, root, agent, ds, "delegation", true)
	policyRequest(http.MethodDelete, "/"+columnsID, etag(columnsID), nil, 409)
	const rows = "SELECT order_id FROM app.scope_orders WHERE status = 'paid' OR status = 'shipped' ORDER BY scope_orders.order_id LIMIT 20"
	for _, sql := range []string{rows, "SELECT order_id FROM scope_orders LIMIT 20"} {
		raw := policyRequest(http.MethodPost, "/preflight", "", policyPreflightInput{AgentID: agent, DatasourceID: ds, SQL: sql}, 200)
		var reply adminE2EEnvelope[policyPreflightView]
		require.NoError(t, json.Unmarshal(raw, &reply))
		require.Equal(t, "unknown", reply.Data.Decision)
		require.True(t, reply.Data.LiveCheck)
		require.Len(t, reply.Data.Objects, 1)
		require.Equal(t, []string{tableID}, reply.Data.Objects[0].AllowPolicyIDs)
	}
	query := func(token, sql string) scopeMCPReply {
		return queryMCPScope(ctx, server, apiKey, token, ds, sql, false)
	}
	check := func(p person, reply scopeMCPReply, status int, expected ...string) string {
		t.Helper()
		require.NoError(t, reply.err)
		require.Equal(t, status, reply.status)
		for _, value := range []string{reader, inspector, apiKey, alice.token, bob.token, manager.token, unmapped.token, "HIDDEN_NOTE", "mcp_scope_v1:", "ACME", "E101", "E102", "EAST"} {
			if bytes.Contains(reply.body, []byte(value)) {
				t.Fatal("MCP reply disclosed a credential, hidden field or internal scope")
			}
		}
		// Inspect both structuredContent and the escaped JSON text copy.
		for _, id := range []string{"101", "102", "103", "104", "105", "106", "107", "108", "109"} {
			if !slices.Contains(expected, id) {
				require.NotContains(t, string(reply.body), `"`+id+`"`)
				require.NotContains(t, string(reply.body), `\"`+id+`\"`)
			}
		}
		if status != http.StatusOK {
			return ""
		}
		var rpc struct {
			Result struct {
				Tool struct {
					Decision string               `json:"decision"`
					Code     string               `json:"error_code"`
					Data     adminE2EPipelineData `json:"data"`
				} `json:"structuredContent"`
			} `json:"result"`
		}
		require.NoError(t, json.Unmarshal(reply.body, &rpc))
		tool := rpc.Result.Tool
		if len(expected) == 0 {
			require.Contains(t, []string{"deny", "error"}, tool.Decision)
			require.Nil(t, tool.Data.Result)
			return ""
		}
		require.Equal(t, "allow", tool.Decision, tool.Code)
		require.NotNil(t, tool.Data.Result)
		want := make([][]string, 0, len(expected))
		for _, id := range expected {
			want = append(want, []string{id})
		}
		require.Equal(t, want, tool.Data.Result.Rows)
		require.Positive(t, tool.Data.AuditID)
		page, err := runtime.Store.AuditLogs().Page(ctx, 1, 100)
		require.NoError(t, err)
		for _, entry := range page.List {
			if entry.ID != tool.Data.AuditID {
				continue
			}
			require.Equal(t, "allow", entry.Decision)
			require.Equal(t, stringPointerAdmin(agent), entry.AgentID)
			require.Equal(t, stringPointerAdmin(ds), entry.DatasourceID)
			require.NotNil(t, entry.DetailsJSON)
			var audit struct {
				Subject string `json:"delegated_user_id"`
				Column  struct {
					Filter    string  `json:"row_filter_digest"`
					Scope     string  `json:"mcp_scope_digest"`
					Revisions []int64 `json:"mcp_scope_revisions"`
				} `json:"column_auth"`
			}
			require.NoError(t, json.Unmarshal([]byte(*entry.DetailsJSON), &audit))
			require.Equal(t, p.id, audit.Subject)
			require.Regexp(t, "^[a-f0-9]{64}$", audit.Column.Filter)
			require.Regexp(t, "^[a-f0-9]{64}$", audit.Column.Scope)
			require.Len(t, audit.Column.Revisions, 1)
			require.Equal(t, etag(tableID), policyETag(tableID, audit.Column.Revisions[0]))
			raw, err := json.Marshal(entry)
			require.NoError(t, err)
			for _, value := range []string{reader, inspector, apiKey, p.token, "mcp_scope_v1:", "ACME", "E101", "E102", "E103", "EAST"} {
				if bytes.Contains(raw, []byte(value)) {
					t.Fatal("MCP audit exposed a credential or resolved scope")
				}
			}
			return audit.Column.Filter
		}
		t.Fatal("missing durable MCP audit")
		return ""
	}
	read := func(p person, ids ...string) string {
		t.Helper()
		return check(p, query(p.token, rows), 200, ids...)
	}
	aliceDigest := read(alice, "101")
	compat := alice
	compat.token = post("auth/delegation-token", alice.session, map[string]string{"agent_id": agent}, "token")
	require.Equal(t, 1, strings.Count(compat.token, "."))
	read(compat, "101")
	t.Log("MYSQL_JWT_AND_LEGACY_SAME_ROWS=PASS")
	bobDigest := read(bob, "102", "106")
	require.NotEqual(t, aliceDigest, bobDigest)
	read(manager, "101", "103")
	aliceReply := make(chan scopeMCPReply, 1)
	go func() { aliceReply <- query(alice.token, rows) }()
	read(bob, "102", "106")
	check(alice, <-aliceReply, 200, "101")
	check(alice, query(alice.token, "SELECT order_id FROM scope_orders ORDER BY scope_orders.order_id LIMIT 20"), 200, "101", "104")
	check(alice, query("", rows), 401)
	check(alice, query(strings.TrimPrefix(alice.session, "Bearer "), rows), 401)
	read(unmapped)
	for _, sql := range []string{"SELECT private_note FROM app.scope_orders", "SELECT owner_id FROM app.scope_orders",
		"SELECT * FROM app.scope_orders", "SELECT order_id FROM other.scope_orders",
		"SELECT o.order_id FROM app.scope_orders o JOIN app.customers c ON o.order_id=c.id LIMIT 20"} {
		check(alice, query(alice.token, sql), 200)
	}
	t.Log("MYSQL_SCOPE_SELF_INHERITED_FIXED_OR_TENANT_AND_BINARY_CODES=PASS")

	migrate := func(op, rule, tag, digest, proof string, status int) migrationResult {
		t.Helper()
		payload := migrationInput{Operation: op, RowFilter: rule, Digest: digest, RollbackProof: proof}
		raw := policyRequest(http.MethodPost, "/"+tableID+"/mcp-migration", tag, payload, status)
		var result adminE2EEnvelope[migrationResult]
		if status == http.StatusOK {
			require.NoError(t, json.Unmarshal(raw, &result))
		}
		return result.Data
	}
	initial := etag(tableID)
	changed := strings.Replace(filter, "E101", "E103", 1)
	for _, bad := range []string{strings.Replace(changed, "region", "unsafe_code", 1), strings.Replace(changed, "owner_id", "order_id", 1),
		strings.Replace(changed, "ACME", strings.Repeat("A", 33), 1), strings.Replace(changed, "owner_id", "private_note", 1)} {
		blocked := migrate("preview", bad, initial, "", "", 200)
		require.False(t, blocked.Ready)
		require.Contains(t, blocked.Issues, migrationIssue{"columns_unavailable", ""})
		require.Empty(t, blocked.Digest)
	}
	preview := migrate("preview", changed, initial, "", "", 200)
	require.True(t, preview.Ready, "%v", preview.Issues)
	require.True(t, preview.Checks.Columns)
	require.NotEmpty(t, preview.Digest)
	require.Equal(t, initial, etag(tableID))
	read(alice, "101")
	setRoles(bob, sales, east)
	migrate("apply", changed, initial, preview.Digest, "", 409)
	read(bob)
	setRoles(bob, sales)
	preview = migrate("preview", changed, initial, "", "", 200)
	require.True(t, preview.Ready, "%v", preview.Issues)
	applied := migrate("apply", changed, initial, preview.Digest, "", 200)
	require.Equal(t, filter, applied.RollbackFilter)
	require.NotEmpty(t, applied.RollbackProof)
	read(alice, "103")
	read(bob, "102", "106")
	migrate("apply", changed, initial, preview.Digest, "", 412)
	next := etag(tableID)
	migrate("rollback-preview", changed, next, "", applied.RollbackProof, 409)
	revert := migrate("rollback-preview", applied.RollbackFilter, next, "", applied.RollbackProof, 200)
	require.True(t, revert.Ready, "%v", revert.Issues)
	migrate("rollback", applied.RollbackFilter, next, revert.Digest, applied.RollbackProof, 200)
	read(alice, "101")
	t.Log("MYSQL_SCOPE_MIGRATION_STALE_REVIEW_AND_ROLLBACK=PASS")

	setRoles(bob, other)
	read(bob)
	setRoles(unmapped, sales)
	read(unmapped)
	adminE2ERequest(t, ctx, server.Client(), server.URL, http.MethodPost, "/api/v1/auth/delegation-token/revoke", alice.session, map[string]string{"token": alice.token})
	check(alice, query(alice.token, rows), 401)
	alice.token = delegate(alice.session)
	read(alice, "101")
	scoped.RowFilter = &changed
	policyRequest(http.MethodPut, "/"+tableID, etag(tableID), scoped, 200)
	read(alice, "103")
	scoped.RowFilter = nil
	policyRequest(http.MethodPut, "/"+tableID, etag(tableID), scoped, 409)
	bind("order_id", "tenant_code", "region", "status") // revoke owner reference
	read(alice)
	preview = migrate("preview", filter, etag(tableID), "", "", 200)
	require.False(t, preview.Ready)
	require.Contains(t, preview.Issues, migrationIssue{"columns_unavailable", ""})
	t.Log("MYSQL_SCOPE_LIVE_ROLE_DELEGATION_AND_COLUMN_REVOCATION=PASS")

	// Also exercise first-time adoption on an existing qualified table
	// allow. The recovery receipt must never restore unrestricted reads.
	setRoles(unmapped, other)
	setRoles(bob, sales)
	policyRequest(http.MethodDelete, "/"+tableID, etag(tableID), nil, 200)
	bind("order_id", "tenant_code", "owner_id", "region", "status")
	scoped.ObjectName = "app." + table
	post("policies", root, scoped, "id")
	initial = etag(tableID)
	preview = migrate("preview", filter, initial, "", "", 200)
	require.True(t, preview.Ready, "%v", preview.Issues)
	bind("order_id", "tenant_code", "owner_id", "region", "status")
	migrate("apply", filter, initial, preview.Digest, "", 409)
	preview = migrate("preview", filter, initial, "", "", 200)
	require.True(t, preview.Ready, "%v", preview.Issues)
	applied = migrate("apply", filter, initial, preview.Digest, "", 200)
	read(alice, "101")
	next = etag(tableID)
	revert = migrate("rollback-preview", applied.RollbackFilter, next, "", applied.RollbackProof, 200)
	require.True(t, revert.Ready, "%v", revert.Issues)
	migrate("rollback", applied.RollbackFilter, next, revert.Digest, applied.RollbackProof, 200)
	read(alice)
	read(manager)
	t.Log("MYSQL_SCOPE_REENROLLMENT_AND_FIRST_MIGRATION_DENY_ALL_RECOVERY=PASS")
}
