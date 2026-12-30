package pipeline

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cuipengdba/agentsql/internal/accessreport"
	executor "github.com/cuipengdba/agentsql/internal/authorizedexecute"
	"github.com/cuipengdba/agentsql/internal/mcptrace"
	"github.com/cuipengdba/agentsql/internal/model"
)

func mapAuditLog(
	request Request,
	agent *model.Agent,
	datasource *model.Datasource,
	ast *model.AST,
	response Response,
	executionResult *model.QueryResult,
	auditDecision string,
	operationError error,
	started time.Time,
) (model.AuditLog, error) {
	hits := response.Assessment.Hits
	if hits == nil {
		hits = []model.RuleHit{}
	}
	encodedHits, err := json.Marshal(hits)
	if err != nil {
		return model.AuditLog{}, fmt.Errorf("marshal audit rule hits: %w", err)
	}
	log := model.AuditLog{
		AgentID:        agentIDPointer(agent),
		DatasourceID:   optionalNonEmptyString(request.DatasourceID),
		SessionID:      optionalNonEmptyString(request.SessionID),
		ConversationID: cloneStringPointer(request.ConversationID),
		MCPTool:        optionalNonEmptyString(request.MCPTool),
		SQLRaw:         stringPointer(request.SQL),
		Decision:       auditDecision,
		RuleHits:       stringPointer(string(encodedHits)),
		RiskLevel:      intPointer(int(response.Assessment.Risk)),
		LatencyMS:      int64Pointer(time.Since(started).Milliseconds()),
		ClientIP:       cloneStringPointer(request.ClientIP),
		ModelName:      cloneStringPointer(request.ModelName),
	}
	if datasource != nil {
		log.DBType = optionalNonEmptyString(datasource.DBType)
	}
	if ast != nil {
		log.SQLNorm = optionalNonEmptyString(ast.Normalized)
		log.StmtType = optionalNonEmptyString(string(ast.StmtType))
		if objects := normalizedAuditObjects(ast.Tables); objects != "" {
			log.Objects = stringPointer(objects)
		}
		if ast.Explain != nil {
			log.EstRows = int64Pointer(ast.Explain.EstScanRows)
		}
	}
	if agent != nil && agent.TaskGrantID != "" {
		// The grant stores only a digest. Traffic audit must not become a
		// secondary copy of the exact SQL bound to the temporary key.
		log.SQLRaw = nil
		log.SQLNorm = nil
	}
	if executionResult != nil {
		log.RowsReturned = intPointer(executionResult.RowCount)
	}
	if operationError != nil {
		log.ErrorMsg = stringPointer(safeAuditErrorMessage(operationError))
	}
	if auditDecision == string(model.DecisionError) && isStableAuditErrorCode(response.ErrorCode) {
		log.ErrorCode = stringPointer(response.ErrorCode)
	}
	details, err := auditEventDetailsJSON(response.auditPhase, response.relatedAuditID, response.Redact.HashKeyVersion, response.ColumnAuth)
	if err != nil {
		return model.AuditLog{}, err
	}
	fixture := syntheticAudit(request, agent, datasource, ast, response, auditDecision)
	if fixture != nil || request.DelegatedUserID != "" || agent != nil && agent.TaskGrantID != "" {
		var grantDetails auditEventDetails
		if details != nil {
			if err := json.Unmarshal([]byte(*details), &grantDetails); err != nil {
				return model.AuditLog{}, fmt.Errorf("decode audit event details: %w", err)
			}
		}
		grantDetails.Fixture = fixture
		grantDetails.DelegatedUserID = request.DelegatedUserID
		if request.DelegatedUserID != "" && request.MCPTool == "query" && mcptrace.Valid(request.MCPTraceID) && mcptrace.Valid(request.MCPCallID) {
			grantDetails.MCPTraceID, grantDetails.MCPCallID = request.MCPTraceID, request.MCPCallID
			if auditDecision == string(model.DecisionDeny) || auditDecision == string(model.DecisionError) {
				// A failed traced read must not copy submitted SQL or its literals into diagnostics.
				log.SQLRaw, log.SQLNorm = nil, nil
			}
		}
		if agent != nil && agent.TaskGrantID != "" {
			grantDetails.TaskGrantID = agent.TaskGrantID
			grantDetails.TaskGrantIssuerID = response.taskGrantIssuerID
		}
		encoded, err := json.Marshal(grantDetails)
		if err != nil {
			return model.AuditLog{}, fmt.Errorf("marshal task grant audit details: %w", err)
		}
		text := string(encoded)
		details = &text
	}
	log.DetailsJSON = details
	return log, nil
}

func isStableAuditErrorCode(code string) bool {
	switch executor.DBErrorCode(code) {
	case executor.DBErrorCodeObjectNotFound,
		executor.DBErrorCodeColumnNotFound,
		executor.DBErrorCodeAlreadyExists,
		executor.DBErrorCodeSyntax,
		executor.DBErrorCodeSemantic,
		executor.DBErrorCodeData,
		executor.DBErrorCodeConstraint,
		executor.DBErrorCodeRetryable,
		executor.DBErrorCodeTransaction,
		executor.DBErrorCodeResource,
		executor.DBErrorCodeTimeout,
		executor.DBErrorCodeInterrupted,
		executor.DBErrorCodePermission,
		executor.DBErrorCodeReadOnly,
		executor.DBErrorCodeAuthentication,
		executor.DBErrorCodeDatabaseNotFound,
		executor.DBErrorCodeConnection,
		executor.DBErrorCodeExecution,
		executor.DBErrorCodeGatewayInternal,
		executor.DBErrorCodeAuditUnavailable,
		executor.DBErrorCodeAuditOverloaded,
		executor.DBErrorCodeCommitOutcomeUnknown:
		return true
	default:
		return false
	}
}

type auditEventDetails struct {
	Fixture           *accessreport.AuditFixture         `json:"fixture_review,omitempty"`
	MCPTraceID        string                             `json:"mcp_trace_id,omitempty"`
	MCPCallID         string                             `json:"mcp_call_id,omitempty"`
	DelegatedUserID   string                             `json:"delegated_user_id,omitempty"`
	AuditPhase        string                             `json:"audit_phase,omitempty"`
	RelatedAuditID    int64                              `json:"related_audit_id,omitempty"`
	KeyVersion        *int                               `json:"key_version,omitempty"`
	ColumnAuth        *executor.ColumnAuthorizationAudit `json:"column_auth,omitempty"`
	TaskGrantID       string                             `json:"task_grant_id,omitempty"`
	TaskGrantIssuerID string                             `json:"task_grant_issuer_id,omitempty"`
}

func auditEventDetailsJSON(phase auditPhase, relatedAuditID int64, keyVersion *int, columnAuth ...*executor.ColumnAuthorizationAudit) (*string, error) {
	var column *executor.ColumnAuthorizationAudit
	if len(columnAuth) > 0 {
		column = columnAuth[0]
	}
	if phase == auditPhaseSingle && keyVersion == nil && column == nil {
		return nil, nil
	}
	details := auditEventDetails{KeyVersion: keyVersion, ColumnAuth: column}
	if phase != auditPhaseSingle {
		details.AuditPhase = string(phase)
		details.RelatedAuditID = relatedAuditID
	}
	encoded, err := json.Marshal(details)
	if err != nil {
		return nil, fmt.Errorf("marshal audit event details: %w", err)
	}
	return stringPointer(string(encoded)), nil
}

func safeAuditErrorMessage(operationError error) string {
	if databaseError, ok := businessDatabaseError(operationError); ok {
		return databaseError.Error()
	}
	switch {
	case errors.Is(operationError, ErrBusinessCommitUncertain):
		return "数据库提交结果未知，请勿自动重试"
	case errors.Is(operationError, ErrAuditUnavailable):
		return "审计服务不可用"
	default:
		return "网关内部错误"
	}
}

func normalizedAuditObjects(objects []model.ObjectRef) string {
	values := make([]string, 0, len(objects))
	for _, object := range objects {
		table := strings.TrimSpace(object.Table)
		schema := strings.TrimSpace(object.Schema)
		if table == "" {
			continue
		}
		if schema != "" {
			values = append(values, schema+"."+table)
		} else {
			values = append(values, table)
		}
	}
	return strings.Join(values, ",")
}

func agentIDPointer(agent *model.Agent) *string {
	if agent == nil {
		return nil
	}
	return optionalNonEmptyString(agent.ID)
}

func optionalNonEmptyString(value string) *string {
	if value == "" {
		return nil
	}
	return stringPointer(value)
}

func stringPointer(value string) *string {
	copyValue := value
	return &copyValue
}

func cloneStringPointer(value *string) *string {
	if value == nil {
		return nil
	}
	return stringPointer(*value)
}

func intPointer(value int) *int {
	copyValue := value
	return &copyValue
}

func int64Pointer(value int64) *int64 {
	copyValue := value
	return &copyValue
}
