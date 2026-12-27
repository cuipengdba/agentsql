package adminapi

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

// TestCASBridgeMySQLRealServer verifies the trusted application's boundary.
// No external subject is registered as a gateway user.
func TestCASBridgeMySQLRealServer(t *testing.T) {
	if os.Getenv("AGENTSQL_MYSQL_SCOPE_E2E") != "1" {
		t.Skip("run scripts/test-mysql-column-join.sh for the isolated MySQL scope fixture")
	}
	const ds = "mysql-scope"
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

	datasource := model.Datasource{ID: ds, Name: ds, DBType: "mysql",
		Host: "127.0.0.1", Port: 3306, Database: "app", Username: "reader", ConnLimit: 4, StmtTimeoutMS: 15000, RowLimit: 100}
	runCASBridgeDatabase(t, ctx, cfg, datasource, reader, secret)
}

func runCASBridgeDatabase(t *testing.T, ctx context.Context, cfg config.Config, datasource model.Datasource, reader string, secret []byte) {
	runCASBridgeFixture(t, ctx, cfg, datasource, reader, secret)
	if dsn := os.Getenv("AGENTSQL_CAS_SESSION_METADATA_URL"); dsn != "" {
		t.Run("SharedSessionEvents", func(t *testing.T) {
			cfg.Store = casSessionMetadata(t, dsn)
			runCASBridgeFixture(t, ctx, cfg, datasource, reader, secret)
		})
	}
}

func runCASBridgeFixture(t *testing.T, ctx context.Context, cfg config.Config, datasource model.Datasource, reader string, secret []byte) {
	const columnsID, tableID = "scope-columns", "scope-table"
	ds, agent, table := datasource.ID, "mysql-orders-read", "scope_orders"
	pg := datasource.DBType == "postgres"
	if pg {
		agent, table = "orders-read", "scope_fixture.orders"
	}
	const tenant = rbac.DefaultTenantID
	signingKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	encoded, err := x509.MarshalPKIXPublicKey(&signingKey.PublicKey)
	require.NoError(t, err)
	c := config.MCPCASBridgeConfig{Enabled: true, Issuer: "https://portal.example.org", Audience: "urn:agentsql:orders", ClientID: "orders", KeyID: "test",
		PublicKeyPEM: string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: encoded})), AgentID: agent, TenantID: tenant, DatasourceID: ds,
		GroupRoleMap: map[string][]string{"sales": {"field-sales"}, "east": {"east-manager"}}}
	require.NoError(t, c.Validate())
	// Same issuer, audience, tenant, employee, group name and data source.
	// Only the independently authenticated application selects the roles.
	supportKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	supportDER, err := x509.MarshalPKIXPublicKey(&supportKey.PublicKey)
	require.NoError(t, err)
	support := c
	support.AgentID, support.ClientID = "support-read", "support"
	support.PublicKeyPEM = string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: supportDER}))
	support.GroupRoleMap = map[string][]string{"sales": {"east-manager"}, "east": {"field-sales"}}
	cfg.MCP.CASBridges = []config.MCPCASBridgeConfig{c, support}
	shared := cfg.Store.Metadata != nil
	var issuer *DelegationJWT
	var options []mcpserver.HTTPOption
	if shared {
		cfg.MCP.Delegation.JWT = testJWTConfig(t, "sessions")
		cfg.MCP.CASBridges[0].Audience = cfg.MCP.Delegation.JWT.Audience
		cfg.MCP.CASBridges[0].ExchangeAudience = "https://gateway.example.org/api/v1/auth/cas-exchange"
		for i := range cfg.MCP.CASBridges {
			cfg.MCP.CASBridges[i].SessionEvents = &config.MCPCASSessionEventsConfig{Audience: "https://gateway.example.org/api/v1/auth/cas-session-events"}
		}
		issuer, err = LoadDelegationJWT(cfg.MCP, DeriveTokenKey(secret))
		require.NoError(t, err)
		options = append(options, mcpserver.WithCASExchange(issuer))
	}
	resolved, err := config.ResolveStore(&cfg, nil)
	require.NoError(t, err)
	seed, err := store.OpenMetadata(ctx, resolved.MetadataOptions(), secret)
	require.NoError(t, err)
	_, err = seed.Datasources().Create(ctx, datasource, reader)
	require.NoError(t, seed.Close())
	require.NoError(t, err)
	runtime, err := bootstrap.Assemble(ctx, cfg, secret)
	require.NoError(t, err)
	defer func() { require.NoError(t, runtime.Close()) }()
	require.True(t, runtime.B2Ready())
	if !pg {
		require.Equal(t, "mysql-single-and-two-table", runtime.B2Status().DatasourceModes[ds])
	}
	key := DeriveTokenKey(secret)
	admin, err := NewHandler(Deps{Runtime: runtime, Config: cfg, DelegationJWT: issuer, AdminUsername: "admin", AdminPassword: "password", TokenKey: key}, zerolog.Nop())
	require.NoError(t, err)
	verifier, err := NewHumanDelegationVerifier(key, runtime.Store.AdminSessions(), rbac.NewService(runtime.Store.RBAC()))
	require.NoError(t, err)
	options = append(options, mcpserver.WithAdminAPI(admin), mcpserver.WithHumanDelegation(verifier))
	handler, err := mcpserver.NewHTTPHandler(runtime, cfg, zerolog.Nop(), options...)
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

	supportAPI := post("agents", root, map[string]string{"id": support.AgentID, "name": support.AgentID, "level": "readonly"}, "api_key")
	for _, name := range []string{"field-sales", "east-manager"} {
		_, err := runtime.Store.RBAC().CreateRole(ctx, model.Role{ID: name, TenantID: tenant, Name: name, Permissions: []string{rbac.PermissionQueryExecute}})
		require.NoError(t, err)
	}
	before, err := runtime.Store.RBAC().ListUsers(ctx, tenant)
	require.NoError(t, err)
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
	enroll := func(agent, columnsID, tableID string) {
		t.Helper()
		columns := "order_id,tenant_code,owner_id,region,status,unsafe_code"
		if pg {
			selected := "order_id,tenant_code,owner_id,region,status"
			if agent == support.AgentID {
				selected += ",display_label"
			}
			post("policies", root, policyInput{ID: columnsID, AgentID: agent, DatasourceID: ds, ObjectType: "column", ObjectName: table, Columns: &selected, Action: "allow"}, "id")
			policyRequest(http.MethodPost, "/"+columnsID+"/bind-postgres", etag(columnsID), map[string]string{"sql": "SELECT " + selected + " FROM " + table}, 200)
		} else {
			post("policies", root, policyInput{ID: columnsID, AgentID: agent, DatasourceID: ds, ObjectType: "column", ObjectName: "app." + table, Columns: &columns, Action: "allow"}, "id")
			bind := func(refs ...string) {
				t.Helper()
				grants := []bootstrap.MySQLColumnGrant{{Column: "order_id", Usage: "output"}}
				if agent == support.AgentID {
					grants = append(grants, bootstrap.MySQLColumnGrant{Column: "status", Usage: "output"})
				}
				for _, col := range refs {
					grants = append(grants, bootstrap.MySQLColumnGrant{Column: col, Usage: "reference"})
				}
				policyRequest(http.MethodPost, "/"+columnsID+"/bind-mysql", etag(columnsID), mysqlColumnBindingInput{Schema: "app", Table: table, Grants: grants}, 200)
			}
			bind("order_id", "tenant_code", "owner_id", "region", "status", "unsafe_code")
		}
		// Start with a normal table allow. A bridge principal cannot query it.
		post("policies", root, policyInput{ID: tableID, AgentID: agent, DatasourceID: ds, ObjectType: "table", ObjectName: table, Action: "allow"}, "id")
	}
	const supportTable = "support-table"
	enroll(agent, columnsID, tableID)
	enroll(support.AgentID, "support-columns", supportTable)
	rows := "SELECT order_id FROM app.scope_orders WHERE status = 'paid' OR status = 'shipped' ORDER BY scope_orders.order_id LIMIT 20"
	if pg {
		rows = "SELECT order_id FROM scope_fixture.orders WHERE status = 'paid' OR status = 'shipped' LIMIT 20"
	}
	migrateTable := func(tableID, op, rule, tag, digest, proof string, status int) migrationResult {
		t.Helper()
		payload := migrationInput{Operation: op, RowFilter: rule, Digest: digest, RollbackProof: proof}
		raw := policyRequest(http.MethodPost, "/"+tableID+"/mcp-migration", tag, payload, status)
		var result adminE2EEnvelope[migrationResult]
		if status == http.StatusOK {
			require.NoError(t, json.Unmarshal(raw, &result))
		}
		return result.Data
	}

	migrate := func(op, rule, tag, digest, proof string, status int) migrationResult {
		t.Helper()
		return migrateTable(tableID, op, rule, tag, digest, proof, status)
	}
	signApp := func(c config.MCPCASBridgeConfig, signingKey *rsa.PrivateKey, subject, employee string, groups ...string) string {
		t.Helper()
		now := time.Now().Unix()
		part := func(v any) string {
			raw, err := json.Marshal(v)
			require.NoError(t, err)
			return base64.RawURLEncoding.EncodeToString(raw)
		}
		payload := part(map[string]string{"alg": "RS256", "typ": "JWT", "kid": c.KeyID}) + "." + part(map[string]any{
			"iss": c.Issuer, "aud": c.Audience, "client_id": c.ClientID, "sub": subject, "employee_id": employee, "groups": groups,
			"tenant_id": tenant, "agent_id": c.AgentID, "datasource_id": ds, "iat": now, "nbf": now, "exp": now + 75})
		digest := sha256.Sum256([]byte(payload))
		sig, err := rsa.SignPKCS1v15(rand.Reader, signingKey, crypto.SHA256, digest[:])
		require.NoError(t, err)
		return payload + "." + base64.RawURLEncoding.EncodeToString(sig)
	}
	sign := func(subject, employee string, groups ...string) string {
		t.Helper()
		return signApp(c, signingKey, subject, employee, groups...)
	}
	checkAppOn := func(server *httptest.Server, c config.MCPCASBridgeConfig, apiKey, token string, status int, subject string, ids ...string) {
		t.Helper()
		reply := queryMCPScopeWithHeader(ctx, server, apiKey, token, ds, rows, false, "X-AgentSQL-CAS-Assertion")
		require.NoError(t, reply.err)
		require.Equal(t, status, reply.status)
		for _, value := range []string{apiKey, token, "E101", "E102", "ACME", "HIDDEN_NOTE", "sampleAlice", "sampleBob", "mcp_scope_v1:"} {
			if value != "" && bytes.Contains(reply.body, []byte(value)) {
				t.Fatal("subject, scope or credential returned by MCP")
			}
		}
		if status != 200 {
			return
		}
		require.Regexp(t, "^mct_[0-9a-f]{32}$", reply.trace)
		require.Regexp(t, "^mct_[0-9a-f]{32}$", reply.call)
		require.NotEqual(t, "mct_11111111111111111111111111111111", reply.call)
		require.NotEqual(t, "mct_11111111111111111111111111111111", reply.trace)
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
		if len(ids) == 0 {
			require.Contains(t, []string{"deny", "error"}, tool.Decision)
			require.Nil(t, tool.Data.Result)
			return
		}
		require.Equal(t, "allow", tool.Decision, tool.Code)
		require.NotNil(t, tool.Data.Result)
		var expected [][]string
		for _, id := range ids {
			expected = append(expected, []string{id})
		}
		require.ElementsMatch(t, expected, tool.Data.Result.Rows)
		require.Positive(t, tool.Data.AuditID)
		page, err := runtime.Store.AuditLogs().Page(ctx, 1, 100)
		require.NoError(t, err)
		for _, entry := range page.List {
			if entry.ID != tool.Data.AuditID {
				continue
			}
			require.NotNil(t, entry.DetailsJSON)
			var detail struct {
				Human string `json:"delegated_user_id"`
				Trace string `json:"mcp_trace_id"`
				Call  string `json:"mcp_call_id"`
			}
			require.NoError(t, json.Unmarshal([]byte(*entry.DetailsJSON), &detail))
			require.Equal(t, mcpserver.CASBridgeUserID(tenant, c.Issuer, c.ClientID, subject), detail.Human)
			require.Equal(t, reply.trace, detail.Trace)
			require.Equal(t, reply.call, detail.Call)
			data, err := json.Marshal(entry)
			require.NoError(t, err)
			for _, value := range []string{token, subject, "E101", "E102", "ACME"} {
				if bytes.Contains(data, []byte(value)) {
					t.Fatal("assertion or direct identifier leaked into audit")
				}
			}
			return
		}
		t.Fatal("missing query audit")
	}
	checkApp := func(c config.MCPCASBridgeConfig, apiKey, token string, status int, subject string, ids ...string) {
		t.Helper()
		checkAppOn(server, c, apiKey, token, status, subject, ids...)
	}
	check := func(token string, status int, subject string, ids ...string) {
		t.Helper()
		checkApp(c, apiKey, token, status, subject, ids...)
	}
	const scope = `mcp_scope_v1:{"tenant_column":"tenant_code","tenant_value":"ACME","owner_column":"owner_id","roles":[{"role_id":"field-sales","scope":"self"},{"role_id":"east-manager","scope":"fixed","column":"region","value":"EAST"}],"users":[]}`
	comparison := comparisonDatabase{server: server, runtime: runtime, root: root, agent: agent, other: support.AgentID, ds: ds, dialect: datasource.DBType}
	if shared {
		for _, id := range []string{tableID, supportTable} {
			tag := etag(id)
			preview := migrateTable(id, "preview", scope, tag, "", "", 200)
			require.True(t, preview.Ready && preview.Checks.CASBridge)
			require.True(t, migrateTable(id, "apply", scope, tag, preview.Digest, "", 200).Ready)
		}
		comparison.exercise(t, ctx, true)
		server.Close() // Retire the setup listener before testing the two TLS listeners.
		exerciseCASSessionEvents(t, ctx, cfg, runtime, secret, pg, rows, checkAppOn, apiKey, supportAPI, signingKey, supportKey)
		after, err := runtime.Store.RBAC().ListUsers(ctx, tenant)
		require.NoError(t, err)
		userIDs := func(users []model.User) []string {
			ids := make([]string, 0, len(users))
			for _, u := range users {
				ids = append(ids, u.ID)
			}
			return ids
		}
		require.ElementsMatch(t, userIDs(before), userIDs(after))
		t.Logf("CAS_SESSION_%s_TWO_REPLICAS_PG_METADATA_NO_USER_COPY=PASS", datasource.DBType)
		return
	}
	requireHubIdentitySnapshot(t, ctx, server, root, agent, ds, "direct", false)
	alice := func() string { return sign("sampleAlice", "E101", "sales") }
	check("", 401, "")
	check("sampleAlice", 401, "")
	check(alice(), 200, "")
	tag := etag(tableID)
	mixed := strings.Replace(scope, `"users":[]`, `"users":[{"user_id":"any","value":"E111"}]`, 1)
	rejected := migrate("preview", mixed, tag, "", "", 200)
	require.False(t, rejected.Ready)
	require.Contains(t, rejected.Issues, migrationIssue{"cas_users_forbidden", ""})
	preview := migrate("preview", scope, tag, "", "", 200)
	require.True(t, preview.Ready, "%v", preview.Issues)
	require.True(t, preview.Checks.CASBridge)
	require.Len(t, preview.Changes, 2)
	require.Equal(t, "group:sales", preview.Changes[1].UserID)
	require.Contains(t, preview.Changes[1].After, "EMPLOYEE_ID")
	applied := migrate("apply", scope, tag, preview.Digest, "", 200)
	require.True(t, applied.Ready)
	requireHubIdentitySnapshot(t, ctx, server, root, agent, ds, "direct", true)
	check(alice(), 200, "sampleAlice", orderID(pg, "101"))
	check(sign("sampleBob", "E102", "sales"), 200, "sampleBob", orderID(pg, "102"), orderID(pg, "106"))
	check(sign("sampleCarol", "E103", "east"), 200, "sampleCarol", orderID(pg, "101"), orderID(pg, "103"))
	check(sign("sampleAlice", "E101", "sales", "east"), 200, "")
	check(sign("sampleAlice", "E101", "unmapped"), 401, "")
	supportTag := etag(supportTable)
	otherPreview := migrateTable(supportTable, "preview", scope, supportTag, "", "", 200)
	require.True(t, otherPreview.Ready, "%v", otherPreview.Issues)
	require.True(t, otherPreview.Checks.CASBridge)
	require.Len(t, otherPreview.Changes, 2)
	require.Equal(t, "group:sales", otherPreview.Changes[1].UserID)
	require.NotEqual(t, preview.Changes[1].After, otherPreview.Changes[1].After)
	require.True(t, migrateTable(supportTable, "apply", scope, supportTag, otherPreview.Digest, "", 200).Ready)
	requireHubIdentitySnapshot(t, ctx, server, root, support.AgentID, ds, "direct", true)
	otherAlice := func() string { return signApp(support, supportKey, "sampleAlice", "E101", "sales") }
	checkApp(support, supportAPI, alice(), 401, "")
	check(otherAlice(), 401, "")
	checkApp(support, supportAPI, otherAlice(), 200, "sampleAlice", orderID(pg, "101"), orderID(pg, "103"))
	check(alice(), 200, "sampleAlice", orderID(pg, "101"))
	review := comparison.exercise(t, ctx, false)
	comparison.checkColumns(t, ctx, rows, apiKey, alice(), supportAPI, otherAlice())
	direct := server
	paused := cfg
	paused.MCP.CASBridges = []config.MCPCASBridgeConfig{c, support}
	paused.MCP.CASBridges[0].Enabled = false
	pausedHandler, err := mcpserver.NewHTTPHandler(runtime, paused, zerolog.Nop(), mcpserver.WithHumanDelegation(verifier))
	require.NoError(t, err)
	server = httptest.NewServer(pausedHandler)
	defer server.Close()
	check(alice(), 401, "")
	checkApp(support, supportAPI, otherAlice(), 200, "sampleAlice", orderID(pg, "101"), orderID(pg, "103"))
	server = direct
	exerciseCASKeyHandover(t, ctx, cfg, runtime, pg, checkAppOn, apiKey, supportAPI, signingKey, supportKey)
	exchangeServer, tokens := exerciseCASExchange(t, ctx, cfg, runtime, signingKey, supportKey, apiKey, supportAPI, alice(), rows, pg)
	check(tokens.alice, 401, "")
	server = exchangeServer
	requireHubIdentitySnapshot(t, ctx, server, root, agent, ds, "exchange", true)
	check(alice(), 401, "")
	check(tokens.proof, 401, "")
	check(tokens.alice, 200, "sampleAlice", orderID(pg, "101"))
	check(tokens.bob, 200, "sampleBob", orderID(pg, "102"), orderID(pg, "106"))
	check(tokens.manager, 200, "sampleCarol", orderID(pg, "101"), orderID(pg, "103"))
	requireHubIdentitySnapshot(t, ctx, server, root, support.AgentID, ds, "exchange", true)
	checkApp(support, supportAPI, tokens.alice, 401, "")
	check(tokens.support, 401, "")
	checkApp(support, supportAPI, tokens.support, 200, "sampleAlice", orderID(pg, "101"), orderID(pg, "103"))
	server = direct
	after, err := runtime.Store.RBAC().ListUsers(ctx, tenant)
	require.NoError(t, err)
	require.Len(t, after, len(before))
	if !pg {
		t.Log("CAS_MYSQL_NO_USER_COPY_GROUP_PREVIEW_SELF_REGION_CONFLICT_AUDIT=PASS")
	}
	comparison.compare(t, ctx, false, []string{"sales"}, []string{"sales"}, &review, http.StatusOK)
	old := alice()
	require.NoError(t, runtime.Store.RBAC().DeleteRole(ctx, tenant, "field-sales"))
	comparison.afterRevocation(t, ctx, review)
	check(old, 401, "")
	if !pg {
		t.Log("CAS_MYSQL_REVOKED_ROLE_STILL_SIGNED_ASSERTION_REJECTED=PASS")
	}
	server = exchangeServer
	check(tokens.alice, 401, "")
	check(tokens.manager, 200, "sampleCarol", orderID(pg, "101"), orderID(pg, "103"))
	checkApp(support, supportAPI, tokens.support, 200, "sampleAlice", orderID(pg, "101"), orderID(pg, "103"))
	t.Logf("CAS_MULTI_APP_%s_SAME_EMPLOYEE_DISTINCT_SCOPES_EXCHANGE_REVOCATION=PASS", datasource.DBType)
	t.Logf("CAS_JWT_EXCHANGE_%s_CONCURRENT_SPEND_EMPLOYEE_REGION_AUDIT_REVOCATION=PASS", datasource.DBType)
}
