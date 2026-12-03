package mcpserver

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/version"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

func TestSDKInProcessListsCurrentAndCallsSelectedTools(t *testing.T) {
	fixture := newMCPFixture(t, "dml")
	_, err := fixture.runtime.Store.Approvals().Create(context.Background(), model.Approval{
		ID: "sdk-owned", AgentID: stringPointerForMCP(fixture.agent.ID), Status: "pending",
	})
	require.NoError(t, err)
	server, err := NewServer(context.Background(), Options{
		APIKey: fixture.handlers.apiKey, Runtime: fixture.runtime,
		Logger: zerolog.Nop(), Version: version.Version,
	})
	require.NoError(t, err)
	server.handlers.schemaFor = fixture.handlers.schemaFor

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	serverErrors := make(chan error, 1)
	go func() {
		serverErrors <- server.sdk.Run(ctx, serverTransport)
	}()
	client := mcp.NewClient(&mcp.Implementation{Name: "agentsql-test", Version: "test"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	require.NoError(t, err)
	require.Equal(t, version.Version, session.InitializeResult().ServerInfo.Version)
	t.Cleanup(func() {
		_ = session.Close()
		cancel()
		select {
		case <-serverErrors:
		case <-time.After(time.Second):
		}
	})

	listed, err := session.ListTools(ctx, nil)
	require.NoError(t, err)
	names := make([]string, 0, len(listed.Tools))
	for _, tool := range listed.Tools {
		names = append(names, tool.Name)
		encoded, marshalError := json.Marshal(tool)
		require.NoError(t, marshalError)
		require.Contains(t, string(encoded), "inputSchema")
		require.Contains(t, string(encoded), "description")
		require.True(t, strings.ContainsAny(string(encoded), "数据库查询写入审批权限"))
	}
	sort.Strings(names)
	require.Equal(t, []string{
		"execute_approved",
		"execute_write",
		"explain_query",
		"find_documents",
		"get_approval_result",
		"list_datasources",
		"list_schema",
		"query",
		"query_analytics",
		"read_hash_fields",
		"read_key",
		"request_approval",
		"search_vectors",
	}, names)
	require.NotContains(t, names, "execute_raw_sql")

	calls := []mcp.CallToolParams{
		{Name: "list_datasources", Arguments: map[string]any{}},
		{Name: "list_schema", Arguments: map[string]any{"datasource_id": "ds-allowed", "table": "public.customers"}},
		{Name: "explain_query", Arguments: map[string]any{"datasource_id": "ds-allowed", "sql": "SELECT phone FROM public.customers LIMIT 1"}},
		{Name: "query", Arguments: map[string]any{"datasource_id": "ds-allowed", "sql": "SELECT phone FROM public.customers LIMIT 1"}},
		{Name: "execute_write", Arguments: map[string]any{"datasource_id": "ds-allowed", "sql": "UPDATE public.customers SET phone='x' WHERE id=1", "reason": "test"}},
		{Name: "request_approval", Arguments: map[string]any{"datasource_id": "ds-allowed", "sql": "SELECT phone FROM public.customers LIMIT 1", "reason": "test"}},
		{Name: "get_approval_result", Arguments: map[string]any{"approval_id": "sdk-owned"}},
		{Name: "execute_approved", Arguments: map[string]any{"approval_id": "sdk-owned"}},
	}
	for _, call := range calls {
		result, err := session.CallTool(ctx, &call)
		require.NoError(t, err, call.Name)
		require.NotNil(t, result, call.Name)
	}
}

func TestNewServerFailsClosedBeforeServing(t *testing.T) {
	fixture := newMCPFixture(t, "dml")
	_, err := NewServer(context.Background(), Options{Runtime: fixture.runtime})
	require.Error(t, err)
	_, err = NewServer(context.Background(), Options{
		APIKey: "asql_invalid", Runtime: fixture.runtime,
	})
	require.Error(t, err)
}

func TestSDKSessionRechecksWorkspaceAgentAccessCeiling(t *testing.T) {
	fixture := newMCPFixture(t, "dml")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	server, err := NewServer(ctx, Options{
		APIKey: fixture.handlers.apiKey, Runtime: fixture.runtime, Logger: zerolog.Nop(),
	})
	require.NoError(t, err)
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	go func() { _ = server.sdk.Run(ctx, serverTransport) }()
	client := mcp.NewClient(&mcp.Implementation{Name: "agentsql-access-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	require.NoError(t, err)
	defer session.Close()

	call := func(name string, arguments map[string]any) string {
		t.Helper()
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: arguments})
		require.NoError(t, err)
		encoded, err := json.Marshal(result.StructuredContent)
		require.NoError(t, err)
		return string(encoded)
	}
	require.Contains(t, call("list_datasources", nil), "ds-allowed")
	_, err = fixture.runtime.Store.UpdateAgentAccess(ctx, model.AgentAccessReadOnly, 0, "test-admin")
	require.NoError(t, err)
	before := fixture.provider.calls()
	write := map[string]any{"datasource_id": "ds-allowed", "sql": "UPDATE public.customers SET phone = 'sample' WHERE id = 1", "reason": "test"}
	require.Contains(t, call("execute_write", write), "AGENT_ACCESS_READ_ONLY")
	require.Equal(t, before, fixture.provider.calls())
	require.Contains(t, call("list_datasources", nil), "ds-allowed")
	_, err = fixture.runtime.Store.UpdateAgentAccess(ctx, model.AgentAccessDisabled, 1, "test-admin")
	require.NoError(t, err)
	require.Contains(t, call("list_datasources", nil), "AGENT_ACCESS_DENIED")
	_, err = fixture.runtime.Store.UpdateAgentAccess(ctx, model.AgentAccessPolicy, 2, "test-admin")
	require.NoError(t, err)
	require.Contains(t, call("list_datasources", nil), "ds-allowed")
}
