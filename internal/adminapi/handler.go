package adminapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/cuipengdba/agentsql/internal/audit"
	executor "github.com/cuipengdba/agentsql/internal/authorizedexecute"
	"github.com/cuipengdba/agentsql/internal/bootstrap"
	"github.com/cuipengdba/agentsql/internal/compliance"
	"github.com/cuipengdba/agentsql/internal/config"
	"github.com/cuipengdba/agentsql/internal/discovery"
	"github.com/cuipengdba/agentsql/internal/mask"
	"github.com/cuipengdba/agentsql/internal/mcptrace"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/policy"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/cuipengdba/agentsql/internal/rowfilter"
	"github.com/cuipengdba/agentsql/internal/store"
	"github.com/rs/zerolog"
)

type Deps struct {
	Runtime          *bootstrap.Runtime
	ManagedFiles     bootstrap.ManagedFilePhysical
	Config           config.Config
	AdminUsername    string
	AdminPassword    string
	TokenKey         []byte
	DelegationJWT    *DelegationJWT
	RBAC             *rbac.Service
	DatasourcePinger DatasourcePinger
	Native           NativeBackend
	Discovery        DiscoveryRunner
	ChainManifests   ChainManifestProvider
	// B5Admin is nil only for an explicit feature-off assembly. S9 routes remain
	// registered so clients receive stable empty capability responses, while an
	// activated assembly must explicitly provide the
	// read/operation boundary.
	B5Admin B5AdminBackend
	// EventStreamHeartbeatInterval is injectable for deterministic stream tests.
	// Zero uses the production interval.
	EventStreamHeartbeatInterval time.Duration

	demoRunner DemoRunner
	demoKeys   demoProfileKeys
}

type DiscoveryRunner interface {
	Discover(context.Context, string, string, discovery.ScanRequest) (discovery.ScanResult, error)
}

type DatasourcePinger interface {
	Ping(ctx context.Context, datasource model.Datasource) (PingResult, error)
}

type PingResult struct {
	OK           bool    `json:"ok"`
	LatencyMS    int64   `json:"latency_ms"`
	ErrorCode    *string `json:"error_code,omitempty"`
	ErrorMessage *string `json:"error_message,omitempty"`
}

type runtimePinger struct{ runtime *bootstrap.Runtime }

func (pinger runtimePinger) Ping(ctx context.Context, datasource model.Datasource) (PingResult, error) {
	started := time.Now()
	err := pinger.runtime.PingDatasource(ctx, datasource)
	return pingResult(started, err), err
}

func pingResult(started time.Time, err error) PingResult {
	result := PingResult{OK: err == nil, LatencyMS: time.Since(started).Milliseconds()}
	var databaseError *executor.DBError
	if errors.As(err, &databaseError) {
		code, message := string(databaseError.Code), databaseError.Error()
		result.ErrorCode, result.ErrorMessage = &code, &message
	}
	return result
}

type Handler struct {
	bindingReviews bindingReviewCache
	deps           Deps
	logger         zerolog.Logger
	mux            *http.ServeMux
	adminUser      string
	adminPassword  string
	tokenKey       []byte
	rbac           *rbac.Service
	streamSlots    chan struct{}
	heartbeat      time.Duration
	notificationMu sync.Mutex
	chainVerifyMu  sync.Mutex
	chainVerifying map[string]bool
	chainLastStart map[string]time.Time
	oidc           *oidcProvider
	scim           *scimConnector
	ldap           *ldapAuthenticator
	loginAttempts  *loginAttemptLimiter
}

func NewHandler(deps Deps, logger zerolog.Logger) (http.Handler, error) {
	if deps.Runtime == nil || deps.Runtime.Store == nil {
		return nil, fmt.Errorf("create admin handler: runtime is incomplete")
	}
	if err := deps.Config.Validate(); err != nil {
		return nil, fmt.Errorf("create admin handler: invalid configuration: %w", err)
	}
	// The runtime owns redaction capability. The HTTP layer must never retain
	// the configured hash key merely because it needs the rest of Config.
	deps.Config.Redaction.HashKey = ""
	deps.Config.Redaction.HashKeys = nil
	if strings.TrimSpace(deps.AdminUsername) == "" {
		deps.AdminUsername = "admin"
	}
	if deps.AdminPassword == "" {
		return nil, fmt.Errorf("create admin handler: administrator password is required")
	}
	if len(deps.TokenKey) == 0 {
		return nil, fmt.Errorf("create admin handler: token key is required")
	}
	if deps.Config.EffectiveMCP().Delegation.JWT.Enabled != (deps.DelegationJWT != nil) {
		return nil, fmt.Errorf("create admin handler: delegation JWT configuration mismatch")
	}
	if deps.RBAC == nil {
		deps.RBAC = rbac.NewService(deps.Runtime.Store.RBAC())
	}
	if err := bootstrapRBAC(deps.RBAC, deps.AdminUsername, deps.AdminPassword); err != nil {
		return nil, fmt.Errorf("create admin handler: bootstrap RBAC: %w", err)
	}
	if deps.Config.DemoEnabled() {
		if deps.demoRunner == nil {
			return nil, fmt.Errorf("create admin handler: demo pipeline is unavailable")
		}
		if !deps.demoKeys.valid() {
			return nil, fmt.Errorf("create admin handler: demo credentials were not validated")
		}
	}
	streamEnabled := deps.Config.Server.ConsoleEnabled && deps.Config.Server.EventStream
	if streamEnabled && deps.Runtime.Events == nil {
		return nil, fmt.Errorf("create admin handler: event stream is enabled but runtime hub is unavailable")
	}
	if deps.DatasourcePinger == nil {
		deps.DatasourcePinger = runtimePinger{runtime: deps.Runtime}
	}
	if deps.Discovery == nil {
		deps.Discovery = deps.Runtime.ControlledRead
	}
	if deps.B5Admin != nil {
		deps.Runtime.SetB5StatusProvider(func(ctx context.Context) (bootstrap.B5Status, error) {
			status, err := deps.B5Admin.Status(ctx)
			return bootstrap.B5Status{Enabled: true, State: status.State, Reason: status.Reason, Ready: status.Ready}, err
		})
	}
	handler := &Handler{deps: deps, logger: logger, adminUser: deps.AdminUsername,
		adminPassword: deps.AdminPassword, tokenKey: append([]byte(nil), deps.TokenKey...), rbac: deps.RBAC,
		chainVerifying: make(map[string]bool), chainLastStart: make(map[string]time.Time), loginAttempts: newLoginAttemptLimiter()}
	if deps.Config.Auth.OIDC.Enabled {
		provider, providerErr := newOIDCProvider(context.Background(), deps.Config.Auth.OIDC)
		if providerErr != nil {
			return nil, fmt.Errorf("create admin handler: initialize OIDC: %w", providerErr)
		}
		handler.oidc = provider
	}
	if deps.Config.Auth.LDAP.Enabled {
		authenticator, authenticatorErr := newLDAPAuthenticator(deps.Config.Auth.LDAP)
		if authenticatorErr != nil {
			return nil, fmt.Errorf("create admin handler: initialize LDAP: %w", authenticatorErr)
		}
		handler.ldap = authenticator
	}
	if deps.Config.Auth.SCIM.Enabled {
		connector, err := newSCIMConnector(context.Background(), deps.Config.Auth, deps.Runtime.Store)
		if err != nil {
			return nil, fmt.Errorf("create admin handler: initialize SCIM: %w", err)
		}
		handler.scim = connector
	}
	if streamEnabled {
		handler.streamSlots = make(chan struct{}, deps.Config.Server.EventStreamMaxConnections)
		handler.heartbeat = deps.EventStreamHeartbeatInterval
		if handler.heartbeat <= 0 {
			handler.heartbeat = 25 * time.Second
		}
	}
	mux := http.NewServeMux()
	handler.mux = mux
	mux.HandleFunc("POST /api/v1/auth/login", handler.login)
	mux.HandleFunc("POST /api/v1/auth/refresh", handler.refresh)
	mux.HandleFunc("GET /api/v1/auth/config", handler.authConfig)
	if deps.DelegationJWT != nil {
		mux.HandleFunc("GET "+delegationJWKSPath, deps.DelegationJWT.serveKeys)
	}
	mux.HandleFunc("POST /api/v1/auth/mfa/verify", handler.mfaVerify)
	mux.HandleFunc("GET /api/v1/auth/mfa", handler.mfaStatus)
	mux.HandleFunc("POST /api/v1/auth/mfa/enroll", handler.mfaEnroll)
	mux.HandleFunc("POST /api/v1/auth/mfa/confirm", handler.mfaConfirm)
	mux.HandleFunc("DELETE /api/v1/auth/mfa", handler.mfaDisable)
	mux.HandleFunc("GET /api/v1/auth/oidc/start", handler.oidcStart)
	mux.HandleFunc("GET "+webQAStartPath, handler.webQAStart)
	mux.HandleFunc("POST "+webQAExchangePath, handler.webQAExchange)
	mux.HandleFunc("GET /api/v1/auth/oidc/callback", handler.oidcCallback)
	mux.HandleFunc("POST /api/v1/auth/oidc/logout", handler.oidcLogout)
	mux.HandleFunc("POST /api/v1/auth/ldap/login", handler.ldapLogin)
	mux.HandleFunc("GET /api/v1/auth/me", handler.me)
	mux.HandleFunc("POST /api/v1/auth/logout", handler.logout)
	mux.HandleFunc("POST /api/v1/auth/delegation-token", handler.delegationTokenIssue)
	mux.HandleFunc("POST /api/v1/auth/delegation-token/revoke", handler.delegationTokenRevoke)
	mux.HandleFunc("GET /api/v1/permissions", handler.permissionsList)
	mux.HandleFunc("GET /api/v1/users", handler.usersList)
	mux.HandleFunc("POST /api/v1/users", handler.usersCreate)
	mux.HandleFunc("GET /api/v1/users/{id}", handler.usersGet)
	mux.HandleFunc("PUT /api/v1/users/{id}", handler.usersUpdate)
	mux.HandleFunc("DELETE /api/v1/users/{id}", handler.usersDelete)
	mux.HandleFunc("PUT /api/v1/users/{id}/roles", handler.usersSetRoles)
	mux.HandleFunc("POST /api/v1/users/{id}/offboard", handler.usersOffboardExternal)
	mux.HandleFunc("GET /api/v1/roles", handler.rolesList)
	mux.HandleFunc("POST /api/v1/roles", handler.rolesCreate)
	mux.HandleFunc("GET /api/v1/roles/{id}", handler.rolesGet)
	mux.HandleFunc("PUT /api/v1/roles/{id}", handler.rolesUpdate)
	mux.HandleFunc("DELETE /api/v1/roles/{id}", handler.rolesDelete)
	mux.HandleFunc("PUT /api/v1/roles/{id}/permissions", handler.rolesSetPermissions)
	mux.HandleFunc("GET /api/v1/tenants", handler.tenantsList)
	mux.HandleFunc("POST /api/v1/tenants", handler.tenantsCreate)
	mux.HandleFunc("GET /api/v1/tenants/{id}", handler.tenantsGet)
	mux.HandleFunc("PUT /api/v1/tenants/{id}", handler.tenantsUpdate)
	mux.HandleFunc("DELETE /api/v1/tenants/{id}", handler.tenantsDelete)
	mux.HandleFunc("GET /api/v1/agents", handler.agentsList)
	mux.HandleFunc("GET /api/v1/audit/query-admission", handler.queryAdmissionSummary)
	mux.HandleFunc("GET /api/v1/agent-access", handler.agentAccessGet)
	mux.HandleFunc("PUT /api/v1/agent-access", handler.agentAccessUpdate)
	mux.HandleFunc("POST /api/v1/agents", handler.agentsCreate)
	mux.HandleFunc("GET /api/v1/agents/{id}", handler.agentsGet)
	mux.HandleFunc("POST /api/v1/agents/{id}/effective-access", handler.agentEffectiveAccess)
	mux.HandleFunc("POST /api/v1/access-reviews/{mode}", handler.accessReview)
	mux.HandleFunc("GET /api/v1/agents/{id}/mcp-comparison-options", handler.mcpComparisonOptions)
	mux.HandleFunc("POST /api/v1/agents/{id}/mcp-comparison", handler.mcpComparison)
	mux.HandleFunc("PUT /api/v1/agents/{id}", handler.agentsUpdate)
	mux.HandleFunc("DELETE /api/v1/agents/{id}", handler.agentsDelete)
	mux.HandleFunc("POST /api/v1/agents/{id}/rotate-key", handler.agentsRotate)
	mux.HandleFunc("POST /api/v1/agents/{id}/revoke-key", handler.agentsRevokeKey)
	mux.HandleFunc("GET /api/v1/task-read-grants", handler.taskReadGrantsList)
	mux.HandleFunc("POST /api/v1/task-read-grants", handler.taskReadGrantsCreate)
	mux.HandleFunc("GET /api/v1/task-read-grants/{id}", handler.taskReadGrantsGet)
	mux.HandleFunc("POST /api/v1/task-read-grants/{id}/revoke", handler.taskReadGrantsRevoke)
	mux.HandleFunc("GET /api/v1/mobile/review-inbox", handler.mobileReviews)
	mux.HandleFunc("POST /api/v1/mobile/review", handler.mobileReviewDecision)
	mux.HandleFunc("POST /api/v1/mobile/grants", handler.mobileRevoke)
	mux.HandleFunc("POST /api/v1/mobile/events", handler.mobileEvents)
	mux.HandleFunc("GET /api/v1/mobile/tasks", handler.mobileTasks)
	mux.HandleFunc("POST /api/v1/mobile/tasks/preview", handler.mobileTasks)
	mux.HandleFunc("POST /api/v1/mobile/tasks/submit", handler.mobileTasks)
	mux.HandleFunc("GET /api/v1/task-read-grant-requests", handler.taskReadGrantRequestsList)
	mux.HandleFunc("POST /api/v1/task-read-grant-requests", handler.taskReadGrantRequestsCreate)
	mux.HandleFunc("GET /api/v1/task-read-grant-requests/{id}", handler.taskReadGrantRequestsGet)
	mux.HandleFunc("POST /api/v1/task-read-grant-requests/{id}/approve", handler.taskReadGrantRequestsApprove)
	mux.HandleFunc("POST /api/v1/task-read-grant-requests/{id}/reject", handler.taskReadGrantRequestsReject)
	mux.HandleFunc("POST /api/v1/task-read-grant-requests/{id}/issue", handler.taskReadGrantRequestsIssue)
	mux.HandleFunc("GET /api/v1/task-read-grant-review-policies/{datasource}", handler.taskReadGrantReviewPolicy)
	mux.HandleFunc("PUT /api/v1/task-read-grant-review-policies/{datasource}", handler.taskReadGrantReviewPolicy)
	mux.HandleFunc("GET /api/v1/datasources", handler.datasourcesList)
	mux.HandleFunc("GET /api/v1/datasource-types", handler.datasourceTypesList)
	mux.HandleFunc("POST /api/v1/datasources", handler.datasourcesCreate)
	mux.HandleFunc("GET /api/v1/datasources/{id}", handler.datasourcesGet)
	mux.HandleFunc("PUT /api/v1/datasources/{id}", handler.datasourcesUpdate)
	mux.HandleFunc("DELETE /api/v1/datasources/{id}", handler.datasourcesDelete)
	mux.HandleFunc("POST /api/v1/datasources/{id}/ping", handler.datasourcesPing)
	mux.HandleFunc("POST /api/v1/datasources/{id}/native-ping", handler.nativePing)
	mux.HandleFunc("POST /api/v1/datasources/{id}/native-query", handler.nativeQuery)
	mux.HandleFunc("GET /api/v1/datasources/{id}/native-schema", handler.nativeSchema)
	mux.HandleFunc("POST /api/v1/datasources/{id}/discover", handler.datasourcesDiscover)
	mux.HandleFunc("POST /api/v1/datasources/{id}/discover/apply", handler.datasourcesDiscoverApply)
	mux.HandleFunc("GET /api/v1/policies", handler.policiesList)
	mux.HandleFunc("GET /api/v1/policy-bundles/current", handler.policyBundlesCurrent)
	mux.HandleFunc("GET /api/v1/data-tags", handler.dataTagsList)
	mux.HandleFunc("POST /api/v1/data-tags", handler.dataTagCreate)
	mux.HandleFunc("GET /api/v1/data-tags/{key}/columns", handler.dataTagColumns)
	mux.HandleFunc("GET /api/v1/data-tags/{key}/impact", handler.dataTagImpact)
	mux.HandleFunc("POST /api/v1/data-tags/{key}/columns", handler.dataTagAttach)
	mux.HandleFunc("GET /api/v1/data-tags/{key}/policies/{policy}/restriction", handler.dataTagRestrictionPreview)
	mux.HandleFunc("POST /api/v1/data-tags/{key}/policies/{policy}/restriction", handler.dataTagRestrictionApply)
	mux.HandleFunc("POST /api/v1/policy-bundles/plan", handler.policyBundlesPlan)
	mux.HandleFunc("GET /api/v1/policy-bundles/status", handler.policyBundlesStatus)
	mux.HandleFunc("POST /api/v1/policy-bundles/proposals", handler.policyBundlesPropose)
	mux.HandleFunc("GET /api/v1/policy-bundles/proposals/{id}", handler.policyBundlesProposalGet)
	mux.HandleFunc("POST /api/v1/policy-bundles/proposals/{id}/approve", handler.policyBundlesApprove)
	mux.HandleFunc("POST /api/v1/policy-bundles/proposals/{id}/reject", handler.policyBundlesReject)
	mux.HandleFunc("POST /api/v1/policy-bundles/proposals/{id}/apply", handler.policyBundlesApply)
	mux.HandleFunc("POST /api/v1/policies/preflight", handler.policiesPreflight)
	mux.HandleFunc("POST /api/v1/policies", handler.policiesCreate)
	mux.HandleFunc("GET /api/v1/policies/{id}", handler.policiesGet)
	mux.HandleFunc("PUT /api/v1/policies/{id}", handler.policiesUpdate)
	mux.HandleFunc("DELETE /api/v1/policies/{id}", handler.policiesDelete)
	mux.HandleFunc("POST /api/v1/policies/{id}/bind-mysql", handler.policiesBindMySQL)
	mux.HandleFunc("POST /api/v1/policies/{id}/bind-postgres", handler.policiesBindPostgres)
	mux.HandleFunc("POST /api/v1/policies/{id}/mcp-origins", handler.mcpOrigin)
	mux.HandleFunc("POST /api/v1/policies/{id}/mcp-migration", handler.migrateMCPScope)
	mux.HandleFunc("GET /api/v1/rules", handler.rulesList)
	mux.HandleFunc("POST /api/v1/rules", handler.rulesCreate)
	mux.HandleFunc("PUT /api/v1/rules/{id}", handler.rulesUpdate)
	mux.HandleFunc("DELETE /api/v1/rules/{id}", handler.rulesDelete)
	mux.HandleFunc("GET /api/v1/mask_rules", handler.maskRulesList)
	mux.HandleFunc("GET /api/v1/redaction/keys", handler.redactionKeysList)
	mux.HandleFunc("POST /api/v1/mask_rules", handler.maskRulesCreate)
	mux.HandleFunc("PUT /api/v1/mask_rules/{id}", handler.maskRulesUpdate)
	mux.HandleFunc("DELETE /api/v1/mask_rules/{id}", handler.maskRulesDelete)
	mux.HandleFunc("GET /api/v1/audit", handler.auditList)
	mux.HandleFunc("GET /api/v1/audit/outbox-status", handler.auditOutboxStatus)
	mux.HandleFunc("GET /api/v1/audit/export", handler.auditExport)
	mux.HandleFunc("GET /api/v1/audit/evidence", handler.auditEvidenceExport)
	mux.HandleFunc("GET /api/v1/audit-chain/status", handler.auditChainStatus)
	mux.HandleFunc("POST /api/v1/audit-chain/verify", handler.auditChainVerify)
	mux.HandleFunc("GET /api/v1/approvals", handler.approvalsList)
	mux.HandleFunc("POST /api/v1/approvals/{id}/decide", handler.approvalsDecide)
	mux.HandleFunc("GET /api/v1/dashboard/summary", handler.dashboardSummary)
	mux.HandleFunc("GET /api/v1/system/release", handler.systemRelease)
	mux.HandleFunc("GET /api/v1/b5/status", handler.b5Status)
	mux.HandleFunc("GET /api/v1/b5/sessions", handler.b5SessionsList)
	mux.HandleFunc("GET /api/v1/b5/sessions/{id}", handler.b5SessionsGet)
	mux.HandleFunc("GET /api/v1/b5/transactions", handler.b5TransactionsList)
	mux.HandleFunc("GET /api/v1/b5/transactions/{id}", handler.b5TransactionsGet)
	mux.HandleFunc("GET /api/v1/b5/quarantine", handler.b5QuarantineList)
	mux.HandleFunc("POST /api/v1/b5/quarantine/{id}/confirm-discard", handler.b5ConfirmDiscard)
	mux.HandleFunc("GET /api/v1/b5/inventory", handler.b5Inventory)
	mux.HandleFunc("GET /api/v1/b5/metrics", handler.b5Metrics)
	mux.HandleFunc("GET /api/v1/b5/reconciliation", handler.b5ReconciliationList)
	mux.HandleFunc("POST /api/v1/b5/reconciliation", handler.b5Reconcile)
	mux.HandleFunc("GET /api/v1/integrations/notifications", handler.notificationsGet)
	mux.HandleFunc("POST /api/v1/integrations/sqlbot/resolve", handler.sqlbotResolve)
	mux.HandleFunc("POST /api/v1/integrations/sqlbot/identity-status", handler.sqlbotIdentityStatus)
	mux.HandleFunc("POST /api/v1/integrations/sqlbot/managed-files/import", handler.sqlbotManagedFileImport)
	mux.HandleFunc("POST /api/v1/integrations/sqlbot/managed-files/check", handler.sqlbotManagedFileImport)
	mux.HandleFunc("POST /api/v1/integrations/sqlbot/managed-files/delete", handler.sqlbotManagedFileDelete)
	mux.HandleFunc("GET /api/v1/integrations/sqlbot/bindings", handler.sqlbotBindingsList)
	mux.HandleFunc("POST /api/v1/integrations/sqlbot/bindings", handler.sqlbotBindingsCreate)
	mux.HandleFunc("POST /api/v1/integrations/sqlbot/bindings/preview", handler.previewQABinding)
	mux.HandleFunc("POST /api/v1/integrations/sqlbot/bindings/confirm", handler.confirmQABinding)
	mux.HandleFunc("POST /api/v1/integrations/sqlbot/export", handler.sqlbotBindingsExport)
	mux.HandleFunc("GET /api/v1/integrations/sqlbot/bindings/{id}", handler.sqlbotBindingsGet)
	mux.HandleFunc("PUT /api/v1/integrations/sqlbot/bindings/{id}", handler.sqlbotBindingsUpdate)
	mux.HandleFunc("DELETE /api/v1/integrations/sqlbot/bindings/{id}", handler.sqlbotBindingsDelete)
	mux.HandleFunc("POST /api/v1/integrations/sqlbot/bindings/{id}/rotate", handler.sqlbotBindingsRotate)
	mux.HandleFunc("GET /api/v1/integrations/sqlbot/bindings/{id}/diagnostics", handler.sqlbotBindingsDiagnostics)
	mux.HandleFunc("PUT /api/v1/integrations/notifications", handler.notificationsPut)
	mux.HandleFunc("POST /api/v1/integrations/notifications/test", handler.notificationsTest)
	mux.HandleFunc("GET /api/v1/integrations/notifications/health", handler.notificationsHealth)
	mux.HandleFunc("POST /api/v1/integrations/notifications/{id}/replay", handler.notificationsReplay)
	mux.HandleFunc("POST /api/v1/playground/assess", handler.playgroundAssess)
	if deps.Config.DemoEnabled() {
		mux.HandleFunc("POST /api/v1/playground/run", handler.playgroundRun)
	}
	if streamEnabled {
		mux.HandleFunc("GET /api/v1/stream", handler.stream)
	}
	root := handler.recover(handler.adminAuth(mux))
	var directory http.Handler
	if handler.scim != nil {
		directory = executor.SealedHTTP(handler.recover(handler.scim), executor.DefaultLimits.EnvelopeBytes)
	}
	sealed := executor.SealedHTTP(root, executor.DefaultLimits.EnvelopeBytes)
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if directory != nil && strings.HasPrefix(request.URL.Path, scimPath+"/") {
			directory.ServeHTTP(writer, request)
			return
		}
		// The audit event stream is not a SQL/result transport. It remains a
		// deliberate streaming endpoint; every SQL-bearing admin route is sealed.
		if request.URL.Path == "/api/v1/stream" {
			root.ServeHTTP(writer, request)
			return
		}
		sealed.ServeHTTP(writer, request)
	}), nil
}

func bootstrapRBAC(service *rbac.Service, username, password string) error {
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		err = service.Bootstrap(context.Background(), username, password)
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "database is locked") && !strings.Contains(strings.ToLower(err.Error()), "sqlite_busy") {
			return err
		}
		if attempt < 2 {
			time.Sleep(100 * time.Millisecond)
		}
	}
	return err
}

func (handler *Handler) adminAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet && request.URL.Path == webQAStartPath || request.Method == http.MethodPost && request.URL.Path == webQAExchangePath {
			next.ServeHTTP(writer, request)
			return
		}
		// Each of these exact routes authenticates its own connector credential.
		// No management route accepts connector credentials.
		if request.Method == http.MethodPost && (request.URL.Path == "/api/v1/integrations/sqlbot/resolve" ||
			request.URL.Path == "/api/v1/integrations/sqlbot/identity-status" ||
			request.URL.Path == "/api/v1/integrations/sqlbot/managed-files/import" ||
			request.URL.Path == "/api/v1/integrations/sqlbot/managed-files/check" ||
			request.URL.Path == "/api/v1/integrations/sqlbot/managed-files/delete") {
			next.ServeHTTP(writer, request)
			return
		}
		if (request.Method == http.MethodPost && (request.URL.Path == "/api/v1/auth/login" || request.URL.Path == "/api/v1/auth/refresh" || request.URL.Path == "/api/v1/auth/mfa/verify" || request.URL.Path == "/api/v1/auth/ldap/login")) ||
			(request.Method == http.MethodGet && (request.URL.Path == delegationJWKSPath || request.URL.Path == "/api/v1/auth/config" || request.URL.Path == "/api/v1/auth/oidc/start" || request.URL.Path == "/api/v1/auth/oidc/callback")) {
			next.ServeHTTP(writer, request)
			return
		}
		token, ok := adminBearerToken(request.Header.Get("Authorization"))
		payload, tokenErr := parseAdminToken(handler.tokenKey, token, time.Now())
		if !ok || tokenErr != nil {
			handler.fail(writer, http.StatusUnauthorized, "unauthorized")
			return
		}
		valid, err := handler.deps.Runtime.Store.AdminSessions().ValidateAccessToken(request.Context(), payload.JTI, payload.SessionID, time.Now())
		if err != nil || !valid {
			handler.fail(writer, http.StatusUnauthorized, "unauthorized")
			return
		}
		principal, err := handler.rbac.Principal(request.Context(), payload.TenantID, payload.UserID)
		if err != nil || principal.Username != payload.Username {
			handler.fail(writer, http.StatusUnauthorized, "unauthorized")
			return
		}
		permission, protected := requiredPermission(request.Method, request.URL.Path)
		if protected && !principal.Has(permission) {
			handler.fail(writer, http.StatusForbidden, "forbidden")
			return
		}
		selfServiceAuth := request.URL.Path == "/api/v1/auth/me" || request.URL.Path == "/api/v1/auth/logout" ||
			strings.HasPrefix(request.URL.Path, "/api/v1/auth/mfa") || request.URL.Path == "/api/v1/auth/oidc/logout"
		if !protected && !selfServiceAuth {
			handler.fail(writer, http.StatusForbidden, "forbidden")
			return
		}
		ctx := context.WithValue(request.Context(), principalContextKey{}, principal)
		ctx = context.WithValue(ctx, tokenPayloadContextKey{}, payload)
		ctx, err = store.WithTenant(ctx, principal.TenantID)
		if err != nil {
			handler.fail(writer, http.StatusUnauthorized, "unauthorized")
			return
		}
		next.ServeHTTP(writer, request.WithContext(ctx))
	})
}

type principalContextKey struct{}
type tokenPayloadContextKey struct{}

func requestPrincipal(request *http.Request) (rbac.Principal, bool) {
	if request == nil {
		return rbac.Principal{}, false
	}
	principal, ok := request.Context().Value(principalContextKey{}).(rbac.Principal)
	return principal, ok && principal.UserID != "" && principal.TenantID != ""
}

func requestTokenPayload(request *http.Request) (tokenPayload, bool) {
	if request == nil {
		return tokenPayload{}, false
	}
	payload, ok := request.Context().Value(tokenPayloadContextKey{}).(tokenPayload)
	return payload, ok && payload.JTI != "" && payload.Expires > 0
}

func requiredPermission(method, path string) (string, bool) {
	switch {
	case method == http.MethodGet && path == "/api/v1/mobile/tasks", method == http.MethodPost && (path == "/api/v1/mobile/tasks/preview" || path == "/api/v1/mobile/tasks/submit"):
		return rbac.PermissionQueryExecute, true
	case method == http.MethodGet && path == "/api/v1/mobile/review-inbox", method == http.MethodPost && (path == "/api/v1/mobile/review" || path == "/api/v1/mobile/grants" || path == "/api/v1/mobile/events"):
		return rbac.PermissionStrategyManage, true
	case method == http.MethodPost && (path == "/api/v1/auth/delegation-token" || path == "/api/v1/auth/delegation-token/revoke"):
		return rbac.PermissionQueryExecute, true
	case strings.HasPrefix(path, "/api/v1/users"):
		return rbac.PermissionUserManage, true
	case strings.HasPrefix(path, "/api/v1/roles"), path == "/api/v1/permissions":
		return rbac.PermissionRoleManage, true
	case strings.HasPrefix(path, "/api/v1/tenants"):
		return rbac.PermissionTenantManage, true
	case path == "/api/v1/agent-access" && method == http.MethodPut:
		return rbac.PermissionTenantManage, true
	case path == "/api/v1/agent-access" && method == http.MethodGet:
		return rbac.PermissionDatasourceManage, true
	case strings.HasPrefix(path, "/api/v1/task-read-grant-review-policies/"):
		return rbac.PermissionRoleManage, true
	case strings.HasPrefix(path, "/api/v1/agents"), strings.HasPrefix(path, "/api/v1/datasources"), path == "/api/v1/datasource-types":
		return rbac.PermissionDatasourceManage, true
	case method == http.MethodPost && strings.HasPrefix(path, "/api/v1/task-read-grants/") && strings.HasSuffix(path, "/revoke"):
		return rbac.PermissionQueryExecute, true
	case strings.HasPrefix(path, "/api/v1/access-reviews/"), strings.HasPrefix(path, "/api/v1/policies"), strings.HasPrefix(path, "/api/v1/policy-bundles"), strings.HasPrefix(path, "/api/v1/data-tags"), strings.HasPrefix(path, "/api/v1/rules"),
		strings.HasPrefix(path, "/api/v1/task-read-grants"),
		strings.HasPrefix(path, "/api/v1/mask_rules"), strings.HasPrefix(path, "/api/v1/redaction"),
		strings.HasPrefix(path, "/api/v1/integrations"):
		return rbac.PermissionStrategyManage, true
	case strings.HasPrefix(path, "/api/v1/audit"), strings.HasPrefix(path, "/api/v1/dashboard"), path == "/api/v1/stream":
		return rbac.PermissionAuditView, true
	case path == "/api/v1/system/release":
		return rbac.PermissionAuditView, true
	case strings.HasPrefix(path, "/api/v1/approvals"), strings.HasPrefix(path, "/api/v1/playground"), strings.HasPrefix(path, "/api/v1/b5"),
		strings.HasPrefix(path, "/api/v1/task-read-grant-requests"):
		return rbac.PermissionQueryExecute, true
	default:
		_ = method
		return "", false
	}
}

func (handler *Handler) recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		started := time.Now()
		statusWriter := &statusRecorder{ResponseWriter: writer, status: http.StatusOK}
		defer func() {
			if recovered := recover(); recovered != nil {
				handler.logger.Error().Bytes("stack", debug.Stack()).Str("panic_type", fmt.Sprintf("%T", recovered)).Msg("admin API panic recovered")
				if !statusWriter.wroteHeader {
					handler.fail(statusWriter, http.StatusInternalServerError, "internal error")
				}
			}
			handler.logger.Info().Str("method", request.Method).Str("path", request.URL.Path).
				Str("admin_user", handler.adminUser).
				Int("status", statusWriter.status).
				Int64("latency_ms", time.Since(started).Milliseconds()).Msg("admin API request")
		}()
		next.ServeHTTP(statusWriter, request)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (writer *statusRecorder) WriteHeader(status int) {
	if writer.wroteHeader {
		return
	}
	writer.status = status
	writer.wroteHeader = true
	writer.ResponseWriter.WriteHeader(status)
}

func (writer *statusRecorder) Write(body []byte) (int, error) {
	if !writer.wroteHeader {
		writer.WriteHeader(http.StatusOK)
	}
	return writer.ResponseWriter.Write(body)
}

func (writer *statusRecorder) Unwrap() http.ResponseWriter {
	return writer.ResponseWriter
}

func (writer *statusRecorder) AfterCommit(callback func()) {
	if transactional, ok := writer.ResponseWriter.(interface{ AfterCommit(func()) }); ok {
		transactional.AfterCommit(callback)
	}
}

func (handler *Handler) login(writer http.ResponseWriter, request *http.Request) {
	var input struct {
		Username string `json:"username"`
		Password string `json:"password"`
		TenantID string `json:"tenant_id,omitempty"`
	}
	if err := decodeJSON(writer, request, &input); err != nil {
		handler.fail(writer, http.StatusBadRequest, "invalid request body")
		return
	}
	if input.TenantID == "" {
		input.TenantID = rbac.DefaultTenantID
	}
	allowed, attemptErr := handler.allowLoginAttempt(request.Context(), input.TenantID, input.Username)
	if attemptErr != nil {
		handler.logger.Error().Err(attemptErr).Msg("shared login budget unavailable")
		handler.fail(writer, http.StatusServiceUnavailable, "login temporarily unavailable")
		return
	}
	if !allowed {
		handler.fail(writer, http.StatusTooManyRequests, "login rate limit exceeded")
		return
	}
	principal, err := handler.rbac.Authenticate(request.Context(), input.TenantID, input.Username, input.Password)
	if err != nil {
		handler.fail(writer, http.StatusUnauthorized, "unauthorized")
		return
	}
	if handler.deps.Config.Auth.MFA.Enabled {
		mfa, mfaErr := handler.deps.Runtime.Store.HumanAuth().MFA(request.Context(), principal.TenantID, principal.UserID)
		if mfaErr == nil && mfa.Status == "enabled" {
			challenge, challengeHash, challengeErr := newOpaqueToken()
			if challengeErr != nil {
				handler.fail(writer, http.StatusInternalServerError, "internal error")
				return
			}
			expires := time.Now().UTC().Add(5 * time.Minute)
			if challengeErr = handler.deps.Runtime.Store.HumanAuth().CreateLoginChallenge(request.Context(), store.LoginChallenge{
				Hash: challengeHash, TenantID: principal.TenantID, UserID: principal.UserID, Username: principal.Username, ExpiresAt: expires,
			}); challengeErr != nil {
				handler.internal(writer, challengeErr)
				return
			}
			handler.ok(writer, map[string]any{"mfa_required": true, "challenge_token": challenge, "expires_at": expires.Format(time.RFC3339)})
			return
		}
		if mfaErr != nil && !errors.Is(mfaErr, store.ErrNotFound) {
			handler.fail(writer, http.StatusUnauthorized, "unauthorized")
			return
		}
	}
	handler.issueSession(writer, request, principal)
}

func (handler *Handler) issueSession(writer http.ResponseWriter, request *http.Request, principal rbac.Principal) {
	response, err := handler.newSession(request.Context(), principal)
	if err != nil {
		handler.internal(writer, err)
		return
	}
	handler.ok(writer, response)
}

func (handler *Handler) newSession(ctx context.Context, principal rbac.Principal) (map[string]any, error) {
	now := time.Now().UTC()
	jti, err := randomHex(16)
	if err != nil {
		return nil, err
	}
	familyID, err := randomHex(16)
	if err != nil {
		return nil, err
	}
	refreshToken, refreshHash, err := newAdminRefreshToken()
	if err != nil {
		return nil, err
	}
	token, expires, err := issuePrincipalSessionToken(handler.tokenKey, now, jti, familyID, principal)
	if err != nil {
		return nil, err
	}
	refreshExpires := now.Add(adminRefreshTokenLifetime)
	err = handler.deps.Runtime.Store.AdminSessions().CreateRefreshSession(ctx, store.AdminRefreshSession{
		FamilyID: familyID, TokenHash: refreshHash, TenantID: principal.TenantID, UserID: principal.UserID,
		Username: principal.Username, CreatedAt: now, ExpiresAt: refreshExpires, RequireActiveUser: true,
	})
	if err != nil {
		return nil, err
	}
	return tokenResponse(token, expires, refreshToken, refreshExpires), nil
}

func (handler *Handler) refresh(writer http.ResponseWriter, request *http.Request) {
	var input struct {
		RefreshToken string `json:"refresh_token"`
	}
	if err := decodeJSON(writer, request, &input); err != nil {
		handler.fail(writer, http.StatusBadRequest, "invalid request body")
		return
	}
	oldHash, ok := adminRefreshTokenHash(input.RefreshToken)
	if !ok {
		handler.fail(writer, http.StatusUnauthorized, "unauthorized")
		return
	}
	newRefreshToken, newHash, err := newAdminRefreshToken()
	if err != nil {
		handler.fail(writer, http.StatusInternalServerError, "internal error")
		return
	}
	now := time.Now().UTC()
	session, err := handler.deps.Runtime.Store.AdminSessions().RotateRefreshToken(request.Context(), oldHash, newHash, now)
	if err != nil {
		if errors.Is(err, store.ErrAdminRefreshTokenReplay) {
			handler.logger.Warn().Msg("admin refresh token replay rejected; refresh family revoked")
		}
		handler.fail(writer, http.StatusUnauthorized, "unauthorized")
		return
	}
	principal, err := handler.rbac.Principal(request.Context(), session.TenantID, session.UserID)
	if err != nil || principal.Username != session.Username {
		if revokeErr := handler.deps.Runtime.Store.AdminSessions().RevokeRefreshFamily(request.Context(), session.FamilyID, now); revokeErr != nil {
			handler.logger.Error().Str("error_type", fmt.Sprintf("%T", revokeErr)).Msg("admin refresh family cleanup failed")
		}
		handler.fail(writer, http.StatusUnauthorized, "unauthorized")
		return
	}
	jti, err := randomHex(16)
	if err != nil {
		_ = handler.deps.Runtime.Store.AdminSessions().RevokeRefreshFamily(request.Context(), session.FamilyID, now)
		handler.fail(writer, http.StatusInternalServerError, "internal error")
		return
	}
	accessToken, accessExpires, err := issuePrincipalSessionToken(handler.tokenKey, now, jti, session.FamilyID, principal)
	if err != nil {
		_ = handler.deps.Runtime.Store.AdminSessions().RevokeRefreshFamily(request.Context(), session.FamilyID, now)
		handler.fail(writer, http.StatusInternalServerError, "internal error")
		return
	}
	handler.ok(writer, tokenResponse(accessToken, accessExpires, newRefreshToken, session.ExpiresAt))
}

func tokenResponse(accessToken string, accessExpires time.Time, refreshToken string, refreshExpires time.Time) map[string]any {
	return map[string]any{
		"token": accessToken, "expires_at": accessExpires.Format(time.RFC3339),
		"refresh_token": refreshToken, "refresh_expires_at": refreshExpires.Format(time.RFC3339),
	}
}

func (handler *Handler) me(writer http.ResponseWriter, request *http.Request) {
	principal, ok := requestPrincipal(request)
	if !ok {
		handler.fail(writer, http.StatusUnauthorized, "unauthorized")
		return
	}
	handler.ok(writer, map[string]any{"id": principal.UserID, "tenant_id": principal.TenantID,
		"username": principal.Username, "roles": principal.RoleIDs, "permissions": principal.Permissions})
}

func (handler *Handler) logout(writer http.ResponseWriter, request *http.Request) {
	if err := handler.revokeRequestSession(request); err != nil {
		handler.internal(writer, err)
		return
	}
	handler.ok(writer, map[string]bool{"ok": true})
}

func (handler *Handler) revokeRequestSession(request *http.Request) error {
	payload, ok := requestTokenPayload(request)
	if !ok {
		return errors.New("request session is unavailable")
	}
	now := time.Now().UTC()
	return handler.deps.Runtime.Store.AdminSessions().RevokeAccessAndRefreshFamily(
		request.Context(), payload.JTI, payload.SessionID, time.Unix(payload.Expires, 0).UTC(), now,
	)
}

func randomHex(byteLength int) (string, error) {
	value := make([]byte, byteLength)
	if _, err := io.ReadFull(rand.Reader, value); err != nil {
		return "", err
	}
	return hex.EncodeToString(value), nil
}

func newAdminRefreshToken() (string, string, error) {
	value := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, value); err != nil {
		return "", "", err
	}
	token := base64.RawURLEncoding.EncodeToString(value)
	digest := sha256.Sum256(value)
	return token, hex.EncodeToString(digest[:]), nil
}

func adminRefreshTokenHash(token string) (string, bool) {
	if token == "" || strings.TrimSpace(token) != token || strings.ContainsAny(token, " \t\r\n") {
		return "", false
	}
	value, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(value) != 32 || base64.RawURLEncoding.EncodeToString(value) != token {
		return "", false
	}
	digest := sha256.Sum256(value)
	return hex.EncodeToString(digest[:]), true
}

func newOpaqueToken() (string, string, error) {
	value := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, value); err != nil {
		return "", "", err
	}
	token := base64.RawURLEncoding.EncodeToString(value)
	digest := sha256.Sum256(value)
	return token, hex.EncodeToString(digest[:]), nil
}

func (handler *Handler) agentsList(writer http.ResponseWriter, request *http.Request) {
	page, size, err := parsePage(request)
	if err != nil {
		handler.fail(writer, http.StatusBadRequest, err.Error())
		return
	}
	search, err := parseInventorySearch(request)
	if err != nil {
		handler.fail(writer, http.StatusBadRequest, err.Error())
		return
	}
	agents, err := handler.deps.Runtime.Store.Agents().List(request.Context())
	if err != nil {
		handler.internal(writer, err)
		return
	}
	filtered := agents[:0]
	for _, item := range agents {
		if search.matches(item.ID, item.Name) {
			filtered = append(filtered, item)
		}
	}
	handler.ok(writer, paginateInventory(filtered, page, size, func(agent model.Agent) agentView { return agentToView(agent, "") }))
}

// validAgentLevel mirrors mcpserver.validAgentLevel. The level vocabulary is a
// cross-package domain invariant; v0.1 keeps a local copy to avoid widening the
// refactor, and may lift it into model once a third caller appears.
func validAgentLevel(level string) bool {
	switch level {
	case "readonly", "dml", "ddl":
		return true
	default:
		return false
	}
}

func (handler *Handler) agentsCreate(writer http.ResponseWriter, request *http.Request) {
	var input agentCreateInput
	if err := decodeJSON(writer, request, &input); err != nil {
		handler.fail(writer, http.StatusBadRequest, "invalid request body")
		return
	}
	if strings.TrimSpace(input.ID) == "" || strings.TrimSpace(input.Name) == "" || !validAgentLevel(input.Level) {
		if !validAgentLevel(input.Level) {
			handler.fail(writer, http.StatusUnprocessableEntity, "invalid agent level")
			return
		}
		handler.fail(writer, http.StatusUnprocessableEntity, "id and name are required")
		return
	}
	status := input.Status
	if status == "" {
		status = "active"
	}
	plain, hash, err := store.GenerateAPIKey()
	if err != nil {
		handler.internal(writer, err)
		return
	}
	agent, err := handler.deps.Runtime.Store.Agents().Create(request.Context(), model.Agent{ID: input.ID, Name: input.Name, Owner: input.Owner, Status: status, APIKeyHash: hash, Level: input.Level, ExpiresAt: input.ExpiresAt})
	if err != nil {
		handler.fail(writer, http.StatusConflict, "agent already exists or is invalid")
		return
	}
	handler.refreshNotificationNames(request.Context())
	handler.ok(writer, agentToView(agent, plain))
}

func (handler *Handler) agentsGet(writer http.ResponseWriter, request *http.Request) {
	agent, err := handler.deps.Runtime.Store.Agents().Get(request.Context(), request.PathValue("id"))
	if err != nil {
		handler.notFound(writer)
		return
	}
	handler.ok(writer, agentToView(agent, ""))
}

func (handler *Handler) agentsUpdate(writer http.ResponseWriter, request *http.Request) {
	agent, err := handler.deps.Runtime.Store.Agents().Get(request.Context(), request.PathValue("id"))
	if err != nil {
		handler.notFound(writer)
		return
	}
	var input agentUpdateInput
	if err := decodeJSON(writer, request, &input); err != nil {
		handler.fail(writer, http.StatusBadRequest, "invalid request body")
		return
	}
	if input.Name != nil {
		agent.Name = *input.Name
	}
	if input.Owner != nil {
		agent.Owner = input.Owner
	}
	if input.Status != nil {
		agent.Status = *input.Status
	}
	if input.Level != nil {
		if !validAgentLevel(*input.Level) {
			handler.fail(writer, http.StatusUnprocessableEntity, "invalid agent level")
			return
		}
		agent.Level = *input.Level
	}
	if input.ExpiresAt.Present {
		agent.ExpiresAt = input.ExpiresAt.Value
	}
	updated, err := handler.deps.Runtime.Store.Agents().Update(request.Context(), agent)
	if err != nil {
		handler.credentialFailure(writer, err)
		return
	}
	handler.refreshNotificationNames(request.Context())
	handler.ok(writer, agentToView(updated, ""))
}

func (handler *Handler) agentsDelete(writer http.ResponseWriter, request *http.Request) {
	id := request.PathValue("id")
	if _, err := handler.deps.Runtime.Store.Agents().Get(request.Context(), id); err != nil {
		handler.notFound(writer)
		return
	}
	policies, err := handler.deps.Runtime.Store.Policies().ListByAgent(request.Context(), id)
	if err != nil {
		handler.internal(writer, err)
		return
	}
	if len(policies) > 0 {
		handler.fail(writer, http.StatusConflict, "agent has policies; remove them first")
		return
	}
	if err := handler.deps.Runtime.Store.Agents().Delete(request.Context(), id); err != nil {
		handler.internal(writer, err)
		return
	}
	handler.refreshNotificationNames(request.Context())
	handler.ok(writer, map[string]bool{"deleted": true})
}

func (handler *Handler) datasourcesList(writer http.ResponseWriter, request *http.Request) {
	page, size, err := parsePage(request)
	if err != nil {
		handler.fail(writer, http.StatusBadRequest, err.Error())
		return
	}
	search, err := parseInventorySearch(request)
	if err != nil {
		handler.fail(writer, http.StatusBadRequest, err.Error())
		return
	}
	datasources, err := handler.deps.Runtime.Store.Datasources().List(request.Context())
	if err != nil {
		handler.internal(writer, err)
		return
	}
	filtered := datasources[:0]
	for _, item := range datasources {
		if search.matches(item.ID, item.Name) {
			filtered = append(filtered, item)
		}
	}
	handler.ok(writer, paginateInventory(filtered, page, size, datasourceToView))
}

func (handler *Handler) datasourcesCreate(writer http.ResponseWriter, request *http.Request) {
	var input datasourceInput
	if err := decodeJSON(writer, request, &input); err != nil {
		handler.fail(writer, http.StatusBadRequest, "invalid request body")
		return
	}
	if spec, ok := model.TypeSpecFor(strings.TrimSpace(input.DBType)); !ok || (spec.RequiresPassword && input.Password == "") {
		handler.fail(writer, http.StatusUnprocessableEntity, "password is required")
		return
	}
	datasource, validationErr := datasourceFromInput(input)
	if validationErr != nil {
		handler.fail(writer, http.StatusUnprocessableEntity, validationErr.Error())
		return
	}
	created, err := handler.deps.Runtime.Store.Datasources().Create(request.Context(), datasource, input.Password)
	if err != nil {
		handler.fail(writer, http.StatusConflict, "datasource already exists or is invalid")
		return
	}
	handler.refreshNotificationNames(request.Context())
	handler.ok(writer, datasourceToView(created))
}

func (handler *Handler) datasourcesGet(writer http.ResponseWriter, request *http.Request) {
	datasource, err := handler.deps.Runtime.Store.Datasources().Get(request.Context(), request.PathValue("id"))
	if err != nil {
		handler.notFound(writer)
		return
	}
	handler.ok(writer, datasourceToView(datasource))
}

func (handler *Handler) datasourcesUpdate(writer http.ResponseWriter, request *http.Request) {
	current, err := handler.deps.Runtime.Store.Datasources().Get(request.Context(), request.PathValue("id"))
	if err != nil {
		handler.notFound(writer)
		return
	}
	var input datasourceInput
	if err := decodeJSON(writer, request, &input); err != nil {
		handler.fail(writer, http.StatusBadRequest, "invalid request body")
		return
	}
	if input.ID == "" {
		input.ID = current.ID
	}
	if input.Name == "" {
		input.Name = current.Name
	}
	if input.DBType == "" {
		input.DBType = current.DBType
	}
	if input.Host == "" {
		input.Host = current.Host
	}
	if input.Port == 0 {
		input.Port = current.Port
	}
	if input.Database == "" {
		input.Database = current.Database
	}
	if input.Username == "" {
		input.Username = current.Username
	}
	if input.ConnLimit == 0 {
		input.ConnLimit = current.ConnLimit
	}
	if input.StmtTimeoutMS == 0 {
		input.StmtTimeoutMS = current.StmtTimeoutMS
	}
	if input.RowLimit == 0 {
		input.RowLimit = current.RowLimit
	}
	if input.ReadControlJSON == "" {
		input.ReadControlJSON = current.ReadControlJSON
	}
	// A supplied TLS mode is a complete replacement of its certificate settings.
	// Inheriting a previous CA or server name would make verify-full -> disable
	// impossible and could silently retain an obsolete trust root after rotation.
	if input.TLSMode == "" {
		input.TLSMode = current.TLSMode
		if input.TLSServerName == "" {
			input.TLSServerName = current.TLSServerName
		}
		if input.TLSCAFile == "" {
			input.TLSCAFile = current.TLSCAFile
		}
	}
	password := input.Password
	if password == "" {
		password, err = handler.deps.Runtime.Store.Datasources().DecryptPassword(current.PasswordEnc)
		if err != nil {
			handler.internal(writer, err)
			return
		}
	}
	input.ID = current.ID
	datasource, validationErr := datasourceFromInput(input)
	if validationErr != nil {
		handler.fail(writer, http.StatusUnprocessableEntity, validationErr.Error())
		return
	}
	updated, err := handler.deps.Runtime.Store.Datasources().Update(request.Context(), datasource, password)
	if err != nil {
		handler.internal(writer, err)
		return
	}
	handler.refreshNotificationNames(request.Context())
	handler.ok(writer, datasourceToView(updated))
}

func (handler *Handler) datasourcesDelete(writer http.ResponseWriter, request *http.Request) {
	id := request.PathValue("id")
	if _, err := handler.deps.Runtime.Store.Datasources().Get(request.Context(), id); err != nil {
		handler.notFound(writer)
		return
	}
	policies, err := handler.deps.Runtime.Store.Policies().List(request.Context())
	if err != nil {
		handler.internal(writer, err)
		return
	}
	for _, stored := range policies {
		if stored.DatasourceID == id {
			handler.fail(writer, http.StatusConflict, "datasource has policies; remove them first")
			return
		}
	}
	if err := handler.deps.Runtime.Store.Datasources().Delete(request.Context(), id); err != nil {
		handler.internal(writer, err)
		return
	}
	handler.refreshNotificationNames(request.Context())
	handler.ok(writer, map[string]bool{"deleted": true})
}

func (handler *Handler) datasourcesPing(writer http.ResponseWriter, request *http.Request) {
	datasource, err := handler.deps.Runtime.Store.Datasources().Get(request.Context(), request.PathValue("id"))
	if err != nil {
		handler.notFound(writer)
		return
	}
	result, err := handler.deps.DatasourcePinger.Ping(request.Context(), datasource)
	var databaseError *executor.DBError
	if errors.As(err, &databaseError) {
		result.OK = false
		code, message := string(databaseError.Code), databaseError.Error()
		result.ErrorCode, result.ErrorMessage = &code, &message
	}
	if auditErr := handler.recordDatasourcePing(request, datasource, result, err); auditErr != nil {
		handler.fail(writer, http.StatusServiceUnavailable, "audit unavailable")
		return
	}
	if err != nil && databaseError == nil {
		handler.internal(writer, err)
		return
	}
	handler.ok(writer, result)
}

func (handler *Handler) recordDatasourcePing(request *http.Request, datasource model.Datasource, result PingResult, pingErr error) error {
	principal, ok := requestPrincipal(request)
	if !ok || handler.deps.Runtime.ManagementAudit == nil {
		return errors.New("datasource ping audit unavailable")
	}
	action, actorType := audit.ActionDatasourcePing, "user"
	entry := model.AuditLog{DatasourceID: &datasource.ID, DBType: &datasource.DBType,
		Decision: string(model.DecisionAllow), Action: &action, ActorType: &actorType,
		ActorID: &principal.UserID, LatencyMS: &result.LatencyMS}
	if pingErr != nil || !result.OK {
		entry.Decision = string(model.DecisionError)
		code := string(executor.DBErrorCodeGatewayInternal)
		if result.ErrorCode != nil {
			code = *result.ErrorCode
		}
		entry.ErrorCode = &code
	}
	_, err := handler.deps.Runtime.ManagementAudit.Record(request.Context(), entry)
	return err
}

func datasourceFromInput(input datasourceInput) (model.Datasource, error) {
	input.ID = strings.TrimSpace(input.ID)
	input.Name = strings.TrimSpace(input.Name)
	input.DBType = strings.TrimSpace(input.DBType)
	input.Host = strings.TrimSpace(input.Host)
	input.Database = strings.TrimSpace(input.Database)
	input.Username = strings.TrimSpace(input.Username)
	input.TLSMode = strings.TrimSpace(input.TLSMode)
	input.TLSServerName = strings.TrimSpace(input.TLSServerName)
	input.TLSCAFile = strings.TrimSpace(input.TLSCAFile)
	input.ReadControlJSON = strings.TrimSpace(input.ReadControlJSON)
	if input.ID == "" || input.Name == "" || input.Host == "" {
		return model.Datasource{}, fmt.Errorf("datasource identity and connection fields are required")
	}
	if !model.SupportedDatasourceType(input.DBType) {
		return model.Datasource{}, fmt.Errorf("unsupported datasource type")
	}
	spec, _ := model.TypeSpecFor(input.DBType)
	if (spec.RequiresDatabase && input.Database == "") || (spec.RequiresUsername && input.Username == "") {
		return model.Datasource{}, fmt.Errorf("datasource connection fields are required")
	}
	if input.Port == 0 {
		input.Port = spec.DefaultPort
	}
	if input.Port < 1 || input.Port > 65_535 {
		return model.Datasource{}, fmt.Errorf("datasource port is invalid")
	}
	if input.DBType == "redis" || input.DBType == "valkey" {
		if input.Database != "" {
			db, err := strconv.Atoi(input.Database)
			if err != nil || db < 0 || db > 15 {
				return model.Datasource{}, fmt.Errorf("redis database must be a number from 0 to 15")
			}
		}
	}
	readControl, err := model.ParseNativeReadControl(input.ReadControlJSON, input.DBType)
	if err != nil {
		return model.Datasource{}, err
	}
	if readControl.Mongo != nil {
		member := net.JoinHostPort(input.Host, strconv.Itoa(input.Port))
		allowed := false
		for _, address := range readControl.Mongo.Members {
			allowed = allowed || address == member
		}
		if !allowed || (input.TLSMode != "strict" && input.TLSMode != "verify-full") ||
			input.TLSCAFile == "" || !filepath.IsAbs(input.TLSCAFile) || input.TLSServerName != "" ||
			input.TrustServerCertificate {
			return model.Datasource{}, fmt.Errorf("MongoDB replica control requires an allowed seed, verified TLS CA, and per-member certificate names")
		}
	}
	if readControl.Redis != nil {
		master := net.JoinHostPort(input.Host, strconv.Itoa(input.Port))
		allowed := false
		for _, address := range readControl.Redis.AllowedMasters {
			allowed = allowed || address == master
		}
		if !allowed || (input.TLSMode != "strict" && input.TLSMode != "verify-full") ||
			input.TLSCAFile == "" || !filepath.IsAbs(input.TLSCAFile) || input.TLSServerName != "" ||
			input.TrustServerCertificate || input.Username == "" ||
			input.Username == readControl.Redis.SentinelUsername {
			return model.Datasource{}, fmt.Errorf("Redis Sentinel control requires an allowed master, verified per-node TLS, and separate ACL identities")
		}
	}
	if readControl.ClickHouse != nil || readControl.Milvus != nil {
		if (input.TLSMode != "strict" && input.TLSMode != "verify-full") ||
			input.TrustServerCertificate || input.TLSCAFile == "" || !filepath.IsAbs(input.TLSCAFile) ||
			input.Username == "" {
			return model.Datasource{}, fmt.Errorf("controlled read profile requires verified TLS CA and an authenticated account")
		}
		if readControl.Milvus != nil && (input.Database != "default" || input.Username == "root") {
			return model.Datasource{}, fmt.Errorf("Milvus tenant scope requires the default database and a non-root account")
		}
	}
	if readControl.Oracle != nil {
		if input.TLSMode != "verify-full" || input.TLSCAFile == "" ||
			!filepath.IsAbs(input.TLSCAFile) || input.Username == "" ||
			strings.EqualFold(input.Username, "SYS") || strings.EqualFold(input.Username, "SYSTEM") ||
			strings.EqualFold(input.Username, "PDBADMIN") {
			return model.Datasource{}, fmt.Errorf("Oracle plan control requires verified TLS and a dedicated reader account")
		}
	}
	if input.DBType == string(model.DialectSQLServer) {
		if input.TLSMode == "" {
			input.TLSMode = "strict"
		}
		if input.TLSMode != "strict" && input.TLSMode != "verify-full" {
			return model.Datasource{}, fmt.Errorf("SQL Server tls_mode must be strict or verify-full")
		}
		if input.TLSMode == "strict" && input.TrustServerCertificate {
			return model.Datasource{}, fmt.Errorf("strict TLS cannot trust an unverified server certificate")
		}
	} else {
		if input.DBType == string(model.DialectOracle) {
			if input.TrustServerCertificate {
				return model.Datasource{}, fmt.Errorf("Oracle cannot trust an unverified server certificate")
			}
			switch input.TLSMode {
			case "":
				if input.TLSServerName != "" || input.TLSCAFile != "" {
					return model.Datasource{}, fmt.Errorf("Oracle certificate options require verify-full")
				}
			case "verify-full":
				if input.TLSCAFile == "" || !filepath.IsAbs(input.TLSCAFile) ||
					input.TLSServerName == "" || !strings.EqualFold(input.TLSServerName, input.Host) {
					return model.Datasource{}, fmt.Errorf("Oracle verify-full requires an absolute CA path and a certificate name matching the connection host")
				}
			default:
				return model.Datasource{}, fmt.Errorf("Oracle tls_mode must be verify-full")
			}
		}
		if input.DBType == string(model.DialectDM) {
			if input.TrustServerCertificate {
				return model.Datasource{}, fmt.Errorf("DM cannot trust an unverified server certificate")
			}
			switch input.TLSMode {
			case "":
				if input.TLSServerName != "" || input.TLSCAFile != "" {
					return model.Datasource{}, fmt.Errorf("DM certificate options require verify-full")
				}
			case "verify-full":
				if input.TLSCAFile == "" || !filepath.IsAbs(input.TLSCAFile) || input.TLSServerName == "" {
					return model.Datasource{}, fmt.Errorf("DM verify-full requires an absolute CA path and server name")
				}
			default:
				return model.Datasource{}, fmt.Errorf("DM tls_mode must be verify-full")
			}
		}
		if input.DBType == "highgo" &&
			(input.TLSMode != "" || input.TLSServerName != "" || input.TLSCAFile != "" || input.TrustServerCertificate) {
			return model.Datasource{}, fmt.Errorf("HighGo TLS options have not been verified")
		}
		if input.DBType == "milvus" && (input.TLSMode != "" || input.TLSServerName != "" || input.TLSCAFile != "") {
			if (input.TLSMode != "strict" && input.TLSMode != "verify-full") || input.TLSCAFile == "" ||
				!filepath.IsAbs(input.TLSCAFile) || input.TrustServerCertificate {
				return model.Datasource{}, fmt.Errorf("controlled Milvus requires verified TLS and an absolute CA path")
			}
			if input.Database != "default" || input.Username == "" || input.Username == "root" {
				return model.Datasource{}, fmt.Errorf("controlled Milvus requires default database and a non-root account")
			}
		}
		if input.DBType == "postgres" || input.DBType == string(model.DialectVastbase) || input.DBType == string(model.DialectOpenGauss) {
			databaseLabel := "PostgreSQL"
			if input.DBType == string(model.DialectVastbase) {
				databaseLabel = "Vastbase"
			} else if input.DBType == string(model.DialectOpenGauss) {
				databaseLabel = "openGauss"
			}
			if input.DBType == string(model.DialectOpenGauss) && input.TLSMode != "verify-full" {
				return model.Datasource{}, fmt.Errorf("openGauss requires verify-full TLS")
			}
			if input.TrustServerCertificate {
				return model.Datasource{}, fmt.Errorf("%s cannot trust an unverified server certificate", databaseLabel)
			}
			switch input.TLSMode {
			case "":
				if input.TLSServerName != "" || input.TLSCAFile != "" {
					return model.Datasource{}, fmt.Errorf("%s tls_mode is required with certificate options", databaseLabel)
				}
			case "disable":
				if input.TLSServerName != "" || input.TLSCAFile != "" {
					return model.Datasource{}, fmt.Errorf("%s disabled TLS cannot use certificate options", databaseLabel)
				}
			case "verify-full":
				if input.TLSCAFile == "" {
					return model.Datasource{}, fmt.Errorf("%s verify-full requires a CA file", databaseLabel)
				}
				if !filepath.IsAbs(input.TLSCAFile) {
					return model.Datasource{}, fmt.Errorf("%s CA file path must be absolute", databaseLabel)
				}
			default:
				return model.Datasource{}, fmt.Errorf("%s tls_mode must be disable or verify-full", databaseLabel)
			}
		}
		if input.DBType != "postgres" && input.DBType != string(model.DialectVastbase) && input.DBType != string(model.DialectOpenGauss) && input.DBType != string(model.DialectDM) && input.DBType != string(model.DialectOracle) && !model.IsNative(input.DBType) {
			input.TLSMode, input.TLSServerName, input.TLSCAFile = "", "", ""
		}
		input.TrustServerCertificate = false
	}
	return model.Datasource{
		ID: input.ID, Name: input.Name, DBType: input.DBType, Host: input.Host,
		Port: input.Port, Database: input.Database, Username: input.Username,
		ConnLimit: input.ConnLimit, StmtTimeoutMS: input.StmtTimeoutMS, RowLimit: input.RowLimit,
		TLSMode: input.TLSMode, TLSServerName: input.TLSServerName, TLSCAFile: input.TLSCAFile,
		ReadControlJSON:        input.ReadControlJSON,
		TrustServerCertificate: input.TrustServerCertificate,
	}, nil
}

func (handler *Handler) policiesList(writer http.ResponseWriter, request *http.Request) {
	page, size, err := parsePage(request)
	if err != nil {
		handler.fail(writer, http.StatusBadRequest, err.Error())
		return
	}
	search, err := parseInventorySearch(request)
	if err != nil {
		handler.fail(writer, http.StatusBadRequest, err.Error())
		return
	}
	var policies []model.Policy
	agentID, datasourceID := request.URL.Query().Get("agent_id"), request.URL.Query().Get("datasource_id")
	if agentID != "" && datasourceID != "" {
		policies, err = handler.deps.Runtime.Store.Policies().ListByAgentAndDatasource(request.Context(), agentID, datasourceID)
	} else if agentID != "" {
		policies, err = handler.deps.Runtime.Store.Policies().ListByAgent(request.Context(), agentID)
	} else {
		policies, err = handler.deps.Runtime.Store.Policies().List(request.Context())
	}
	if err != nil {
		handler.internal(writer, err)
		return
	}
	filtered := policies[:0]
	for _, policy := range policies {
		if (datasourceID == "" || policy.DatasourceID == datasourceID) && search.matches(policy.ID, policy.ObjectName) {
			filtered = append(filtered, policy)
		}
	}
	handler.ok(writer, paginateInventory(filtered, page, size, policyToView))
}

func policyFromInput(input policyInput) model.Policy {
	result := model.Policy{ID: input.ID, AgentID: input.AgentID, DatasourceID: input.DatasourceID, ObjectType: input.ObjectType, ObjectName: input.ObjectName, Columns: input.Columns, RelationBindingID: input.RelationBindingID, RowFilter: input.RowFilter, Action: input.Action}
	if input.ColumnPermissions != nil {
		result.ColumnPermissions = make([]model.PolicyColumnPermission, 0, len(*input.ColumnPermissions))
		for _, permission := range *input.ColumnPermissions {
			result.ColumnPermissions = append(result.ColumnPermissions, model.PolicyColumnPermission{
				PolicyID: input.ID, RelationEnrollmentID: permission.RelationEnrollmentID,
				ColumnOrdinal: permission.ColumnOrdinal, ColumnName: permission.ColumnName,
				ColumnTypeDigest: permission.ColumnTypeDigest, Usage: permission.Usage,
			})
		}
	}
	return result
}

func validatePolicyInput(input policyInput) error {
	if strings.TrimSpace(input.ID) == "" || input.AgentID == "" || input.DatasourceID == "" || input.ObjectName == "" {
		return fmt.Errorf("policy identity fields are required")
	}
	legacyTokens, err := legacyColumnTokens(input.Columns)
	if err != nil {
		return err
	}
	for _, token := range legacyTokens {
		if token == "*" {
			return fmt.Errorf("new wildcard column grants are forbidden")
		}
	}
	if input.ColumnPermissions != nil {
		seen := make(map[string]struct{}, len(*input.ColumnPermissions))
		for _, permission := range *input.ColumnPermissions {
			if permission.RelationEnrollmentID == "" || permission.ColumnOrdinal <= 0 || strings.TrimSpace(permission.ColumnName) == "" || permission.ColumnName == "*" || permission.ColumnTypeDigest == "" || (permission.Usage != "output" && permission.Usage != "reference") {
				return fmt.Errorf("invalid column permission")
			}
			key := permission.RelationEnrollmentID + "\x00" + strconv.Itoa(permission.ColumnOrdinal) + "\x00" + permission.Usage
			if _, duplicate := seen[key]; duplicate {
				return fmt.Errorf("duplicate column permission")
			}
			seen[key] = struct{}{}
		}
		if input.Columns != nil && !legacyPermissionsEquivalent(legacyTokens, *input.ColumnPermissions) {
			return errPolicyRepresentationsConflict
		}
	}
	// Row policy validation depends on the stored datasource dialect and
	// runs in savePolicy before any write.
	if input.RowFilter == nil {
		_, err = policy.NewResolver().Resolve([]model.Policy{policyFromInput(input)}, "readonly")
	}
	return err
}

var errInvalidRowPolicy = errors.New("invalid row filter datasource or authorization")

func (handler *Handler) savePolicy(ctx context.Context, input policyInput, revision int64) (model.Policy, error) {
	normalizePolicyRepresentations(&input)
	candidate := policyFromInput(input)
	candidate.LegacyUnrepresentable = input.ColumnPermissions != nil && input.Columns == nil
	metadata := handler.deps.Runtime.Store
	if input.RowFilter != nil {
		ds, err := metadata.Datasources().Get(ctx, input.DatasourceID)
		if err != nil || (ds.DBType != "postgres" && ds.DBType != "mysql") {
			return model.Policy{}, errInvalidRowPolicy
		}
		if rowfilter.IsMCPScope(input.RowFilter) {
			agent, err := metadata.Agents().Get(ctx, input.AgentID)
			if err != nil || agent.Level != "readonly" || agent.TenantID != ds.TenantID {
				return model.Policy{}, errInvalidRowPolicy
			}
			if b, reserved := handler.deps.Config.EffectiveMCP().CASBindingForAgent(agent.ID); reserved {
				configured, err := rowfilter.ParseMCPScope(*input.RowFilter)
				if !b.Enabled || err != nil || len(configured.Users) != 0 || b.TenantID != ds.TenantID || b.DatasourceID != ds.ID {
					return model.Policy{}, errInvalidRowPolicy
				}
			}
		}
		if ds.DBType == "mysql" {
			scope, err := rowfilter.ParseMCPScope(*input.RowFilter)
			if err != nil || !handler.deps.Config.ColumnAuthorization.Enabled || !handler.deps.Config.ColumnAuthorization.MySQLSingleTableEnabled {
				return model.Policy{}, errInvalidRowPolicy
			}
			if _, err := policy.NewResolver().ResolveWithMySQLRowPolicies([]model.Policy{candidate}, "readonly"); err != nil {
				return model.Policy{}, errInvalidRowPolicy
			}
			return metadata.SaveMySQLMCPScope(ctx, candidate, revision, func(s store.MCPScopeSnapshot) (func() error, error) {
				var review migrationResult
				grant, required := review.reviewTable(s, *input.RowFilter, scope)
				if len(review.Issues) != 0 || grant.ID == "" {
					return nil, errInvalidRowPolicy
				}
				release, err := handler.deps.Runtime.VerifyMCPScopeColumns(ctx, s.Datasource, grant, required)
				if err != nil {
					return release, errInvalidRowPolicy
				}
				return release, nil
			})
		}
		if _, err := policy.NewResolver().ResolveWithPostgresRowPolicies([]model.Policy{candidate}, "readonly"); err != nil {
			return model.Policy{}, errInvalidRowPolicy
		}
	}
	if revision == 0 {
		return metadata.Policies().Create(ctx, candidate)
	}
	return metadata.Policies().UpdateIfRevision(ctx, candidate, revision)
}

func (handler *Handler) validateKeyPolicyDatasource(ctx context.Context, input policyInput) error {
	if input.ObjectType != "key" && input.ObjectType != "key_field" {
		return nil
	}
	objectName := input.ObjectName
	if input.ObjectType == "key_field" {
		var err error
		objectName, _, err = policy.ParseHashFieldScope(input.ObjectName)
		if err != nil {
			return err
		}
	}
	datasource, err := handler.deps.Runtime.Store.Datasources().Get(ctx, input.DatasourceID)
	if err != nil || (datasource.DBType != "redis" && datasource.DBType != "valkey") {
		return fmt.Errorf("key policies require a Redis or Valkey datasource")
	}
	database, err := executor.RedisDatabaseNumber(datasource)
	if err != nil || !strings.HasPrefix(objectName, "db"+strconv.Itoa(database)+":") {
		return fmt.Errorf("key policy database must match datasource")
	}
	return nil
}

var errPolicyRepresentationsConflict = errors.New("legacy columns and column_permissions conflict")

func legacyColumnTokens(columns *string) ([]string, error) {
	if columns == nil || strings.TrimSpace(*columns) == "" {
		return nil, nil
	}
	parts := strings.Split(*columns, ",")
	result := make([]string, len(parts))
	for index, part := range parts {
		result[index] = strings.TrimSpace(part)
		if result[index] == "" {
			return nil, fmt.Errorf("empty legacy column token")
		}
	}
	return result, nil
}

func legacyPermissionsEquivalent(tokens []string, permissions []columnPermissionInput) bool {
	if len(permissions) != len(tokens)*2 {
		return false
	}
	want := make(map[string]int, len(tokens)*2)
	for _, token := range tokens {
		want[token+"\x00output"]++
		want[token+"\x00reference"]++
	}
	for _, permission := range permissions {
		key := permission.ColumnName + "\x00" + permission.Usage
		if want[key] == 0 {
			return false
		}
		want[key]--
	}
	return true
}

func normalizePolicyRepresentations(input *policyInput) {
	if input.ColumnPermissions == nil {
		return
	}
	permissions := *input.ColumnPermissions
	byName := make(map[string]uint8)
	order := make([]string, 0)
	for _, permission := range permissions {
		if _, exists := byName[permission.ColumnName]; !exists {
			order = append(order, permission.ColumnName)
		}
		if permission.Usage == "output" {
			byName[permission.ColumnName] |= 1
		} else {
			byName[permission.ColumnName] |= 2
		}
	}
	representable := true
	for _, bits := range byName {
		if bits != 3 {
			representable = false
			break
		}
	}
	if input.Columns == nil && representable {
		columns := strings.Join(order, ",")
		input.Columns = &columns
	}
}

func (handler *Handler) policiesCreate(writer http.ResponseWriter, request *http.Request) {
	var input policyInput
	if err := decodeJSON(writer, request, &input); err != nil {
		handler.fail(writer, 400, "invalid request body")
		return
	}
	if err := validatePolicyInput(input); err != nil {
		handler.fail(writer, 422, "invalid policy")
		return
	}
	if err := handler.validateKeyPolicyDatasource(request.Context(), input); err != nil {
		handler.fail(writer, 422, "invalid key policy datasource")
		return
	}
	created, err := handler.savePolicy(request.Context(), input, 0)
	if errors.Is(err, errInvalidRowPolicy) {
		handler.fail(writer, 422, "invalid row filter datasource")
		return
	}
	if err != nil {
		handler.fail(writer, 409, "policy already exists or is invalid")
		return
	}
	writer.Header().Set("ETag", policyETag(created.ID, created.Revision))
	handler.ok(writer, policyToView(created))
}

func (handler *Handler) policiesGet(writer http.ResponseWriter, request *http.Request) {
	stored, err := handler.deps.Runtime.Store.Policies().Get(request.Context(), request.PathValue("id"))
	if err != nil {
		handler.notFound(writer)
		return
	}
	writer.Header().Set("ETag", policyETag(stored.ID, stored.Revision))
	handler.ok(writer, policyToView(stored))
}

func (handler *Handler) policiesUpdate(writer http.ResponseWriter, request *http.Request) {
	id, expected, status := parsePolicyIfMatch(request)
	if status != 0 {
		handler.fail(writer, status, http.StatusText(status))
		return
	}
	if id != request.PathValue("id") {
		handler.fail(writer, http.StatusBadRequest, "If-Match policy does not match request path")
		return
	}
	current, err := handler.deps.Runtime.Store.Policies().Get(request.Context(), id)
	if err != nil {
		handler.notFound(writer)
		return
	}
	if current.Revision != expected {
		handler.fail(writer, http.StatusPreconditionFailed, "policy revision changed")
		return
	}
	var input policyInput
	if err := decodeJSON(writer, request, &input); err != nil {
		handler.fail(writer, 400, "invalid request body")
		return
	}
	input.ID = request.PathValue("id")
	// A generic editor omitting row_filter must never remove a person boundary.
	hadScope, wantsScope := rowfilter.IsMCPScope(current.RowFilter), rowfilter.IsMCPScope(input.RowFilter)
	if (hadScope || wantsScope) && (!wantsScope || current.RowFilter != nil && !hadScope || current.Action != "allow" || current.ObjectType != "table" || current.AgentID != input.AgentID || current.DatasourceID != input.DatasourceID || current.ObjectName != input.ObjectName || current.Columns != nil || current.RelationBindingID != nil || current.LegacyUnrepresentable) {
		handler.fail(writer, http.StatusConflict, "cannot replace or move a row access boundary")
		return
	}
	if current.LegacyUnrepresentable && input.Columns != nil && input.ColumnPermissions == nil {
		handler.fail(writer, http.StatusConflict, "legacy columns cannot represent the current policy")
		return
	}
	if err := validatePolicyInput(input); err != nil {
		handler.fail(writer, http.StatusUnprocessableEntity, "invalid policy")
		return
	}
	if err := handler.validateKeyPolicyDatasource(request.Context(), input); err != nil {
		handler.fail(writer, http.StatusUnprocessableEntity, "invalid key policy datasource")
		return
	}
	updated, err := handler.savePolicy(request.Context(), input, expected)
	if errors.Is(err, errInvalidRowPolicy) {
		handler.fail(writer, http.StatusUnprocessableEntity, "invalid row filter datasource")
		return
	}
	if err != nil {
		if errors.Is(err, store.ErrRevisionMismatch) {
			handler.fail(writer, http.StatusPreconditionFailed, "policy revision changed")
			return
		}
		if errors.Is(err, store.ErrPolicyUpdateWouldWiden) {
			handler.fail(writer, http.StatusConflict, "remove the table allow policy before changing this MySQL column policy scope")
			return
		}
		handler.notFound(writer)
		return
	}
	writer.Header().Set("ETag", policyETag(updated.ID, updated.Revision))
	handler.ok(writer, policyToView(updated))
}
func (handler *Handler) policiesDelete(writer http.ResponseWriter, request *http.Request) {
	id, expected, status := parsePolicyIfMatch(request)
	if status != 0 {
		handler.fail(writer, status, http.StatusText(status))
		return
	}
	if id != request.PathValue("id") {
		handler.fail(writer, http.StatusBadRequest, "If-Match policy does not match request path")
		return
	}
	if err := handler.deps.Runtime.Store.Policies().DeleteIfRevision(request.Context(), id, expected); err != nil {
		if errors.Is(err, store.ErrRevisionMismatch) {
			handler.fail(writer, http.StatusPreconditionFailed, "policy revision changed")
			return
		}
		if errors.Is(err, store.ErrPolicyDeleteWouldWiden) {
			handler.fail(writer, http.StatusConflict, "remove the table allow policy before deleting this MySQL column policy")
			return
		}
		handler.notFound(writer)
		return
	}
	handler.ok(writer, map[string]bool{"deleted": true})
}

func policyETag(id string, revision int64) string {
	return `"policy-` + base64.RawURLEncoding.EncodeToString([]byte(id)) + `-r` + strconv.FormatInt(revision, 10) + `"`
}

func parsePolicyIfMatch(request *http.Request) (string, int64, int) {
	values := request.Header.Values("If-Match")
	if len(values) == 0 {
		return "", 0, http.StatusPreconditionRequired
	}
	if len(values) != 1 {
		return "", 0, http.StatusBadRequest
	}
	value := values[0]
	if len(value) < len(`"policy--r1"`) || value[0] != '"' || value[len(value)-1] != '"' || strings.ContainsAny(value, " \t\r\n,") || strings.HasPrefix(value, `W/`) {
		return "", 0, http.StatusBadRequest
	}
	body := value[1 : len(value)-1]
	if !strings.HasPrefix(body, "policy-") {
		return "", 0, http.StatusBadRequest
	}
	encodedAndRevision := strings.TrimPrefix(body, "policy-")
	separator := strings.LastIndex(encodedAndRevision, "-r")
	if separator <= 0 {
		return "", 0, http.StatusBadRequest
	}
	encoded, revisionText := encodedAndRevision[:separator], encodedAndRevision[separator+2:]
	if revisionText == "" || revisionText[0] == '0' {
		return "", 0, http.StatusBadRequest
	}
	revision, err := strconv.ParseInt(revisionText, 10, 64)
	if err != nil || revision <= 0 {
		return "", 0, http.StatusBadRequest
	}
	decoded, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil || len(decoded) == 0 || base64.RawURLEncoding.EncodeToString(decoded) != encoded {
		return "", 0, http.StatusBadRequest
	}
	id := string(decoded)
	if !utf8.ValidString(id) || policyETag(id, revision) != value {
		return "", 0, http.StatusBadRequest
	}
	return id, revision, 0
}

func (handler *Handler) rulesList(writer http.ResponseWriter, request *http.Request) {
	listed, err := handler.deps.Runtime.Store.Rules().List(request.Context(), request.URL.Query().Get("db_type"))
	if err != nil {
		handler.internal(writer, err)
		return
	}
	page, size, err := parsePage(request)
	if err != nil {
		handler.fail(writer, 400, err.Error())
		return
	}
	handler.ok(writer, paginate(ruleToViews(listed), page, size))
}
func (handler *Handler) rulesCreate(writer http.ResponseWriter, request *http.Request) {
	var input ruleInput
	if err := decodeJSON(writer, request, &input); err != nil {
		handler.fail(writer, 400, "invalid request body")
		return
	}
	if input.ID == "" || input.DBType == "" || input.PatternType == "" {
		handler.fail(writer, 422, "rule identity fields are required")
		return
	}
	enabled := true
	if input.Enabled != nil {
		enabled = *input.Enabled
	}
	builtin := false
	if input.Builtin != nil {
		builtin = *input.Builtin
	}
	created, err := handler.deps.Runtime.Store.Rules().Create(request.Context(), model.Rule{ID: input.ID, DBType: input.DBType, Title: input.Title, RiskLevel: input.RiskLevel, PatternType: input.PatternType, Definition: input.Definition, Enabled: enabled, Builtin: builtin})
	if err != nil {
		handler.fail(writer, 409, "rule already exists or is invalid")
		return
	}
	handler.ok(writer, ruleToView(created))
}
func (handler *Handler) rulesUpdate(writer http.ResponseWriter, request *http.Request) {
	current, err := handler.deps.Runtime.Store.Rules().Get(request.Context(), request.PathValue("id"))
	if err != nil {
		handler.notFound(writer)
		return
	}
	var input ruleInput
	if err := decodeJSON(writer, request, &input); err != nil {
		handler.fail(writer, 400, "invalid request body")
		return
	}
	if current.Builtin {
		if input.Enabled != nil {
			current.Enabled = *input.Enabled
		}
		if input.Definition != "" {
			current.Definition = input.Definition
		}
	} else {
		if input.DBType != "" {
			current.DBType = input.DBType
		}
		if input.Title != "" {
			current.Title = input.Title
		}
		if input.RiskLevel != 0 {
			current.RiskLevel = input.RiskLevel
		}
		if input.PatternType != "" {
			current.PatternType = input.PatternType
		}
		if input.Definition != "" {
			current.Definition = input.Definition
		}
		if input.Enabled != nil {
			current.Enabled = *input.Enabled
		}
		if input.Builtin != nil {
			current.Builtin = *input.Builtin
		}
	}
	updated, err := handler.deps.Runtime.Store.Rules().Update(request.Context(), current)
	if err != nil {
		handler.internal(writer, err)
		return
	}
	handler.ok(writer, ruleToView(updated))
}
func (handler *Handler) rulesDelete(writer http.ResponseWriter, request *http.Request) {
	rule, err := handler.deps.Runtime.Store.Rules().Get(request.Context(), request.PathValue("id"))
	if err != nil {
		handler.notFound(writer)
		return
	}
	if rule.Builtin {
		handler.fail(writer, 403, "builtin rules cannot be deleted")
		return
	}
	if err := handler.deps.Runtime.Store.Rules().Delete(request.Context(), rule.ID); err != nil {
		handler.internal(writer, err)
		return
	}
	handler.ok(writer, map[string]bool{"deleted": true})
}

func validateMaskInput(input maskRuleInput) error {
	if input.ID == "" || input.ColumnName == "" {
		return fmt.Errorf("mask rule identity fields are required")
	}
	if !safeMaskScopeIdentifier(input.SchemaName) || !safeMaskScopeIdentifier(input.TableName) {
		return fmt.Errorf("schema_name or table_name is not a valid external identifier")
	}
	if input.SchemaName != "" && input.TableName == "" {
		return fmt.Errorf("schema_name must be provided together with table_name")
	}
	return mask.ValidateRule(maskRuleFromInput(input))
}

func maskRuleFromInput(input maskRuleInput) mask.Rule {
	return mask.Rule{
		Column:        input.ColumnName,
		SensitiveType: mask.SensitiveType(input.SensitiveType),
		Algorithm:     mask.Algorithm(input.Algo),
		Range:         rangeParamsFromInput(input),
	}
}

func rangeParamsFromInput(input maskRuleInput) *mask.RangeParams {
	if input.Algo != string(mask.AlgoRange) && input.RangeBucketWidth == nil &&
		input.RangeBucketOffset == nil && input.RangeGranularity == nil {
		return nil
	}
	params := &mask.RangeParams{}
	if input.RangeBucketWidth != nil {
		value := *input.RangeBucketWidth
		params.BucketWidth = &value
	}
	if input.RangeBucketOffset != nil {
		value := *input.RangeBucketOffset
		params.BucketOffset = &value
	}
	if input.RangeGranularity != nil {
		value := mask.RangeGranularity(*input.RangeGranularity)
		params.Granularity = &value
	}
	return params
}

func maskRuleModelFromInput(input maskRuleInput, enabled bool) model.MaskRule {
	rule := model.MaskRule{
		ID: input.ID, DatasourceID: input.DatasourceID, SchemaName: input.SchemaName, TableName: input.TableName,
		ColumnName: input.ColumnName, SensitiveType: input.SensitiveType, Algo: input.Algo,
		Enabled: enabled,
	}
	params := rangeParamsFromInput(input)
	if params == nil {
		return rule
	}
	if params.BucketWidth != nil {
		value := *params.BucketWidth
		rule.RangeBucketWidth = &value
	}
	if params.BucketOffset != nil {
		value := *params.BucketOffset
		rule.RangeBucketOffset = &value
	}
	if params.Granularity != nil {
		value := string(*params.Granularity)
		rule.RangeGranularity = &value
	}
	return rule
}

func normalizeMaskInput(input maskRuleInput) maskRuleInput {
	input.ColumnName = mask.NormalizeColumnName(input.ColumnName)
	if input.DatasourceID != nil {
		trimmed := strings.TrimSpace(*input.DatasourceID)
		if trimmed == "" {
			input.DatasourceID = nil
		} else {
			input.DatasourceID = stringPointer(trimmed)
		}
	}
	if input.Algo == string(mask.AlgoRange) {
		switch mask.SensitiveType(input.SensitiveType) {
		case mask.TypeNumber:
			if input.RangeBucketOffset == nil {
				value := int64(0)
				input.RangeBucketOffset = &value
			}
		case mask.TypeDate:
			if input.RangeGranularity == nil {
				value := string(mask.RangeYear)
				input.RangeGranularity = &value
			}
		}
	}
	return input
}

func (handler *Handler) validateMaskActivation(writer http.ResponseWriter, rule mask.Rule) bool {
	err := handler.deps.Runtime.ValidateRedactionActivation(rule)
	if err == nil {
		return true
	}
	if errors.Is(err, mask.ErrHashKeyRequired) {
		handler.maskRuleFailure(writer, http.StatusServiceUnavailable, "HASH_REDACTION_UNAVAILABLE", "hash redaction is unavailable")
		return false
	}
	handler.maskRuleFailure(writer, http.StatusUnprocessableEntity, "INVALID_MASK_RULE", "invalid mask rule")
	return false
}

type maskRuleConflictKind uint8

const (
	maskRuleNoConflict maskRuleConflictKind = iota
	maskRulePhysicalConflict
	maskRuleAlgorithmScopeConflict
)

func (handler *Handler) maskRuleConflict(
	ctx context.Context,
	candidate model.MaskRule,
	excludeID string,
) (maskRuleConflictKind, error) {
	rules, err := handler.deps.Runtime.Store.MaskRules().List(ctx)
	if err != nil {
		return maskRuleNoConflict, err
	}
	for _, rule := range rules {
		if rule.ID == excludeID || !sameMaskScope(rule.DatasourceID, candidate.DatasourceID) {
			continue
		}
		if mask.NormalizeColumnName(rule.ColumnName) != mask.NormalizeColumnName(candidate.ColumnName) {
			continue
		}
		if rule.SchemaName == candidate.SchemaName && rule.TableName == candidate.TableName {
			return maskRulePhysicalConflict, nil
		}
	}
	if !candidate.Enabled {
		return maskRuleNoConflict, nil
	}
	for _, rule := range rules {
		if rule.ID == excludeID || !rule.Enabled || !maskScopesOverlap(rule.DatasourceID, candidate.DatasourceID) ||
			mask.NormalizeColumnName(rule.ColumnName) != mask.NormalizeColumnName(candidate.ColumnName) {
			continue
		}
		oneGlobalOneTable := isGlobalColumnMaskRule(rule) != isGlobalColumnMaskRule(candidate) &&
			(isGlobalColumnMaskRule(rule) || isGlobalColumnMaskRule(candidate))
		if oneGlobalOneTable && !sameMaskAlgorithm(rule, candidate) {
			return maskRuleAlgorithmScopeConflict, nil
		}
	}
	return maskRuleNoConflict, nil
}

func isGlobalColumnMaskRule(rule model.MaskRule) bool {
	return rule.SchemaName == "" && rule.TableName == ""
}

func sameMaskAlgorithm(left, right model.MaskRule) bool {
	if left.Algo != right.Algo {
		return false
	}
	if left.Algo != string(mask.AlgoRange) {
		return true
	}
	if left.SensitiveType != right.SensitiveType {
		return false
	}
	switch mask.SensitiveType(left.SensitiveType) {
	case mask.TypeNumber:
		return equalOptionalInt64(left.RangeBucketWidth, right.RangeBucketWidth) &&
			optionalInt64(left.RangeBucketOffset, 0) == optionalInt64(right.RangeBucketOffset, 0)
	case mask.TypeDate:
		return optionalString(left.RangeGranularity, string(mask.RangeYear)) ==
			optionalString(right.RangeGranularity, string(mask.RangeYear))
	default:
		return false
	}
}

func equalOptionalInt64(left, right *int64) bool {
	return left == nil && right == nil || left != nil && right != nil && *left == *right
}

func optionalInt64(value *int64, fallback int64) int64 {
	if value == nil {
		return fallback
	}
	return *value
}

func optionalString(value *string, fallback string) string {
	if value == nil {
		return fallback
	}
	return *value
}

func sameMaskScope(left, right *string) bool {
	return normalizedMaskScope(left) == normalizedMaskScope(right)
}

func maskScopesOverlap(left, right *string) bool {
	leftScope, rightScope := normalizedMaskScope(left), normalizedMaskScope(right)
	return leftScope == "" || rightScope == "" || leftScope == rightScope
}

func normalizedMaskScope(scope *string) string {
	if scope == nil {
		return ""
	}
	return strings.TrimSpace(*scope)
}
func (handler *Handler) maskRulesList(writer http.ResponseWriter, request *http.Request) {
	var listed []model.MaskRule
	var err error
	if id := request.URL.Query().Get("datasource_id"); id != "" {
		listed, err = handler.deps.Runtime.Store.MaskRules().ListByDatasource(request.Context(), id)
	} else {
		listed, err = handler.listAllMaskRules(request.Context())
	}
	if err != nil {
		handler.internal(writer, err)
		return
	}
	page, size, err := parsePage(request)
	if err != nil {
		handler.fail(writer, 400, err.Error())
		return
	}
	handler.ok(writer, paginate(maskRuleToViews(listed), page, size))
}
func (handler *Handler) listAllMaskRules(ctx context.Context) ([]model.MaskRule, error) {
	return handler.deps.Runtime.Store.MaskRules().List(ctx)
}
func (handler *Handler) maskRulesCreate(writer http.ResponseWriter, request *http.Request) {
	var input maskRuleInput
	if err := decodeJSON(writer, request, &input); err != nil {
		handler.fail(writer, 400, "invalid request body")
		return
	}
	input = normalizeMaskInput(input)
	if err := validateMaskInput(input); err != nil {
		handler.maskRuleFailure(writer, http.StatusUnprocessableEntity, "INVALID_MASK_RULE", err.Error())
		return
	}
	enabled := true
	if input.Enabled != nil {
		enabled = *input.Enabled
	}
	if enabled {
		if !handler.validateMaskActivation(writer, maskRuleFromInput(input)) {
			return
		}
	}
	candidate := maskRuleModelFromInput(input, enabled)
	conflict, err := handler.maskRuleConflict(request.Context(), candidate, "")
	if err != nil {
		handler.internal(writer, err)
		return
	}
	if conflict == maskRulePhysicalConflict {
		handler.maskRuleFailure(writer, http.StatusConflict, "MASK_RULE_CONFLICT", "mask rule conflicts with an existing scope and column")
		return
	}
	if conflict == maskRuleAlgorithmScopeConflict {
		handler.maskRuleFailure(writer, http.StatusConflict, "MASK_RULE_SCOPE_CONFLICT", "global and table-level mask rules for this column use different algorithms; align the algorithms or delete one rule")
		return
	}
	created, err := handler.deps.Runtime.Store.MaskRules().Create(request.Context(), candidate)
	if err != nil {
		if store.IsMaskRuleConflict(err) {
			handler.maskRuleFailure(writer, http.StatusConflict, "MASK_RULE_CONFLICT", "mask rule conflicts with an existing scope and column")
			return
		}
		handler.fail(writer, 409, "mask rule already exists or is invalid")
		return
	}
	handler.ok(writer, maskRuleToView(created))
}
func (handler *Handler) maskRulesUpdate(writer http.ResponseWriter, request *http.Request) {
	var input maskRuleInput
	if err := decodeJSON(writer, request, &input); err != nil {
		handler.fail(writer, 400, "invalid request body")
		return
	}
	input.ID = request.PathValue("id")
	input = normalizeMaskInput(input)
	current, err := handler.deps.Runtime.Store.MaskRules().Get(request.Context(), input.ID)
	if err != nil {
		handler.notFound(writer)
		return
	}
	if err := validateMaskInput(input); err != nil {
		handler.maskRuleFailure(writer, http.StatusUnprocessableEntity, "INVALID_MASK_RULE", err.Error())
		return
	}
	enabled := current.Enabled
	if input.Enabled != nil {
		enabled = *input.Enabled
	}
	if enabled {
		if !handler.validateMaskActivation(writer, maskRuleFromInput(input)) {
			return
		}
	}
	candidate := maskRuleModelFromInput(input, enabled)
	conflict, err := handler.maskRuleConflict(request.Context(), candidate, input.ID)
	if err != nil {
		handler.internal(writer, err)
		return
	}
	if conflict == maskRulePhysicalConflict {
		handler.maskRuleFailure(writer, http.StatusConflict, "MASK_RULE_CONFLICT", "mask rule conflicts with an existing scope and column")
		return
	}
	if conflict == maskRuleAlgorithmScopeConflict {
		handler.maskRuleFailure(writer, http.StatusConflict, "MASK_RULE_SCOPE_CONFLICT", "global and table-level mask rules for this column use different algorithms; align the algorithms or delete one rule")
		return
	}
	updated, err := handler.deps.Runtime.Store.MaskRules().Update(request.Context(), candidate)
	if err != nil {
		if store.IsMaskRuleConflict(err) {
			handler.maskRuleFailure(writer, http.StatusConflict, "MASK_RULE_CONFLICT", "mask rule conflicts with an existing scope and column")
			return
		}
		handler.notFound(writer)
		return
	}
	handler.ok(writer, maskRuleToView(updated))
}
func (handler *Handler) maskRulesDelete(writer http.ResponseWriter, request *http.Request) {
	if err := handler.deps.Runtime.Store.MaskRules().Delete(request.Context(), request.PathValue("id")); err != nil {
		handler.notFound(writer)
		return
	}
	handler.ok(writer, map[string]bool{"deleted": true})
}

func auditFilterFromRequest(request *http.Request) (model.AuditFilter, error) {
	q := request.URL.Query()
	f := model.AuditFilter{Keyword: q.Get("keyword"), ObjectLike: q.Get("object")}
	if value := q.Get("agent_id"); value != "" {
		f.AgentID = &value
	}
	if value := q.Get("datasource_id"); value != "" {
		f.DatasourceID = &value
	}
	if value := q.Get("session_id"); value != "" {
		f.SessionID = &value
	}
	if value := q.Get("mcp_tool"); value != "" {
		f.MCPTool = &value
	}
	if value := q.Get("action"); value != "" {
		if len(value) > 128 || strings.ContainsAny(value, "\r\n") {
			return model.AuditFilter{}, fmt.Errorf("invalid action")
		}
		f.Action = &value
	}
	if ids, ok := q["mcp_trace_id"]; ok {
		if len(ids) != 1 || !mcptrace.Valid(ids[0]) {
			return model.AuditFilter{}, fmt.Errorf("invalid mcp_trace_id")
		}
		f.MCPTraceID = &ids[0]
	}
	if value := q.Get("task_grant_id"); value != "" {
		if len(value) > 128 || strings.ContainsAny(value, "\r\n") {
			return model.AuditFilter{}, fmt.Errorf("invalid task_grant_id")
		}
		f.TaskGrantID = &value
	}
	f.Decisions = splitCSV(q.Get("decisions"))
	f.StmtTypes = splitCSV(q.Get("stmt_types"))
	if value := q.Get("risk_min"); value != "" {
		parsed, err := parseInt(value)
		if err != nil {
			return model.AuditFilter{}, fmt.Errorf("invalid risk_min")
		}
		f.RiskMin = &parsed
	}
	if value := q.Get("risk_max"); value != "" {
		parsed, err := parseInt(value)
		if err != nil {
			return model.AuditFilter{}, fmt.Errorf("invalid risk_max")
		}
		f.RiskMax = &parsed
	}
	if value := q.Get("time_start"); value != "" {
		parsed, err := time.Parse(time.RFC3339, value)
		if err != nil {
			return model.AuditFilter{}, fmt.Errorf("invalid time_start")
		}
		f.TimeStart = &parsed
	}
	if value := q.Get("time_end"); value != "" {
		parsed, err := time.Parse(time.RFC3339, value)
		if err != nil {
			return model.AuditFilter{}, fmt.Errorf("invalid time_end")
		}
		f.TimeEnd = &parsed
	}
	return f, nil
}
func parseInt(value string) (int, error) {
	var sign, number int = 1, 0
	for index, r := range value {
		if index == 0 && r == '-' {
			sign = -1
			continue
		}
		if r < '0' || r > '9' {
			return 0, fmt.Errorf("invalid number")
		}
		number = number*10 + int(r-'0')
	}
	return sign * number, nil
}
func (handler *Handler) auditList(writer http.ResponseWriter, request *http.Request) {
	page, size, err := parsePage(request)
	if err != nil {
		handler.fail(writer, 400, err.Error())
		return
	}
	filter, err := auditFilterFromRequest(request)
	if err != nil {
		handler.fail(writer, 400, err.Error())
		return
	}
	listed, err := handler.deps.Runtime.Store.AuditLogs().FilteredPage(request.Context(), filter, page, size)
	if err != nil {
		handler.internal(writer, err)
		return
	}
	handler.ok(writer, pageResponse{
		Total: listed.Total, Page: listed.Page, PageSize: listed.PageSize, List: auditToViews(listed.List),
	})
}
func (handler *Handler) auditExport(writer http.ResponseWriter, request *http.Request) {
	format := request.URL.Query().Get("format")
	if format != "" && format != "jsonl" && format != "csv" && format != "pdf" && format != "archive" {
		handler.fail(writer, http.StatusBadRequest, "format must be csv, jsonl, pdf, or archive")
		return
	}
	filter, err := auditFilterFromRequest(request)
	if err != nil {
		handler.fail(writer, http.StatusBadRequest, err.Error())
		return
	}
	logs, err := handler.collectAuditExportLogs(request.Context(), filter)
	if err != nil {
		if errors.Is(err, errAuditExportLimit) {
			handler.fail(writer, http.StatusUnprocessableEntity, errAuditExportLimit.Error())
			return
		}
		handler.internal(writer, err)
		return
	}

	generatedAt := time.Now().UTC()
	var body []byte
	contentType := "application/x-ndjson"
	contentDisposition := "attachment; filename=agentsql-audit.jsonl"
	switch format {
	case "csv":
		body, err = renderAuditCSV(logs)
		contentType = "text/csv; charset=utf-8"
		contentDisposition = "attachment; filename=agentsql-audit.csv"
	case "pdf":
		body, err = compliance.RenderAuditPDF(logs, compliance.PDFOptions{GeneratedAt: generatedAt, Filters: auditCompliancePDFFilters(filter)})
		contentType = "application/pdf"
		contentDisposition = "attachment; filename=agentsql-audit.pdf"
	case "archive":
		body, err = renderAuditArchive(logs, filter, generatedAt)
		contentType = "application/zip"
		contentDisposition = "attachment; filename=agentsql-audit-archive.zip"
	default:
		body, err = renderAuditJSONL(logs)
	}
	if err != nil {
		handler.internal(writer, err)
		return
	}

	writer.Header().Set("Content-Type", contentType)
	writer.Header().Set("Content-Disposition", contentDisposition)
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	written, writeErr := writer.Write(body)
	if writeErr != nil || written != len(body) {
		return
	}
	if transactional, ok := writer.(interface{ AfterCommit(func()) }); ok {
		transactional.AfterCommit(func() {
			handler.recordAuditExportTrail(request, normalizedAuditExportFormat(format), len(logs), filter)
		})
		return
	}
	handler.recordAuditExportTrail(request, normalizedAuditExportFormat(format), len(logs), filter)
}

func (handler *Handler) approvalsList(writer http.ResponseWriter, request *http.Request) {
	page, size, err := parsePage(request)
	if err != nil {
		handler.fail(writer, 400, err.Error())
		return
	}
	listed, err := handler.deps.Runtime.Store.Approvals().ListPage(request.Context(), request.URL.Query().Get("status"), page, size)
	if err != nil {
		handler.internal(writer, err)
		return
	}
	handler.ok(writer, pageResponse{
		Total: listed.Total, Page: listed.Page, PageSize: listed.PageSize, List: approvalToViews(listed.List),
	})
}
func (handler *Handler) approvalsDecide(writer http.ResponseWriter, request *http.Request) {
	principal, ok := requestPrincipal(request)
	if !ok {
		handler.fail(writer, http.StatusUnauthorized, "unauthorized")
		return
	}
	id := request.PathValue("id")
	var input decideInput
	if err := decodeJSON(writer, request, &input); err != nil {
		handler.fail(writer, 400, "invalid request body")
		return
	}
	if input.Decision != "approve" && input.Decision != "reject" {
		handler.fail(writer, 422, "decision must be approve or reject")
		return
	}
	status := "approved"
	if input.Decision == "reject" {
		status = "rejected"
	}
	now := time.Now().UTC()
	var reason *string
	if strings.TrimSpace(input.Comment) != "" {
		reason = stringPointer(input.Comment)
	}
	updated, err := handler.deps.Runtime.Store.Approvals().DecidePending(
		request.Context(), id, status, principal.UserID, reason, now,
	)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			handler.notFound(writer)
			return
		}
		if errors.Is(err, store.ErrApprovalNotPending) {
			handler.fail(writer, 409, "approval is no longer pending")
			return
		}
		handler.internal(writer, err)
		return
	}
	handler.ok(writer, approvalToView(updated))
}

func (handler *Handler) dashboardSummary(writer http.ResponseWriter, request *http.Request) {
	days := 14
	if value := request.URL.Query().Get("days"); value != "" {
		parsed, err := parseInt(value)
		if err != nil || parsed < 1 || parsed > 90 {
			handler.fail(writer, 400, "days must be between 1 and 90")
			return
		}
		days = parsed
	}
	summary, err := handler.deps.Runtime.Store.Dashboard().Summary(request.Context(), days)
	if err != nil {
		handler.internal(writer, err)
		return
	}
	handler.ok(writer, summary)
}

func (handler *Handler) ok(writer http.ResponseWriter, data any) {
	handler.write(writer, http.StatusOK, 0, "ok", data)
}
func (handler *Handler) fail(writer http.ResponseWriter, status int, msg string) {
	handler.write(writer, status, status, msg, nil)
}
func (handler *Handler) maskRuleFailure(writer http.ResponseWriter, status int, code, message string) {
	handler.write(writer, status, status, message, struct {
		ErrorCode string `json:"error_code"`
	}{ErrorCode: code})
}
func (handler *Handler) notFound(writer http.ResponseWriter) {
	handler.fail(writer, http.StatusNotFound, "not found")
}
func (handler *Handler) internal(writer http.ResponseWriter, err error) {
	handler.logger.Error().Str("error_type", fmt.Sprintf("%T", err)).Msg("admin API internal error")
	handler.fail(writer, http.StatusInternalServerError, "internal error")
}
func (handler *Handler) refreshNotificationNames(ctx context.Context) {
	if err := handler.deps.Runtime.RefreshNotificationNames(ctx); err != nil {
		handler.logger.Warn().Str("error_type", fmt.Sprintf("%T", err)).
			Msg("notification name cache refresh failed; retaining previous snapshot")
	}
}
func (handler *Handler) write(writer http.ResponseWriter, status, code int, msg string, data any) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(apiResponse{Code: code, Msg: msg, Data: data})
}

func adminBearerToken(header string) (string, bool) {
	// Do NOT trim the whole header first: that would silently accept a trailing
	// space after the token. Require the exact single-space scheme and reject any
	// whitespace inside, before or after the token (fail-closed).
	if !strings.HasPrefix(header, "Bearer ") {
		return "", false
	}
	token := strings.TrimPrefix(header, "Bearer ")
	if token == "" || strings.ContainsAny(token, " \t\r\n") {
		return "", false
	}
	return token, true
}
func stringPointer(value string) *string { return &value }
