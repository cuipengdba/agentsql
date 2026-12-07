ALTER TABLE agents ADD COLUMN credential_revision BIGINT NOT NULL DEFAULT 1 CHECK (credential_revision > 0);
ALTER TABLE agents ADD COLUMN credential_expires_at TIMESTAMPTZ;
ALTER TABLE agents ADD COLUMN credential_revoked_at TIMESTAMPTZ;
ALTER TABLE agents ADD COLUMN previous_api_key_hash TEXT;
ALTER TABLE agents ADD COLUMN previous_api_key_expires_at TIMESTAMPTZ;

CREATE UNIQUE INDEX idx_agents_previous_keyhash ON agents(previous_api_key_hash) WHERE previous_api_key_hash IS NOT NULL;
