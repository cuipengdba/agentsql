ALTER TABLE tenants ADD COLUMN agent_access_mode TEXT NOT NULL DEFAULT 'policy'
  CHECK (agent_access_mode IN ('policy', 'read_only', 'disabled'));
ALTER TABLE tenants ADD COLUMN agent_access_revision BIGINT NOT NULL DEFAULT 0
  CHECK (agent_access_revision >= 0);
