ALTER TABLE agents ADD COLUMN credential_owner_user_id TEXT;
CREATE INDEX agents_directory_credential_owner
  ON agents(tenant_id, credential_owner_user_id) WHERE credential_owner_user_id IS NOT NULL;

CREATE TABLE scim_directories (
  tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE RESTRICT,
  id TEXT NOT NULL,
  provider TEXT NOT NULL CHECK (provider IN ('oidc', 'ldap')),
  binding_sha256 TEXT NOT NULL CHECK (length(binding_sha256) = 64),
  PRIMARY KEY (tenant_id, id),
  UNIQUE (tenant_id, provider)
);

CREATE TABLE scim_directory_users (
  tenant_id TEXT NOT NULL,
  directory_id TEXT NOT NULL,
  user_id TEXT NOT NULL,
  revision BIGINT NOT NULL DEFAULT 1 CHECK (revision > 0),
  administratively_disabled INTEGER NOT NULL DEFAULT 0 CHECK (administratively_disabled IN (0, 1)),
  deleted_at TIMESTAMPTZ,
  PRIMARY KEY (tenant_id, user_id),
  UNIQUE (tenant_id, directory_id, user_id),
  FOREIGN KEY (tenant_id, directory_id) REFERENCES scim_directories(tenant_id, id) ON DELETE RESTRICT,
  FOREIGN KEY (user_id, tenant_id) REFERENCES users(id, tenant_id) ON DELETE CASCADE
);

CREATE TABLE scim_groups (
  tenant_id TEXT NOT NULL,
  directory_id TEXT NOT NULL,
  id TEXT NOT NULL,
  revision BIGINT NOT NULL DEFAULT 1 CHECK (revision > 0),
  created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (tenant_id, directory_id, id),
  FOREIGN KEY (tenant_id, directory_id) REFERENCES scim_directories(tenant_id, id) ON DELETE CASCADE
);

CREATE TABLE scim_group_members (
  tenant_id TEXT NOT NULL,
  directory_id TEXT NOT NULL,
  group_id TEXT NOT NULL,
  user_id TEXT NOT NULL,
  PRIMARY KEY (tenant_id, directory_id, group_id, user_id),
  FOREIGN KEY (tenant_id, directory_id, group_id)
    REFERENCES scim_groups(tenant_id, directory_id, id) ON DELETE CASCADE,
  FOREIGN KEY (tenant_id, directory_id, user_id)
    REFERENCES scim_directory_users(tenant_id, directory_id, user_id) ON DELETE CASCADE
);
CREATE INDEX scim_group_members_user ON scim_group_members(tenant_id, directory_id, user_id);
