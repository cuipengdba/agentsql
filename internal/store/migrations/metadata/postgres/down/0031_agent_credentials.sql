CREATE TEMP TABLE agent_credential_downgrade_guard (untouched INTEGER NOT NULL CHECK (untouched = 1));
INSERT INTO agent_credential_downgrade_guard SELECT 0 FROM agents WHERE credential_revision <> 1 LIMIT 1;
DROP TABLE agent_credential_downgrade_guard;

DROP INDEX idx_agents_previous_keyhash;
ALTER TABLE agents DROP COLUMN previous_api_key_expires_at;
ALTER TABLE agents DROP COLUMN previous_api_key_hash;
ALTER TABLE agents DROP COLUMN credential_revoked_at;
ALTER TABLE agents DROP COLUMN credential_expires_at;
ALTER TABLE agents DROP COLUMN credential_revision;
