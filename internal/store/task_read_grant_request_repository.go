package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/google/uuid"
)

var (
	ErrTaskReadGrantRequestInvalid  = errors.New("invalid task read grant request")
	ErrTaskReadGrantRequestConflict = errors.New("task read grant request conflict")
	taskRequestKeyPattern           = regexp.MustCompile(`^[A-Za-z0-9._:-]{8,128}$`)
)

var externalTaskTicketPattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]{1,29}-[1-9][0-9]{0,11}$`)

const taskRequestColumns = `id, tenant_id, requester_user_id, agent_id, datasource_id,
	  risk_level, reviewer_role_id, ticket_reference,
	  sql_sha256, sql_ciphertext, request_digest, idempotency_key, expires_at, max_uses, status,
	  reviewer_user_id, reviewed_at, issued_at, grant_id, created_at,
	  (SELECT revoked_at FROM task_read_grants WHERE id = task_read_grant_requests.grant_id),
	  review_policy_revision, required_approvals,
	  COALESCE((SELECT revision FROM task_read_grant_review_policies p WHERE p.tenant_id=task_read_grant_requests.tenant_id
	     AND p.datasource_id=task_read_grant_requests.datasource_id), 0),
	  (SELECT count(*) FROM task_read_grant_review_steps s WHERE s.tenant_id=task_read_grant_requests.tenant_id
	     AND s.request_id=task_read_grant_requests.id AND s.decision='approved')`

// TaskReadGrantRequestRepository keeps approval and one-time issuance in the
// metadata database. The request stores encrypted SQL and no usable API key.
type TaskReadGrantRequestRepository struct {
	repositoryBase
	auditSeparate bool
	outbox        *ManagementAuditOutboxRepository
}

func taskRequestDigest(request model.TaskReadGrantRequest) string {
	input := strings.Join([]string{request.AgentID, request.DatasourceID,
		request.SQLSHA256, request.ExpiresAt.UTC().Format(time.RFC3339Nano)}, "\x00")
	// Preserve v0.8 idempotency digests for requests without a usage budget.
	if request.MaxUses != nil {
		input += "\x00max_uses=" + strconv.FormatInt(*request.MaxUses, 10)
	}
	if request.ReviewPolicyRevision > 0 {
		input += "\x00review_policy=" + strconv.FormatInt(request.ReviewPolicyRevision, 10) + ":" + strconv.Itoa(request.RequiredApprovals)
	}
	if request.RiskLevel == model.TaskReadGrantRiskHigh {
		input += "\x00risk=" + request.RiskLevel + "\x00reviewer_role=" + request.ReviewerRoleID
	}
	if request.TicketReference != "" {
		input += "\x00ticket=" + request.TicketReference
	}
	digest := sha256.Sum256([]byte(input))
	return hex.EncodeToString(digest[:])
}

func (repository *TaskReadGrantRequestRepository) normalizeReviewExpiry(request *model.TaskReadGrantRequest) {
	if repository.dialect == DialectPostgres && (request.ReviewPolicyRevision > 0 || request.TicketReference != "") {
		// PostgreSQL timestamps preserve microseconds. Hash the value that a
		// later approval will read back from the database.
		request.ExpiresAt = request.ExpiresAt.Truncate(time.Microsecond)
	}
}

func (repository *TaskReadGrantRequestRepository) Create(ctx context.Context, request model.TaskReadGrantRequest) (model.TaskReadGrantRequest, error) {
	tenantID, err := repository.requireTenant(ctx, "create task read grant request")
	if err != nil {
		return model.TaskReadGrantRequest{}, err
	}
	now := time.Now().UTC()
	if request.TenantID != tenantID || strings.TrimSpace(request.ID) == "" ||
		strings.TrimSpace(request.RequesterUserID) == "" || strings.TrimSpace(request.AgentID) == "" ||
		strings.TrimSpace(request.DatasourceID) == "" || validateAPIKeyHash(request.SQLSHA256) != nil ||
		strings.TrimSpace(request.SQLCiphertext) == "" ||
		!taskRequestKeyPattern.MatchString(request.IdempotencyKey) || !request.ExpiresAt.After(now) ||
		(request.TicketReference != "" && !externalTaskTicketPattern.MatchString(request.TicketReference)) ||
		request.ExpiresAt.After(now.Add(MaxTaskReadGrantDuration)) ||
		(request.MaxUses != nil && (*request.MaxUses < 1 || *request.MaxUses > MaxTaskReadGrantUses)) {
		return model.TaskReadGrantRequest{}, ErrTaskReadGrantRequestInvalid
	}
	request.Status = "pending"
	tx, err := repository.db.BeginTx(ctx, nil)
	if err != nil {
		return model.TaskReadGrantRequest{}, fmt.Errorf("create task read grant request: %w", err)
	}
	defer tx.Rollback()
	if err := repository.lockReviewScope(ctx, tx, tenantID, request.DatasourceID); err != nil {
		if errors.Is(err, ErrNotFound) {
			return model.TaskReadGrantRequest{}, ErrTaskReadGrantRequestInvalid
		}
		return model.TaskReadGrantRequest{}, err
	}
	if err := lockActiveUserIdentity(ctx, tx, repository.repositoryBase, tenantID, request.RequesterUserID, ""); err != nil {
		if errors.Is(err, ErrNotFound) {
			return model.TaskReadGrantRequest{}, ErrTaskReadGrantRequestInvalid
		}
		return model.TaskReadGrantRequest{}, err
	}
	stored, err := repository.byIdempotency(ctx, tx, request.RequesterUserID, request.IdempotencyKey)
	if err == nil {
		request.ReviewPolicyRevision = stored.ReviewPolicyRevision
		request.RequiredApprovals = stored.RequiredApprovals
		request.RiskLevel, request.ReviewerRoleID = stored.RiskLevel, stored.ReviewerRoleID
		repository.normalizeReviewExpiry(&request)
		if stored.RequestDigest != taskRequestDigest(request) {
			return model.TaskReadGrantRequest{}, ErrTaskReadGrantRequestConflict
		}
		return stored, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return model.TaskReadGrantRequest{}, err
	}
	policy, err := repository.reviewPolicy(ctx, tx, tenantID, request.DatasourceID)
	if err != nil {
		return model.TaskReadGrantRequest{}, err
	}
	request.ReviewPolicyRevision = policy.Revision
	request.RequiredApprovals = policy.RequiredApprovals
	request.RiskLevel, request.ReviewerRoleID = policy.RiskLevel, policy.ReviewerRoleID
	if request.RiskLevel == model.TaskReadGrantRiskHigh && request.TicketReference == "" {
		return model.TaskReadGrantRequest{}, ErrTaskReadGrantRequestInvalid
	}
	repository.normalizeReviewExpiry(&request)
	now = time.Now().UTC()
	if !request.ExpiresAt.After(now) || request.ExpiresAt.After(now.Add(time.Duration(policy.MaxValiditySeconds)*time.Second)) ||
		(policy.Revision > 0 && (request.MaxUses == nil || *request.MaxUses > policy.MaxUses)) {
		return model.TaskReadGrantRequest{}, ErrTaskReadGrantRequestInvalid
	}
	request.RequestDigest = taskRequestDigest(request)
	result, err := tx.ExecContext(ctx, repository.bind(`
INSERT INTO task_read_grant_requests
  (id, tenant_id, requester_user_id, agent_id, datasource_id, sql_sha256,
   sql_ciphertext, request_digest, idempotency_key, expires_at, max_uses, review_policy_revision, required_approvals,
   risk_level, reviewer_role_id, ticket_reference)
SELECT ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?
WHERE EXISTS (SELECT 1 FROM users WHERE id = ? AND tenant_id = ? AND status = 'active')
  AND EXISTS (SELECT 1 FROM tenants WHERE id = ? AND status = 'active' AND agent_access_mode IN ('policy', 'read_only'))
  AND EXISTS (SELECT 1 FROM agents WHERE id = ? AND tenant_id = ? AND status = 'active'
              AND (expires_at IS NULL OR expires_at > ?))
  AND EXISTS (SELECT 1 FROM datasources WHERE id = ? AND tenant_id = ?)
ON CONFLICT (tenant_id, requester_user_id, idempotency_key) DO NOTHING`),
		request.ID, tenantID, request.RequesterUserID, request.AgentID, request.DatasourceID,
		request.SQLSHA256, request.SQLCiphertext, request.RequestDigest, request.IdempotencyKey, request.ExpiresAt.UTC(), request.MaxUses,
		request.ReviewPolicyRevision, request.RequiredApprovals,
		request.RiskLevel, request.ReviewerRoleID, request.TicketReference,
		request.RequesterUserID, tenantID, tenantID, request.AgentID, tenantID, now,
		request.DatasourceID, tenantID)
	if err != nil {
		return model.TaskReadGrantRequest{}, fmt.Errorf("create task read grant request: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return model.TaskReadGrantRequest{}, fmt.Errorf("create task read grant request: %w", err)
	}
	if affected == 1 {
		if err := repository.writeAudit(ctx, tx, request, "task_read_grant_request", request.RequesterUserID); err != nil {
			return model.TaskReadGrantRequest{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return model.TaskReadGrantRequest{}, fmt.Errorf("commit task read grant request: %w", err)
	}
	stored, err = repository.byIdempotency(ctx, repository.db, request.RequesterUserID, request.IdempotencyKey)
	if errors.Is(err, sql.ErrNoRows) {
		return model.TaskReadGrantRequest{}, ErrTaskReadGrantRequestInvalid
	}
	if err != nil {
		return model.TaskReadGrantRequest{}, err
	}
	if stored.RequestDigest != request.RequestDigest {
		return model.TaskReadGrantRequest{}, ErrTaskReadGrantRequestConflict
	}
	return stored, nil
}

func (repository *TaskReadGrantRequestRepository) byIdempotency(ctx context.Context, database taskReviewPolicyReader, requesterID, key string) (model.TaskReadGrantRequest, error) {
	tenantID, err := repository.requireTenant(ctx, "get task read grant request")
	if err != nil {
		return model.TaskReadGrantRequest{}, err
	}
	request, err := scanTaskReadGrantRequest(database.QueryRowContext(ctx, repository.bind(`SELECT `+taskRequestColumns+`
FROM task_read_grant_requests WHERE tenant_id = ? AND requester_user_id = ? AND idempotency_key = ?`), tenantID, requesterID, key))
	if errors.Is(err, sql.ErrNoRows) {
		return model.TaskReadGrantRequest{}, err
	}
	if err != nil {
		return model.TaskReadGrantRequest{}, fmt.Errorf("get task read grant request: %w", err)
	}
	return request, nil
}

func (repository *TaskReadGrantRequestRepository) Get(ctx context.Context, id string) (model.TaskReadGrantRequest, error) {
	tenantID, err := repository.requireTenant(ctx, "get task read grant request")
	if err != nil {
		return model.TaskReadGrantRequest{}, err
	}
	request, err := scanTaskReadGrantRequest(repository.db.QueryRowContext(ctx, repository.bind(`SELECT `+taskRequestColumns+`
FROM task_read_grant_requests WHERE id = ? AND tenant_id = ?`), id, tenantID))
	if errors.Is(err, sql.ErrNoRows) {
		return model.TaskReadGrantRequest{}, ErrNotFound
	}
	if err != nil {
		return model.TaskReadGrantRequest{}, fmt.Errorf("get task read grant request: %w", err)
	}
	return request, nil
}

func (repository *TaskReadGrantRequestRepository) List(ctx context.Context, requesterID string, reviewer bool) ([]model.TaskReadGrantRequest, error) {
	return repository.ListByAgent(ctx, requesterID, reviewer, "")
}

func (repository *TaskReadGrantRequestRepository) ListByAgent(ctx context.Context, requesterID string, reviewer bool, agentID string) ([]model.TaskReadGrantRequest, error) {
	items, err := repository.VisibleReviews(ctx, requesterID, reviewer, agentID, "")
	if err != nil {
		return nil, err
	}
	requests := make([]model.TaskReadGrantRequest, 0, len(items))
	for _, item := range items {
		requests = append(requests, item.Request)
	}
	return requests, nil
}

// TaskGrantReviewItem is a point-in-time hint. Only Review can record a decision.
type TaskGrantReviewItem struct {
	Request   model.TaskReadGrantRequest
	CanReview bool
}

// VisibleReviews applies tenant and direct-role visibility to both list and detail reads.
func (repository *TaskReadGrantRequestRepository) VisibleReviews(ctx context.Context, requesterID string, reviewer bool, agentID, requestID string) ([]TaskGrantReviewItem, error) {
	tenantID, err := repository.requireTenant(ctx, "list task read grant requests")
	if err != nil {
		return nil, err
	}
	// Membership, the current policy and prior decisions share one read.
	query := `SELECT ` + taskRequestColumns + `,
  CASE WHEN status='pending' AND requester_user_id<>?
  AND EXISTS (SELECT 1 FROM users u WHERE u.tenant_id=task_read_grant_requests.tenant_id
    AND u.id=task_read_grant_requests.requester_user_id AND u.status='active')
  AND EXISTS (SELECT 1 FROM users u WHERE u.tenant_id=task_read_grant_requests.tenant_id AND u.id=? AND u.status='active')
  AND NOT EXISTS (SELECT 1 FROM task_read_grant_review_steps s WHERE s.tenant_id=task_read_grant_requests.tenant_id
    AND s.request_id=task_read_grant_requests.id AND s.reviewer_user_id=?)
  AND EXISTS (SELECT 1 FROM datasources d LEFT JOIN task_read_grant_review_policies p
    ON p.tenant_id=d.tenant_id AND p.datasource_id=d.id
    WHERE d.tenant_id=task_read_grant_requests.tenant_id AND d.id=task_read_grant_requests.datasource_id
    AND COALESCE(p.required_approvals,1)=task_read_grant_requests.required_approvals
    AND COALESCE(p.risk_level,'standard')=task_read_grant_requests.risk_level
    AND COALESCE(p.reviewer_role_id,'')=task_read_grant_requests.reviewer_role_id)
  THEN 1 ELSE 0 END
 FROM task_read_grant_requests WHERE tenant_id = ?`
	args := []any{requesterID, requesterID, requesterID, tenantID}
	if requestID != "" {
		query += ` AND id = ?`
		args = append(args, requestID)
	}
	if !reviewer {
		query += ` AND requester_user_id = ?`
		args = append(args, requesterID)
	} else {
		query += ` AND (requester_user_id=? OR risk_level='standard' OR (risk_level='high' AND reviewer_role_id<>'' AND EXISTS (
SELECT 1 FROM user_roles ur WHERE ur.tenant_id=task_read_grant_requests.tenant_id
  AND ur.user_id=? AND ur.role_id=task_read_grant_requests.reviewer_role_id)))`
		args = append(args, requesterID, requesterID)
	}
	if agentID != "" {
		query += ` AND agent_id = ?`
		args = append(args, agentID)
	}
	query += ` ORDER BY created_at DESC, id DESC`
	rows, err := repository.db.QueryContext(ctx, repository.bind(query), args...)
	if err != nil {
		return nil, fmt.Errorf("list task read grant requests: %w", err)
	}
	defer rows.Close()
	requests := make([]TaskGrantReviewItem, 0)
	for rows.Next() {
		var eligible int
		request, scanErr := scanTaskReadGrantRequest(rows, &eligible)
		if scanErr != nil {
			return nil, fmt.Errorf("scan task read grant requests: %w", scanErr)
		}
		requests = append(requests, TaskGrantReviewItem{
			Request: request,
			CanReview: reviewer && eligible == 1 && !request.ReviewPolicyChanged &&
				request.CompletedApprovals < request.RequiredApprovals && repository.validReviewDigest(request),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate task read grant requests: %w", err)
	}
	now := time.Now().UTC()
	for i := range requests {
		requests[i].CanReview = requests[i].CanReview && requests[i].Request.ExpiresAt.After(now)
	}
	return requests, nil
}

func (repository *TaskReadGrantRequestRepository) Review(ctx context.Context, id, reviewerID string, approve bool) (model.TaskReadGrantRequest, error) {
	return repository.review(ctx, id, reviewerID, approve, "", -1)
}

// ReviewAtStep rejects a stale confirmation after locking the request row.
func (repository *TaskReadGrantRequestRepository) ReviewAtStep(ctx context.Context, id, reviewerID string, approve bool, digest string, completed int) (model.TaskReadGrantRequest, error) {
	if digest == "" || completed < 0 {
		return model.TaskReadGrantRequest{}, ErrTaskReadGrantRequestConflict
	}
	return repository.review(ctx, id, reviewerID, approve, digest, completed)
}

func (repository *TaskReadGrantRequestRepository) review(ctx context.Context, id, reviewerID string, approve bool, digest string, completed int) (model.TaskReadGrantRequest, error) {
	tenantID, err := repository.requireTenant(ctx, "review task read grant request")
	if err != nil {
		return model.TaskReadGrantRequest{}, err
	}
	tx, err := repository.db.BeginTx(ctx, nil)
	if err != nil {
		return model.TaskReadGrantRequest{}, fmt.Errorf("review task read grant request: %w", err)
	}
	defer tx.Rollback()
	request, err := repository.lockRequestForReview(ctx, tx, tenantID, id)
	if err != nil {
		return model.TaskReadGrantRequest{}, err
	}
	if completed >= 0 && (request.RequestDigest != digest || request.CompletedApprovals != completed) {
		return model.TaskReadGrantRequest{}, ErrTaskReadGrantRequestConflict
	}
	if request.Status != "pending" || request.RequesterUserID == reviewerID ||
		request.CompletedApprovals >= request.RequiredApprovals {
		return model.TaskReadGrantRequest{}, ErrTaskReadGrantRequestConflict
	}
	reviewers := []string{reviewerID}
	if approve && request.RiskLevel == model.TaskReadGrantRiskHigh && request.CompletedApprovals > 0 {
		previous, readErr := repository.approvedReviewerIDs(ctx, tx, request)
		if readErr != nil {
			return model.TaskReadGrantRequest{}, readErr
		}
		if len(previous) != request.CompletedApprovals {
			return model.TaskReadGrantRequest{}, ErrTaskReadGrantRequestConflict
		}
		for _, id := range previous {
			if id == reviewerID {
				return model.TaskReadGrantRequest{}, ErrTaskReadGrantRequestConflict
			}
		}
		reviewers = append(reviewers, previous...)
		sort.Strings(reviewers)
	}
	for _, id := range reviewers {
		if err := lockActiveUserIdentity(ctx, tx, repository.repositoryBase, tenantID, id, ""); err != nil {
			if errors.Is(err, ErrNotFound) {
				return model.TaskReadGrantRequest{}, ErrTaskReadGrantRequestConflict
			}
			return model.TaskReadGrantRequest{}, err
		}
	}
	for _, id := range reviewers {
		if err := repository.checkTaskRiskReviewer(ctx, tx, request, id, true); err != nil {
			return model.TaskReadGrantRequest{}, err
		}
	}
	now := time.Now().UTC()
	if !request.ExpiresAt.After(now) {
		return model.TaskReadGrantRequest{}, ErrTaskReadGrantRequestConflict
	}
	status, decision, action := "rejected", "rejected", "task_read_grant_reject"
	var finalReviewer *string = &reviewerID
	var finalReviewTime *time.Time = &now
	if approve {
		status, decision, action = "approved", "approved", "task_read_grant_approve"
		if request.CompletedApprovals+1 < request.RequiredApprovals {
			status, action = "pending", "task_read_grant_approve_step"
			finalReviewer, finalReviewTime = nil, nil
		}
	}
	result, err := tx.ExecContext(ctx, repository.bind(`
INSERT INTO task_read_grant_review_steps
  (tenant_id,request_id,step,reviewer_user_id,request_digest,decision,created_at)
VALUES (?,?,?,?,?,?,?)
ON CONFLICT (tenant_id,request_id,reviewer_user_id) DO NOTHING`),
		tenantID, id, request.CompletedApprovals+1, reviewerID, request.RequestDigest, decision, now)
	if err != nil {
		return model.TaskReadGrantRequest{}, fmt.Errorf("record task read grant review step: %w", err)
	}
	if err := checkRowsAffected(result, "task grant reviewer", reviewerID); err != nil {
		if errors.Is(err, ErrNotFound) {
			return model.TaskReadGrantRequest{}, ErrTaskReadGrantRequestConflict
		}
		return model.TaskReadGrantRequest{}, err
	}
	result, err = tx.ExecContext(ctx, repository.bind(`
UPDATE task_read_grant_requests SET status = ?, reviewer_user_id = ?, reviewed_at = ?
WHERE id = ? AND tenant_id = ? AND requester_user_id <> ? AND status = 'pending'
  AND expires_at > ?
  AND EXISTS (SELECT 1 FROM users WHERE id = task_read_grant_requests.requester_user_id AND tenant_id = ? AND status = 'active')
  AND EXISTS (SELECT 1 FROM users WHERE id = ? AND tenant_id = ? AND status = 'active')`),
		status, finalReviewer, finalReviewTime, id, tenantID, reviewerID, now, tenantID, reviewerID, tenantID)
	if err != nil {
		return model.TaskReadGrantRequest{}, fmt.Errorf("review task read grant request: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return model.TaskReadGrantRequest{}, err
	}
	if affected != 1 {
		return model.TaskReadGrantRequest{}, ErrTaskReadGrantRequestConflict
	}
	request, err = scanTaskReadGrantRequest(tx.QueryRowContext(ctx, repository.bind(`SELECT `+taskRequestColumns+`
FROM task_read_grant_requests WHERE id = ? AND tenant_id = ?`), id, tenantID))
	if err != nil {
		return model.TaskReadGrantRequest{}, err
	}
	if err := repository.writeAudit(ctx, tx, request, action, reviewerID); err != nil {
		return model.TaskReadGrantRequest{}, err
	}
	if err := tx.Commit(); err != nil {
		return model.TaskReadGrantRequest{}, fmt.Errorf("commit task read grant review: %w", err)
	}
	return request, nil
}

// Issue atomically marks one approved request and inserts its only grant. A
// repeated or concurrent call cannot create another usable key.
func (repository *TaskReadGrantRequestRepository) Issue(ctx context.Context, id, requesterID, grantID, keyHash string) (model.TaskReadGrantRequest, error) {
	tenantID, err := repository.requireTenant(ctx, "issue task read grant")
	if err != nil {
		return model.TaskReadGrantRequest{}, err
	}
	if grantID == "" || validateAPIKeyHash(keyHash) != nil {
		return model.TaskReadGrantRequest{}, ErrTaskReadGrantRequestInvalid
	}
	tx, err := repository.db.BeginTx(ctx, nil)
	if err != nil {
		return model.TaskReadGrantRequest{}, fmt.Errorf("issue task read grant: %w", err)
	}
	defer tx.Rollback()
	request, err := repository.lockRequestForReview(ctx, tx, tenantID, id)
	if err != nil {
		return model.TaskReadGrantRequest{}, err
	}
	if request.Status != "approved" || request.RequesterUserID != requesterID || request.ReviewerUserID == nil {
		return model.TaskReadGrantRequest{}, ErrTaskReadGrantRequestConflict
	}
	reviewers, err := repository.issueReviewers(ctx, tx, request)
	if err != nil {
		return model.TaskReadGrantRequest{}, err
	}
	// All issuers acquire identity rows in the same order, including when
	// reviewers and requesters are exchanged across different datasources.
	users := append([]string{requesterID}, reviewers...)
	sort.Strings(users)
	for _, userID := range users {
		if err := lockActiveUserIdentity(ctx, tx, repository.repositoryBase, tenantID, userID, ""); err != nil {
			if errors.Is(err, ErrNotFound) {
				return model.TaskReadGrantRequest{}, ErrTaskReadGrantRequestConflict
			}
			return model.TaskReadGrantRequest{}, err
		}
	}
	for _, reviewer := range reviewers {
		if err := repository.checkTaskRiskReviewer(ctx, tx, request, reviewer, true); err != nil {
			return model.TaskReadGrantRequest{}, err
		}
	}
	now := time.Now().UTC()
	result, err := tx.ExecContext(ctx, repository.bind(`
UPDATE task_read_grant_requests SET status = 'issued', issued_at = ?, grant_id = ?
WHERE id = ? AND tenant_id = ? AND requester_user_id = ? AND status = 'approved'
  AND expires_at > ? AND reviewer_user_id IS NOT NULL AND reviewer_user_id <> requester_user_id
  AND EXISTS (SELECT 1 FROM users WHERE id = ? AND tenant_id = ? AND status = 'active')
  AND EXISTS (SELECT 1 FROM users WHERE id = reviewer_user_id AND tenant_id = ? AND status = 'active')`),
		now, grantID, id, tenantID, requesterID, now, requesterID, tenantID, tenantID)
	if err != nil {
		return model.TaskReadGrantRequest{}, fmt.Errorf("issue task read grant: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return model.TaskReadGrantRequest{}, err
	}
	if affected != 1 {
		return model.TaskReadGrantRequest{}, ErrTaskReadGrantRequestConflict
	}
	result, err = tx.ExecContext(ctx, repository.bind(`
INSERT INTO task_read_grants
  (id, tenant_id, issuer_user_id, agent_id, datasource_id, sql_sha256, key_hash, expires_at, max_uses)
SELECT ?, r.tenant_id, r.requester_user_id, r.agent_id, r.datasource_id, r.sql_sha256, ?, r.expires_at, r.max_uses
FROM task_read_grant_requests AS r
WHERE r.id = ? AND r.tenant_id = ? AND r.status = 'issued'
  AND EXISTS (SELECT 1 FROM tenants WHERE id = r.tenant_id AND status = 'active'
              AND agent_access_mode IN ('policy', 'read_only'))
  AND EXISTS (SELECT 1 FROM agents WHERE id = r.agent_id AND tenant_id = r.tenant_id
              AND status = 'active' AND (expires_at IS NULL OR expires_at > ?))
  AND EXISTS (SELECT 1 FROM datasources WHERE id = r.datasource_id AND tenant_id = r.tenant_id)`),
		grantID, keyHash, id, tenantID, now)
	if err != nil {
		return model.TaskReadGrantRequest{}, fmt.Errorf("issue task read grant: %w", err)
	}
	affected, err = result.RowsAffected()
	if err != nil {
		return model.TaskReadGrantRequest{}, err
	}
	if affected != 1 {
		return model.TaskReadGrantRequest{}, ErrTaskReadGrantRequestConflict
	}
	request, err = scanTaskReadGrantRequest(tx.QueryRowContext(ctx, repository.bind(`SELECT `+taskRequestColumns+`
FROM task_read_grant_requests WHERE id = ? AND tenant_id = ?`), id, tenantID))
	if err != nil {
		return model.TaskReadGrantRequest{}, err
	}
	if err := repository.writeAudit(ctx, tx, request, "task_read_grant_issue", requesterID); err != nil {
		return model.TaskReadGrantRequest{}, err
	}
	if err := tx.Commit(); err != nil {
		return model.TaskReadGrantRequest{}, fmt.Errorf("commit task read grant issuance: %w", err)
	}
	return request, nil
}

func (repository *TaskReadGrantRequestRepository) writeAudit(ctx context.Context, tx *sql.Tx, request model.TaskReadGrantRequest, action, actorID string) error {
	details, err := json.Marshal(struct {
		RequestID            string  `json:"request_id"`
		AgentID              string  `json:"agent_id"`
		DatasourceID         string  `json:"datasource_id"`
		GrantID              *string `json:"grant_id,omitempty"`
		SQLSHA256            string  `json:"sql_sha256"`
		MaxUses              *int64  `json:"max_uses,omitempty"`
		Status               string  `json:"status"`
		ReviewPolicyRevision int64   `json:"review_policy_revision"`
		RequiredApprovals    int     `json:"required_approvals"`
		CompletedApprovals   int     `json:"completed_approvals"`
		RiskLevel            string  `json:"risk_level"`
		ReviewerRoleID       string  `json:"reviewer_role_id,omitempty"`
		TicketReference      string  `json:"ticket_reference,omitempty"`
	}{request.ID, request.AgentID, request.DatasourceID, request.GrantID, request.SQLSHA256, request.MaxUses, request.Status,
		request.ReviewPolicyRevision, request.RequiredApprovals, request.CompletedApprovals, request.RiskLevel, request.ReviewerRoleID, request.TicketReference})
	if err != nil {
		return err
	}
	return repository.writeReviewAudit(ctx, tx, request.TenantID, &request.AgentID, &request.DatasourceID, action, actorID, string(details))
}

func (repository *TaskReadGrantRequestRepository) writeReviewAudit(ctx context.Context, tx *sql.Tx, tenantID string, agentID, datasourceID *string, action, actorID, details string) error {
	eventID := uuid.NewString()
	if repository.auditSeparate {
		return repository.outbox.Append(ctx, tx, model.ManagementAuditOutbox{
			EventUUID: eventID, Action: action, ActorType: "user", ActorID: actorID,
			DetailsJSON: details,
		})
	}
	actorType := "user"
	_, err := insertAuditLog(ctx, tx, repository.dialect, model.AuditLog{
		TenantID: tenantID, AgentID: agentID, DatasourceID: datasourceID,
		Decision: string(model.DecisionAllow), Action: &action, ActorType: &actorType,
		ActorID: &actorID, DetailsJSON: &details, EventUUID: &eventID,
	})
	return err
}

func scanTaskReadGrantRequest(scanner rowScanner, extra ...any) (model.TaskReadGrantRequest, error) {
	var request model.TaskReadGrantRequest
	var reviewer, grantID sql.NullString
	var maxUses sql.NullInt64
	var currentPolicyRevision int64
	var expiresAt, reviewedAt, issuedAt, createdAt, grantRevokedAt databaseTimestamp
	columns := []any{&request.ID, &request.TenantID, &request.RequesterUserID,
		&request.AgentID, &request.DatasourceID, &request.RiskLevel, &request.ReviewerRoleID,
		&request.TicketReference, &request.SQLSHA256, &request.SQLCiphertext,
		&request.RequestDigest, &request.IdempotencyKey, &expiresAt, &maxUses, &request.Status,
		&reviewer, &reviewedAt, &issuedAt, &grantID, &createdAt, &grantRevokedAt,
		&request.ReviewPolicyRevision, &request.RequiredApprovals, &currentPolicyRevision, &request.CompletedApprovals}
	if err := scanner.Scan(append(columns, extra...)...); err != nil {
		return model.TaskReadGrantRequest{}, err
	}
	var err error
	request.ExpiresAt, err = expiresAt.required("task_read_grant_requests.expires_at")
	if err != nil {
		return model.TaskReadGrantRequest{}, err
	}
	request.CreatedAt, err = createdAt.required("task_read_grant_requests.created_at")
	if err != nil {
		return model.TaskReadGrantRequest{}, err
	}
	request.ReviewerUserID = stringPointer(reviewer)
	request.ReviewPolicyChanged = (request.Status == "pending" || request.Status == "approved") &&
		request.ReviewPolicyRevision != currentPolicyRevision
	if request.ReviewPolicyRevision == 0 && request.CompletedApprovals == 0 &&
		(request.Status == "approved" || request.Status == "issued") && request.ReviewerUserID != nil {
		request.CompletedApprovals = 1
	}
	if maxUses.Valid {
		request.MaxUses = &maxUses.Int64
	}
	request.GrantID = stringPointer(grantID)
	request.GrantRevokedAt = grantRevokedAt.pointer()
	request.ReviewedAt = reviewedAt.pointer()
	request.IssuedAt = issuedAt.pointer()
	return request, nil
}
