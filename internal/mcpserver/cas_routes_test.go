package mcpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/cuipengdba/agentsql/internal/config"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/pipeline"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/cuipengdba/agentsql/internal/store"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

func TestCASBridgeApplicationsShareAudienceButNotIdentity(t *testing.T) {
	ctx := context.Background()
	a, keyA := casTestApplication(t)
	b, keyB := casTestApplication(t)
	b.ClientID, b.AgentID, b.DatasourceID = "support", "support-agent", "ds-support"
	b.GroupRoleMap = map[string][]string{"sales": {"support-reader"}}
	f := newMCPFixtureWithOpener(t, "readonly", func(path string) (*store.Store, error) { return store.OpenWithSecret(ctx, path, mcpTestSecret) },
		pipeline.WithCASBridgeTarget(a.AgentID, a.TenantID, a.DatasourceID),
		pipeline.WithCASBridgeTarget(b.AgentID, b.TenantID, b.DatasourceID))
	roles := f.runtime.Store.RBAC()
	for _, role := range []string{"sales-reader", "support-reader"} {
		_, err := roles.CreateRole(ctx, model.Role{ID: role, Name: role, TenantID: a.TenantID, Permissions: []string{rbac.PermissionQueryExecute}})
		require.NoError(t, err)
	}
	apiA := f.handlers.apiKey
	apiB, hash, err := store.GenerateAPIKey()
	require.NoError(t, err)
	_, err = f.runtime.Store.Agents().Create(ctx, model.Agent{ID: b.AgentID, Name: "Support", Status: "active", APIKeyHash: hash, Level: "readonly"})
	require.NoError(t, err)
	cfg := statefulHTTPTestConfig(1000)
	cfg.Server.ConsoleEnabled = true
	cfg.MCP.Delegation.RequireHumanToken = true
	cfg.MCP.CASBridges = []config.MCPCASBridgeConfig{b, a}
	fallback := &testHumanVerifier{principal: rbac.Principal{UserID: "local-1", TenantID: a.TenantID}}
	build := func() (http.Handler, error) {
		return NewHTTPHandler(f.runtime, cfg, zerolog.Nop(), WithHumanDelegation(fallback))
	}
	handler, err := build()
	require.NoError(t, err)
	now := time.Now().Unix()
	bodyA, bodyB := casTestClaims(t, a, now), casTestClaims(t, b, now)
	tokenA := casTestSign(t, keyA, casTestHeader, bodyA)
	tokenB := casTestSign(t, keyB, casTestHeader, bodyB)
	routes, err := newCASRoutes(cfg.MCP, f.runtime, nil)
	require.NoError(t, err)
	personA, err := routes[a.AgentID].Verify(ctx, tokenA, a.AgentID)
	require.NoError(t, err)
	personB, err := routes[b.AgentID].Verify(ctx, tokenB, b.AgentID)
	require.NoError(t, err)
	require.NotEqual(t, personA.UserID, personB.UserID)
	require.Equal(t, []string{"sales-reader"}, personA.RoleIDs)
	require.Equal(t, []string{"support-reader"}, personB.RoleIDs)
	serve := func(api, token, body, session string, status int) string {
		t.Helper()
		r := newMCPRequest(api, http.MethodPost, body, session)
		if token != "" {
			r.Header.Set(casAssertionHeader, "Bearer "+token)
		} else {
			r.Header.Set(humanDelegationHeader, "Bearer local-token")
		}
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, r)
		require.Equal(t, status, out.Code, out.Body.String())
		return out.Header().Get(mcpSessionIDHeader)
	}
	sessionA := serve(apiA, tokenA, initializeRequest, "", 200)
	sessionB := serve(apiB, tokenB, initializeRequest, "", 200)
	require.NotEmpty(t, sessionA)
	require.NotEmpty(t, sessionB)
	require.NotEqual(t, sessionA, sessionB)
	serve(apiB, tokenA, initializeRequest, "", 401)
	serve(apiA, tokenB, initializeRequest, "", 401)
	serve(apiB, casTestSign(t, keyA, casTestHeader, bodyB), initializeRequest, "", 401)
	serve(apiB, tokenB, listToolsRequest, sessionA, 403)
	serve(apiA, tokenA, listToolsRequest, sessionB, 403)
	serve(apiB, tokenB, toolCall("query", map[string]any{"datasource_id": a.DatasourceID, "sql": "SELECT 1"}), sessionB, 403)
	cfg.MCP.CASBridges[0].Enabled = false
	handler, err = build()
	require.NoError(t, err)
	serve(apiA, tokenA, initializeRequest, "", 200)
	serve(apiB, tokenB, initializeRequest, "", 401)
	serve(apiB, "", initializeRequest, "", 401)
	require.Zero(t, fallback.calls)
	cfg.MCP.CASBridges[0].Enabled = true
	cfg.MCP.CASBridges[0].DatasourceID = a.DatasourceID
	_, err = build()
	require.Error(t, err)
	cfg.MCP.CASBridges[0] = b
	handler, err = build()
	require.NoError(t, err)
	require.NoError(t, roles.DeleteRole(ctx, a.TenantID, "sales-reader"))
	serve(apiA, tokenA, initializeRequest, "", 401)
	serve(apiB, tokenB, initializeRequest, "", 200)
}
