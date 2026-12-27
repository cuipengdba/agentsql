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

	"github.com/cuipengdba/agentsql/internal/bootstrap"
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
	return inspectMCPIdentity(Deps{Config: cfg, DelegationJWT: issuer}, rbac.DefaultTenantID, s, current)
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

func hubApplicationKey(t *testing.T) string {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	pub, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
	require.NoError(t, err)
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pub}))
}

func TestMCPIdentityKeyRotationSnapshot(t *testing.T) {
	cfg, s := hubSnapshot()
	start := time.Date(2027, 1, 15, 2, 0, 0, 0, time.UTC)
	end := start.Add(24 * time.Hour)
	b := cfg.MCP.CASBridge
	b.PublicKeyPEM = hubApplicationKey(t)
	b.KeyRotation = &config.MCPCASKeyRotationConfig{
		NextKeyID: "private-next", NextPublicKeyPEM: hubApplicationKey(t),
		AcceptFrom: start.Format(time.RFC3339), RetireAt: end.Format(time.RFC3339),
	}
	original := hubReview(cfg, s, nil)
	require.Nil(t, original.KeyRotation)
	cfg.MCP.CASBridge = b
	runtime := &bootstrap.Runtime{}
	read := func() *mcpIdentityView {
		current := evaluateAgentAccess(policy.NewResolver(), s, s.Agent, nil, false)
		return inspectMCPIdentity(Deps{Config: cfg, Runtime: runtime}, rbac.DefaultTenantID, s, current)
	}
	for _, tc := range []struct {
		at    time.Time
		phase string
	}{
		{start.Add(-time.Second), "scheduled"}, {start, "overlap"},
		{end.Add(-time.Second), "overlap"}, {end, "retired"}, {end.Add(time.Hour), "retired"},
	} {
		s.ReadAt = tc.at
		view := read()
		require.Equal(t, original.Mode, view.Mode)
		require.Equal(t, original.Checks, view.Checks)
		require.Equal(t, &mcpKeyRotationView{Phase: tc.phase, AcceptFrom: b.KeyRotation.AcceptFrom, RetireAt: b.KeyRotation.RetireAt}, view.KeyRotation)
	}
	s.ReadAt = start.Add(2 * time.Second)
	for _, scope := range [][3]string{{"another", b.AgentID, b.DatasourceID}, {b.TenantID, "another", b.DatasourceID}, {b.TenantID, b.AgentID, "another"}} {
		runtime.RecordCASKeyUse(scope[0], scope[1], scope[2], true, start)
	}
	require.Empty(t, read().KeyRotation.NextLastSeen)
	runtime.RecordCASKeyUse(b.TenantID, b.AgentID, b.DatasourceID, false, start.Add(-time.Second))
	runtime.RecordCASKeyUse(b.TenantID, b.AgentID, b.DatasourceID, true, start.Add(time.Second))
	s.ReadAt = start
	require.Empty(t, read().KeyRotation.NextLastSeen, "a later observation must not enter an earlier snapshot")
	s.ReadAt = end
	observation := read().KeyRotation
	require.Equal(t, "2027-01-15T01:59:59Z", observation.CurrentLastSeen)
	require.Equal(t, "2027-01-15T02:00:01Z", observation.NextLastSeen)
	b.ExchangeAudience = "https://portal.example.org/api/v1/auth/cas-exchange"
	cfg.MCP.CASBridge = config.MCPCASBridgeConfig{}
	cfg.MCP.CASBridges = []config.MCPCASBridgeConfig{b}
	s.Datasource.DBType = "mysql"
	require.Equal(t, "exchange", read().Mode)
	require.Equal(t, observation, read().KeyRotation)
	for _, change := range []func(*config.MCPCASBridgeConfig){
		func(c *config.MCPCASBridgeConfig) { c.Enabled = false },
		func(c *config.MCPCASBridgeConfig) { c.TenantID = "another" },
		func(c *config.MCPCASBridgeConfig) { c.AgentID = "another" },
		func(c *config.MCPCASBridgeConfig) { c.DatasourceID = "another" },
		func(c *config.MCPCASBridgeConfig) { c.KeyRotation = &config.MCPCASKeyRotationConfig{} },
		func(c *config.MCPCASBridgeConfig) { c.PublicKeyPEM = "invalid" },
	} {
		other := b
		change(&other)
		cfg.MCP.CASBridges[0] = other
		require.Nil(t, read().KeyRotation)
	}
	cfg.MCP.CASBridges[0] = b
	cfg.Demo.Enabled = true
	require.Nil(t, read())
}

func TestMCPIdentityKeyRotationHTTP(t *testing.T) {
	f := newAdminFixture(t)
	cfg, _ := hubSnapshot()
	b := &cfg.MCP.CASBridge
	b.PublicKeyPEM = hubApplicationKey(t)
	b.KeyRotation = &config.MCPCASKeyRotationConfig{
		NextKeyID: "private-next", NextPublicKeyPEM: hubApplicationKey(t),
		AcceptFrom: "2020-01-01T00:00:00Z", RetireAt: "2021-01-01T00:00:00Z",
	}
	f.runtime.RecordCASKeyUse(b.TenantID, b.AgentID, b.DatasourceID, true, time.Date(2021, 1, 2, 0, 0, 0, 0, time.UTC))
	var err error
	f.handler, err = NewHandler(Deps{Runtime: f.runtime, Config: cfg, AdminPassword: "password",
		TokenKey: DeriveTokenKey([]byte(adminTestSecret)), DatasourcePinger: f.pinger}, zerolog.New(f.logs))
	require.NoError(t, err)
	status, body := f.request(http.MethodPost, "/api/v1/agents/agent-1/effective-access", f.adminToken, `{"datasource_id":"ds-1"}`)
	require.Equal(t, http.StatusOK, status)
	var result struct {
		Data struct {
			Identity struct {
				Rotation json.RawMessage `json:"key_rotation"`
			} `json:"mcp_identity"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &result))
	require.JSONEq(t, `{"phase":"retired","accept_from":"2020-01-01T00:00:00Z","retire_at":"2021-01-01T00:00:00Z","next_last_seen":"2021-01-02T00:00:00Z"}`, string(result.Data.Identity.Rotation))
	for _, marker := range []string{"private-", "BEGIN PUBLIC KEY", "portal.example.org", "urn:private:orders"} {
		require.NotContains(t, body+f.logs.String(), marker)
	}
	require.Zero(t, f.pinger.calls)
}

func TestMCPIdentityEffectiveAccessHTTP(t *testing.T) {
	f := newAdminFixture(t)
	ctx := context.Background()
	cfg, s := hubSnapshot()
	cfg.MCP.CASBridge.PublicKeyPEM = hubApplicationKey(t)
	var err error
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
