UPDATE task_read_grants SET revoked_at=COALESCE(revoked_at,CURRENT_TIMESTAMP)
WHERE id IN (
  SELECT grant_id FROM task_read_grant_requests
  WHERE risk_level='high' AND status='issued' AND grant_id IS NOT NULL
);
UPDATE task_read_grant_requests SET status='rejected'
WHERE risk_level='high' AND status IN ('pending','approved');

ALTER TABLE task_read_grant_requests DROP COLUMN ticket_reference;
ALTER TABLE task_read_grant_requests DROP COLUMN reviewer_role_id;
ALTER TABLE task_read_grant_requests DROP COLUMN risk_level;
ALTER TABLE task_read_grant_review_policies DROP COLUMN reviewer_role_id;
ALTER TABLE task_read_grant_review_policies DROP COLUMN risk_level;
