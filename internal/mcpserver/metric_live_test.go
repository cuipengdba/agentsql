package mcpserver

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cuipengdba/agentsql/internal/bootstrap"
	"github.com/cuipengdba/agentsql/internal/chatbi"
	"github.com/cuipengdba/agentsql/internal/mask"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/store"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

// Only opt in against loopback disposable TLS fixtures containing synthetic
// numeric, masked and non-numeric values. No fixture mutation is performed.
func TestKeyMetricLiveTLS(t *testing.T) {
	ca := os.Getenv("AGENTSQL_TEST_METRIC_CA")
	password := os.Getenv("AGENTSQL_TEST_METRIC_READER")
	if ca == "" || password == "" {
		t.Skip("requires isolated Redis 8.2.9 and Valkey 8.1.10 TLS fixtures")
	}
	for _, dialect := range []string{"redis", "valkey"} {
		t.Run(dialect, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			cfg := httpTestConfig(200)
			cfg.Store.SQLitePath = filepath.Join(t.TempDir(), "metric-http.db")
			runtime, err := bootstrap.Assemble(ctx, cfg, mcpTestSecret)
			require.NoError(t, err)
			defer runtime.Close()
			db := runtime.Store
			key, hash, err := store.GenerateAPIKey()
			require.NoError(t, err)
			agent, err := db.Agents().Create(ctx, model.Agent{ID: "metric-agent", Name: "Metric", Status: "active", Level: "readonly", APIKeyHash: hash})
			require.NoError(t, err)
			port := 6379
			if dialect == "valkey" {
				port = 6380
			}
			source, err := db.Datasources().Create(ctx, model.Datasource{ID: "metric-source", Name: "Isolated", DBType: dialect, Host: "127.0.0.1", Port: port, Database: "0", Username: "agent_reader", TLSMode: "strict", TLSCAFile: ca, TLSServerName: "127.0.0.1", StmtTimeoutMS: 2000, ConnLimit: 2, RowLimit: 1}, password)
			require.NoError(t, err)
			grant := func(id, target string) model.Policy {
				item, err := db.Policies().Create(ctx, model.Policy{ID: id, AgentID: agent.ID, DatasourceID: source.ID, ObjectType: "key", ObjectName: "db0:metrics:" + target, Action: "allow"})
				require.NoError(t, err)
				return item
			}
			handler, err := NewHTTPHandler(runtime, cfg, zerolog.Nop())
			require.NoError(t, err)
			gateway := httptest.NewTLSServer(handler)
			defer gateway.Close()
			dir := t.TempDir()
			gwCA := filepath.Join(dir, "gw.crt")
			require.NoError(t, os.WriteFile(gwCA, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: gateway.Certificate().Raw}), 0600))
			path := filepath.Join(dir, "chat.db")
			secret := strings.Repeat("z", 32)
			t.Setenv("AGENTSQL_TEST_METRIC_SECRET", secret)
			chat, err := chatbi.OpenStore(ctx, path, []byte(secret))
			require.NoError(t, err)
			const login = "Synthetic-Metric-password-42"
			profile, err := chatbi.NewInstallation("fixture-admin", login)
			require.NoError(t, err)
			member := profile.Users[0]
			member.ID = "2"
			member.Name = "Viewer"
			member.Account = "viewer"
			member.Admin = false
			profile.Users = append(profile.Users, member)
			require.NoError(t, chat.ImportSnapshot(ctx, profile))
			require.NoError(t, chat.Close())
			now := time.Now().UTC()
			m := chatbi.KeyMetric{ID: "orders", Name: "订单数", UserID: "2", WorkspaceID: "1", DatasourceID: source.ID, KeyEnv: "AGENTSQL_METRIC_ORDERS_KEY", AgentEnv: "AGENTSQL_METRIC_ORDERS_AGENT", ExpiresAt: now.Add(time.Hour)}
			t.Setenv(m.KeyEnv, "metrics:orders")
			t.Setenv(m.AgentEnv, key)
			expired := m
			expired.ID = "expired"
			expired.ExpiresAt = now.Add(-time.Minute)
			service, err := chatbi.Assemble(ctx, chatbi.Config{StorePath: path, SecretEnv: "AGENTSQL_TEST_METRIC_SECRET", Gateway: gateway.URL + "/mcp", GatewayCA: gwCA, KeyMetrics: []chatbi.KeyMetric{m, expired}})
			require.NoError(t, err)
			defer service.Store.Close()
			api, err := chatbi.NewHandler(service, "v8.7.0")
			require.NoError(t, err)
			_, token, err := service.Identity.Login(ctx, "viewer", login)
			require.NoError(t, err)
			_, admin, err := service.Identity.Login(ctx, "fixture-admin", login)
			require.NoError(t, err)
			call := func(user, method, suffix, body string) *httptest.ResponseRecorder {
				t.Helper()
				r := httptest.NewRequest(method, "/api/v1/agentsql/key-metrics"+suffix, strings.NewReader(body))
				r.Header.Set("X-SQLBOT-TOKEN", "Bearer "+user)
				r.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				api.ServeHTTP(w, r)
				require.NotContains(t, w.Body.String(), "metrics:")
				require.NotContains(t, w.Body.String(), key)
				require.NotContains(t, w.Body.String(), "13812345678")
				require.NotContains(t, w.Body.String(), "private-text")
				if w.Code != http.StatusOK {
					require.NotContains(t, w.Body.String(), "97975")
				}
				return w
			}
			const query = "/orders/query"
			list := call(token, "GET", "", "")
			require.Equal(t, 200, list.Code)
			require.Contains(t, list.Body.String(), "订单数")
			require.NotContains(t, list.Body.String(), "expired")
			require.NotContains(t, call(admin, "GET", "", "").Body.String(), "订单数")
			require.Equal(t, 404, call(admin, "POST", query, "{}").Code)
			require.Equal(t, 404, call(token, "POST", "/expired/query", "{}").Code)
			require.Equal(t, 422, call(token, "POST", query, `{"key":"other"}`).Code)
			require.Equal(t, 422, call(token, "POST", query+"?cmd=SET", "{}").Code)
			prefix := grant("prefix", "*")
			require.Equal(t, 403, call(token, "POST", query, "{}").Code)
			require.NoError(t, db.Policies().Delete(ctx, prefix.ID))
			order := grant("exact", "orders")
			var previous int64
			for i := 0; i < 2; i++ {
				w := call(token, "POST", query, "{}")
				require.Equal(t, 200, w.Code)
				require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
				var envelope struct {
					Data struct {
						AuditID int64     `json:"audit_id"`
						ReadAt  time.Time `json:"read_at"`
						Value   string    `json:"value"`
					} `json:"data"`
				}
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &envelope))
				require.Equal(t, "97975.50", envelope.Data.Value)
				require.True(t, envelope.Data.ReadAt.After(now))
				require.Greater(t, envelope.Data.AuditID, previous)
				previous = envelope.Data.AuditID
			}
			page, err := db.AuditLogs().Page(ctx, 1, 50)
			require.NoError(t, err)
			complete := 0
			for _, row := range page.List {
				if row.Action != nil && *row.Action == "key_metric_complete" {
					require.Equal(t, "allow", row.Decision)
					require.NotNil(t, row.Objects)
					require.NotContains(t, *row.Objects, "metrics:orders")
					require.NotContains(t, *row.DetailsJSON, "97975")
					complete++
				}
			}
			require.Equal(t, 2, complete)
			require.NoError(t, db.Policies().Delete(ctx, order.ID))
			require.Equal(t, 403, call(token, "POST", query, "{}").Code)
			_, err = db.MaskRules().Create(ctx, model.MaskRule{ID: "metric-mask", DatasourceID: &source.ID, SchemaName: "db0", TableName: "metrics:masked", ColumnName: "value", SensitiveType: string(mask.TypePhone), Algo: string(mask.AlgoMask), Enabled: true})
			require.NoError(t, err)
			for _, denied := range []string{"masked", "text", "absent"} {
				t.Setenv(m.KeyEnv, "metrics:"+denied)
				grant("grant-"+denied, denied)
				require.Equal(t, 403, call(token, "POST", query, "{}").Code)
			}
			t.Logf("%s TLS approved exact key: two fresh reads, last audit=%d; cross-user, expiry, extra arguments, prefix-only, revocation, mask, text and missing key blocked", dialect, previous)
		})
	}
}
