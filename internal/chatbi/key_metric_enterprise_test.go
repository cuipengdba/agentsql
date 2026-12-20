package chatbi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestKeyMetricEnterpriseWorkspaceClosesUnboundAccess(t *testing.T) {
	s, h, admin, member, _ := enterpriseFixture(t)
	m := KeyMetric{ID: "orders", Name: "Order count", UserID: "2", WorkspaceID: "1", DatasourceID: "approved-redis", KeyEnv: "AGENTSQL_METRIC_ORDERS_KEY", AgentEnv: "AGENTSQL_METRIC_ORDERS_AGENT", ExpiresAt: time.Now().Add(time.Hour)}
	t.Setenv(m.KeyEnv, "metrics:orders")
	t.Setenv(m.AgentEnv, "asql_"+strings.Repeat("x", 43))
	a := m
	a.UserID = "1"
	s.keyMetrics = []KeyMetric{m, a}
	const path = "/api/v1/agentsql/key-metrics"
	list := func(token string) string {
		r := accountRequest(t, h, http.MethodGet, path, "", token)
		require.Equal(t, 200, r.Code)
		return r.Body.String()
	}
	for _, token := range []string{member, admin} {
		require.Contains(t, list(token), m.Name)
	}
	input := enterprisePreview(t, h, admin, 0, testEnterprisePolicy())
	enterpriseRequest(t, h, admin, "/commit", input, 200)
	var calls atomic.Int32
	gateway := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(http.StatusForbidden) }))
	defer gateway.Close()
	s.Gateway = &ControlledGateway{Endpoint: gateway.URL + "/mcp", Transport: gateway.Client().Transport}
	blocked := func(token string) {
		require.NotContains(t, list(token), m.Name)
		response := accountRequest(t, h, http.MethodPost, path+"/orders/query", "{}", token)
		require.Equal(t, 403, response.Code)
		require.NotContains(t, response.Body.String(), m.Name)
		require.Zero(t, calls.Load())
	}
	blocked(member)
	blocked(admin)
	require.True(t, s.keyMetricWorkspaceAllowed(t.Context(), "2"))
	_, err := s.Store.db.Exec("DELETE FROM chatbi_objects WHERE kind='enterprise-access' AND scope='1'")
	require.NoError(t, err)
	blocked(member)
}
