package adminapi

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cuipengdba/agentsql/internal/config"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/policy"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/cuipengdba/agentsql/internal/store"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

const hubScope = `mcp_scope_v1:{"tenant_column":"tenant_id","tenant_value":"HUB_PRIVATE_TENANT","owner_column":"staff_id","roles":[{"role_id":"private-sales-role","scope":"self"}],"users":[]}`

func hubSnapshot() (config.Config, store.AgentAccessSnapshot) {
	cfg := adminTestConfig("unused.db")
	cfg.ColumnAuthorization = config.ColumnAuthorizationConfig{Enabled: true, InstanceID: "test-instance"}
	cfg.MCP.Delegation.RequireHumanToken = true
	cfg.MCP.CASBridge = config.MCPCASBridgeConfig{
		Enabled: true, TenantID: rbac.DefaultTenantID, AgentID: "agent-1", DatasourceID: "ds-1",
		Issuer: "https://portal.example.org", Audience: "urn:private:orders", ClientID: "private-client", KeyID: "private-id",
		GroupRoleMap: map[string][]string{"private-group": {"private-sales-role"}},
	}
	a := model.Agent{ID: "agent-1", TenantID: rbac.DefaultTenantID, Level: "readonly", Status: "active", APIKeyHash: "synthetic-hash"}
	ds := model.Datasource{ID: "ds-1", TenantID: a.TenantID, DBType: "postgres", Database: "app"}
	table := model.Policy{ID: "policy-1", TenantID: a.TenantID, AgentID: a.ID, DatasourceID: ds.ID,
		ObjectType: "table", ObjectName: "app.orders", Action: "allow", RowFilter: stringPointerAdmin(hubScope), Revision: 1}
	column := table
	column.ID, column.ObjectType, column.RowFilter = "hub-column", "column", nil
	column.RelationBinding = &model.RelationPolicyBinding{ID: "hub-binding", PolicyID: column.ID,
		DatasourceID: ds.ID, SchemaName: "app", RelationName: "orders", Status: "healthy",
		StableObjectID: stringPointerAdmin("stable"), CatalogFingerprint: stringPointerAdmin("fingerprint")}
	column.RelationBindingID = &column.RelationBinding.ID
	for i, name := range []string{"id", "tenant_id", "staff_id", "region"} {
		usage := "reference"
		if i == 0 {
			usage = "output"
		}
		column.ColumnPermissions = append(column.ColumnPermissions, model.PolicyColumnPermission{
			PolicyID: column.ID, RelationEnrollmentID: column.RelationBinding.ID, ParentRevision: 1, ColumnOrdinal: i + 1,
			ColumnTypeDigest: "digest", ColumnName: name, Usage: usage,
		})
	}
	return cfg, store.AgentAccessSnapshot{Agent: a, Datasource: ds, Policies: []model.Policy{table, column}, ReadAt: time.Now().UTC()}
}

func hubReview(cfg config.Config, s store.AgentAccessSnapshot, issuer *DelegationJWT) *mcpIdentityView {
	current := evaluateAgentAccess(policy.NewResolver(), s, s.Agent, nil, false)
	return inspectMCPIdentity(cfg, issuer, rbac.DefaultTenantID, s, current)
}

func TestMCPIdentityModes(t *testing.T) {
	cfg, s := hubSnapshot()
	expect := func(mode string, view *mcpIdentityView, cas, jwt, exchange string) {
		t.Helper()
		require.Equal(t, &mcpIdentityView{Mode: mode, Checks: []mcpIdentityCheck{
			{"agent", "pass"}, {"datasource", "pass"}, {"human_token", "pass"}, {"cas_binding", cas},
			{"jwt", jwt}, {"column_grant", "pass"}, {"row_scope", "pass"}, {"exchange_audience", exchange},
		}}, view)
	}
	const skip = "not_applicable"
	expect("direct", hubReview(cfg, s, nil), "pass", skip, skip)
	jwt := config.DelegationJWTConfig{Enabled: true, Issuer: "https://issuer.example.org", Audience: "https://service.example.org/mcp"}
	cfg.MCP.Delegation.JWT = jwt
	issuer := &DelegationJWT{issuer: jwt.Issuer, resource: jwt.Audience}
	expect("direct", hubReview(cfg, s, issuer), "pass", skip, skip)

	bridge := &cfg.MCP.CASBridge
	bridge.Audience = jwt.Audience
	bridge.ExchangeAudience = "https://external.example.org:8443/api/v1/auth/cas-exchange"
	expect("exchange", hubReview(cfg, s, issuer), "pass", "pass", "pass")
	expect("exchange", hubReview(cfg, s, nil), "pass", "blocked", "pass")
	bridge.Audience = "https://wrong.example.org/mcp"
	expect("exchange", hubReview(cfg, s, issuer), "pass", "blocked", "pass")
	bridge.Audience = jwt.Audience
	bridge.DatasourceID = "other-source"
	expect("exchange", hubReview(cfg, s, issuer), "blocked", "pass", "pass")
	bridge.DatasourceID = s.Datasource.ID
	bridge.TenantID = "other-tenant"
	expect("unavailable", hubReview(cfg, s, issuer), "blocked", skip, skip)
	bridge.TenantID = s.Agent.TenantID
	for _, path := range []string{"/prefix/api/v1/auth/cas-exchange", "/api/v1/auth/cas-exchange/", "/api/v1/auth/cas-exchange?", "/api/v1/auth/%63as-exchange"} {
		bridge.ExchangeAudience = "https://external.example.org" + path
		expect("exchange", hubReview(cfg, s, issuer), "pass", "pass", "blocked")
	}

	bridge.AgentID = "another-agent"
	s.Policies[0].RowFilter = stringPointerAdmin(migrationFixtureFilter)
	expect("delegation", hubReview(cfg, s, issuer), skip, "pass", skip)
	expect("unavailable", hubReview(cfg, s, nil), skip, "blocked", skip)
	cfg.MCP.Delegation.RequireHumanToken = false
	disabled := hubReview(cfg, s, issuer)
	require.Equal(t, "unavailable", disabled.Mode)
	require.Equal(t, mcpIdentityCheck{"human_token", "blocked"}, disabled.Checks[2])
	cfg.Demo.Enabled = true
	require.Nil(t, hubReview(cfg, s, issuer))
}

func TestMCPIdentityMultipleCASApplications(t *testing.T) {
	cfg, s := hubSnapshot()
	b := cfg.MCP.CASBridge
	a := b
	a.AgentID = "agent-2"
	a.ClientID = "second"
	a.ExchangeAudience = "https://external.example.org/api/v1/auth/cas-exchange"
	cfg.MCP.CASBridge = config.MCPCASBridgeConfig{}
	cfg.MCP.CASBridges = []config.MCPCASBridgeConfig{a, b}
	jwt := config.DelegationJWTConfig{Enabled: true, Issuer: "https://issuer.example.org", Audience: b.Audience}
	cfg.MCP.Delegation.JWT = jwt
	signer := &DelegationJWT{issuer: jwt.Issuer, resource: jwt.Audience}
	require.Equal(t, "direct", hubReview(cfg, s, signer).Mode)
	cfg.MCP.CASBridges[1].Enabled = false
	blocked := hubReview(cfg, s, signer)
	require.Equal(t, "unavailable", blocked.Mode)
	require.Equal(t, mcpIdentityCheck{"cas_binding", "blocked"}, blocked.Checks[3])
	s.Agent.ID = a.AgentID
	require.Equal(t, "exchange", hubReview(cfg, s, signer).Mode)
	s.Agent.ID = "unreserved"
	require.Equal(t, "delegation", hubReview(cfg, s, signer).Mode)
}

func TestMCPIdentityBlockingConditions(t *testing.T) {
	for _, tc := range []struct {
		name, code string
		change     func(*config.Config, *store.AgentAccessSnapshot)
	}{
		{"workspace paused", "agent", func(_ *config.Config, s *store.AgentAccessSnapshot) {
			s.Agent.AccessCeiling = model.AgentAccessDisabled
		}},
		{"write level", "agent", func(_ *config.Config, s *store.AgentAccessSnapshot) { s.Agent.Level = "dml" }},
		{"agent expired", "agent", func(_ *config.Config, s *store.AgentAccessSnapshot) { s.Agent.ExpiresAt = &s.ReadAt }},
		{"credential expired", "agent", func(_ *config.Config, s *store.AgentAccessSnapshot) { s.Agent.Credential.ExpiresAt = &s.ReadAt }},
		{"revoked", "agent", func(_ *config.Config, s *store.AgentAccessSnapshot) { s.Agent.Credential.RevokedAt = &s.ReadAt }},
		{"missing key", "agent", func(_ *config.Config, s *store.AgentAccessSnapshot) { s.Agent.APIKeyHash = "" }},
		{"task credential", "agent", func(_ *config.Config, s *store.AgentAccessSnapshot) { s.Agent.TaskGrantID = "task" }},
		{"other tenant", "datasource", func(_ *config.Config, s *store.AgentAccessSnapshot) { s.Datasource.TenantID = "other" }},
		{"unsupported engine", "datasource", func(_ *config.Config, s *store.AgentAccessSnapshot) { s.Datasource.DBType = "sqlite" }},
		{"no audience", "cas_binding", func(c *config.Config, _ *store.AgentAccessSnapshot) { c.MCP.CASBridge.Audience = "" }},
		{"foreign policy", "row_scope", func(_ *config.Config, s *store.AgentAccessSnapshot) { s.Policies[0].TenantID = "other" }},
		{"no roles", "row_scope", func(_ *config.Config, s *store.AgentAccessSnapshot) {
			s.Policies[0].RowFilter = stringPointerAdmin(strings.Replace(hubScope, `{"role_id":"private-sales-role","scope":"self"}`, "", 1))
		}},
		{"explicit users on CAS", "row_scope", func(_ *config.Config, s *store.AgentAccessSnapshot) {
			s.Policies[0].RowFilter = stringPointerAdmin(migrationFixtureFilter)
		}},
		{"unmapped ordinary self", "row_scope", func(c *config.Config, _ *store.AgentAccessSnapshot) { c.MCP.CASBridge.Enabled = false }},
		{"malformed scope", "row_scope", func(_ *config.Config, s *store.AgentAccessSnapshot) {
			s.Policies[0].RowFilter = stringPointerAdmin("mcp_scope_v1:{}")
		}},
		{"extra CAS policy", "row_scope", func(_ *config.Config, s *store.AgentAccessSnapshot) { s.Policies = append(s.Policies, s.Policies[1]) }},
		{"wrong object", "column_grant", func(_ *config.Config, s *store.AgentAccessSnapshot) { s.Policies[1].ObjectName = "app.other" }},
		{"wrong enrollment", "column_grant", func(_ *config.Config, s *store.AgentAccessSnapshot) {
			s.Policies[1].RelationBinding.RelationName = "other"
		}},
		{"missing output", "column_grant", func(_ *config.Config, s *store.AgentAccessSnapshot) {
			s.Policies[1].ColumnPermissions = s.Policies[1].ColumnPermissions[1:]
		}},
		{"missing owner reference", "column_grant", func(_ *config.Config, s *store.AgentAccessSnapshot) {
			s.Policies[1].ColumnPermissions[2].Usage = "output"
		}},
		{"stale revision", "column_grant", func(_ *config.Config, s *store.AgentAccessSnapshot) { s.Policies[1].Revision++ }},
		{"stale catalog", "column_grant", func(_ *config.Config, s *store.AgentAccessSnapshot) { s.Policies[1].RelationBinding.Status = "stale" }},
		{"empty fingerprint", "column_grant", func(_ *config.Config, s *store.AgentAccessSnapshot) {
			s.Policies[1].RelationBinding.CatalogFingerprint = stringPointerAdmin("")
		}},
		{"disabled column checks", "column_grant", func(c *config.Config, _ *store.AgentAccessSnapshot) { c.ColumnAuthorization.Enabled = false }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, s := hubSnapshot()
			tc.change(&cfg, &s)
			require.Contains(t, hubReview(cfg, s, nil).Checks, mcpIdentityCheck{tc.code, "blocked"})
		})
	}
}

func TestMCPIdentityMySQLSingleTable(t *testing.T) {
	cfg, s := hubSnapshot()
	s.Datasource.DBType = "mysql"
	s.Policies[0].ObjectName = "orders"
	check := func(state string) {
		t.Helper()
		require.Contains(t, hubReview(cfg, s, nil).Checks, mcpIdentityCheck{"column_grant", state})
	}
	check("blocked")
	cfg.ColumnAuthorization.MySQLSingleTableEnabled = true
	check("blocked")
	cfg.ColumnAuthorization.MySQLMetadataAccounts = map[string]config.MySQLMetadataAccount{
		s.Datasource.ID: {Username: "sample", PasswordEnv: "UNRESOLVED_TEST_METADATA_PASSWORD"},
	}
	check("pass")
	s.Policies[0].ObjectName = "other.orders"
	check("blocked")
}

func TestMCPIdentityEffectiveAccessHTTP(t *testing.T) {
	f := newAdminFixture(t)
	ctx := context.Background()
	cfg, s := hubSnapshot()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	pub, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
	require.NoError(t, err)
	cfg.MCP.CASBridge.PublicKeyPEM = string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pub}))
	f.handler, err = NewHandler(Deps{Runtime: f.runtime, Config: cfg, AdminPassword: "password",
		TokenKey: DeriveTokenKey([]byte(adminTestSecret)), DatasourcePinger: f.pinger}, zerolog.New(f.logs))
	require.NoError(t, err)
	_, err = f.store.Policies().Update(ctx, s.Policies[0])
	require.NoError(t, err)
	_, err = f.store.Policies().Create(ctx, s.Policies[1])
	require.NoError(t, err)
	settings, err := f.store.UpdateAgentAccess(ctx, model.AgentAccessReadOnly, 0, "admin")
	require.NoError(t, err)
	before, err := f.store.AuditLogs().Page(ctx, 1, 1)
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/agents/agent-1/effective-access", strings.NewReader(`{"datasource_id":"ds-1","proposed_ceiling":"disabled"}`))
	req.Header.Set("Authorization", f.adminToken)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	var result struct {
		Data struct {
			Identity json.RawMessage       `json:"mcp_identity"`
			Proposed agentAccessAssessment `json:"proposed"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
	require.Equal(t, "workspace_paused", result.Data.Proposed.KeyState)
	expected, err := json.Marshal(hubReview(cfg, s, nil))
	require.NoError(t, err)
	require.JSONEq(t, string(expected), string(result.Data.Identity))
	status, public := f.request(http.MethodGet, "/api/v1/auth/config", "", "")
	require.Equal(t, http.StatusOK, status)
	require.NotContains(t, public, "mcp_identity")
	for _, marker := range []string{f.agentKey, f.agent.APIKeyHash, "database-password", "private-", "portal.example.org", "BEGIN PUBLIC KEY", "urn:private:orders", "HUB_PRIVATE_TENANT", "mcp_scope_v1"} {
		require.NotContains(t, rec.Body.String()+public+f.logs.String(), marker)
	}
	require.Zero(t, f.pinger.calls)
	after, err := f.store.AuditLogs().Page(ctx, 1, 1)
	require.NoError(t, err)
	require.Equal(t, before.Total, after.Total)
	actual, err := f.store.AgentAccess(ctx)
	require.NoError(t, err)
	require.Equal(t, settings, actual)
}

// Both real database suites check the same inventory seen by the console,
// independently of the row results returned by the MCP server.
func requireHubIdentitySnapshot(t *testing.T, ctx context.Context, server *httptest.Server, root, agent, ds, mode string, scoped bool) {
	t.Helper()
	raw := adminE2ERequest(t, ctx, server.Client(), server.URL, http.MethodPost, "/api/v1/agents/"+agent+"/effective-access", root, map[string]string{"datasource_id": ds})
	var reply adminE2EEnvelope[agentAccessInventory]
	require.NoError(t, json.Unmarshal(raw, &reply))
	view := reply.Data.MCPIdentity
	require.NotNil(t, view)
	require.Equal(t, mode, view.Mode)
	want := map[string]string{
		"agent": "pass", "datasource": "pass", "human_token": "pass", "cas_binding": "pass",
		"jwt": "pass", "column_grant": "pass", "row_scope": "pass", "exchange_audience": "pass",
	}
	if mode != "exchange" {
		want["exchange_audience"] = "not_applicable"
	}
	if mode == "direct" {
		want["jwt"] = "not_applicable"
	}
	if mode == "delegation" {
		want["cas_binding"] = "not_applicable"
	}
	if !scoped {
		want["column_grant"] = "blocked"
		want["row_scope"] = "blocked"
	}
	require.Len(t, view.Checks, len(want))
	for _, check := range view.Checks {
		require.Contains(t, want, check.Code)
		require.Equal(t, want[check.Code], check.State, check.Code)
		delete(want, check.Code)
	}
	t.Logf("MCP_IDENTITY_SNAPSHOT=PASS dialect=%s mode=%s scoped=%t", reply.Data.Dialect, mode, scoped)
}
