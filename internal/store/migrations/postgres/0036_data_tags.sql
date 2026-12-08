CREATE TABLE data_tags (
  tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE RESTRICT,
  tag_key TEXT NOT NULL,
  display_name TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (tenant_id, tag_key)
);

CREATE TABLE data_tag_policy_columns (
  tenant_id TEXT NOT NULL,
  tag_key TEXT NOT NULL,
  policy_id TEXT NOT NULL REFERENCES policies(id) ON DELETE CASCADE,
  column_ordinal INTEGER NOT NULL CHECK (column_ordinal > 0),
  column_name TEXT NOT NULL,
  column_type_digest TEXT NOT NULL,
  relation_binding_id TEXT NOT NULL,
  catalog_fingerprint TEXT NOT NULL,
  policy_revision BIGINT NOT NULL CHECK (policy_revision > 0),
  created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (tenant_id, tag_key, policy_id, column_ordinal),
  FOREIGN KEY (tenant_id, tag_key) REFERENCES data_tags(tenant_id, tag_key) ON DELETE RESTRICT
);
CREATE INDEX data_tag_policy_columns_policy ON data_tag_policy_columns(tenant_id, policy_id);
