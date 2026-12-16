package adminapi

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	executor "github.com/cuipengdba/agentsql/internal/authorizedexecute"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/parser"
	"github.com/cuipengdba/agentsql/internal/policy"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/cuipengdba/agentsql/internal/store"
)

// A direct review accepts a single simple, schema-qualified PostgreSQL name.
// No search_path inference, SQL generation, quoting or identifier folding.
type accessTableTarget struct {
	Schema string `json:"schema"`
	Table  string `json:"table"`
}

var simpleAccessName = regexp.MustCompile("^[a-z_][a-z0-9_]{0,62}$")

func (target accessTableTarget) valid() bool {
	return simpleAccessName.MatchString(target.Schema) && simpleAccessName.MatchString(target.Table)
}

type agentAccessInventoryPolicy struct {
	ID            string   `json:"id"`
	ObjectType    string   `json:"object_type"`
	ObjectName    string   `json:"object_name"`
	Action        string   `json:"action"`
	RowFilter     bool     `json:"row_filter"`
	ColumnScope   string   `json:"column_scope,omitempty"`
	OutputColumns []string `json:"output_columns,omitempty"`
	BindingStatus string   `json:"binding_status,omitempty"`
}

type agentAccessInventoryMask struct {
	ID     string `json:"id"`
	Schema string `json:"schema"`
	Table  string `json:"table"`
	Column string `json:"column"`
	Method string `json:"method"`
}

type agentAccessAssessment struct {
	Ceiling        model.AgentAccessMode   `json:"ceiling"`
	EffectiveLevel string                  `json:"effective_level"`
	KeyState       string                  `json:"key_state"`
	KeyExpiresAt   *time.Time              `json:"key_expires_at,omitempty"`
	SQLState       string                  `json:"sql_state,omitempty"`
	SQLObjects     []policyPreflightObject `json:"sql_objects,omitempty"`
}

type agentAccessInventory struct {
	TableMatch      *policyPreflightObject       `json:"table_match,omitempty"`
	ReadAt          time.Time                    `json:"read_at"`
	DatasourceID    string                       `json:"datasource_id"`
	Dialect         string                       `json:"dialect"`
	AgentID         string                       `json:"agent_id"`
	ConfiguredLevel string                       `json:"configured_level"`
	Current         agentAccessAssessment        `json:"current"`
	Proposed        *agentAccessAssessment       `json:"proposed,omitempty"`
	Policies        []agentAccessInventoryPolicy `json:"policies"`
	MaskRules       []agentAccessInventoryMask   `json:"mask_rules"`
	Grants          *[]taskReadGrantView         `json:"task_grants,omitempty"`
}

func (handler *Handler) agentEffectiveAccess(writer http.ResponseWriter, request *http.Request) {
	principal, ok := requestPrincipal(request)
	if !ok {
		handler.fail(writer, http.StatusUnauthorized, "unauthorized")
		return
	}
	if !principal.Has(rbac.PermissionStrategyManage) {
		handler.fail(writer, http.StatusForbidden, "forbidden")
		return
	}

	var input struct {
		TableTarget  *accessTableTarget     `json:"table_target,omitempty"`
		DatasourceID string                 `json:"datasource_id"`
		SQL          string                 `json:"sql,omitempty"`
		Ceiling      *model.AgentAccessMode `json:"proposed_ceiling,omitempty"`
	}
	agentID := request.PathValue("id")
	if decodeJSON(writer, request, &input) != nil || !validAccessInventoryID(agentID) ||
		!validAccessInventoryID(input.DatasourceID) || (input.Ceiling != nil && !input.Ceiling.Valid()) ||
		(input.TableTarget != nil && (!input.TableTarget.valid() || input.SQL != "")) ||
		(input.SQL != "" && executor.ValidatePreParse(input.SQL, nil, executor.DefaultLimits) != nil) {
		handler.fail(writer, http.StatusUnprocessableEntity, "invalid effective access request")
		return
	}

	includeGrants := principal.Has(rbac.PermissionQueryExecute)
	ctx := request.Context()
	if input.TableTarget != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
	}
	snapshot, err := handler.deps.Runtime.Store.ReadAgentAccessSnapshot(ctx, agentID, input.DatasourceID, includeGrants)
	switch {
	case input.TableTarget != nil && (ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded)):
		handler.fail(writer, http.StatusGatewayTimeout, "effective access snapshot unavailable")
		return
	case errors.Is(err, store.ErrNotFound):
		handler.notFound(writer)
		return
	case errors.Is(err, store.ErrAgentAccessSnapshotLimit):
		handler.fail(writer, http.StatusUnprocessableEntity, "effective access inventory exceeds the supported size")
		return
	case err != nil:
		handler.internal(writer, err)
		return
	}

	if input.TableTarget != nil && snapshot.Datasource.DBType != "postgres" {
		handler.fail(writer, http.StatusUnprocessableEntity, "table review requires PostgreSQL")
		return
	}
	resolver := policy.NewResolver()
	var ast *model.AST
	if snapshot.Datasource.DBType == "postgres" && input.SQL != "" {
		sqlParser, err := parser.NewParser(model.DBDialect(snapshot.Datasource.DBType))
		if err != nil {
			handler.internal(writer, err)
			return
		}
		ast, err = sqlParser.Parse(input.SQL)
		if err != nil {
			ast = nil
		}
	}
	agent := snapshot.Agent
	result := agentAccessInventory{
		ReadAt: snapshot.ReadAt, DatasourceID: snapshot.Datasource.ID, Dialect: snapshot.Datasource.DBType,
		AgentID: agent.ID, ConfiguredLevel: agent.Level,
		Policies:  make([]agentAccessInventoryPolicy, 0, len(snapshot.Policies)),
		MaskRules: make([]agentAccessInventoryMask, 0, len(snapshot.MaskRules)),
	}
	for _, row := range snapshot.Policies {
		item := agentAccessInventoryPolicy{ID: row.ID, ObjectType: row.ObjectType, ObjectName: row.ObjectName, Action: row.Action, RowFilter: row.RowFilter != nil}
		if row.Columns != nil || row.ObjectType == "column" {
			item.ColumnScope = "configured"
			switch {
			case row.Columns != nil:
				for _, column := range strings.Split(*row.Columns, ",") {
					if column = strings.TrimSpace(column); column != "" {
						item.OutputColumns = append(item.OutputColumns, column)
					}
				}
			case row.RelationBinding != nil:
				for _, column := range row.ColumnPermissions {
					if column.Usage == "output" && column.RelationEnrollmentID == row.RelationBinding.ID {
						item.OutputColumns = append(item.OutputColumns, column.ColumnName)
					}
				}
			}
		}
		if row.RelationBinding != nil {
			item.BindingStatus = row.RelationBinding.Status
		}
		result.Policies = append(result.Policies, item)
	}
	for _, row := range snapshot.MaskRules {
		result.MaskRules = append(result.MaskRules, agentAccessInventoryMask{
			ID: row.ID, Schema: row.SchemaName, Table: row.TableName, Column: row.ColumnName, Method: row.Algo,
		})
	}
	if includeGrants {
		grants := make([]taskReadGrantView, 0, len(snapshot.Grants))
		for _, row := range snapshot.Grants {
			grants = append(grants, taskReadGrantToView(row, ""))
		}
		result.Grants = &grants
	}
	result.Current = evaluateAgentAccess(resolver, snapshot, agent, ast, input.SQL != "")
	if target := input.TableTarget; target != nil {
		// Describe the saved rules even when this identity is paused. The
		// independent key_state and effective_level still apply at runtime.
		decision, resolveErr := resolveInventoryPolicies(resolver, snapshot, result.Current.EffectiveLevel)
		if resolveErr != nil {
			result.TableMatch = &policyPreflightObject{
				Schema: target.Schema, Table: target.Table, State: "runtime_check",
				AllowPolicyIDs: []string{}, DenyPolicyIDs: []string{},
			}
		} else {
			match := inventoryTableMatch(snapshot.Policies, decision, model.ObjectRef{Schema: target.Schema, Table: target.Table})
			result.TableMatch = &match
		}
		if ctx.Err() != nil {
			handler.fail(writer, http.StatusGatewayTimeout, "effective access snapshot unavailable")
			return
		}
	}
	if input.Ceiling != nil {
		agent.AccessCeiling = *input.Ceiling
		proposed := evaluateAgentAccess(resolver, snapshot, agent, ast, input.SQL != "")
		result.Proposed = &proposed
	}

	writer.Header().Set("Cache-Control", "no-store")
	handler.ok(writer, result)
}

func validAccessInventoryID(id string) bool {
	return id != "" && len(id) <= 128 && strings.TrimSpace(id) == id
}

func resolveInventoryPolicies(resolver *policy.Resolver, snapshot store.AgentAccessSnapshot, level string) (*model.PolicyDecision, error) {
	if snapshot.Datasource.DBType == "postgres" {
		return resolver.ResolveWithPostgresRowPolicies(snapshot.Policies, level)
	}
	return resolver.Resolve(snapshot.Policies, level)
}

func evaluateAgentAccess(resolver *policy.Resolver, snapshot store.AgentAccessSnapshot, agent model.Agent, ast *model.AST, inspectSQL bool) agentAccessAssessment {
	agent = agent.WithAccessCeiling()
	view := agentAccessAssessment{
		Ceiling: agent.AccessCeiling, EffectiveLevel: agent.Level, KeyState: "conditions_met",
		KeyExpiresAt: agent.ExpiresAt,
	}
	if expiry := agent.Credential.ExpiresAt; expiry != nil && (view.KeyExpiresAt == nil || expiry.Before(*view.KeyExpiresAt)) {
		view.KeyExpiresAt = expiry
	}
	switch {
	case agent.AccessCeiling != "" && agent.AccessCeiling != model.AgentAccessPolicy && agent.AccessCeiling != model.AgentAccessReadOnly:
		view.KeyState = "workspace_paused"
	case agent.Status != "active":
		view.KeyState = "agent_unavailable"
	case agent.Credential.RevokedAt != nil:
		view.KeyState = "revoked"
	case view.KeyExpiresAt != nil && !snapshot.ReadAt.Before(*view.KeyExpiresAt):
		view.KeyState = "expired"
	}
	if !inspectSQL {
		return view
	}
	if view.KeyState != "conditions_met" {
		view.SQLState = "identity_blocked"
		return view
	}
	view.SQLState = "runtime_check"
	if snapshot.Datasource.DBType != "postgres" {
		return view
	}
	if ast == nil || ast.IsMulti {
		view.SQLState = "invalid_statement"
		return view
	}
	if ast.StmtType != model.StmtType("SELECT") {
		if agent.AccessCeiling == model.AgentAccessReadOnly {
			view.SQLState = "ceiling_blocked"
		}
		return view
	}
	if len(ast.Tables) == 0 || executor.NewBudget(executor.DefaultLimits).ChargeAST(ast) != nil {
		return view
	}
	for _, ref := range ast.Tables {
		// An unqualified name needs live resolution through the database's search path.
		if ref.Schema == "" {
			return view
		}
	}
	decision, err := resolveInventoryPolicies(resolver, snapshot, agent.Level)
	if err != nil {
		return view
	}

	view.SQLState = "table_candidate"
	for _, ref := range ast.Tables {
		object := inventoryTableMatch(snapshot.Policies, decision, ref)
		if object.State != "candidate" {
			// SQL previews historically fold missing grants into the deny state.
			object.State = "deny"
			view.SQLState = "table_blocked"
		}
		view.SQLObjects = append(view.SQLObjects, object)
	}
	return view
}

func inventoryTableMatch(rows []model.Policy, decision *model.PolicyDecision, ref model.ObjectRef) policyPreflightObject {
	object := policyPreflightObject{Schema: ref.Schema, Table: ref.Table, State: "candidate", AllowPolicyIDs: []string{}, DenyPolicyIDs: []string{}}
	for _, row := range rows {
		switch row.ObjectType {
		case "database", "schema", "table":
		default:
			continue
		}
		if !policy.MatchesAnyTable([]string{row.ObjectName}, ref) {
			continue
		}
		if row.Action == "deny" {
			object.DenyPolicyIDs = append(object.DenyPolicyIDs, row.ID)
		} else if row.Action == "allow" {
			object.AllowPolicyIDs = append(object.AllowPolicyIDs, row.ID)
		}
	}
	switch {
	case policy.MatchesAnyTable(decision.DeniedTables, ref):
		object.State = "deny"
	case !policy.MatchesAnyTable(decision.AllowedTables, ref):
		object.State = "no_allow"
	}
	return object
}
