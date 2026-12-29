package pipeline

import (
	"context"
	"errors"
	"time"

	executor "github.com/cuipengdba/agentsql/internal/authorizedexecute"
	"github.com/cuipengdba/agentsql/internal/config"
	"github.com/cuipengdba/agentsql/internal/engine"
	"github.com/cuipengdba/agentsql/internal/mask"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/store"
)

const (
	StageAuth         = "auth"
	StageLoad         = "load"
	StageParse        = "parse"
	StageGuardStatic  = "guard_static"
	StageGuardDynamic = "guard_dynamic"
	StageExecute      = "execute"
	StageRedact       = "redact"
	StageAudit        = "audit"
)

const (
	defaultRowLimit          = 1_000
	defaultStatementTimeout  = 5_000
	approvalIDRandomByteSize = 16
)

var (
	ErrInvalidPorts            = errors.New("invalid pipeline ports")
	ErrInvalidSecret           = errors.New("invalid pipeline secret")
	ErrInvalidOption           = errors.New("invalid pipeline option")
	ErrInvalidRequest          = errors.New("invalid pipeline request")
	ErrAuditUnavailable        = errors.New("audit unavailable")
	ErrBusinessCommitUncertain = errors.New("business commit result uncertain")
	ErrTaskGrantUnavailable    = errors.New("task read grant validation unavailable")
)

// Request is one protected SQL operation.
type Request struct {
	FixtureChannel      string `json:"-"`
	APIKey              string
	DatasourceID        string
	SQL                 string
	Reason              string
	SessionID           string
	ConversationID      *string
	MCPTool             string
	ClientIP            *string
	ModelName           *string
	DelegatedUserID     string
	MCPTraceID          string `json:"-"`
	MCPCallID           string `json:"-"`
	DelegatedBindingID  string
	ManagedPreviewScope string
	DelegatedTenantID   string
	ExplainOnly         bool
	RequireApproval     bool
}

// Response is the complete guarded SQL outcome.
type Response struct {
	Decision          model.Decision
	Assessment        model.Assessment
	Result            *model.QueryResult
	Redact            mask.RedactReport
	ApprovalID        string
	AuditID           int64
	ErrorCode         string                             `json:"error_code,omitempty"`
	ErrorStage        string                             `json:"error_stage,omitempty"`
	ErrorMessage      string                             `json:"error_message,omitempty"`
	Suggestion        string                             `json:"suggestion,omitempty"`
	ColumnAuth        *executor.ColumnAuthorizationAudit `json:"column_auth,omitempty"`
	taskGrantIssuerID string
	auditPhase        auditPhase
	relatedAuditID    int64
}

type IdentityAuthenticator interface {
	Authenticate(ctx context.Context, rawKey string) (model.Agent, error)
}

type DatasourceReader interface {
	Get(ctx context.Context, id string) (model.Datasource, error)
}

type PolicyLoader interface {
	ListByAgentAndDatasource(
		ctx context.Context,
		agentID string,
		datasourceID string,
	) ([]model.Policy, error)
}

// TaskReadGrantReader checks a temporary grant against trusted identity and
// exact SQL digest at every admission, execution, and delivery gate.
type TaskReadGrantReader interface {
	Validate(context.Context, string, string, string, string, string, time.Time) (model.TaskReadGrant, error)
	Consume(context.Context, string, string, string, string, string, time.Time) error
}

type ExecutorProvider interface {
	AuthorizedExecute(context.Context, model.Datasource, []byte, string, string) (executor.Statement, error)
}

type ApprovalWriter interface {
	Create(ctx context.Context, approval model.Approval) (model.Approval, error)
}

// ApprovalWorkflow persists a pending approval and its approve audit event.
// A shared metadata/audit store provides all-or-nothing transaction semantics.
// With separate stores, implementations write audit first; metadata failure may
// therefore leave a valid immutable orphan audit and must return no approval.
type ApprovalWorkflow interface {
	CreatePendingWithAudit(
		ctx context.Context,
		approval model.Approval,
		log model.AuditLog,
	) (model.Approval, model.AuditLog, error)
}

type AuditRecorder interface {
	Record(ctx context.Context, log model.AuditLog) (model.AuditLog, error)
}

type RedactorBuilder interface {
	RedactorFor(ctx context.Context, datasourceID string) (mask.Redactor, error)
}

// ColumnAuthorizationSnapshot owns one protocol-3 control snapshot. Its
// policies and mask plan source were read inside that snapshot; FinalCheck is
// called only after the business transaction and durable audit have ended.
type ColumnAuthorizationSnapshot interface {
	Policies() []model.Policy
	Redactor() mask.Redactor
	RevisionDigest() string
	FinalCheck(context.Context) error
	Close() error
}

type ColumnAuthorizationController interface {
	Begin(context.Context, model.Agent, model.Datasource) (ColumnAuthorizationSnapshot, error)
}

// ColumnAuthorizationRouter lets an activated controller keep unsupported
// dialects on the existing table-level path. Once it returns true, later
// runtime/fence failures are handled inside Begin and fail closed rather than
// silently falling back.
type ColumnAuthorizationRouter interface {
	ColumnAuthorizationEnabled(model.Datasource) bool
}

// ColumnAuthorizationConfiguration reports that B2 enforcement was requested
// even for a dialect that deliberately remains on the table-level route.
type ColumnAuthorizationConfiguration interface {
	ColumnAuthorizationConfigured() bool
}

// RuleOverrideReader reads administrator-maintained global rule overrides.
type RuleOverrideReader interface {
	List(ctx context.Context, dbType string) ([]model.Rule, error)
}

// ManagedFileAccess is a control-store gate for the dedicated file schema.
// It never grants access by itself; regular SQL, policy, and audit checks still
// apply after it confirms the current delegated human owns a published table.
type ManagedFileAccess interface {
	PublishedTableOwner(ctx context.Context, bindingID, datasourceID, agentID, ownerUserID, tableName string) (bool, error)
}

// Ports contains the seven required pipeline dependencies plus the optional
// runtime rule-override reader. A nil RuleOverrides preserves built-in rules.
type Ports struct {
	Authenticator  IdentityAuthenticator
	Datasources    DatasourceReader
	Policies       PolicyLoader
	Executors      ExecutorProvider
	Approvals      ApprovalWriter
	Audit          AuditRecorder
	Redactors      RedactorBuilder
	RuleOverrides  RuleOverrideReader
	TaskReadGrants TaskReadGrantReader
}

// Option configures immutable pipeline behavior at construction time.
type Option func(*pipelineOptions) error

type pipelineOptions struct {
	bridges           map[string]bridgeTarget
	ruleLayers        engine.RuleLayers
	observer          DecisionObserver
	demo              config.DemoConfig
	column            ColumnAuthorizationController
	managedFile       ManagedFileAccess
	preview           *executor.ManagedPreviewCache
	sharedQueryBudget *store.GatewayRateBudgetRepository
}

// WithManagedPreviewCache enables short-lived reuse only for the designated managed file target.
func WithManagedPreviewCache(tenant, datasource string, seconds int) Option {
	return func(options *pipelineOptions) error {
		cache := executor.NewManagedPreviewCache(tenant, datasource, seconds)
		if cache == nil {
			return ErrInvalidOption
		}
		options.preview = cache
		return nil
	}
}

func WithManagedFileAccess(access ManagedFileAccess) Option {
	return func(options *pipelineOptions) error {
		if isNilInterface(access) {
			return ErrInvalidOption
		}
		options.managedFile = access
		return nil
	}
}

// WithColumnAuthorization enables the feature-gated S4 SELECT path. Normal
// construction omits this option, preserving the protocol-2 table pipeline.
func WithColumnAuthorization(controller ColumnAuthorizationController) Option {
	return func(options *pipelineOptions) error {
		if isNilInterface(controller) {
			return ErrInvalidOption
		}
		options.column = controller
		return nil
	}
}

// WithRuleLayers supplies global, datasource, and Agent rule overrides.
func WithRuleLayers(layers engine.RuleLayers) Option {
	return func(options *pipelineOptions) error {
		if options == nil {
			return ErrInvalidOption
		}
		options.ruleLayers = cloneRuleLayers(layers)
		return nil
	}
}

var _ ExecutorProvider = (*executor.Gateway)(nil)
