package adminapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cuipengdba/agentsql/internal/accessreport"
	"github.com/cuipengdba/agentsql/internal/authorizedexecute"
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

// Both suites require disposable, loopback-only databases from the existing
// column authorization drivers. Only the OIDC provider and model are synthetic.
func TestWebQAOIDCMySQL(t *testing.T) {
	if os.Getenv("AGENTSQL_MYSQL_SCOPE_E2E") != "1" {
		t.Skip("requires isolated MySQL scope fixture")
	}
	const meta = "AGENTSQL_TEST_MYSQL_IDENTITY_PASSWORD"
	reader := os.Getenv("AGENTSQL_TEST_MYSQL_READER_PASSWORD")
	require.NotEmpty(t, reader)
	require.NotEmpty(t, os.Getenv(meta))
	ds := model.Datasource{ID: "web-mysql", Name: "web-mysql", DBType: "mysql", Host: "127.0.0.1", Port: 3306, Database: "app", Username: "reader", ConnLimit: 4, StmtTimeoutMS: 15000, RowLimit: 100}
	cfg := adminTestConfig(filepath.Join(t.TempDir(), "web-mysql.db"))
	cfg.ColumnAuthorization = config.ColumnAuthorizationConfig{Enabled: true, InstanceID: "web-qa-mysql", MySQLSingleTableEnabled: true, MySQLTwoTableEnabled: true,
		MySQLMetadataAccounts: map[string]config.MySQLMetadataAccount{ds.ID: {Username: "identity", PasswordEnv: meta}}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	runWebQADatabase(t, ctx, cfg, ds, reader, "app", "scope_orders", 9)
}

func TestWebQAOIDCPostgres(t *testing.T) {
	dsn := os.Getenv("AGENTSQL_MCP_SCOPE_PG_URL")
	if dsn == "" {
		t.Skip("requires isolated PostgreSQL scope fixture")
	}
	u, err := url.Parse(dsn)
	if err != nil || u.Scheme != "postgres" || u.Hostname() != "127.0.0.1" || u.Path != "/mcp_scope" || u.RawQuery != "sslmode=disable" {
		t.Fatal("requires loopback mcp_scope fixture")
	}
	port, err := strconv.Atoi(u.Port())
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	pg, err := pgx.Connect(ctx, dsn)
	require.NoError(t, err)
	defer pg.Close(context.Background())
	reader := rand.Text()
	_, err = pg.Exec(ctx, `CREATE ROLE qa_sso_reader LOGIN PASSWORD '`+reader+`' NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS;
CREATE SCHEMA qa_sso_fixture;
CREATE TABLE qa_sso_fixture.orders(order_id bigint,status text,private_note text);
INSERT INTO qa_sso_fixture.orders VALUES (101,'paid','HIDDEN_NOTE'),(102,'shipped','HIDDEN_NOTE');
GRANT USAGE ON SCHEMA qa_sso_fixture TO qa_sso_reader;
GRANT SELECT ON qa_sso_fixture.orders TO qa_sso_reader;
CREATE TABLE qa_sso_fixture.agentsql_access_fixture(fixture_order_id bigint primary key, status text);
INSERT INTO qa_sso_fixture.agentsql_access_fixture SELECT order_id,status FROM qa_sso_fixture.orders;
GRANT SELECT ON qa_sso_fixture.agentsql_access_fixture TO qa_sso_reader;`)
	require.NoError(t, err)
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		_, err := pg.Exec(cleanup, "DROP SCHEMA qa_sso_fixture CASCADE; DROP OWNED BY qa_sso_reader; DROP ROLE qa_sso_reader")
		require.NoError(t, err)
	}()
	var native bool
	require.NoError(t, pg.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM pg_extension WHERE extname='agentsql_binder')").Scan(&native))
	if native {
		_, err = pg.Exec(ctx, "GRANT USAGE ON SCHEMA agentsql_catalog TO qa_sso_reader; GRANT EXECUTE ON ALL FUNCTIONS IN SCHEMA agentsql_catalog TO qa_sso_reader")
		require.NoError(t, err)
	}
	cfg := adminTestConfig(filepath.Join(t.TempDir(), "web-pg.db"))
	cfg.ColumnAuthorization = config.ColumnAuthorizationConfig{Enabled: true, InstanceID: "web-qa-postgres"}
	ds := model.Datasource{ID: "web-pg", Name: "web-pg", DBType: "postgres", Host: u.Hostname(), Port: port, Database: "mcp_scope", Username: "qa_sso_reader", TLSMode: "disable", ConnLimit: 4, StmtTimeoutMS: 15000, RowLimit: 100}
	runWebQADatabase(t, ctx, cfg, ds, reader, "qa_sso_fixture", "orders", 2)
}

func runWebQADatabase(t *testing.T, ctx context.Context, cfg config.Config, ds model.Datasource, password, schema, table string, rowCount int) {
	t.Helper()
	// Independent identity stores keep a personal disconnect distinct from
	// offboarding the underlying employee, on the same business fixture.
	for _, name := range []string{"PersonalConnection", "CrossChannel", "SyntheticReceipts", "PrivateBI"} {
		if !t.Run(name, func(t *testing.T) {
			scenario := cfg
			scenario.Store.SQLitePath = filepath.Join(t.TempDir(), "scenario.db")
			relation := table
			if name == "SyntheticReceipts" || name == "PrivateBI" {
				relation = accessreport.FixtureTable
				t.Setenv("AGENTSQL_SYNTHETIC_REVIEW", rbac.DefaultTenantID+"/web-reader/"+ds.ID)
			}
			runWebQAScenario(t, ctx, scenario, ds, password, schema, relation, rowCount, name != "PersonalConnection", name == "PrivateBI")
		}) {
			return
		}
	}
}

func runWebQAScenario(t *testing.T, ctx context.Context, cfg config.Config, ds model.Datasource, password, schema, table string, rowCount int, cross, privateBI bool) {
	t.Helper()
	cfg.Defaults.QPSPerAgent = 100
	cfg.MCP.Delegation.RequireHumanToken = true
	secret := []byte(adminTestSecret)
	seed, err := store.OpenWithSecret(ctx, cfg.Store.SQLitePath, secret)
	require.NoError(t, err)
	_, err = seed.Datasources().Create(ctx, ds, password)
	require.NoError(t, seed.Close())
	require.NoError(t, err)
	runtime, err := bootstrap.Assemble(ctx, cfg, secret)
	require.NoError(t, err)
	defer func() { require.NoError(t, runtime.Close()) }()
	require.True(t, runtime.B2Ready())
	db := runtime.Store
	roles := rbac.NewService(db.RBAC())
	require.NoError(t, roles.Bootstrap(ctx, "admin", "Synthetic-console-password-42"))
	username := "employee-console"
	if cross {
		username = "business-login"
	}
	person, err := db.HumanAuth().CreateExternalIdentity(ctx, model.User{ID: "qa-sso-person", Username: username, DisplayName: "QA SSO", TenantID: rbac.DefaultTenantID}, "oidc", "employee-subject")
	require.NoError(t, err)
	require.NoError(t, db.RBAC().SetUserRoles(ctx, person.TenantID, person.ID, []string{rbac.OperatorRoleID}))
	agentKey, hash, err := store.GenerateAPIKey()
	require.NoError(t, err)
	agent, err := db.Agents().Create(ctx, model.Agent{ID: "web-reader", Name: "web-reader", Status: "active", Level: "readonly", APIKeyHash: hash})
	require.NoError(t, err)
	full := schema + "." + table
	dialect := "pg"
	if ds.DBType == "mysql" {
		dialect = "mysql"
	}
	_, err = db.Policies().Create(ctx, model.Policy{ID: "web-orders", AgentID: agent.ID, DatasourceID: ds.ID, ObjectType: "table", ObjectName: full, Action: "allow"})
	require.NoError(t, err)
	columns := "order_id"
	if table == accessreport.FixtureTable {
		columns = accessreport.FixtureColumn
	}
	policy, err := db.Policies().Create(ctx, model.Policy{ID: "web-columns", AgentID: agent.ID, DatasourceID: ds.ID, ObjectType: "column", ObjectName: full, Action: "allow", Columns: &columns})
	require.NoError(t, err)
	sql := "SELECT " + columns + " FROM " + full
	if dialect == "mysql" {
		_, err = runtime.BindMySQLColumnPolicy(ctx, policy.ID, policy.Revision, schema, table, []bootstrap.MySQLColumnGrant{{Column: columns, Usage: "output"}, {Column: columns, Usage: "reference"}})
	} else {
		_, err = runtime.BindPostgresColumnPolicy(ctx, policy.ID, policy.Revision, sql)
	}
	require.NoError(t, err)
	binding, connector, err := db.SQLBotBindings().Create(ctx, store.SQLBotBinding{
		WorkspaceID: "1", SQLBotUserID: "2", AgentSQLUserID: person.ID, AgentID: agent.ID, DatasourceID: ds.ID, DatasourceName: "orders", SchemaName: schema, Enabled: true,
	}, rbac.BootstrapUserID)
	require.NoError(t, err)

	qa := httptest.NewUnstartedServer(nil)
	gateway := httptest.NewUnstartedServer(nil)
	defer qa.Close()
	defer gateway.Close()
	qaURL := "https://" + qa.Listener.Addr().String()
	callback := qaURL + "/sso/callback"
	identity, issuer := webQATestProvider(t, ctx, "https://"+gateway.Listener.Addr().String()+"/api/v1/auth/oidc/callback", callback)
	defer issuer.Close()
	key := DeriveTokenKey(secret)
	h := &Handler{deps: Deps{Runtime: runtime, Config: cfg}, oidc: identity, tokenKey: key, rbac: roles}
	mux := http.NewServeMux()
	if cross {
		identity.config.GroupRoleMap = map[string][]string{"sales": {rbac.OperatorRoleID}}
		mux.HandleFunc("GET /api/v1/auth/oidc/start", h.oidcStart)
		mux.HandleFunc("POST /api/v1/auth/delegation-token", h.delegationTokenIssue)
	}
	mux.HandleFunc("GET "+webQAStartPath, h.webQAStart)
	mux.HandleFunc("GET /api/v1/auth/oidc/callback", h.oidcCallback)
	mux.HandleFunc("POST "+webQAExchangePath, h.webQAExchange)
	mux.HandleFunc("POST /api/v1/integrations/sqlbot/resolve", h.sqlbotResolve)
	mux.HandleFunc("POST /api/v1/integrations/sqlbot/identity-status", h.sqlbotIdentityStatus)
	control := authorizedexecute.SealedHTTP(h.adminAuth(mux), authorizedexecute.DefaultLimits.EnvelopeBytes)
	human, err := NewHumanDelegationVerifier(key, db.AdminSessions(), roles)
	require.NoError(t, err)
	gateway.Config.Handler, err = mcpserver.NewHTTPHandler(runtime, cfg, zerolog.Nop(), mcpserver.WithAdminAPI(control),
		mcpserver.WithHumanDelegation(human), mcpserver.WithSQLBotDelegation(NewSQLBotDelegationVerifier(key, db, roles)))
	require.NoError(t, err)
	gateway.StartTLS()
	dir := t.TempDir()
	ca := filepath.Join(dir, "test-gateway.crt")
	require.NoError(t, os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: gateway.Certificate().Raw}), 0600))
	var modelCalls atomic.Int32
	localModel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		modelCalls.Add(1)
		msg, _ := json.Marshal(map[string]string{"sql": sql})
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"finish_reason": "stop", "message": map[string]string{"content": string(msg)}}}})
	}))
	defer localModel.Close()
	settings := chatbi.Config{SecretEnv: "AGENTSQL_TEST_CHATBI_SECRET", StorePath: filepath.Join(dir, "qa.db"), WebOIDCClientID: "chatbi", WebOIDCCallback: callback, Gateway: gateway.URL + "/mcp", GatewayCA: ca}
	t.Setenv(settings.SecretEnv, adminTestSecret)
	chat, err := chatbi.OpenStore(ctx, settings.StorePath, secret)
	require.NoError(t, err)
	setup, err := chatbi.NewInstallation("qa-admin", "Synthetic-QA-password-42")
	require.NoError(t, err)
	member := setup.Users[0]
	member.ID, member.Account, member.Name, member.Admin = "2", "qa-viewer", "Viewer", false
	member.Memberships = []chatbi.Membership{{Workspace: "1", Name: "One", Weight: 0}}
	setup.Users = append(setup.Users, member)
	require.NoError(t, chat.ImportSnapshot(ctx, setup))
	require.NoError(t, chat.ConfigureConnections(ctx, chatbi.ConnectionConfig{
		Models:   []chatbi.WorkspaceModel{{Workspace: "1", Model: chatbi.ModelConfig{ID: "20", Model: "synthetic", Endpoint: localModel.URL + "/v1", AllowHTTP: true}}},
		Bindings: []chatbi.Binding{{User: member.ID, Workspace: "1", Datasource: "10", Name: binding.DatasourceName, Dialect: dialect, BindingID: binding.ID, ConnectorToken: connector, AgentKey: agentKey}},
	}))
	require.NoError(t, chat.Close())
	service, err := chatbi.Assemble(ctx, settings)
	require.NoError(t, err)
	defer service.Store.Close()
	plan, err := service.SyncUsers(ctx, true, "")
	require.NoError(t, err)
	require.Equal(t, 1, plan.Changes)
	_, err = service.SyncUsers(ctx, true, plan.Digest)
	require.NoError(t, err)
	qa.Config.Handler, err = chatbi.NewHandler(service, "test")
	require.NoError(t, err)
	qa.StartTLS()

	// Follow redirects manually, retaining the two independent browser
	// correlation cookies. The fragment itself is never sent with HTTP GET.
	roots := x509.NewCertPool()
	for _, srv := range []*httptest.Server{qa, gateway, issuer} {
		roots.AddCert(srv.Certificate())
	}
	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	client := &http.Client{Timeout: 30 * time.Second, Jar: jar, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	call := func(method, path, token string, body any, want int) (string, []byte) {
		t.Helper()
		var payload io.Reader
		if body != nil {
			raw, err := json.Marshal(body)
			require.NoError(t, err)
			payload = bytes.NewReader(raw)
		}
		request, err := http.NewRequestWithContext(ctx, method, path, payload)
		require.NoError(t, err)
		if body != nil {
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Origin", qaURL)
		}
		if token != "" {
			request.Header.Set("X-SQLBOT-TOKEN", "Bearer "+token)
		}
		reply, err := client.Do(request)
		if err != nil {
			t.Fatalf("%s %s request failed (%T)", method, request.URL.Path, err)
		}
		defer reply.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(reply.Body, 1<<20))
		require.NoError(t, err)
		require.Equal(t, want, reply.StatusCode, "%s %s", method, request.URL.Path)
		return reply.Header.Get("Location"), raw
	}
	var mcp crossChannelMCP
	if cross {
		mcp = loginCrossChannelMCP(t, ctx, gateway, issuer, identity, human, agentKey, binding, call)
	}
	next, _ := call("GET", qaURL+"/sso/start", "", nil, 303)
	require.True(t, strings.HasPrefix(next, gateway.URL+webQAStartPath+"?"))
	next, _ = call("GET", next, "", nil, 302)
	require.True(t, strings.HasPrefix(next, issuer.URL+"/authorize?"))
	next, _ = call("GET", next, "", nil, 303)
	require.True(t, strings.HasPrefix(next, identity.config.RedirectURL+"?"))
	next, _ = call("GET", next, "", nil, 303)
	require.True(t, strings.HasPrefix(next, callback+"#"))
	fields, err := url.ParseQuery(strings.TrimPrefix(next, callback+"#"))
	require.NoError(t, err)
	require.Len(t, fields, 2)
	_, page := call("GET", callback, "", nil, 200)
	require.Contains(t, string(page), "/ui/web-login.js")
	_, reply := call("POST", callback, "", map[string]string{"code": fields.Get("code"), "state": fields.Get("state")}, 200)
	var login struct {
		Data struct {
			Token string `json:"access_token"`
		}
	}
	require.NoError(t, json.Unmarshal(reply, &login))
	token := login.Data.Token
	require.NotEmpty(t, token)
	require.False(t, bytes.Contains(reply, []byte("web_oidc_proof")))
	who, err := service.Identity.Verify(ctx, token)
	require.NoError(t, err)
	require.Equal(t, member.ID, who.User.ID)
	require.False(t, who.User.Admin)
	require.Equal(t, member.Workspace, who.Workspace)

	session := webQATestSession{
		runtime: runtime, gateway: gateway, service: service, person: who, binding: binding, table: full, column: columns,
		api: func(method, path string, input any, want int) []byte {
			t.Helper()
			_, data := call(method, qaURL+"/api/v1/"+path, token, input, want)
			return data
		},
	}
	beforeChecks := modelCalls.Load()
	preflight := session.api("GET", "agentsql/preflight/10", nil, 200)
	require.True(t, bytes.Contains(preflight, []byte(`"tables":"ok"`)))
	require.False(t, bytes.Contains(preflight, []byte("order_id")))
	require.Equal(t, beforeChecks, modelCalls.Load())
	record, reopened := session.askAndReopen(t, rowCount)
	require.Positive(t, modelCalls.Load())
	if cross {
		session.checkChannels(t, ctx, ds.DBType, rowCount, mcp, record, reopened, privateBI)
		return
	}
	calls := modelCalls.Load()
	session.disableAndCheck(t, ctx, record.Chat)
	require.Equal(t, calls, modelCalls.Load())
	t.Logf("WEB_QA_OIDC_DB=PASS database=%s provider=synthetic-tls model=synthetic linked_login=200 first_ask=200 rows=%d query_audit=%d history=200 revoked_history=401 revoked_ask=401", ds.DBType, rowCount, record.Data.AuditID)
}

// Keep the same database, employee and personal mapping alive through the
// entire comparison. The request closure holds the Web session privately.
type webQATestSession struct {
	runtime *bootstrap.Runtime
	gateway *httptest.Server
	service *chatbi.Service
	person  chatbi.Principal
	binding store.SQLBotBinding
	table   string
	column  string
	api     func(method, path string, input any, want int) []byte
}

func (s webQATestSession) askAndReopen(t *testing.T, rowCount int) (chatbi.Record, chatbi.QueryData) {
	t.Helper()
	raw := s.api("POST", "chat/start", map[string]string{"datasource": "10", "question": "List order IDs"}, 200)
	var chatReply struct{ Data chatbi.Chat }
	require.NoError(t, json.Unmarshal(raw, &chatReply))
	require.True(t, chatReply.Data.ID.Valid())
	input := map[string]any{"chat_id": chatReply.Data.ID, "question": "List order IDs"}
	raw = s.api("POST", "agentsql/chat/ask", input, 200)
	var answer struct{ Data chatbi.Record }
	require.NoError(t, json.Unmarshal(raw, &answer))
	require.Equal(t, chatReply.Data.ID, answer.Data.Chat)
	data := answer.Data.Data
	require.NotNil(t, data)
	require.Positive(t, data.AuditID)
	require.Len(t, data.Data, rowCount)
	found := map[string]bool{}
	for _, row := range data.Data {
		require.Len(t, row, 1)
		found[fmt.Sprint(row[s.column])] = true
	}
	for index := 0; index < rowCount; index++ {
		require.True(t, found[strconv.Itoa(101+index)])
	}
	raw = s.api("GET", "chat/"+string(chatReply.Data.ID)+"/with_data", nil, 200)
	require.False(t, bytes.Contains(raw, []byte("HIDDEN_NOTE")))
	var reopened struct{ Data chatbi.Chat }
	require.NoError(t, json.Unmarshal(raw, &reopened))
	var refreshed chatbi.QueryData
	for _, record := range reopened.Data.Records {
		if record.ID == answer.Data.ID {
			require.NotNil(t, record.Data)
			require.ElementsMatch(t, data.Data, record.Data.Data)
			refreshed = *record.Data
		}
	}
	require.Positive(t, refreshed.AuditID)
	return answer.Data, refreshed
}

func (s webQATestSession) disableAndCheck(t *testing.T, ctx context.Context, chatID chatbi.ID) {
	t.Helper()
	s.binding.Enabled = false
	_, err := s.runtime.Store.SQLBotBindings().Update(ctx, s.binding, rbac.BootstrapUserID)
	require.NoError(t, err)
	denied := s.api("GET", "chat/"+string(chatID)+"/with_data", nil, 401)
	require.False(t, bytes.Contains(denied, []byte("order_id")))
	denied = s.api("POST", "agentsql/chat/ask", map[string]any{"chat_id": chatID, "question": "List order IDs"}, 401)
	require.False(t, bytes.Contains(denied, []byte("order_id")))
}

func webQATestProvider(t *testing.T, ctx context.Context, redirect, callback string) (*oidcProvider, *httptest.Server) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	idp := httptest.NewUnstartedServer(nil)
	origin := "https://" + idp.Listener.Addr().String()
	cfg := config.OIDCConfig{Enabled: true, ClientID: "web-qa-gateway", IssuerURL: origin, RedirectURL: redirect, TenantID: rbac.DefaultTenantID, UsernameClaim: "preferred_username", GroupsClaim: "groups", WebQA: true, WebQAClientID: "chatbi", WebQACallback: callback}
	pending := make(chan url.Values, 1)
	idp.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(oidcDiscovery{Issuer: origin, AuthorizationEndpoint: origin + "/authorize", TokenEndpoint: origin + "/token", JWKSURI: origin + "/keys"})
		case "/authorize":
			q := r.URL.Query()
			if q.Get("client_id") != cfg.ClientID || q.Get("redirect_uri") != redirect || q.Get("code_challenge_method") != "S256" || q.Get("nonce") == "" {
				w.WriteHeader(400)
				return
			}
			pending <- q
			w.Header().Set("Location", redirect+"?"+url.Values{"state": {q.Get("state")}, "code": {"synthetic"}}.Encode())
			w.WriteHeader(http.StatusSeeOther)
		case "/keys":
			_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{"kty": "RSA", "kid": "local", "alg": "RS256", "use": "sig",
				"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
			}}})
		case "/token":
			var q url.Values
			select {
			case q = <-pending:
			default:
				w.WriteHeader(400)
				return
			}
			digest := sha256.Sum256([]byte(r.PostFormValue("code_verifier")))
			if r.PostFormValue("code") != "synthetic" || q.Get("code_challenge") != base64.RawURLEncoding.EncodeToString(digest[:]) {
				w.WriteHeader(400)
				return
			}
			now := time.Now()
			token := signTestIDToken(t, key, "local", map[string]any{
				"iss": origin, "sub": "employee-subject", "aud": cfg.ClientID, "nonce": q.Get("nonce"), "iat": now.Unix(), "exp": now.Add(time.Minute).Unix(),
				"preferred_username": "business-login", "groups": []string{"sales"},
			})
			_ = json.NewEncoder(w).Encode(map[string]string{"id_token": token})
		default:
			http.NotFound(w, r)
		}
	})
	idp.StartTLS()
	provider, err := newOIDCProviderWithClient(ctx, cfg, idp.Client())
	require.NoError(t, err)
	return provider, idp
}
