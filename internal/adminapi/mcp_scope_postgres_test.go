package adminapi

import (
	"bytes"
	"context"
	"crypto/rand"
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
	"github.com/cuipengdba/agentsql/internal/config"
	"github.com/cuipengdba/agentsql/internal/mcpserver"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

// The only out-of-band setup is creation of the business database and its
// read-only connection. All identities, grants and revocations use HTTP.
func TestMCPPersonScopePostgres(t *testing.T) {
	dsn := os.Getenv("AGENTSQL_MCP_SCOPE_PG_URL")
	if dsn == "" {
		t.Skip("set AGENTSQL_MCP_SCOPE_PG_URL to a disposable local PostgreSQL 16 database")
	}
	u, err := url.Parse(dsn)
	if err != nil || u.Scheme != "postgres" || u.Hostname() != "127.0.0.1" || u.Path != "/mcp_scope" || u.RawQuery != "sslmode=disable" {
		t.Fatal("this test requires the disposable loopback mcp_scope database")
	}
	port, err := strconv.Atoi(u.Port())
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	pg, err := pgx.Connect(ctx, dsn)
	require.NoError(t, err)
	defer pg.Close(context.Background())
	var major int
	require.NoError(t, pg.QueryRow(ctx, "SELECT current_setting('server_version_num')::int / 10000").Scan(&major))
	require.Equal(t, 16, major)
	password := rand.Text() // base32, only used inside this disposable fixture
	_, err = pg.Exec(ctx, `CREATE ROLE scope_reader LOGIN PASSWORD '`+password+`' NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS;
CREATE SCHEMA scope_fixture;
CREATE TABLE scope_fixture.orders(order_id text,tenant_code text,owner_id text,region text,status text,private_note text);
INSERT INTO scope_fixture.orders VALUES
    ('ORD_01','ACME','E101','EAST','paid','HIDDEN_NOTE'),
    ('ORD_02','ACME','E102','WEST','paid','HIDDEN_NOTE'),
    ('ORD_03','ACME','E103','EAST','shipped','HIDDEN_NOTE'),
    ('ORD_04','ACME','E101','EAST','pending','HIDDEN_NOTE'),
    ('ORD_05','OTHER','E101','EAST','shipped','HIDDEN_NOTE'),
    ('ORD_06','ACME','E102','WEST','shipped','HIDDEN_NOTE');
ALTER TABLE scope_fixture.orders ADD COLUMN display_label text;
UPDATE scope_fixture.orders SET display_label = status;
GRANT USAGE ON SCHEMA scope_fixture TO scope_reader;
GRANT SELECT ON scope_fixture.orders TO scope_reader;`)
	require.NoError(t, err)
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		_, err := pg.Exec(cleanup, "DROP SCHEMA scope_fixture CASCADE; DROP OWNED BY scope_reader; DROP ROLE scope_reader")
		require.NoError(t, err)
	}()

	var native bool
	require.NoError(t, pg.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM pg_extension WHERE extname='agentsql_binder')").Scan(&native))
	if native {
		_, err = pg.Exec(ctx, "GRANT USAGE ON SCHEMA agentsql_catalog TO scope_reader; GRANT EXECUTE ON ALL FUNCTIONS IN SCHEMA agentsql_catalog TO scope_reader")
		require.NoError(t, err)
	}
	t.Run("CASProofExchange", func(t *testing.T) {
		cfg := adminTestConfig(filepath.Join(t.TempDir(), "cas.db"))
		cfg.Defaults.QPSPerAgent = 100
		cfg.MCP.Delegation.RequireHumanToken = true
		cfg.ColumnAuthorization = config.ColumnAuthorizationConfig{Enabled: true, InstanceID: "pg-cas-exchange"}
		runCASBridgeDatabase(t, ctx, cfg, model.Datasource{ID: "scope-read", Name: "scope-read", DBType: "postgres", Host: u.Hostname(), Port: port, Database: "mcp_scope", Username: "scope_reader", TLSMode: "disable", ConnLimit: 3, StmtTimeoutMS: 15000, RowLimit: 100}, password, []byte(adminTestSecret))
	})
	cfg := adminTestConfig(filepath.Join(t.TempDir(), "scope.db"))
	cfg.ColumnAuthorization = config.ColumnAuthorizationConfig{Enabled: true, InstanceID: "scope-test"}
	cfg.MCP.Delegation.RequireHumanToken = true
	// A cold start must enroll the stored connection and activate protocol 3.
	seed, err := bootstrap.Assemble(ctx, cfg, []byte(adminTestSecret))
	require.NoError(t, err)
	const ds = "scope-read"
	_, err = seed.Store.Datasources().Create(ctx, model.Datasource{
		ID: ds, Name: ds, DBType: "postgres", Host: u.Hostname(), Port: port, Database: "mcp_scope", Username: "scope_reader",
		TLSMode: "disable", ConnLimit: 3, StmtTimeoutMS: 15000, RowLimit: 100,
	}, password)
	require.NoError(t, seed.Close())
	require.NoError(t, err)
	runtime, err := bootstrap.Assemble(ctx, cfg, []byte(adminTestSecret))
	require.NoError(t, err)
	defer func() { require.NoError(t, runtime.Close()) }()
	require.True(t, runtime.B2Ready())
	require.Equal(t, 3, runtime.B2Status().Protocol)
	t.Logf("PostgreSQL %d B2 mode %s", major, runtime.B2Status().DatasourceModes[ds])
	if native {
		require.Equal(t, "NATIVE_C_V1", runtime.B2Status().DatasourceModes[ds])
	} else {
		require.Equal(t, "CATALOG_CLOSED_V1", runtime.B2Status().DatasourceModes[ds])
	}
	key := DeriveTokenKey([]byte(adminTestSecret))
	cfg.MCP.Delegation.JWT = testJWTConfig(t, "scope-key")
	jwtIssuer, err := LoadDelegationJWT(cfg.MCP, key)
	require.NoError(t, err)
	admin, err := NewHandler(Deps{Runtime: runtime, Config: cfg, DelegationJWT: jwtIssuer, AdminUsername: "admin", AdminPassword: "password", TokenKey: key}, zerolog.Nop())
	require.NoError(t, err)
	verifier, err := NewHumanDelegationVerifier(key, runtime.Store.AdminSessions(), rbac.NewService(runtime.Store.RBAC()), jwtIssuer)
	require.NoError(t, err)
	// Only the external OAuth verifier is synthetic. Both routes resolve live local RBAC.
	cfg.MCP.OAuth = config.MCPOAuthConfig{Enabled: true, IssuerURL: "https://id.example.test", ResourceURL: "http://127.0.0.1:7780/mcp/oauth", TenantID: rbac.DefaultTenantID, RequiredScope: "agentsql:mcp"}
	cfg.Auth.OIDC = config.OIDCConfig{
		Enabled: true, IssuerURL: cfg.MCP.OAuth.IssuerURL, TenantID: rbac.DefaultTenantID,
		ClientID: "agentsql-console", RedirectURL: "https://mcp.example.test/api/v1/auth/oidc/callback",
		UsernameClaim: "preferred_username", GroupsClaim: "groups",
		GroupRoleMap: map[string][]string{"operators": {rbac.OperatorRoleID}},
	}
	cfg.Defaults.QPSPerAgent = 100
	oauth := &scopeOAuthAdapter{token: rand.Text(), roles: rbac.NewService(runtime.Store.RBAC())}
	handler, err := mcpserver.NewHTTPHandler(runtime, cfg, zerolog.Nop(), mcpserver.WithAdminAPI(admin), mcpserver.WithHumanDelegation(verifier), mcpserver.WithOAuthAccessVerifier(oauth))
	require.NoError(t, err)
	server := httptest.NewServer(handler)
	defer server.Close()
	post := func(path, auth string, payload any, field string) string {
		t.Helper()
		body := adminE2ERequest(t, ctx, server.Client(), server.URL, http.MethodPost, "/api/v1/"+path, auth, payload)
		var response adminE2EEnvelope[map[string]any]
		require.NoError(t, json.Unmarshal(body, &response))
		value, _ := response.Data[field].(string)
		require.NotEmpty(t, value, path+" missing "+field)
		return value
	}
	login := func(name, pw string) string {
		t.Helper()
		return "Bearer " + post("auth/login", "", map[string]string{"username": name, "password": pw}, "token")
	}
	root := login("admin", "password")
	const agent = "orders-read"
	apiKey := post("agents", root, map[string]string{"id": agent, "name": agent, "level": "readonly"}, "api_key")
	createRole := func(name string, parents ...string) string {
		t.Helper()
		return post("roles", root, roleInput{Name: name, Permissions: []string{rbac.PermissionQueryExecute}, ParentIDs: parents}, "id")
	}
	sales, east, unmapped := createRole("sales"), createRole("east-manager"), createRole("unmapped")
	junior := createRole("junior", sales)
	type person struct{ id, session, token string }
	delegate := func(session string) string {
		t.Helper()
		tok := post("auth/delegation-token", session, map[string]string{"agent_id": agent, "format": "jwt", "audience": jwtIssuer.resource}, "token")
		require.Equal(t, 2, strings.Count(tok, "."))
		return tok
	}
	createUser := func(name, role string) person {
		t.Helper()
		pw := rand.Text()
		id := post("users", root, map[string]any{"username": name, "display_name": name, "password": pw, "role_ids": []string{role}}, "id")
		session := login(name, pw)
		return person{id, session, delegate(session)}
	}
	alice, bob := createUser("alice", sales), createUser("bob", junior)
	manager, other := createUser("carol", east), createUser("other", unmapped)
	oauth.userID = alice.id
	setRoles := func(user person, roles ...string) {
		t.Helper()
		adminE2ERequest(t, ctx, server.Client(), server.URL, http.MethodPut, "/api/v1/users/"+user.id+"/roles", root, map[string]any{"role_ids": roles})
	}
	columns := "order_id,tenant_code,owner_id,region,status"
	const table = "scope_fixture.orders"
	created := adminE2ERequest(t, ctx, server.Client(), server.URL, http.MethodPost, "/api/v1/policies", root,
		policyInput{ID: "scope-columns", AgentID: agent, DatasourceID: ds, ObjectType: "column", ObjectName: table, Columns: &columns, Action: "allow"})
	var grant adminE2EEnvelope[policyView]
	require.NoError(t, json.Unmarshal(created, &grant))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/api/v1/policies/scope-columns/bind-postgres",
		strings.NewReader(`{"sql":"SELECT `+columns+` FROM scope_fixture.orders"}`))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", root)
	req.Header.Set("If-Match", policyETag(grant.Data.ID, grant.Data.Revision))
	bound, err := server.Client().Do(req)
	require.NoError(t, err)
	bound.Body.Close()
	require.Equal(t, http.StatusOK, bound.StatusCode)
	mapping, err := json.Marshal(map[string]any{
		"tenant_column": "tenant_code", "tenant_value": "ACME", "owner_column": "owner_id",
		"roles": []map[string]string{{"role_id": sales, "scope": "self"}, {"role_id": east, "scope": "fixed", "column": "region", "value": "EAST"}},
		"users": []map[string]any{{"user_id": alice.id, "value": "E101", "restrict": false}, {"user_id": bob.id, "value": "E102", "restrict": false}},
	})
	require.NoError(t, err)
	filter := "mcp_scope_v1:" + string(mapping)
	scope := policyInput{ID: "scope-table", AgentID: agent, DatasourceID: ds, ObjectType: "table", ObjectName: table, Action: "allow", RowFilter: &filter}
	post("policies", root, scope, "id")
	requireHubIdentitySnapshot(t, ctx, server, root, agent, ds, "delegation", true)

	const suffix = " FROM scope_fixture.orders WHERE status = 'paid' OR status = 'shipped'"
	const rows = "SELECT order_id" + suffix + " LIMIT 20"
	const count = "SELECT pg_catalog.count(*)" + suffix
	call := func(token, sql string) scopeMCPReply {
		return queryMCPScope(ctx, server, apiKey, token, ds, sql, false)
	}
	check := func(reply scopeMCPReply, status int) adminE2EPipelineData {
		t.Helper()
		require.NoError(t, reply.err)
		require.Equal(t, status, reply.status)
		// Check the whole envelope (including the MCP text copy), not just structuredContent.
		for _, secret := range []string{apiKey, alice.token, bob.token, manager.token, other.token, password, oauth.token} {
			if bytes.Contains(reply.body, []byte(secret)) {
				t.Fatal("a credential appeared in MCP output")
			}
		}
		for _, value := range []string{"ORD_05", "HIDDEN_NOTE", "mcp_scope_v1:", "ACME", "E101", "E102", "EAST"} {
			require.NotContains(t, string(reply.body), value)
		}
		if status != http.StatusOK {
			require.NotContains(t, string(reply.body), "ORD_")
			return adminE2EPipelineData{}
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
		require.NotEmpty(t, tool.Decision)
		if tool.Data.Result == nil {
			require.Contains(t, []string{"deny", "error"}, tool.Decision)
			require.NotContains(t, string(reply.body), "ORD_")
		} else {
			require.Equal(t, "allow", tool.Decision, tool.Code)
		}
		return tool.Data
	}
	allowed := func(p person, sql string, expected [][]string) string {
		t.Helper()
		reply := call(p.token, sql)
		data := check(reply, http.StatusOK)
		require.NotNil(t, data.Result, string(reply.body))
		require.ElementsMatch(t, expected, data.Result.Rows)
		require.Positive(t, data.AuditID)
		page, err := runtime.Store.AuditLogs().Page(ctx, 1, 100)
		require.NoError(t, err)
		for _, entry := range page.List {
			if entry.ID != data.AuditID {
				continue
			}
			require.Equal(t, "allow", entry.Decision)
			require.Equal(t, stringPointerAdmin(agent), entry.AgentID)
			require.Equal(t, stringPointerAdmin(ds), entry.DatasourceID)
			require.Equal(t, stringPointerAdmin("query"), entry.MCPTool)
			require.NotNil(t, entry.DetailsJSON)
			var details struct {
				Subject string `json:"delegated_user_id"`
				Column  struct {
					Digest    string  `json:"row_filter_digest"`
					Scope     string  `json:"mcp_scope_digest"`
					Revisions []int64 `json:"mcp_scope_revisions"`
				} `json:"column_auth"`
			}
			require.NoError(t, json.Unmarshal([]byte(*entry.DetailsJSON), &details))
			require.Equal(t, p.id, details.Subject)
			require.Regexp(t, "^[a-f0-9]{64}$", details.Column.Digest)
			require.Regexp(t, "^[a-f0-9]{64}$", details.Column.Scope)
			require.Len(t, details.Column.Revisions, 1)
			require.Positive(t, details.Column.Revisions[0])
			raw, err := json.Marshal(entry)
			require.NoError(t, err)
			for _, value := range []string{p.token, apiKey, "mcp_scope_v1:", "ACME", "E101", "E102", "EAST"} {
				if bytes.Contains(raw, []byte(value)) {
					t.Fatal("MCP audit exposed a credential or resolved policy value")
				}
			}
			return details.Column.Digest
		}
		t.Fatal("missing durable query audit")
		return ""
	}
	aliceRows := [][]string{{"ORD_01"}}
	aliceDigest := allowed(alice, rows, aliceRows)
	compat := alice
	compat.token = post("auth/delegation-token", alice.session, map[string]string{"agent_id": agent}, "token")
	require.Equal(t, 1, strings.Count(compat.token, "."))
	allowed(compat, rows, aliceRows)
	t.Log("POSTGRES_JWT_AND_LEGACY_SAME_ROWS=PASS")
	bobDigest := allowed(bob, rows, [][]string{{"ORD_02"}, {"ORD_06"}})
	require.NotEqual(t, aliceDigest, bobDigest, "identical input SQL must bind distinct employee predicates")
	allowed(manager, rows, [][]string{{"ORD_01"}, {"ORD_03"}})
	allowed(alice, "SELECT order_id FROM scope_fixture.orders", [][]string{{"ORD_01"}, {"ORD_04"}})
	// Exercise the same migration API as the console against an enrolled source.
	// Verify the delivered rows, not just the policy stored in the control plane.
	{
		revision := func() string {
			p, err := runtime.Store.Policies().Get(ctx, scope.ID)
			require.NoError(t, err)
			return policyETag(scope.ID, p.Revision)
		}
		migrate := func(op, rule, etag, digest, proof string, status int) migrationResult {
			t.Helper()
			body := map[string]string{"operation": op, "row_filter": rule}
			if digest != "" {
				body["digest"] = digest
			}
			if proof != "" {
				body["rollback_proof"] = proof
			}
			raw, err := json.Marshal(body)
			require.NoError(t, err)
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/api/v1/policies/"+scope.ID+"/mcp-migration", bytes.NewReader(raw))
			require.NoError(t, err)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", root)
			req.Header.Set("If-Match", etag)
			res, err := server.Client().Do(req)
			require.NoError(t, err)
			defer res.Body.Close()
			require.Equal(t, status, res.StatusCode, op)
			var reply adminE2EEnvelope[migrationResult]
			if status == http.StatusOK {
				require.NoError(t, json.NewDecoder(res.Body).Decode(&reply))
			}
			return reply.Data
		}
		initial := revision()
		changed := strings.Replace(filter, "E101", "E103", 1)
		proposal := migrate("preview", changed, initial, "", "", http.StatusOK)
		require.True(t, proposal.Ready, "%v", proposal.Issues)
		require.NotEmpty(t, proposal.Digest)
		require.Equal(t, initial, revision())
		allowed(alice, rows, aliceRows)
		applied := migrate("apply", changed, initial, proposal.Digest, "", http.StatusOK)
		require.NotEmpty(t, applied.RollbackProof)
		require.NotEmpty(t, applied.RollbackFilter)
		newTag := revision()
		require.NotEqual(t, initial, newTag)
		allowed(alice, rows, [][]string{{"ORD_03"}})
		allowed(bob, rows, [][]string{{"ORD_02"}, {"ORD_06"}})
		migrate("apply", changed, initial, proposal.Digest, "", http.StatusPreconditionFailed)
		revert := migrate("rollback-preview", applied.RollbackFilter, newTag, "", applied.RollbackProof, http.StatusOK)
		require.True(t, revert.Ready, "%v", revert.Issues)
		require.NotEmpty(t, revert.Digest)
		migrate("rollback", applied.RollbackFilter, newTag, revert.Digest, applied.RollbackProof, http.StatusOK)
		require.NotEqual(t, newTag, revision())
		allowed(alice, rows, aliceRows)
		allowed(manager, rows, [][]string{{"ORD_01"}, {"ORD_03"}})
		t.Log("reviewed migration, stale revision denial and scoped rollback verified")
	}
	denied := func(reply scopeMCPReply) {
		t.Helper()
		require.Nil(t, check(reply, http.StatusOK).Result)
	}
	const pageSQL = "SELECT order_id" + suffix + " ORDER BY order_id LIMIT 1 OFFSET 1"
	if native {
		allowed(alice, count, [][]string{{"1"}})
		allowed(manager, count, [][]string{{"2"}})
		allowed(manager, pageSQL, [][]string{{"ORD_03"}})
		t.Log("native aggregate and pagination verified")
	} else {
		denied(call(alice.token, count))
		denied(call(manager.token, pageSQL))
		t.Log("closed binder refuses unsupported aggregate and pagination")
	}
	t.Log("MCP self, inherited self, fixed region, tenant boundary, OR and audit verified")
	oauthCall := func(token string) scopeMCPReply { return queryMCPScope(ctx, server, apiKey, token, ds, rows, true) }
	data := check(oauthCall(oauth.token), http.StatusOK)
	require.NotNil(t, data.Result)
	require.Equal(t, aliceRows, data.Result.Rows)
	check(oauthCall(alice.token), http.StatusUnauthorized)
	t.Log("OAuth HTTP transport verified with test-only issuer adapter")
	check(call("", rows), http.StatusUnauthorized)
	check(call(strings.TrimPrefix(alice.session, "Bearer "), rows), http.StatusUnauthorized)
	denied(call(other.token, rows))
	setRoles(other, sales)
	denied(call(other.token, rows)) // role but no employee mapping
	setRoles(bob, sales, east)
	denied(call(bob.token, rows)) // conflicting active scopes
	setRoles(bob, unmapped)
	denied(call(bob.token, rows)) // mapping alone is not a grant
	denied(call(alice.token, "SELECT private_note FROM scope_fixture.orders"))
	t.Log("missing identity, non-delegation token, missing mapping, role conflict, role removal and ungranted column denied")

	// Hold a PostgreSQL lock until all requests have reached the relation. A
	// successful management update must commit before the rows can be read.
	blocked := func(people []person, change func()) []scopeMCPReply {
		t.Helper()
		tx, err := pg.Begin(ctx)
		require.NoError(t, err)
		defer tx.Rollback(context.Background())
		_, err = tx.Exec(ctx, "LOCK TABLE scope_fixture.orders IN ACCESS EXCLUSIVE MODE")
		require.NoError(t, err)
		done := make([]chan scopeMCPReply, len(people))
		for i, p := range people {
			done[i] = make(chan scopeMCPReply, 1)
			go func() { done[i] <- call(p.token, rows) }()
		}
		deadline := time.Now().Add(5 * time.Second)
		for {
			var waiting int
			err := tx.QueryRow(ctx, `SELECT count(DISTINCT pid) FROM pg_locks
              WHERE relation='scope_fixture.orders'::regclass AND NOT granted
              AND pg_backend_pid()=ANY(pg_blocking_pids(pid))`).Scan(&waiting)
			require.NoError(t, err)
			if waiting == len(done) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("expected %d blocked MCP queries, saw %d", len(done), waiting)
			}
			time.Sleep(15 * time.Millisecond)
		}
		if change != nil {
			change()
		}
		require.NoError(t, tx.Rollback(ctx))
		replies := make([]scopeMCPReply, len(done))
		for i := range done {
			select {
			case replies[i] = <-done[i]:
			case <-time.After(20 * time.Second):
				t.Fatal("in-flight query did not finish after releasing the table")
			}
		}
		return replies
	}
	started := time.Now()
	concurrent := blocked([]person{alice, manager}, nil)
	for i, want := range [][][]string{aliceRows, {{"ORD_01"}, {"ORD_03"}}} {
		result := check(concurrent[i], http.StatusOK).Result
		require.NotNil(t, result)
		require.ElementsMatch(t, want, result.Rows)
	}
	t.Logf("two concurrent HTTP identities isolated in %s (includes lock barrier)", time.Since(started))

	denied(blocked([]person{alice}, func() { setRoles(alice, unmapped) })[0])
	denied(oauthCall(oauth.token))
	setRoles(alice, sales)
	allowed(alice, rows, aliceRows)
	denied(blocked([]person{alice}, func() {
		adminE2ERequest(t, ctx, server.Client(), server.URL, http.MethodPost, "/api/v1/auth/delegation-token/revoke", alice.session, map[string]string{"token": alice.token})
	})[0])
	check(call(alice.token, rows), http.StatusUnauthorized)
	alice.token = delegate(alice.session)
	allowed(alice, rows, aliceRows)
	denied(blocked([]person{alice}, func() {
		current, err := runtime.Store.Policies().Get(ctx, scope.ID)
		require.NoError(t, err)
		filter = strings.Replace(filter, "E101", "E103", 1)
		raw, err := json.Marshal(scope)
		require.NoError(t, err)
		req, err := http.NewRequestWithContext(ctx, http.MethodPut, server.URL+"/api/v1/policies/"+scope.ID, bytes.NewReader(raw))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", root)
		req.Header.Set("If-Match", policyETag(scope.ID, current.Revision))
		response, err := server.Client().Do(req)
		require.NoError(t, err)
		response.Body.Close()
		require.Equal(t, http.StatusOK, response.StatusCode)
	})[0])
	allowed(alice, rows, [][]string{{"ORD_03"}})
	t.Log("in-flight role, delegation and policy changes denied; fresh scoped reads verified")
}

type scopeOAuthAdapter struct {
	token, userID string
	roles         *rbac.Service
}

func (a *scopeOAuthAdapter) Verify(ctx context.Context, token, agent string) (rbac.Principal, error) {
	if token != a.token || agent != "orders-read" {
		return rbac.Principal{}, ErrInvalidAdminToken
	}
	return a.roles.Authorize(ctx, rbac.DefaultTenantID, a.userID, rbac.PermissionQueryExecute)
}

type scopeMCPReply struct {
	trace, call string
	status      int
	body        []byte
	err         error
}

func queryMCPScope(ctx context.Context, server *httptest.Server, apiKey, token, datasource, sql string, oauth bool) scopeMCPReply {
	return queryMCPScopeWithHeader(ctx, server, apiKey, token, datasource, sql, oauth, "X-AgentSQL-User-Authorization")
}

func queryMCPScopeWithHeader(ctx context.Context, server *httptest.Server, apiKey, token, datasource, sql string, oauth bool, header string) scopeMCPReply {
	const version = "2026-07-28"
	payload, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{
		"name": "query", "arguments": map[string]string{"datasource_id": datasource, "sql": sql},
		"_meta": map[string]any{
			"io.modelcontextprotocol/protocolVersion":    version,
			"io.modelcontextprotocol/clientCapabilities": map[string]any{},
			"io.modelcontextprotocol/clientInfo":         map[string]string{"name": "agentsql-scope-test", "version": "1"},
		},
	}})
	if err != nil {
		return scopeMCPReply{err: err}
	}
	path := version
	if oauth {
		path = "oauth"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/mcp/"+path, bytes.NewReader(payload))
	if err != nil {
		return scopeMCPReply{err: err}
	}
	if oauth {
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-AgentSQL-Agent-Key", apiKey)
	} else {
		req.Header.Set("Authorization", "Bearer "+apiKey)
		if token != "" {
			req.Header.Set(header, "Bearer "+token)
		}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", version)
	req.Header.Set("Mcp-Method", "tools/call")
	req.Header.Set("Mcp-Name", "query")
	req.Header.Set("X-AgentSQL-Trace-ID", "mct_11111111111111111111111111111111")
	req.Header.Set("X-AgentSQL-Call-ID", "mct_11111111111111111111111111111111")
	resp, err := server.Client().Do(req)
	if err != nil {
		return scopeMCPReply{err: err}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	return scopeMCPReply{status: resp.StatusCode, body: raw, err: err, trace: resp.Header.Get("X-AgentSQL-Trace-ID"), call: resp.Header.Get("X-AgentSQL-Call-ID")}
}
