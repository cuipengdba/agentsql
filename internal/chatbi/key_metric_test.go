package chatbi

import (
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
	"time"
)

func TestKeyMetricMappingValidationAndIsolation(t *testing.T) {
	now := time.Now()
	m := KeyMetric{ID: "order-count", Name: "订单数", UserID: "2", WorkspaceID: "1", DatasourceID: "reporting-redis", KeyEnv: "AGENTSQL_METRIC_ORDERS_KEY", AgentEnv: "AGENTSQL_METRIC_ORDERS_AGENT", ExpiresAt: now.Add(time.Hour)}
	cfg := Config{Gateway: "https://gateway.invalid/mcp", KeyMetrics: []KeyMetric{m}}
	require.NoError(t, cfg.validateKeyMetrics())
	require.NoError(t, (Config{}).validateKeyMetrics())
	cfg.Gateway = "http://127.0.0.1/mcp"
	require.Error(t, cfg.validateKeyMetrics())
	cfg.Gateway = "https://gateway.invalid/mcp"
	cfg.KeyMetrics = append(cfg.KeyMetrics, m)
	require.Error(t, cfg.validateKeyMetrics())
	for _, change := range []func(*KeyMetric){
		func(n *KeyMetric) { n.ExpiresAt = time.Time{} },
		func(n *KeyMetric) { n.ID = "orders:*" },
		func(n *KeyMetric) { n.UserID = "" },
		func(n *KeyMetric) { n.WorkspaceID = "" },
		func(n *KeyMetric) { n.KeyEnv = "PATH" },
		func(n *KeyMetric) { n.AgentEnv = n.KeyEnv },
		func(n *KeyMetric) { n.DatasourceID = "a b" },
	} {
		n := m
		change(&n)
		cfg.KeyMetrics = []KeyMetric{n}
		require.Error(t, cfg.validateKeyMetrics())
	}
	p := Principal{Workspace: "1", User: User{ID: "2"}}
	t.Setenv(m.KeyEnv, "metric:orders")
	t.Setenv(m.AgentEnv, "asql_"+strings.Repeat("a", 43))
	_, ok := m.approve(p)
	require.True(t, ok)
	for _, other := range []Principal{{Workspace: "2", User: p.User}, {Workspace: "1", User: User{ID: "1", Admin: true}}, {Workspace: "1", User: p.User, EmbeddedApp: "1"}, {Workspace: "1", User: p.User, mobileProof: "proof"}} {
		_, otherOK := m.approve(other)
		require.False(t, otherOK)
	}
	for _, name := range []string{"", "metrics:*", "a b", "GET sales"} {
		t.Setenv(m.KeyEnv, name)
		_, ok = m.approve(p)
		require.False(t, ok)
	}
	t.Setenv(m.KeyEnv, "metric:orders")
	m.ExpiresAt = now
	_, ok = m.approve(p)
	require.False(t, ok)
}
