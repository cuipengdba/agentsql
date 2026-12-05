-- The older application cannot enforce versioned review policies.
UPDATE task_read_grant_requests
SET status = 'rejected'
WHERE review_policy_revision > 0 AND status IN ('pending', 'approved');

DROP TABLE task_read_grant_review_steps;
DROP INDEX ux_task_read_grant_request_tenant_id;
ALTER TABLE task_read_grant_requests DROP COLUMN required_approvals;
ALTER TABLE task_read_grant_requests DROP COLUMN review_policy_revision;
DROP TABLE task_read_grant_review_policies;
