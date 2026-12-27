package adminapi

import (
	"net/url"
	"regexp"

	"github.com/cuipengdba/agentsql/internal/config"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/policy"
	"github.com/cuipengdba/agentsql/internal/rowfilter"
	"github.com/cuipengdba/agentsql/internal/store"
)

// Only fixed codes leave the diagnostic. Do not include configuration values,
// identity attributes, policy expressions or errors from the underlying checks.
type mcpIdentityView struct {
	Mode   string             `json:"mode"`
	Checks []mcpIdentityCheck `json:"checks"`
}

type mcpIdentityCheck struct {
	Code  string `json:"code"`
	State string `json:"state"`
}

func identityCheck(code string, applicable, ok bool) mcpIdentityCheck {
	state := "blocked"
	if !applicable {
		state = "not_applicable"
	} else if ok {
		state = "pass"
	}
	return mcpIdentityCheck{Code: code, State: state}
}

// The reference adapter in examples/mcp/hub.mjs accepts only these IDs.
var hubBindingID = regexp.MustCompile(`^[A-Za-z0-9_.:@-]{1,128}$`)

// inspectMCPIdentity describes the Hub mode for the current Agent, independently
// of any proposed ceiling. A passing configuration still needs a real user,
// live authorization and a query against the enrolled database.
func inspectMCPIdentity(cfg config.Config, issuer *DelegationJWT, tenant string, s store.AgentAccessSnapshot, current agentAccessAssessment) *mcpIdentityView {
	if cfg.DemoEnabled() {
		return nil
	}
	a, ds := s.Agent, s.Datasource
	mcp := cfg.EffectiveMCP()
	cas, jwt := mcp.CASBridge, mcp.Delegation.JWT
	agentOK := a.TenantID == tenant && hubBindingID.MatchString(tenant) && hubBindingID.MatchString(a.ID) &&
		current.KeyState == "conditions_met" && current.EffectiveLevel == "readonly" && a.APIKeyHash != "" && a.TaskGrantID == ""
	sourceOK := ds.TenantID == tenant && hubBindingID.MatchString(ds.ID) && (ds.DBType == "postgres" || ds.DBType == "mysql")
	human := cfg.Server.ConsoleEnabled && mcp.Delegation.RequireHumanToken
	signed := jwt.Enabled && issuer != nil && issuer.issuer == jwt.Issuer && issuer.audience() == jwt.Audience && jwt.Audience != ""
	// A reserved Agent never falls back to ordinary delegation, including
	// when the operator selects another data source.
	reserved := cas.Enabled && cas.AgentID == a.ID
	bridge := reserved && cas.TenantID == tenant && a.TenantID == tenant
	binding := bridge && cas.DatasourceID == ds.ID && ds.TenantID == tenant && cas.Audience != "" && len(cas.GroupRoleMap) > 0
	exchange := bridge && cas.ExchangeAudience != ""
	mode := "unavailable"
	switch {
	case exchange:
		mode = "exchange"
		signed = signed && cas.Audience == jwt.Audience
	case bridge:
		mode = "direct"
	case !reserved && human && signed:
		mode = "delegation"
	}
	var columnGrant, rowScope bool
	if sourceOK && a.TenantID == tenant {
		columnGrant, rowScope = mcpIdentityPolicies(cfg.ColumnAuthorization, s, reserved)
	}
	return &mcpIdentityView{Mode: mode, Checks: []mcpIdentityCheck{
		identityCheck("agent", true, agentOK),
		identityCheck("datasource", true, sourceOK),
		identityCheck("human_token", true, human),
		identityCheck("cas_binding", reserved, binding),
		identityCheck("jwt", !reserved || exchange, signed),
		identityCheck("column_grant", true, columnGrant),
		identityCheck("row_scope", true, rowScope),
		identityCheck("exchange_audience", exchange, exchange && hubExchangePath(cas.ExchangeAudience)),
	}}
}

// The adapter constructs the proof audience from its own HTTPS origin. The
// gateway can only check the fixed path, not the origin used by the adapter.
func hubExchangePath(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Hostname() != "" && raw == "https://"+u.Host+"/api/v1/auth/cas-exchange"
}

// Reuse the non-I/O portion of the single-table migration review. This
// checks the same object, enrolled permissions and all scope references
// without running the live catalog verification or loading a directory.
func mcpIdentityPolicies(cfg config.ColumnAuthorizationConfig, s store.AgentAccessSnapshot, reserved bool) (columnGrant, rowScope bool) {
	mysql := s.Datasource.DBType == "mysql"
	if (reserved || mysql) && len(s.Policies) != 2 {
		return false, false
	}
	var table model.Policy
	for _, p := range s.Policies {
		if p.TenantID != s.Agent.TenantID || p.AgentID != s.Agent.ID || p.DatasourceID != s.Datasource.ID || p.ID == "" || p.Revision <= 0 {
			return false, false
		}
		if rowfilter.IsMCPScope(p.RowFilter) {
			if table.ID != "" {
				return false, false
			}
			table = p
		}
	}
	if table.ID == "" {
		return false, false
	}
	scope, err := rowfilter.ParseMCPScope(*table.RowFilter)
	if err != nil {
		return false, false
	}
	var review migrationResult
	grant, _ := review.reviewTable(store.MCPScopeSnapshot{
		Current: table, Policies: s.Policies, Datasource: s.Datasource,
	}, *table.RowFilter, scope)
	if len(review.Issues) != 0 {
		return false, false
	}
	rowScope = len(scope.Roles) > 0 && (!reserved || len(scope.Users) == 0)
	if !reserved && len(scope.Users) == 0 {
		for _, role := range scope.Roles {
			if role.Scope == "self" {
				rowScope = false
			}
		}
	}
	b := grant.RelationBinding
	if !cfg.Enabled || cfg.DryRun || grant.ID == "" || b == nil || b.ID == "" ||
		b.StableObjectID == nil || *b.StableObjectID == "" || b.CatalogFingerprint == nil || *b.CatalogFingerprint == "" {
		return false, rowScope
	}
	if mysql {
		_, configured := cfg.MySQLMetadataAccounts[s.Datasource.ID]
		if !cfg.MySQLSingleTableEnabled || !configured {
			return false, rowScope
		}
	}
	// Validate the full set, including any additional PostgreSQL static
	// predicate on this same table. The MySQL name was checked by reviewTable.
	resolve := policy.NewResolver().ResolveWithPostgresRowPolicies
	if mysql {
		resolve = policy.NewResolver().ResolveWithMySQLRowPolicies
	}
	_, err = resolve(s.Policies, "readonly")
	return err == nil, rowScope
}
