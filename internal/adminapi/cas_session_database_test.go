package adminapi

import (
	"bytes"
	"context"
	"crypto/rsa"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cuipengdba/agentsql/internal/bootstrap"
	"github.com/cuipengdba/agentsql/internal/config"
	"github.com/cuipengdba/agentsql/internal/mcpserver"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/go-sql-driver/mysql"
	"github.com/golang-jwt/jwt/v5"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

// The extra opt-in fixture always uses a fresh PostgreSQL primary in a
// different container from the MySQL or PostgreSQL business database. Never
// migrate an inherited application DSN or count the default SQLite test here.
func casSessionMetadata(t *testing.T, dsn string) config.StoreConfig {
	t.Helper()
	u, err := url.Parse(dsn)
	if err != nil || u.Scheme != "postgres" || u.Host != "127.0.0.1:5544" || u.Path != "/cas_sessions" ||
		u.RawQuery != "sslmode=disable" || u.Fragment != "" || u.User.Username() != "postgres" {
		t.Fatal("use the disposable cas_sessions metadata fixture on loopback port 5544")
	}
	for _, key := range []string{config.MetadataDSNEnv, config.AuditDSNEnv} {
		if _, set := os.LookupEnv(key); set {
			t.Fatal("remove inherited metadata and audit overrides before integration tests")
		}
	}
	return config.StoreConfig{AutoMigrate: true, Metadata: &config.MetadataStoreConfig{
		Driver: "postgres", DSN: dsn, MaxOpenConns: 12, MaxIdleConns: 4,
	}}
}

// Observe actual reads independently of gateway decisions. Count executed
// statements on PostgreSQL and row fetches on MySQL. Only compare deltas
// while this test exclusively owns the business database.
func sessionReadCounter(t *testing.T, ctx context.Context, pg bool) func() int64 {
	t.Helper()
	var db *sql.DB
	var err error
	var query string
	if pg {
		// TestMCPPersonScopePostgres has already validated the loopback URL.
		db, err = sql.Open("pgx", os.Getenv("AGENTSQL_MCP_SCOPE_PG_URL"))
		query = `SELECT coalesce(sum(calls), 0)::bigint FROM pg_stat_statements
			WHERE dbid = (SELECT oid FROM pg_database WHERE datname = current_database())
			  AND userid = 'scope_reader'::regrole AND query ILIKE '%order_id%from%scope_fixture%orders%'`
	} else {
		cfg := mysql.NewConfig()
		cfg.User, cfg.Passwd = "scope_stats", os.Getenv("AGENTSQL_TEST_MYSQL_STATS_PASSWORD")
		require.NotEmpty(t, cfg.Passwd)
		cfg.Net, cfg.Addr = "tcp", "127.0.0.1:3306"
		db, err = sql.Open("mysql", cfg.FormatDSN())
		query = `SELECT COUNT_FETCH FROM performance_schema.table_io_waits_summary_by_table
			WHERE OBJECT_SCHEMA = 'app' AND OBJECT_NAME = 'scope_orders'`
	}
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	return func() int64 {
		t.Helper()
		var n int64
		require.NoError(t, db.QueryRowContext(ctx, query).Scan(&n))
		return n
	}
}

type sessionApplication struct {
	cfg  config.MCPCASBridgeConfig
	key  *rsa.PrivateKey
	api  string
	rows []string
}

const sessionSubject = "sampleAlice"

func sessionAlias(t *testing.T) string {
	t.Helper()
	id, err := randomHex(16)
	require.NoError(t, err)
	return id
}

func (app sessionApplication) sign(t *testing.T, typ, aud string, claims jwt.MapClaims) string {
	t.Helper()
	now := time.Now().Unix()
	claims["iss"], claims["aud"], claims["client_id"], claims["sub"] = app.cfg.Issuer, aud, app.cfg.ClientID, sessionSubject
	claims["tenant_id"], claims["agent_id"], claims["datasource_id"] = app.cfg.TenantID, app.cfg.AgentID, app.cfg.DatasourceID
	claims["iat"], claims["nbf"], claims["exp"] = now, now, now+55
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	token.Header["kid"], token.Header["typ"] = app.cfg.KeyID, typ
	raw, err := token.SignedString(app.key)
	require.NoError(t, err)
	return raw
}

func (app sessionApplication) assertion(t *testing.T, sid string, epoch int) string {
	t.Helper()
	claims := jwt.MapClaims{"sid": sid, "account_epoch": epoch, "employee_id": "E101", "groups": []string{"sales"}}
	if app.cfg.ExchangeAudience == "" {
		return app.sign(t, "JWT", app.cfg.Audience, claims)
	}
	claims["jti"] = sessionAlias(t)
	return app.sign(t, "agentsql-cas-exchange+jwt", app.cfg.ExchangeAudience, claims)
}

func (app sessionApplication) credential(t *testing.T, ctx context.Context, server *httptest.Server, sid string, epoch int) string {
	t.Helper()
	proof := app.assertion(t, sid, epoch)
	if app.cfg.ExchangeAudience == "" {
		return proof
	}
	return exchangeRotationProof(t, ctx, server, app.api, proof, 200, 0)
}

type sessionChange struct {
	action, id, sid string
	epoch           int
	until           int64
}

func newSessionChange(t *testing.T, action, sid string, epoch int) sessionChange {
	e := sessionChange{action: action, id: sessionAlias(t), sid: sid, epoch: epoch}
	if action == "login" {
		e.until = time.Now().Add(time.Hour).Unix()
	}
	return e
}

func (app sessionApplication) deliver(t *testing.T, ctx context.Context, server *httptest.Server, e sessionChange, status int, duplicate bool) {
	t.Helper()
	claims := jwt.MapClaims{"action": e.action, "event_id": e.id, "account_epoch": e.epoch}
	if e.sid != "" {
		claims["sid"] = e.sid
	}
	if e.action == "login" {
		claims["session_until"] = e.until
	}
	raw := app.sign(t, "agentsql-cas-session+jwt", app.cfg.SessionEvents.Audience, claims)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/api/v1/auth/cas-session-events", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+app.api)
	req.Header.Set("X-AgentSQL-Session-Event", "Bearer "+raw)
	res, err := server.Client().Do(req)
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, status, res.StatusCode, "session event %s", e.action)
	require.Equal(t, "no-store", res.Header.Get("Cache-Control"))
	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	for _, s := range []string{sessionSubject, app.api, raw, e.sid} {
		if s != "" && bytes.Contains(body, []byte(s)) {
			t.Fatal("session reply exposed a credential or subject")
		}
	}
	if status == 200 {
		var reply struct {
			Result    string `json:"result"`
			Duplicate *bool  `json:"duplicate"`
		}
		require.NoError(t, json.Unmarshal(body, &reply))
		require.Equal(t, "applied", reply.Result)
		require.NotNil(t, reply.Duplicate)
		require.Equal(t, duplicate, *reply.Duplicate)
	}
}

// Pause the real gateway verifier only after it successfully opens the
// exchanged credential, before it rechecks the signed assertion and session.
// Every check still uses the real signer, role store and metadata primary.
type sessionCheckBarrier struct {
	mcpserver.CASExchangeSigner
	active atomic.Bool
	hit    chan chan struct{}
	stop   chan struct{}
}

func (b *sessionCheckBarrier) OpenCAS(raw, tenant, agent string) (string, string, error) {
	proof, user, err := b.CASExchangeSigner.OpenCAS(raw, tenant, agent)
	if err == nil && b.active.Load() {
		resume := make(chan struct{})
		select {
		case b.hit <- resume:
			select {
			case <-resume:
			case <-b.stop:
			}
		case <-b.stop:
		}
	}
	return proof, user, err
}

func sessionReplica(t *testing.T, cfg config.Config, runtime *bootstrap.Runtime, secret []byte, barrier *sessionCheckBarrier) *httptest.Server {
	t.Helper()
	key := DeriveTokenKey(secret)
	signer, err := LoadDelegationJWT(cfg.MCP, key)
	require.NoError(t, err)
	verifier, err := NewHumanDelegationVerifier(key, runtime.Store.AdminSessions(), rbac.NewService(runtime.Store.RBAC()), signer)
	require.NoError(t, err)
	var issuer mcpserver.CASExchangeSigner = signer
	if barrier != nil {
		barrier.CASExchangeSigner = signer
		issuer = barrier
	}
	h, err := mcpserver.NewHTTPHandler(runtime, cfg, zerolog.Nop(), mcpserver.WithHumanDelegation(verifier), mcpserver.WithCASExchange(issuer))
	require.NoError(t, err)
	return httptest.NewTLSServer(h)
}

func exerciseCASSessionEvents(t *testing.T, ctx context.Context, cfg config.Config, primary *bootstrap.Runtime, secret []byte, pg bool,
	rows string, query rotationQuery, api, supportAPI string, key, supportKey *rsa.PrivateKey) {
	t.Helper()
	order := sessionApplication{cfg.MCP.CASBridges[0], key, api, []string{orderID(pg, "101")}}
	support := sessionApplication{cfg.MCP.CASBridges[1], supportKey, supportAPI, []string{orderID(pg, "101"), orderID(pg, "103")}}
	require.NotEmpty(t, order.cfg.ExchangeAudience)
	require.Empty(t, support.cfg.ExchangeAudience)
	require.Equal(t, "postgres", cfg.Store.Metadata.Driver)
	ds := order.cfg.DatasourceID
	dialect := "mysql"
	if pg {
		dialect = "postgres"
	}
	barrier := &sessionCheckBarrier{hit: make(chan chan struct{}), stop: make(chan struct{})}
	a := sessionReplica(t, cfg, primary, secret, barrier)
	defer a.Close()
	defer close(barrier.stop)
	startSecond := func(id string) (*bootstrap.Runtime, *httptest.Server) {
		t.Helper()
		peer := cfg
		peer.ColumnAuthorization.InstanceID = id
		second, err := bootstrap.Assemble(ctx, peer, secret)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, second.Close()) })
		require.True(t, second.B2Ready(), "second runtime must enroll all columns")
		require.NotSame(t, primary.Store, second.Store)
		require.NotEqual(t, primary.B2Status().InstanceID, second.B2Status().InstanceID)
		b := sessionReplica(t, peer, second, secret, nil)
		t.Cleanup(b.Close)
		require.NotEqual(t, a.URL, b.URL)
		return second, b
	}
	peer, b := startSecond("session-peer")
	reads := sessionReadCounter(t, ctx, pg)
	audits := func(filter model.AuditFilter) int64 {
		t.Helper()
		page, err := primary.Store.AuditLogs().FilteredPage(ctx, filter, 1, 1)
		require.NoError(t, err)
		return page.Total
	}
	tool := "query"
	queries := func() int64 { return audits(model.AuditFilter{MCPTool: &tool}) }
	successes := func() int64 { return audits(model.AuditFilter{MCPTool: &tool, Decisions: []string{"allow"}}) }
	valid := func(server *httptest.Server, app sessionApplication, token string) {
		t.Helper()
		read, count := reads(), successes()
		query(server, app.cfg, app.api, token, 200, sessionSubject, app.rows...)
		require.Greater(t, reads(), read, "no business read observed")
		require.Equal(t, count+1, successes())
	}
	denied := func(server *httptest.Server, app sessionApplication, token string, status ...int) {
		t.Helper()
		read, count := reads(), queries()
		reply := queryMCPScopeWithHeader(ctx, server, app.api, token, ds, rows, false, "X-AgentSQL-CAS-Assertion")
		require.NoError(t, reply.err)
		require.Contains(t, status, reply.status)
		for _, s := range []string{token, app.api, "order_id", "HIDDEN_NOTE", "ORD_", sessionSubject, "E101", "structuredContent"} {
			if bytes.Contains(reply.body, []byte(s)) {
				t.Fatal("rejected call returned a result or identity")
			}
		}
		require.Equal(t, read, reads())
		require.Equal(t, count, queries())
	}
	emit := func(server *httptest.Server, app sessionApplication, change sessionChange, duplicate bool) {
		t.Helper()
		action := "cas_session_" + change.action
		filter := model.AuditFilter{Action: &action}
		want := audits(filter)
		if !duplicate {
			want++
		}
		app.deliver(t, ctx, server, change, 200, duplicate)
		require.Equal(t, want, audits(filter), "one audit per committed event")
	}
	// Exercise the same subject, alias and event ID independently on both
	// applications. One uses the exchange route and the other a direct JWT.
	first := newSessionChange(t, "login", sessionAlias(t), 1)
	exchangeRotationProof(t, ctx, b, order.api, order.assertion(t, first.sid, 1), 401, 0)
	denied(a, support, support.assertion(t, first.sid, 1), 401)
	emit(a, order, first, false)
	emit(b, order, first, true)
	other := first
	other.until++
	order.deliver(t, ctx, b, other, http.StatusConflict, false)
	emit(b, support, first, false)
	deadline := time.Now().Add(45 * time.Second)
	primaryToken := order.credential(t, ctx, b, first.sid, 1)
	supportToken := support.credential(t, ctx, a, first.sid, 1)
	valid(a, order, primaryToken)
	valid(b, order, primaryToken)
	valid(b, support, supportToken)
	valid(a, support, supportToken)
	fresh := func(server *httptest.Server, app sessionApplication, epoch int) (string, string) {
		t.Helper()
		login := newSessionChange(t, "login", sessionAlias(t), epoch)
		emit(server, app, login, false)
		other := b
		if server == b {
			other = a
		}
		token := app.credential(t, ctx, other, login.sid, epoch)
		valid(server, app, token)
		return login.sid, token
	}
	// A logout does not affect the other device or the second application.
	secondID, secondToken := fresh(b, order, 1)
	exit := newSessionChange(t, "logout", first.sid, 1)
	emit(a, order, exit, false)
	denied(b, order, primaryToken, 401)
	exchangeRotationProof(t, ctx, b, order.api, order.assertion(t, first.sid, 1), 401, 0)
	emit(b, order, first, true)
	denied(a, order, primaryToken, 401)
	valid(a, order, secondToken)
	valid(b, support, supportToken)
	emit(b, support, exit, false)
	denied(a, support, supportToken, 401)
	_, independent := fresh(a, support, 1)
	_, thirdToken := fresh(a, order, 1)
	emit(b, order, newSessionChange(t, "disable", "", 2), false)
	denied(a, order, secondToken, 401)
	denied(b, order, thirdToken, 401)
	valid(a, support, independent)
	emit(a, order, newSessionChange(t, "enable", "", 3), false)
	denied(b, order, secondToken, 401)
	denied(a, order, thirdToken, 401)
	exchangeRotationProof(t, ctx, b, order.api, order.assertion(t, secondID, 1), 401, 0)
	_, restored := fresh(b, order, 3)
	// Repeat device-local logout and account-wide revocation on direct CAS.
	_, device := fresh(b, support, 1)
	emit(a, support, newSessionChange(t, "disable", "", 2), false)
	denied(b, support, independent, 401)
	denied(a, support, device, 401)
	valid(b, order, restored)
	emit(b, support, newSessionChange(t, "enable", "", 3), false)
	denied(a, support, device, 401)
	denied(a, support, support.assertion(t, first.sid, 3), 401)
	_, newDirect := fresh(a, support, 3)
	require.True(t, time.Now().Before(deadline), "session assertions must still be within their original validity period")
	t.Logf("CAS_SESSION_%s_DIRECT_EXCHANGE_LOGOUT_DISABLE_RELOGIN_APP_ISOLATION=PASS", dialect)

	// Interrupt one peer's PostgreSQL connection pool while it is serving.
	// The primary remains usable. Restart the disconnected replica on a fresh
	// pool and recheck both live and revoked credentials before they expire.
	deadline = time.Now().Add(40 * time.Second)
	sid, offline := fresh(b, order, 3)
	require.NoError(t, peer.Store.Close())
	_, err := peer.Store.Agents().Get(ctx, order.cfg.AgentID)
	require.Error(t, err)
	denied(b, order, offline, 401, 503)
	denied(b, support, newDirect, 401, 503)
	valid(a, order, offline)
	emit(a, order, newSessionChange(t, "logout", sid, 3), false)
	b.Close()
	require.NoError(t, peer.Close())
	_, b = startSecond("session-restarted")
	denied(b, order, offline, 401)
	valid(b, order, restored)
	valid(b, support, newDirect)
	require.True(t, time.Now().Before(deadline))
	t.Logf("CAS_SESSION_%s_METADATA_POOL_INTERRUPTION_RESTART=PASS", dialect)

	for _, afterAudit := range []bool{false, true} {
		sid, token := fresh(b, order, 3)
		before, count := reads(), successes()
		done := make(chan scopeMCPReply, 1)
		barrier.active.Store(true)
		go func() {
			done <- queryMCPScopeWithHeader(ctx, a, order.api, token, ds, rows, false, "X-AgentSQL-CAS-Assertion")
		}()
		until := time.After(12 * time.Second)
		for check := 1; ; check++ {
			var resume chan struct{}
			select {
			case resume = <-barrier.hit:
			case <-done:
				t.Fatal("query returned before the required authorization check")
			case <-until:
				t.Fatal("timed out waiting for the authorization check")
			}
			if (!afterAudit && check == 2) || (afterAudit && successes() == count+1) {
				if afterAudit {
					require.Greater(t, reads(), before)
				} else {
					require.Equal(t, before, reads())
				}
				emit(b, order, newSessionChange(t, "logout", sid, 3), false)
				barrier.active.Store(false)
				close(resume)
				break
			}
			close(resume)
		}
		select {
		case result := <-done:
			require.NoError(t, result.err)
			require.Equal(t, 200, result.status)
			var rpc struct {
				Result struct {
					Tool struct {
						Decision string               `json:"decision"`
						Data     adminE2EPipelineData `json:"data"`
					} `json:"structuredContent"`
				} `json:"result"`
			}
			require.NoError(t, json.Unmarshal(result.body, &rpc))
			require.Contains(t, []string{"deny", "error"}, rpc.Result.Tool.Decision)
			require.Nil(t, rpc.Result.Tool.Data.Result)
			if bytes.Contains(result.body, []byte("order_id")) || bytes.Contains(result.body, []byte("HIDDEN_NOTE")) {
				t.Fatal("revoked query exposed data")
			}
			// The credential was used successfully before this call. Match
			// the call ID as well as the trace to avoid crediting its old audit.
			page, err := primary.Store.AuditLogs().FilteredPage(ctx, model.AuditFilter{MCPTool: &tool, MCPTraceID: &result.trace}, 1, 10)
			require.NoError(t, err)
			seen := 0
			var related, candidate int64
			for _, log := range page.List {
				var d struct {
					Call    string `json:"mcp_call_id"`
					Phase   string `json:"audit_phase"`
					Related int64  `json:"related_audit_id"`
				}
				require.NotNil(t, log.DetailsJSON)
				require.NoError(t, json.Unmarshal([]byte(*log.DetailsJSON), &d))
				if d.Call != result.call {
					continue
				}
				seen++
				if log.Decision == "allow" {
					candidate = log.ID
					continue
				}
				require.Equal(t, "deny", log.Decision)
				require.Nil(t, log.RowsReturned)
				require.Nil(t, log.SQLRaw)
				require.Nil(t, log.SQLNorm)
				if afterAudit {
					require.Equal(t, "outcome", d.Phase)
					related = d.Related
				}
			}
			if afterAudit {
				require.Equal(t, 2, seen)
				require.Positive(t, candidate)
				require.Equal(t, candidate, related)
			} else {
				require.Equal(t, 1, seen)
				require.Zero(t, candidate)
			}
		case <-until:
			t.Fatal("query did not terminate after logout")
		}
		if !afterAudit {
			require.Equal(t, before, reads())
			require.Equal(t, count, successes())
		}
		denied(b, order, token, 401)
	}
	t.Logf("CAS_SESSION_%s_INFLIGHT_BEFORE_EXECUTE_AND_AFTER_AUDIT=PASS", dialect)
}
