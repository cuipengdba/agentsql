package adminapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cuipengdba/agentsql/internal/config"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/cuipengdba/agentsql/internal/store"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

const comparisonTestFilter = `mcp_scope_v1:{"tenant_column":"tenant_id","tenant_value":"PRIVATE_TENANT","owner_column":"staff_id","roles":[{"role_id":"sales","scope":"self"},{"role_id":"manager","scope":"fixed","column":"region","value":"PRIVATE_REGION"},{"role_id":"alias","scope":"self"},{"role_id":"same-owner","scope":"fixed","column":"staff_id","value":"P"}],"users":[]}`

func TestMCPComparisonBothEngines(t *testing.T) {
	for _, engine := range []string{"postgres", "mysql"} {
		t.Run(engine, func(t *testing.T) {
			cfg, s := hubSnapshot()
			b := &cfg.MCP.CASBridge
			s.Policies[0].RowFilter = stringPointerAdmin(comparisonTestFilter)
			b.GroupRoleMap = map[string][]string{"sales": {"sales"}, "east": {"manager"}, "multi": {"sales", "alias"}, "collision": {"same-owner"}, "parent": {"inherited"}, "other": {"unmapped"}, "admin": {"admin"}}
			roles := []model.Role{}
			for _, id := range []string{"sales", "manager", "alias", "unmapped", "inherited", "same-owner", "admin"} {
				r := model.Role{ID: id, TenantID: b.TenantID, Permissions: []string{rbac.PermissionQueryExecute}}
				if id == "admin" {
					r.Permissions = append(r.Permissions, rbac.PermissionRoleManage)
				}
				if id == "inherited" {
					r.ParentIDs = []string{"sales"}
				}
				roles = append(roles, r)
			}
			if engine == "mysql" {
				s.Datasource.DBType = "mysql"
				s.Policies[0].ObjectName = "orders"
				cfg.ColumnAuthorization.MySQLSingleTableEnabled = true
				cfg.ColumnAuthorization.MySQLMetadataAccounts = map[string]config.MySQLMetadataAccount{s.Datasource.ID: {Username: "sample", PasswordEnv: "UNRESOLVED_TEST_METADATA_PASSWORD"}}
			}
			leases := 0
			inspect := func(_ context.Context, _ model.Datasource, _ model.Policy, required map[string][]string) (func() error, error) {
				require.Contains(t, required, "region")
				require.Contains(t, required, "staff_id")
				require.Zero(t, leases)
				leases++
				return func() error { leases--; return nil }, nil
			}
			check := func(groups ...string) comparisonEvidence {
				t.Helper()
				e := compareMCPService(context.Background(), Deps{Config: cfg}, *b, s, roles, groups, inspect)
				require.Zero(t, leases)
				return e
			}
			self := check("sales")
			region := check("east")
			require.Equal(t, "conditional", self.view.State, self.view.Issues)
			require.Equal(t, "self", self.view.Scope)
			require.Equal(t, "fixed", region.view.Scope)
			require.Equal(t, []string{"id"}, self.view.Outputs)
			require.Equal(t, []string{"region", "staff_id", "tenant_id"}, self.view.References)
			same := compareMCPProjections(self, check("multi"))
			require.Equal(t, "same", same.RowChange)
			require.Contains(t, same.Reasons, "same_employee_assumption")
			changed := compareMCPProjections(self, region)
			require.Equal(t, "review", changed.RowChange)
			require.Equal(t, "same", changed.OutputChange)
			require.Contains(t, changed.Reasons, "different_predicate")
			raw, err := json.Marshal(changed)
			require.NoError(t, err)
			for _, secret := range []string{"PRIVATE_TENANT", "PRIVATE_REGION", "synthetic-hash", "portal.example.org", "mcp_scope_v1"} {
				require.NotContains(t, string(raw), secret)
			}
			require.Equal(t, "same", compareMCPProjections(region, check("east")).RowChange)
			require.Equal(t, "self", check("parent").view.Scope)
			require.Contains(t, check("parent").view.Issues, "partial_mapping")
			require.Contains(t, check("east", "sales").view.Issues, "scope_conflict")
			require.Contains(t, check("collision", "sales").view.Issues, "employee_dependent")
			require.Equal(t, "blocked", compareMCPProjections(self, check("east", "sales")).OutputChange)
			require.Contains(t, check("admin").view.Issues, "role_unavailable")
			require.Contains(t, check("sales", "missing").view.Issues, "group_unmapped")
			require.Contains(t, check("other").view.Issues, "scope_unmapped")
			require.Equal(t, "wider", compareMCPProjections(check("missing"), self).RowChange)
			require.Equal(t, "narrower", compareMCPProjections(self, check("other")).RowChange)
			// Identical column names with a changed binding do not prove containment.
			other := check("sales")
			other.fingerprint += "changed"
			require.Equal(t, "review", compareMCPProjections(self, other).OutputChange)
			other = check("sales")
			other.tenant.Value = "OTHER"
			require.Contains(t, compareMCPProjections(self, other).Reasons, "different_tenant_scope")
			other = check("sales")
			other.columns["id"] = comparisonColumn{1, "replaced"}
			require.Equal(t, "review", compareMCPProjections(self, other).RowChange)
			grant := &s.Policies[1]
			extra := grant.ColumnPermissions[3]
			extra.Usage = "output"
			grant.ColumnPermissions = append(grant.ColumnPermissions, extra)
			both := check("sales")
			up, down := compareMCPProjections(self, both), compareMCPProjections(both, self)
			require.Equal(t, "wider", up.OutputChange)
			require.Equal(t, []string{"region"}, up.AddedOutputs)
			require.Equal(t, "narrower", down.OutputChange)
			require.Equal(t, []string{"region"}, down.RemovedOutputs)
			grant.ColumnPermissions = grant.ColumnPermissions[1:]
			require.Equal(t, "mixed", compareMCPProjections(self, check("sales")).OutputChange)
			offline := compareMCPService(context.Background(), Deps{Config: cfg}, *b, s, roles, []string{"sales"},
				func(context.Context, model.Datasource, model.Policy, map[string][]string) (func() error, error) {
					return func() error { return errors.New("internal details") }, nil
				})
			require.Contains(t, offline.view.Issues, "catalog_unavailable")
			require.Empty(t, offline.view.Outputs)
			b.Enabled = false
			require.Contains(t, check("sales").view.Issues, "service_unavailable")
		})
	}
}

func TestMCPComparisonStrictInput(t *testing.T) {
	const good = `{"datasource_id":"ds","other_agent_id":"b","groups":["sales","east"],"other_groups":["sales"]}`
	var in mcpComparisonInput
	require.NoError(t, json.Unmarshal([]byte(good), &in))
	require.Equal(t, []string{"east", "sales"}, in.Groups)
	for _, extra := range []string{`"groups":[]`, `"Groups":["other"]`, `"sql":"SELECT 1"`, `"tenant_id":"other"`, `"review":null`, `"review":{"digest":"x","digest":"y"}`} {
		require.Error(t, json.Unmarshal([]byte(strings.TrimSuffix(good, "}")+","+extra+"}"), &in))
	}
	for _, bad := range []string{`null`, `[]`, `["a","a"]`, `[" spaces"]`, `[""]`, `["x",null]`, `["` + strings.Repeat("a", 129) + `"]`} {
		require.Error(t, json.Unmarshal([]byte(strings.Replace(good, `["sales","east"]`, bad, 1)), &in))
	}
}

func TestMCPComparisonHTTPReadOnlyReview(t *testing.T) {
	f := newAdminFixture(t)
	ctx := context.Background()
	cfg, _ := hubSnapshot()
	a := cfg.MCP.CASBridge
	a.PublicKeyPEM = hubApplicationKey(t)
	a.GroupRoleMap = map[string][]string{"sales": {"private-role"}}
	b := a
	b.AgentID, b.ClientID, b.PublicKeyPEM = "second", "private-service", hubApplicationKey(t)
	cfg.MCP.CASBridge = config.MCPCASBridgeConfig{}
	cfg.MCP.CASBridges = []config.MCPCASBridgeConfig{b, a}
	_, hash, err := store.GenerateAPIKey()
	require.NoError(t, err)
	_, err = f.store.Agents().Create(ctx, model.Agent{ID: b.AgentID, Name: "Support", Status: "active", APIKeyHash: hash, Level: "readonly"})
	require.NoError(t, err)
	reset := func() {
		t.Helper()
		h, err := NewHandler(Deps{Runtime: f.runtime, Config: cfg, AdminPassword: "password", TokenKey: DeriveTokenKey([]byte(adminTestSecret)), DatasourcePinger: f.pinger}, zerolog.New(f.logs))
		require.NoError(t, err)
		f.handler = h
	}
	reset()
	const endpoint = "/api/v1/agents/agent-1/mcp-comparison"
	const input = `{"datasource_id":"ds-1","other_agent_id":"second","groups":["sales"],"other_groups":["sales"]}`
	limited := taskGrantTestToken(t, f, rbac.DefaultTenantID, "comparison-operator", []string{rbac.PermissionDatasourceManage, rbac.PermissionStrategyManage})
	all := []string{rbac.PermissionRoleManage, rbac.PermissionUserManage, rbac.PermissionDatasourceManage, rbac.PermissionStrategyManage}
	foreign := taskGrantTestToken(t, f, "other-comparison-tenant", "comparison-foreign", all)
	another := taskGrantTestToken(t, f, rbac.DefaultTenantID, "comparison-admin", all)
	before, err := f.store.AuditLogs().Page(ctx, 1, 1)
	require.NoError(t, err)
	request := func(method, path, actor, body string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", actor)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		f.handler.ServeHTTP(rec, req)
		require.Equal(t, want, rec.Code)
		if want == 200 {
			require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
		}
		for _, secret := range []string{"private-", "BEGIN PUBLIC KEY", "database-password", "portal.example.org", f.agentKey, f.agent.APIKeyHash, hash} {
			require.NotContains(t, rec.Body.String()+f.logs.String(), secret)
		}
		return rec.Body.String()
	}
	var opts struct {
		Data mcpComparisonOptionsResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal([]byte(request("GET", endpoint+"-options", f.adminToken, "", 200)), &opts))
	require.Len(t, opts.Data.Services, 2)
	require.Equal(t, a.AgentID, opts.Data.Services[0].AgentID)
	require.Equal(t, []string{"sales"}, opts.Data.Services[1].Groups)
	request("GET", endpoint+"-options", limited, "", 403)
	request("GET", endpoint+"-options", foreign, "", 404)
	request("POST", endpoint, limited, input, 403)
	request("POST", endpoint, foreign, input, 404)
	request("POST", endpoint, f.adminToken, strings.Replace(input, "second", "agent-1", 1), 400)
	request("POST", endpoint, f.adminToken, strings.Replace(input, "ds-1", "other", 1), 404)
	request("POST", endpoint, f.adminToken, strings.Replace(input, "second", "missing", 1), 404)
	request("POST", endpoint+"?other=true", f.adminToken, input, 400)
	var result struct {
		Data mcpComparisonResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal([]byte(request("POST", endpoint, f.adminToken, input, 200)), &result))
	require.Equal(t, "blocked", result.Data.RowChange)
	require.Contains(t, result.Data.Left.Issues, "service_unavailable")
	require.Contains(t, result.Data.Right.Issues, "policy_unavailable")
	review := result.Data.Review
	require.Len(t, review.Digest, 64)
	withProof := func(r mcpComparisonReview) string {
		bytes, err := json.Marshal(r)
		require.NoError(t, err)
		return strings.TrimSuffix(input, "}") + `,"review":` + string(bytes) + "}"
	}
	checked := withProof(review)
	require.NoError(t, json.Unmarshal([]byte(request("POST", endpoint, f.adminToken, checked, 200)), &result))
	require.Equal(t, review, result.Data.Review)
	request("POST", endpoint, another, checked, 409)
	request("POST", endpoint, f.adminToken, strings.Replace(checked, "sales", "other", 1), 409)
	expired := review
	expired.ExpiresAt = time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)
	request("POST", endpoint, f.adminToken, withProof(expired), 409)
	after, err := f.store.AuditLogs().Page(ctx, 1, 1)
	require.NoError(t, err)
	require.Equal(t, before.Total, after.Total)
	require.Zero(t, f.pinger.calls)
	cfg.MCP.CASBridges[0].PublicKeyPEM = hubApplicationKey(t)
	reset()
	request("POST", endpoint, f.adminToken, checked, 409)
	cfg.MCP.CASBridges[0].PublicKeyPEM = b.PublicKeyPEM
	reset()
	request("POST", endpoint, f.adminToken, checked, 200)
	_, err = f.store.RBAC().CreateRole(ctx, model.Role{ID: "private-role", Name: "private-role", TenantID: a.TenantID, Permissions: []string{rbac.PermissionQueryExecute}})
	require.NoError(t, err)
	request("POST", endpoint, f.adminToken, checked, 409)
}
