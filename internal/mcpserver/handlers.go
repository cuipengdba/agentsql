package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	executor "github.com/cuipengdba/agentsql/internal/authorizedexecute"
	"github.com/cuipengdba/agentsql/internal/bootstrap"
	"github.com/cuipengdba/agentsql/internal/mask"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/parser"
	"github.com/cuipengdba/agentsql/internal/pipeline"
	"github.com/cuipengdba/agentsql/internal/policy"
	"github.com/cuipengdba/agentsql/internal/rowfilter"
	"github.com/cuipengdba/agentsql/internal/store"
	"github.com/rs/zerolog"
)

const schemaRowLimit = 10_000

type ToolResponse struct {
	Decision              string `json:"decision"`
	ErrorCode             string `json:"error_code,omitempty"`
	ErrorStage            string `json:"error_stage,omitempty"`
	Reason                string `json:"reason"`
	Suggestion            string `json:"suggestion"`
	RetrySameRequest      *bool  `json:"retry_same_request,omitempty"`
	NewTransactionAllowed *bool  `json:"new_transaction_allowed,omitempty"`
	TxEffect              string `json:"tx_effect,omitempty"`
	DBOutcome             string `json:"db_outcome,omitempty"`
	AuditDurability       string `json:"audit_durability,omitempty"`
	ConnectionDisposition string `json:"connection_disposition,omitempty"`
	TerminalEventDigest   string `json:"terminal_event_digest,omitempty"`
	Data                  any    `json:"data,omitempty"`
}

type publicDatasource struct {
	ID      string                  `json:"id"`
	Name    string                  `json:"name"`
	DBType  string                  `json:"db_type"`
	Support model.DatasourceSupport `json:"support"`
}

type publicSchemaColumn struct {
	Schema   string `json:"schema"`
	Table    string `json:"table"`
	Column   string `json:"column"`
	DataType string `json:"data_type,omitempty"`
}

type pipelineData struct {
	PreviewCache       *model.PreviewCacheInfo `json:"preview_cache,omitempty"`
	Result             *model.QueryResult      `json:"result,omitempty"`
	NullBitmap         []byte                  `json:"null_bitmap,omitempty"`
	ExactNumericBitmap []byte                  `json:"exact_numeric_bitmap,omitempty"`
	Hits               []model.RuleHit         `json:"hits,omitempty"`
	EstScanRows        int64                   `json:"est_scan_rows,omitempty"`
	ApprovalID         string                  `json:"approval_id,omitempty"`
	AuditID            int64                   `json:"audit_id,omitempty"`
	AuditReference     int64                   `json:"audit_reference,omitempty,string"`
	Redact             mask.RedactReport       `json:"redact,omitempty"`
	Status             string                  `json:"status,omitempty"`
}

type approvalData struct {
	ID               string     `json:"id"`
	Status           string     `json:"status"`
	Approver         *string    `json:"approver,omitempty"`
	DecidedAt        *time.Time `json:"decided_at,omitempty"`
	ExpiresAt        *time.Time `json:"expires_at,omitempty"`
	ExecutionAuditID *int64     `json:"execution_audit_id,omitempty"`
	OutcomeCode      *string    `json:"outcome_code,omitempty"`
}

type toolHandlers struct {
	runtime           *bootstrap.Runtime
	agent             model.Agent
	apiKey            string
	logger            zerolog.Logger
	schemaFor         func(context.Context, model.Datasource, []executor.TableRef) ([]executor.SchemaColumn, error)
	mongoFind         func(context.Context, model.Datasource, executor.MongoFindRequest) (model.QueryResult, error)
	mongoRedactor     func(context.Context, string) (mask.Redactor, error)
	keyRead           func(context.Context, model.Datasource, executor.RedisReadRequest) (model.QueryResult, error)
	hashRead          func(context.Context, model.Datasource, executor.RedisHashReadRequest) (model.QueryResult, error)
	keyRedactor       func(context.Context, string) (mask.Redactor, error)
	keyAuditIdentity  func(string, int, string) (string, error)
	analyticsRead     func(context.Context, model.Datasource, executor.ClickHouseReadRequest) (model.QueryResult, error)
	analyticsRedactor func(context.Context, string) (mask.Redactor, error)
	vectorSearch      func(context.Context, model.Datasource, executor.MilvusSearchRequest) (model.QueryResult, error)
	vectorRedactor    func(context.Context, string) (mask.Redactor, error)
}

func (handlers *toolHandlers) listDatasources(ctx context.Context) ToolResponse {
	allowed, response := handlers.authorizedDatasources(ctx)
	if response != nil {
		return *response
	}
	data := make([]publicDatasource, 0, len(allowed))
	for _, datasource := range allowed {
		support, ok := model.SupportFor(datasource.DBType)
		if !ok {
			return handlers.internalError("list_datasources", errors.New("datasource support registry is unavailable"))
		}
		data = append(data, publicDatasource{ID: datasource.ID, Name: datasource.Name, DBType: datasource.DBType, Support: support})
	}
	return allowToolResponse("已返回当前 Agent 获授权的数据源", data)
}

func (handlers *toolHandlers) listSchema(
	ctx context.Context,
	datasourceID string,
	table string,
) ToolResponse {
	datasource, response := handlers.authorizedDatasource(ctx, datasourceID)
	if response != nil {
		return *response
	}
	tables, err := parseSchemaTable(table)
	if err != nil {
		return denyToolResponse("table 必须是安全的表名或 schema.table", "请仅使用字母、数字、下划线和一个可选的点")
	}
	storedPolicies, err := handlers.runtime.Store.Policies().ListByAgentAndDatasource(
		ctx,
		handlers.agent.ID,
		datasource.ID,
	)
	if err != nil {
		return handlers.internalError("list_schema", err)
	}
	rowFiltered := false
	for _, stored := range storedPolicies {
		if rowfilter.IsMCPScope(stored.RowFilter) {
			return handlers.auditDatasourcePreflightDenial(ctx, datasource.ID, "list_schema", denyToolResponse("MCP row scope requires query", "Use an authorized single-table SELECT"))
		}
		if stored.RowFilter != nil {
			rowFiltered = true
		}
	}
	if rowFiltered && !handlers.runtime.Pipeline.PostgresColumnAuthorizationEnabled(datasource) {
		return handlers.internalError("list_schema", fmt.Errorf("row-filtered schema requires active PostgreSQL B2"))
	}
	var decision *model.PolicyDecision
	if rowFiltered && datasource.DBType == "postgres" {
		decision, err = policy.NewResolver().ResolveWithPostgresRowPolicies(storedPolicies, handlers.agent.Level)
	} else {
		decision, err = policy.NewResolver().Resolve(storedPolicies, handlers.agent.Level)
	}
	if err != nil {
		return handlers.internalError("list_schema", err)
	}
	columns, err := handlers.listSchemaColumns(ctx, datasource, tables)
	if err != nil {
		var databaseError *executor.DBError
		if errors.As(err, &databaseError) {
			return databaseErrorToolResponse(databaseError)
		}
		return handlers.internalError("list_schema", err)
	}
	policyColumns := make([]policy.SchemaColumn, len(columns))
	columnTypes := make(map[[3]string]string, len(columns))
	for index, column := range columns {
		policyColumns[index] = policy.SchemaColumn{Schema: column.Schema, Table: column.Table, Column: column.Column}
		columnTypes[[3]string{column.Schema, column.Table, column.Column}] = column.DataType
	}
	filtered, err := policy.FilterColumnsForSchema(policyColumns, decision)
	if err != nil {
		return handlers.internalError("list_schema", err)
	}
	if rowFiltered {
		filtered, err = handlers.proveRowFilteredSchema(ctx, datasource, filtered, storedPolicies,
			func(probeContext context.Context, sql string) ToolResponse {
				return handlers.process(probeContext, pipeline.Request{
					APIKey: handlers.apiKey, DatasourceID: datasource.ID, SQL: sql, MCPTool: "list_schema",
				})
			})
		if err != nil {
			return handlers.internalError("list_schema", err)
		}
	}
	data := make([]publicSchemaColumn, 0, len(filtered))
	binding, scoped := sqlbotScope(ctx)
	managedVisible := map[string]bool{}
	for _, column := range filtered {
		managedSchema := strings.EqualFold(column.Schema, "agentsql_files")
		managedName := strings.HasPrefix(strings.ToLower(column.Table), "agentsql_file_")
		if managedSchema || managedName {
			if column.Schema != "agentsql_files" || !managedName || !scoped || binding.SchemaName != "agentsql_files" {
				continue
			}
			visible, checked := managedVisible[column.Table]
			if !checked {
				tenantCtx, err := store.WithTenant(ctx, binding.TenantID)
				if err != nil {
					return handlers.internalError("list_schema", err)
				}
				visible, err = handlers.runtime.Store.ManagedFileImports().PublishedTableOwner(tenantCtx,
					binding.ID, datasource.ID, handlers.agent.ID, binding.AgentSQLUserID, column.Table)
				if err != nil {
					return handlers.internalError("list_schema", err)
				}
				managedVisible[column.Table] = visible
			}
			if !visible {
				continue
			}
		}
		if scoped && column.Schema != binding.SchemaName {
			continue
		}
		data = append(data, publicSchemaColumn{
			Schema:   column.Schema,
			Table:    column.Table,
			Column:   column.Column,
			DataType: columnTypes[[3]string{column.Schema, column.Table, column.Column}],
		})
	}
	return allowToolResponse("已按 Agent 的表级和列级权限裁剪结构", data)
}

// Row-filtered metadata is released only after the same active B2 query path
// proves each output column and every predicate reference. The probe selects
// zero rows, and its audit must be durable before a column name is returned.
// This narrow mode exposes only the one exact relation supported by the row
// compiler; additional relations fail closed rather than using coarse ACLs.
func (handlers *toolHandlers) proveRowFilteredSchema(
	ctx context.Context, datasource model.Datasource, columns []policy.SchemaColumn, stored []model.Policy,
	probe func(context.Context, string) ToolResponse,
) ([]policy.SchemaColumn, error) {
	if datasource.DBType != "postgres" || probe == nil {
		return nil, fmt.Errorf("row-filtered schema requires PostgreSQL B2")
	}
	relation := ""
	predicateColumn := ""
	for _, item := range stored {
		if item.RowFilter == nil {
			continue
		}
		if relation != "" && relation != item.ObjectName {
			return nil, fmt.Errorf("row-filtered schema has multiple relations")
		}
		relation = item.ObjectName
		if predicateColumn == "" {
			var err error
			predicateColumn, err = rowfilter.ProbeColumn(*item.RowFilter)
			if err != nil {
				return nil, fmt.Errorf("row-filtered schema has invalid predicate")
			}
		}
	}
	parts := strings.Split(relation, ".")
	if len(parts) != 2 || !validSchemaIdentifier(parts[0]) || !validSchemaIdentifier(parts[1]) || predicateColumn == "" {
		return nil, fmt.Errorf("row-filtered schema has invalid relation")
	}
	const maxProbes = 256
	proved := make([]policy.SchemaColumn, 0, len(columns))
	probes := 0
	quotedPredicate := `"` + strings.ReplaceAll(predicateColumn, `"`, `""`) + `"`
	for _, column := range columns {
		if column.Schema+"."+column.Table != relation {
			continue
		}
		probes++
		if probes > maxProbes {
			return nil, fmt.Errorf("row-filtered schema exceeds bounded column probe count")
		}
		if column.Column == "" || strings.ContainsRune(column.Column, 0) {
			return nil, fmt.Errorf("row-filtered schema has invalid column")
		}
		quotedColumn := `"` + strings.ReplaceAll(column.Column, `"`, `""`) + `"`
		sql := fmt.Sprintf("SELECT %s FROM \"%s\".\"%s\" WHERE %s IS NULL AND %s IS NOT NULL LIMIT 1",
			quotedColumn, parts[0], parts[1], quotedPredicate, quotedPredicate)
		response := probe(ctx, sql)
		if response.Decision == string(model.DecisionDeny) &&
			response.ErrorCode == string(executor.ReasonColumnGrantMissing) {
			continue
		}
		data, ok := response.Data.(pipelineData)
		if response.Decision != string(model.DecisionAllow) || !ok || data.AuditID <= 0 ||
			data.Result == nil || len(data.Result.Rows) != 0 ||
			len(data.Result.Columns) != 1 || data.Result.Columns[0] != column.Column {
			columnCount, rowCount := 0, 0
			if data.Result != nil {
				columnCount, rowCount = len(data.Result.Columns), len(data.Result.Rows)
			}
			return nil, fmt.Errorf("row-filtered schema B2 column proof failed: decision=%s code=%s audit=%t columns=%d rows=%d",
				response.Decision, response.ErrorCode, data.AuditID > 0, columnCount, rowCount)
		}
		proved = append(proved, column)
	}
	current, err := handlers.runtime.Store.Policies().ListByAgentAndDatasource(ctx, handlers.agent.ID, datasource.ID)
	if err != nil || !reflect.DeepEqual(stored, current) {
		return nil, fmt.Errorf("row-filtered schema policy changed during proof")
	}
	if _, response := handlers.authorizedDatasource(ctx, datasource.ID); response != nil {
		return nil, fmt.Errorf("row-filtered schema authorization changed during proof")
	}
	return proved, nil
}

func (handlers *toolHandlers) listSchemaColumns(
	ctx context.Context,
	datasource model.Datasource,
	tables []executor.TableRef,
) ([]executor.SchemaColumn, error) {
	if handlers.schemaFor != nil {
		return handlers.schemaFor(ctx, datasource, tables)
	}
	return handlers.runtime.ListDatasourceSchema(ctx, datasource, tables)
}

func parseSchemaTable(value string) ([]executor.TableRef, error) {
	if value == "" {
		return nil, nil
	}
	parts := strings.Split(value, ".")
	if len(parts) == 1 && validSchemaIdentifier(parts[0]) {
		return []executor.TableRef{{Table: parts[0]}}, nil
	}
	if len(parts) == 2 && validSchemaIdentifier(parts[0]) && validSchemaIdentifier(parts[1]) {
		return []executor.TableRef{{Schema: parts[0], Table: parts[1]}}, nil
	}
	return nil, fmt.Errorf("invalid table identity")
}

func validSchemaIdentifier(value string) bool {
	if value == "" {
		return false
	}
	for index, character := range value {
		if character == '_' || character >= 'A' && character <= 'Z' || character >= 'a' && character <= 'z' ||
			index > 0 && character >= '0' && character <= '9' {
			continue
		}
		return false
	}
	return true
}

func (handlers *toolHandlers) explainQuery(
	ctx context.Context,
	datasourceID string,
	sql string,
) ToolResponse {
	if strings.TrimSpace(sql) == "" {
		return errorToolResponse("sql 不能为空", "请提供一条需要评估的 SQL")
	}
	return handlers.process(ctx, pipeline.Request{
		APIKey: handlers.apiKey, DatasourceID: datasourceID, SQL: sql,
		MCPTool: "explain_query", ExplainOnly: true,
	})
}

func (handlers *toolHandlers) query(
	ctx context.Context,
	datasourceID string,
	sql string,
) ToolResponse {
	if handlers.agent.TaskGrantID != "" {
		// A task key is restricted again inside the pipeline. Send even malformed
		// or unauthorized attempts through that gate so its denial is durably
		// audited with the grant and issuer identity.
		return handlers.process(ctx, pipeline.Request{
			APIKey: handlers.apiKey, DatasourceID: datasourceID, SQL: sql, MCPTool: "query",
		})
	}
	datasource, response := handlers.authorizedDatasource(ctx, datasourceID)
	if response != nil {
		return handlers.auditDatasourcePreflightDenial(ctx, datasourceID, "query", *response)
	}
	ast, response := parseForTool(datasource.DBType, sql)
	if response != nil {
		if response.ErrorCode == string(executor.DBErrorCodeSyntax) {
			return handlers.process(ctx, pipeline.Request{
				APIKey: handlers.apiKey, DatasourceID: datasourceID, SQL: sql, MCPTool: "query",
			})
		}
		return *response
	}
	if ast.StmtType != model.StmtType("SELECT") {
		if handlers.runtime.Pipeline.IsCASBridgeAgent(handlers.agent.ID) {
			return denyToolResponse("受信应用仅支持只读查询", "请提交单条 SELECT 查询")
		}
		return denyToolResponse("query 仅用于 SELECT 查询", "请将写操作改用 execute_write，并补充 reason")
	}
	return handlers.process(ctx, pipeline.Request{
		APIKey: handlers.apiKey, DatasourceID: datasourceID, SQL: sql, MCPTool: "query",
	})
}

func (handlers *toolHandlers) executeWrite(
	ctx context.Context,
	datasourceID string,
	sql string,
	reason string,
) ToolResponse {
	if strings.TrimSpace(reason) == "" {
		return errorToolResponse("reason 不能为空", "请说明写操作目的、影响范围和回滚方案后重试")
	}
	datasource, response := handlers.authorizedDatasource(ctx, datasourceID)
	if response != nil {
		return handlers.auditDatasourcePreflightDenial(ctx, datasourceID, "execute_write", *response)
	}
	ast, response := parseForTool(datasource.DBType, sql)
	if response != nil {
		if response.ErrorCode == string(executor.DBErrorCodeSyntax) {
			// The pipeline records a durable rejection without reaching the
			// business database. Keep this path consistent with query.
			return handlers.process(ctx, pipeline.Request{
				APIKey: handlers.apiKey, DatasourceID: datasourceID, SQL: sql, MCPTool: "execute_write",
			})
		}
		return *response
	}
	switch ast.StmtType {
	case model.StmtType("INSERT"), model.StmtType("UPDATE"), model.StmtType("DELETE"), model.StmtType("DDL"):
	default:
		return denyToolResponse("execute_write 只接受 INSERT、UPDATE、DELETE 或 DDL", "SELECT 请改用 query；管理命令请交由 DBA")
	}
	if ast.StmtType == model.StmtType("DDL") && handlers.agent.Level != "ddl" {
		return denyToolResponse("当前 Agent 没有 DDL 权限", "请改用具备 ddl 级别的 Agent，或提交 request_approval")
	}
	handlers.logger.Info().
		Str("tool", "execute_write").
		Str("agent_id", handlers.agent.ID).
		Str("datasource_id", datasourceID).
		Str("reason", reason).
		Msg("MCP write request")
	return handlers.process(ctx, pipeline.Request{
		APIKey: handlers.apiKey, DatasourceID: datasourceID, SQL: sql, MCPTool: "execute_write", Reason: reason,
	})
}

func (handlers *toolHandlers) requestApproval(
	ctx context.Context,
	datasourceID string,
	sql string,
	reason string,
) ToolResponse {
	if strings.TrimSpace(reason) == "" {
		return errorToolResponse("reason 不能为空", "请说明审批原因、预计影响和回滚方案后重试")
	}
	handlers.logger.Info().
		Str("tool", "request_approval").
		Str("agent_id", handlers.agent.ID).
		Str("datasource_id", datasourceID).
		Str("reason", reason).
		Msg("MCP approval request")
	return handlers.process(ctx, pipeline.Request{
		APIKey: handlers.apiKey, DatasourceID: datasourceID, SQL: sql,
		MCPTool: "request_approval", RequireApproval: true, Reason: reason,
	})
}

func (handlers *toolHandlers) getApprovalResult(ctx context.Context, approvalID string) ToolResponse {
	if strings.TrimSpace(approvalID) == "" {
		return errorToolResponse("approval_id 不能为空", "请提供 request_approval 返回的审批单号")
	}
	approval, err := handlers.runtime.Store.Approvals().Get(ctx, approvalID)
	if err != nil || approval.AgentID == nil || *approval.AgentID != handlers.agent.ID {
		return denyToolResponse("未找到可访问的审批单", "请检查审批单号，并确认它属于当前 Agent")
	}
	if human, delegated := delegatedHumanFromContext(ctx); delegated {
		if approval.RequesterUserID == nil || *approval.RequesterUserID != human.userID || approval.TenantID != human.tenantID {
			return denyToolResponse("未找到可访问的审批单", "请检查审批单号及委托用户身份")
		}
	} else if approval.RequesterUserID != nil {
		return denyToolResponse("未找到可访问的审批单", "此审批单需要原委托用户身份")
	}
	return allowToolResponse("已返回审批单当前状态", approvalData{
		ID: approval.ID, Status: approval.Status, Approver: approval.Approver, DecidedAt: approval.DecidedAt,
		ExpiresAt: approval.ExpiresAt, ExecutionAuditID: approval.ExecutionAuditID, OutcomeCode: approval.OutcomeCode,
	})
}

func (handlers *toolHandlers) executeApproved(ctx context.Context, approvalID string) ToolResponse {
	if strings.TrimSpace(approvalID) == "" {
		return errorToolResponse("approval_id 不能为空", "请提供 request_approval 返回的审批单号")
	}
	var response pipeline.Response
	var err error
	if human, delegated := delegatedHumanFromContext(ctx); delegated {
		response, err = handlers.runtime.Pipeline.ExecuteApprovedDelegated(ctx, handlers.apiKey, approvalID, human.userID, human.tenantID)
	} else {
		response, err = handlers.runtime.Pipeline.ExecuteApproved(ctx, handlers.apiKey, approvalID)
	}
	if errors.Is(err, store.ErrApprovalNotExecutable) {
		return denyToolResponse("审批单不可执行", "请检查审批状态、有效期和归属；已认领请求不得重试")
	}
	if err != nil {
		return handlers.internalError("execute_approved", err)
	}
	return pipelineToolResponse(response, false, false)
}

func (handlers *toolHandlers) process(ctx context.Context, request pipeline.Request) ToolResponse {
	if human, delegated := delegatedHumanFromContext(ctx); delegated {
		request.DelegatedUserID = human.userID
		request.DelegatedTenantID = human.tenantID
		if trace, ok := ctx.Value(mcpTraceKey{}).(mcpTrace); ok && request.MCPTool == "query" {
			request.MCPTraceID, request.MCPCallID = trace.id, trace.call
		}
	}
	binding, scoped := sqlbotScope(ctx)
	if scoped {
		request.DelegatedBindingID = binding.ID
		request.FixtureChannel, _ = ctx.Value(fixtureChannelKey{}).(string)
		request.ManagedPreviewScope, _ = ctx.Value(previewScopeKey{}).(string)
	}
	response, err := handlers.runtime.Pipeline.Process(ctx, request)
	if err != nil {
		return handlers.internalError(request.MCPTool, err)
	}
	managedQuery := scoped && binding.ParentBindingID != "" && binding.SchemaName == "agentsql_files" && request.MCPTool == "query"
	return pipelineToolResponse(response, managedQuery, scoped && request.MCPTool == "query")
}

func pipelineToolResponse(response pipeline.Response, managedQuery, scopedQuery bool) ToolResponse {
	if response.Decision == model.DecisionError {
		reason := response.ErrorMessage
		if reason == "" {
			reason = response.Assessment.Reason
		}
		return ToolResponse{
			Decision: string(model.DecisionError), ErrorCode: response.ErrorCode,
			ErrorStage: response.ErrorStage,
			Reason:     reason, Suggestion: response.Suggestion,
		}
	}
	suggestion := response.Assessment.Suggestion
	if suggestion == "" {
		suggestion = "当前请求无需改写；请继续遵守最小权限和有界查询原则"
	}
	data := pipelineData{
		Result: response.Result, Hits: response.Assessment.Hits,
		EstScanRows: response.Assessment.EstScanRows, ApprovalID: response.ApprovalID,
		AuditID: response.AuditID, AuditReference: response.AuditID, Redact: response.Redact,
	}
	if response.Result != nil && (response.Decision == model.DecisionAllow || response.Decision == model.DecisionWarn) &&
		len(response.Redact.TouchedColumns) == 0 && response.Redact.MaskedCells == 0 {
		if managedQuery && response.ColumnAuth != nil {
			data.PreviewCache = response.ColumnAuth.Preview
		}
		if managedQuery || (scopedQuery && len(response.Result.ExactNumericBitmap) != 0) {
			data.NullBitmap = response.Result.NullBitmap
		}
		if scopedQuery {
			data.ExactNumericBitmap = response.Result.ExactNumericBitmap
		}
	}
	if response.ApprovalID != "" {
		data.Status = "pending"
	}
	return ToolResponse{
		Decision: string(response.Decision), ErrorCode: response.ErrorCode,
		ErrorStage: response.ErrorStage, Reason: response.Assessment.Reason,
		Suggestion: suggestion, Data: data,
	}
}

func (handlers *toolHandlers) authorizedDatasources(
	ctx context.Context,
) ([]model.Datasource, *ToolResponse) {
	policies, err := handlers.runtime.Store.Policies().ListByAgent(ctx, handlers.agent.ID)
	if err != nil {
		response := handlers.internalError("list_datasources", err)
		return nil, &response
	}
	allowedIDs := make(map[string]struct{})
	for _, stored := range policies {
		if stored.Action == "allow" {
			allowedIDs[stored.DatasourceID] = struct{}{}
		}
	}
	datasources, err := handlers.runtime.Store.Datasources().List(ctx)
	if err != nil {
		response := handlers.internalError("list_datasources", err)
		return nil, &response
	}
	allowed := make([]model.Datasource, 0, len(allowedIDs))
	for _, datasource := range datasources {
		if binding, scoped := sqlbotScope(ctx); scoped && datasource.ID != binding.DatasourceID {
			continue
		}
		if _, exists := allowedIDs[datasource.ID]; exists {
			allowed = append(allowed, datasource)
		}
	}
	return allowed, nil
}

func (handlers *toolHandlers) authorizedDatasource(
	ctx context.Context,
	datasourceID string,
) (model.Datasource, *ToolResponse) {
	if strings.TrimSpace(datasourceID) == "" {
		response := errorToolResponse("datasource_id 不能为空", "请先调用 list_datasources 选择授权数据源")
		return model.Datasource{}, &response
	}
	datasources, response := handlers.authorizedDatasources(ctx)
	if response != nil {
		return model.Datasource{}, response
	}
	for _, datasource := range datasources {
		if datasource.ID == datasourceID {
			return datasource, nil
		}
	}
	denied := denyToolResponse("当前 Agent 无权访问该数据源", "请先调用 list_datasources，并仅使用返回的数据源 ID")
	return model.Datasource{}, &denied
}

// auditDatasourcePreflightDenial records SQL-tool attempts rejected before the
// pipeline can load a datasource. Do not persist the unparsed SQL: it may
// contain credentials or literals and has not passed the normal SQL guards.
func (handlers *toolHandlers) auditDatasourcePreflightDenial(
	ctx context.Context,
	datasourceID string,
	tool string,
	response ToolResponse,
) ToolResponse {
	if response.Decision != string(model.DecisionDeny) {
		return response
	}
	agentID := handlers.agent.ID
	action := "datasource_visibility_deny"
	details := `{"phase":"mcp_datasource_preflight"}`
	hits := `[]`
	inserted, err := handlers.runtime.Store.AuditLogs().Insert(ctx, model.AuditLog{
		AgentID: &agentID, DatasourceID: &datasourceID, MCPTool: &tool,
		Decision: string(model.DecisionDeny), RuleHits: &hits,
		Action: &action, DetailsJSON: &details,
	})
	if err != nil {
		handlers.logger.Error().Str("tool", tool).
			Str("error_type", fmt.Sprintf("%T", err)).
			Msg("MCP datasource preflight audit failed")
		return errorToolResponse("审计库不可用，已拒绝请求", "请稍后重试；若持续失败，请联系管理员")
	}
	response.Data = pipelineData{AuditID: inserted.ID}
	return response
}

func parseForTool(dialect, sql string) (*model.AST, *ToolResponse) {
	if strings.TrimSpace(sql) == "" {
		response := errorToolResponse("sql 不能为空", "请提供一条完整且单一的 SQL")
		return nil, &response
	}
	sqlParser, err := parser.NewParser(model.DBDialect(dialect))
	if err != nil {
		response := errorToolResponse("数据源方言不受支持", "请选择 PostgreSQL 或 MySQL 数据源")
		return nil, &response
	}
	ast, err := sqlParser.Parse(sql)
	if err != nil {
		response := databaseErrorToolResponse(executor.NewDBError(
			executor.DBErrorKindSyntax,
			executor.DBErrorCodeSyntax,
			executor.DBStageParse,
		))
		return nil, &response
	}
	return ast, nil
}

func (handlers *toolHandlers) internalError(tool string, err error) ToolResponse {
	var databaseError *executor.DBError
	if errors.As(err, &databaseError) {
		return databaseErrorToolResponse(databaseError)
	}
	var authorizationError *executor.AuthError
	if errors.As(err, &authorizationError) && authorizationError.Reason == executor.ReasonColumnAuthUnsupported {
		return ToolResponse{Decision: "deny", ErrorCode: string(executor.ReasonColumnAuthUnsupported),
			Reason:     "MySQL 等数据源的列级授权暂不支持，已拒绝执行",
			Suggestion: "请仅使用表级保护；列级策略须在具备 B2 绑定器的 PostgreSQL 数据源上使用"}
	}
	if errors.As(err, &authorizationError) && authorizationError.Reason == executor.ReasonColumnAuthUnavailable {
		return ToolResponse{Decision: "deny", ErrorCode: string(executor.ReasonColumnAuthUnavailable),
			Reason:     "PostgreSQL 列级授权当前不可用，已拒绝执行",
			Suggestion: "请检查 B2 健康状态、策略绑定和数据源 catalog 权限后重试"}
	}
	handlers.logger.Error().
		Str("tool", tool).
		Str("error_type", fmt.Sprintf("%T", err)).
		Str("error_detail", err.Error()).
		Msg("MCP tool failed")
	return errorToolResponse("AgentSQL 内部处理失败", "请稍后重试；若持续失败，请联系管理员并提供工具名")
}

func databaseErrorToolResponse(err *executor.DBError) ToolResponse {
	return ToolResponse{
		Decision: "error", ErrorCode: string(err.Code), ErrorStage: string(err.Stage), Reason: err.Error(),
		Suggestion: executor.Suggestion(err.Code),
	}
}

func allowToolResponse(reason string, data any) ToolResponse {
	return ToolResponse{
		Decision: "allow", Reason: reason,
		Suggestion: "无需改写；请继续遵守最小权限原则", Data: data,
	}
}

func denyToolResponse(reason, suggestion string) ToolResponse {
	return ToolResponse{Decision: "deny", Reason: reason, Suggestion: suggestion}
}

func errorToolResponse(reason, suggestion string) ToolResponse {
	return ToolResponse{Decision: "error", Reason: reason, Suggestion: suggestion}
}

func isNilMCPDependency(value any) bool {
	if value == nil {
		return true
	}
	reflected := reflect.ValueOf(value)
	switch reflected.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return reflected.IsNil()
	default:
		return false
	}
}
