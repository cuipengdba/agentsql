package chatbi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
)

func TestKeyMetricRechecksIdentityAndMappingAcrossMCP(t *testing.T) {
	for _, mode := range []string{"allow", "login-before", "login-after", "mapping-before", "mapping-after"} {
		t.Run(mode, func(t *testing.T) {
			s, h, _, member, _ := enterpriseFixture(t)
			m := KeyMetric{ID: "orders", Name: "Order count", UserID: "2", WorkspaceID: "1", DatasourceID: "metrics-source", KeyEnv: "AGENTSQL_METRIC_ORDERS_KEY", AgentEnv: "AGENTSQL_METRIC_ORDERS_AGENT", ExpiresAt: time.Now().Add(time.Hour)}
			t.Setenv(m.KeyEnv, "metrics:orders")
			t.Setenv(m.AgentEnv, "asql_"+strings.Repeat("x", 43))
			s.keyMetrics = []KeyMetric{m}
			var once sync.Once
			var revoked atomic.Bool
			revoke := func() {
				once.Do(func() {
					var err error
					if strings.HasPrefix(mode, "login-") {
						err = s.Identity.Logout(t.Context(), member)
					} else {
						err = os.Setenv(m.KeyEnv, "metrics:replacement")
					}
					revoked.Store(err == nil)
				})
			}
			var reads atomic.Int32
			server := mcp.NewServer(&mcp.Implementation{Name: "metric-fixture", Version: "1"}, nil)
			server.AddTool(&mcp.Tool{Name: "read_key", InputSchema: map[string]any{"type": "object"}}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				reads.Add(1)
				if strings.HasSuffix(mode, "-after") {
					revoke()
				}
				const reply = `{"decision":"allow","data":{"status":"key_metric_verified","audit_id":7,"result":{"Columns":["value"],"Rows":[["973155.37"]],"RowCount":1}}}`
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: reply}}}, nil
			})
			stream := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{JSONResponse: true})
			gateway := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(mode, "-before") {
					revoke()
				}
				stream.ServeHTTP(w, r)
			}))
			defer gateway.Close()
			s.Gateway = &ControlledGateway{Endpoint: gateway.URL + "/mcp", Transport: gateway.Client().Transport}
			resp := accountRequest(t, h, http.MethodPost, "/api/v1/agentsql/key-metrics/orders/query", "{}", member)
			if mode == "allow" {
				require.Equal(t, 200, resp.Code)
				require.Contains(t, resp.Body.String(), "973155.37")
			} else {
				require.True(t, revoked.Load())
				require.Equal(t, 403, resp.Code)
				require.NotContains(t, resp.Body.String(), "973155.37")
			}
			if strings.HasSuffix(mode, "-before") {
				require.Zero(t, reads.Load())
			} else {
				require.Equal(t, int32(1), reads.Load())
			}
		})
	}
}
