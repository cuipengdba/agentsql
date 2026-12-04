package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/cuipengdba/agentsql/internal/model"
)

const maxTaskGrantValiditySeconds = int64(MaxTaskReadGrantDuration / time.Second)

type taskReviewPolicyReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// The datasource row also serializes the initial policy change, when there
// is no policy row to lock yet. The visible datasource revision stays intact.
func (repository *TaskReadGrantRequestRepository) lockReviewScope(ctx context.Context, tx *sql.Tx, tenantID, datasourceID string) error {
	result, err := tx.ExecContext(ctx, repository.bind(`
UPDATE datasources SET updated_at=updated_at WHERE tenant_id=? AND id=?`), tenantID, datasourceID)
	if err != nil {
		return fmt.Errorf("lock task grant review policy: %w", err)
	}
	return checkRowsAffected(result, "datasource", datasourceID)
}

func (repository *TaskReadGrantRequestRepository) reviewPolicy(ctx context.Context, database taskReviewPolicyReader, tenantID, datasourceID string) (model.TaskReadGrantReviewPolicy, error) {
	policy := model.TaskReadGrantReviewPolicy{DatasourceID: datasourceID}
	var updatedAt databaseTimestamp
	err := database.QueryRowContext(ctx, repository.bind(`
SELECT COALESCE(p.revision,0), COALESCE(p.required_approvals,1),
       COALESCE(p.max_validity_seconds,?), COALESCE(p.max_uses,?),
       COALESCE(p.updated_by,''), p.updated_at
FROM datasources AS d LEFT JOIN task_read_grant_review_policies AS p
  ON p.tenant_id=d.tenant_id AND p.datasource_id=d.id
WHERE d.tenant_id=? AND d.id=?`), maxTaskGrantValiditySeconds, MaxTaskReadGrantUses, tenantID, datasourceID).
		Scan(&policy.Revision, &policy.RequiredApprovals, &policy.MaxValiditySeconds, &policy.MaxUses, &policy.UpdatedBy, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return policy, ErrNotFound
	}
	policy.UpdatedAt = updatedAt.pointer()
	return policy, err
}

func (repository *TaskReadGrantRequestRepository) ReviewPolicy(ctx context.Context, datasourceID string) (model.TaskReadGrantReviewPolicy, error) {
	tenantID, err := repository.requireTenant(ctx, "get task grant review policy")
	if err != nil {
		return model.TaskReadGrantReviewPolicy{}, err
	}
	return repository.reviewPolicy(ctx, repository.db, tenantID, datasourceID)
}

func (repository *TaskReadGrantRequestRepository) SaveReviewPolicy(ctx context.Context, policy model.TaskReadGrantReviewPolicy, actorID string) (model.TaskReadGrantReviewPolicy, error) {
	tenantID, err := repository.requireTenant(ctx, "change task grant review policy")
	if err != nil {
		return policy, err
	}
	if policy.Revision < 0 || (policy.RequiredApprovals != 1 && policy.RequiredApprovals != 2) ||
		policy.MaxValiditySeconds < 1 || policy.MaxValiditySeconds > maxTaskGrantValiditySeconds ||
		policy.MaxUses < 1 || policy.MaxUses > MaxTaskReadGrantUses {
		return policy, ErrTaskReadGrantRequestInvalid
	}
	tx, err := repository.db.BeginTx(ctx, nil)
	if err != nil {
		return policy, err
	}
	defer tx.Rollback()
	if err := repository.lockReviewScope(ctx, tx, tenantID, policy.DatasourceID); err != nil {
		return policy, err
	}
	if err := lockActiveUserIdentity(ctx, tx, repository.repositoryBase, tenantID, actorID, ""); err != nil {
		return policy, err
	}
	current, err := repository.reviewPolicy(ctx, tx, tenantID, policy.DatasourceID)
	if err != nil {
		return policy, err
	}
	if current.Revision != policy.Revision {
		return policy, ErrTaskReadGrantRequestConflict
	}
	now := time.Now().UTC()
	policy.Revision++
	policy.UpdatedAt = &now
	policy.UpdatedBy = actorID
	_, err = tx.ExecContext(ctx, repository.bind(`
INSERT INTO task_read_grant_review_policies
  (tenant_id,datasource_id,revision,required_approvals,max_validity_seconds,max_uses,updated_by,updated_at)
VALUES (?,?,?,?,?,?,?,?)
ON CONFLICT (tenant_id,datasource_id) DO UPDATE SET
  revision=excluded.revision, required_approvals=excluded.required_approvals,
  max_validity_seconds=excluded.max_validity_seconds, max_uses=excluded.max_uses,
  updated_by=excluded.updated_by, updated_at=excluded.updated_at`),
		tenantID, policy.DatasourceID, policy.Revision, policy.RequiredApprovals,
		policy.MaxValiditySeconds, policy.MaxUses, actorID, now)
	if err != nil {
		return policy, err
	}
	details, err := json.Marshal(policy)
	if err != nil {
		return policy, err
	}
	if err := repository.writeReviewAudit(ctx, tx, tenantID, nil, &policy.DatasourceID, "task_read_grant_review_policy", actorID, string(details)); err != nil {
		return policy, err
	}
	return policy, tx.Commit()
}

func (repository *TaskReadGrantRequestRepository) ReviewTimeline(ctx context.Context, tenantScopedRequestID string) ([]model.TaskReadGrantReviewStep, error) {
	tenantID, err := repository.requireTenant(ctx, "read task grant review timeline")
	if err != nil {
		return nil, err
	}
	rows, err := repository.db.QueryContext(ctx, repository.bind(`
SELECT step,reviewer_user_id,decision,created_at FROM task_read_grant_review_steps
WHERE tenant_id=? AND request_id=? ORDER BY step`), tenantID, tenantScopedRequestID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	timeline := make([]model.TaskReadGrantReviewStep, 0, 2)
	for rows.Next() {
		var step model.TaskReadGrantReviewStep
		var created databaseTimestamp
		if err := rows.Scan(&step.Step, &step.ReviewerUserID, &step.Decision, &created); err != nil {
			return nil, err
		}
		step.CreatedAt, err = created.required("task_read_grant_review_steps.created_at")
		if err != nil {
			return nil, err
		}
		timeline = append(timeline, step)
	}
	return timeline, rows.Err()
}

func (repository *TaskReadGrantRequestRepository) lockRequestForReview(ctx context.Context, tx *sql.Tx, tenantID, id string) (model.TaskReadGrantRequest, error) {
	result, err := tx.ExecContext(ctx, repository.bind(`
UPDATE datasources SET updated_at=updated_at WHERE tenant_id=? AND id=(
  SELECT datasource_id FROM task_read_grant_requests WHERE tenant_id=? AND id=?
)`), tenantID, tenantID, id)
	if err != nil {
		return model.TaskReadGrantRequest{}, err
	}
	if err := checkRowsAffected(result, "task read grant request", id); err != nil {
		if errors.Is(err, ErrNotFound) {
			return model.TaskReadGrantRequest{}, ErrTaskReadGrantRequestConflict
		}
		return model.TaskReadGrantRequest{}, err
	}
	request, err := scanTaskReadGrantRequest(tx.QueryRowContext(ctx, repository.bind(`SELECT `+taskRequestColumns+`
FROM task_read_grant_requests WHERE id=? AND tenant_id=?`), id, tenantID))
	if err != nil {
		return model.TaskReadGrantRequest{}, err
	}
	policy, err := repository.reviewPolicy(ctx, tx, tenantID, request.DatasourceID)
	if err != nil {
		return model.TaskReadGrantRequest{}, err
	}
	if policy.Revision != request.ReviewPolicyRevision || policy.RequiredApprovals != request.RequiredApprovals {
		return model.TaskReadGrantRequest{}, ErrTaskReadGrantRequestConflict
	}
	// Legacy PostgreSQL requests hashed the original nanoseconds, which are
	// absent from their stored timestamps. Preserve those single-review
	// requests while requiring an exact digest for configured policies.
	legacyPostgres := repository.dialect == DialectPostgres && request.ReviewPolicyRevision == 0
	if !legacyPostgres && taskRequestDigest(request) != request.RequestDigest {
		return model.TaskReadGrantRequest{}, ErrTaskReadGrantRequestConflict
	}
	return request, nil
}

func (repository *TaskReadGrantRequestRepository) issueReviewers(ctx context.Context, tx *sql.Tx, request model.TaskReadGrantRequest) ([]string, error) {
	rows, err := tx.QueryContext(ctx, repository.bind(`
SELECT reviewer_user_id FROM task_read_grant_review_steps
WHERE tenant_id=? AND request_id=? AND decision='approved' AND request_digest=?
  AND reviewer_user_id<>? ORDER BY step`), request.TenantID, request.ID, request.RequestDigest, request.RequesterUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	reviewers := make([]string, 0, request.RequiredApprovals+1)
	for rows.Next() {
		var reviewer string
		if err := rows.Scan(&reviewer); err != nil {
			return nil, err
		}
		reviewers = append(reviewers, reviewer)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Requests approved before the review journal use their persisted single reviewer.
	if request.ReviewPolicyRevision == 0 && request.RequiredApprovals == 1 && len(reviewers) == 0 &&
		*request.ReviewerUserID != request.RequesterUserID && request.CompletedApprovals == 1 {
		return append(reviewers, *request.ReviewerUserID), nil
	}
	if len(reviewers) == 0 || len(reviewers) != request.RequiredApprovals || reviewers[len(reviewers)-1] != *request.ReviewerUserID {
		return nil, ErrTaskReadGrantRequestConflict
	}
	return reviewers, nil
}
