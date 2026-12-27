-- Retain disabled account generations and closed aliases independently of
-- short-lived proof consumption. No CAS subject, raw session or token is stored.
CREATE TABLE cas_subject_state (
  subject_key TEXT NOT NULL CHECK (length(subject_key) = 64),
  tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE RESTRICT,
  account_epoch BIGINT NOT NULL CHECK (account_epoch BETWEEN 0 AND 9007199254740991),
  status TEXT NOT NULL CHECK (status IN ('unknown', 'active', 'disabled')),
  PRIMARY KEY (tenant_id, subject_key),
  CHECK ((status = 'unknown') = (account_epoch = 0))
);

CREATE TABLE cas_login_sessions (
  session_key TEXT NOT NULL CHECK (length(session_key) = 64),
  tenant_id TEXT NOT NULL,
  subject_key TEXT NOT NULL,
  account_epoch BIGINT NOT NULL CHECK (account_epoch BETWEEN 1 AND 9007199254740991),
  status TEXT NOT NULL CHECK (status IN ('active', 'closed')),
  session_until BIGINT NOT NULL,
  PRIMARY KEY (tenant_id, session_key),
  FOREIGN KEY (tenant_id, subject_key) REFERENCES cas_subject_state(tenant_id, subject_key) ON DELETE RESTRICT,
  CHECK ((status = 'active' AND session_until > 0) OR (status = 'closed' AND session_until = 0))
);

CREATE TABLE cas_event_receipts (
  event_key TEXT NOT NULL CHECK (length(event_key) = 64),
  tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE RESTRICT,
  payload_hash TEXT NOT NULL CHECK (length(payload_hash) = 64),
  result TEXT NOT NULL CHECK (result IN ('applied', 'unchanged', 'stale')),
  recorded_at BIGINT NOT NULL,
  PRIMARY KEY (tenant_id, event_key)
);
