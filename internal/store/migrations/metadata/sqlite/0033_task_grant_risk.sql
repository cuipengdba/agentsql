ALTER TABLE task_read_grant_review_policies ADD COLUMN risk_level TEXT NOT NULL DEFAULT 'standard'
  CHECK (risk_level IN ('standard', 'high'));
ALTER TABLE task_read_grant_review_policies ADD COLUMN reviewer_role_id TEXT NOT NULL DEFAULT '';

ALTER TABLE task_read_grant_requests ADD COLUMN risk_level TEXT NOT NULL DEFAULT 'standard'
  CHECK (risk_level IN ('standard', 'high'));
ALTER TABLE task_read_grant_requests ADD COLUMN reviewer_role_id TEXT NOT NULL DEFAULT '';
ALTER TABLE task_read_grant_requests ADD COLUMN ticket_reference TEXT NOT NULL DEFAULT '';
