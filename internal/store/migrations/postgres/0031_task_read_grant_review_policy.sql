CREATE TABLE task_read_grant_review_policies (
  tenant_id TEXT NOT NULL,
  datasource_id TEXT NOT NULL,
  revision BIGINT NOT NULL CHECK (revision > 0),
  required_approvals INTEGER NOT NULL CHECK (required_approvals IN (1, 2)),
  max_validity_seconds INTEGER NOT NULL CHECK (max_validity_seconds > 0),
  max_uses BIGINT NOT NULL CHECK (max_uses > 0),
  updated_by TEXT NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (tenant_id, datasource_id),
  FOREIGN KEY (datasource_id, tenant_id) REFERENCES datasources(id, tenant_id) ON DELETE CASCADE
);

ALTER TABLE task_read_grant_requests ADD COLUMN review_policy_revision BIGINT NOT NULL DEFAULT 0
  CHECK (review_policy_revision >= 0);
ALTER TABLE task_read_grant_requests ADD COLUMN required_approvals INTEGER NOT NULL DEFAULT 1
  CHECK (required_approvals IN (1, 2));

CREATE UNIQUE INDEX ux_task_read_grant_request_tenant_id ON task_read_grant_requests(tenant_id, id);

CREATE TABLE task_read_grant_review_steps (
  tenant_id TEXT NOT NULL,
  request_id TEXT NOT NULL,
  step INTEGER NOT NULL CHECK (step IN (1, 2)),
  reviewer_user_id TEXT NOT NULL,
  request_digest TEXT NOT NULL CHECK (length(request_digest) = 64),
  decision TEXT NOT NULL CHECK (decision IN ('approved', 'rejected')),
  created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (tenant_id, request_id, step),
  UNIQUE (tenant_id, request_id, reviewer_user_id),
  FOREIGN KEY (tenant_id, request_id) REFERENCES task_read_grant_requests(tenant_id, id) ON DELETE CASCADE
);
