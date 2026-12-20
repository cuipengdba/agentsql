package mcpserver

import (
	"context"
	"encoding/json"
	executor "github.com/cuipengdba/agentsql/internal/authorizedexecute"
	"github.com/cuipengdba/agentsql/internal/mask"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestKeyMetricExecutionRechecksRevocationAndExpiry(t *testing.T) {
	fixture := newMCPFixture(t, "readonly")
	ctx := context.Background()
	db := fixture.runtime.Store
	source, err := db.Datasources().Create(ctx, model.Datasource{ID: "metric-source", Name: "Gauge", DBType: "redis", Host: "metrics.test", Port: 6379, Database: "0", Username: "agent_reader", TLSMode: "strict", TLSCAFile: "test-ca.crt", StmtTimeoutMS: 2000, ConnLimit: 2}, "test-password")
	require.NoError(t, err)
	grant, err := db.Policies().Create(ctx, model.Policy{ID: "metric-grant", AgentID: fixture.agent.ID, DatasourceID: source.ID, ObjectType: "key", ObjectName: "db0:metrics:orders", Action: "allow"})
	require.NoError(t, err)
	redactor, err := mask.NewRedactor(nil)
	require.NoError(t, err)
	fixture.handlers.keyRedactor = func(context.Context, string) (mask.Redactor, error) { return redactor, nil }
	fixture.handlers.keyAuditIdentity = func(string, int, string) (string, error) { return "db0:hmac-sha256:test", nil }
	reads := 0
	change := func() {}
	fixture.handlers.keyRead = func(context.Context, model.Datasource, executor.RedisReadRequest) (model.QueryResult, error) {
		reads++
		change()
		return model.QueryResult{Columns: []string{"value"}, Rows: [][]string{{"75005678"}}, RowCount: 1}, nil
	}
	call := func(until time.Time) ToolResponse {
		return fixture.handlers.readKey(ctx, keyReadInput{DatasourceID: source.ID, Key: "metrics:orders", MetricUntil: until.UTC().Format(time.RFC3339Nano)})
	}
	require.Equal(t, "deny", call(time.Now()).Decision)
	require.Zero(t, reads)
	valid := time.Now().Add(time.Hour)
	require.Equal(t, "allow", call(valid).Decision)
	require.Equal(t, 1, reads)
	change = func() { require.NoError(t, db.Policies().Delete(ctx, grant.ID)) }
	withdrawn := call(valid)
	require.Equal(t, 2, reads)
	require.Equal(t, "deny", withdrawn.Decision)
	raw, err := json.Marshal(withdrawn)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "75005678")
}

func TestKeyMetricStrictDecimal(t *testing.T) {
	for _, value := range []string{"", "NaN", "1e3", "0.1x", "a=33", " 7", "3.", ".4", "01", "1\n", "0.1234567890123456789"} {
		_, ok := model.KeyMetricValue(model.QueryResult{RowCount: 1, Columns: []string{"value"}, Rows: [][]string{{value}}})
		require.False(t, ok)
	}
	for _, value := range []string{"0", "-0.3", "123456789012345678.123456789012345678"} {
		actual, ok := model.KeyMetricValue(model.QueryResult{RowCount: 1, Columns: []string{"value"}, Rows: [][]string{{value}}})
		require.True(t, ok)
		require.Equal(t, value, actual)
	}
}
