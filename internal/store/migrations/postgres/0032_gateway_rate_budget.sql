-- Hashes are derived from current gateway identities, never request text.
CREATE TABLE gateway_rate_buckets (
    scope_hash BYTEA PRIMARY KEY CHECK (octet_length(scope_hash) = 32),
    tokens DOUBLE PRECISION NOT NULL CHECK (tokens >= 0),
    updated_at TIMESTAMPTZ NOT NULL
);
CREATE TABLE gateway_rate_leases (
    scope_hash BYTEA NOT NULL REFERENCES gateway_rate_buckets(scope_hash) ON DELETE CASCADE,
    lease_id BYTEA NOT NULL CHECK (octet_length(lease_id) = 16),
    expires_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (scope_hash, lease_id)
);
CREATE INDEX gateway_rate_leases_expiry ON gateway_rate_leases (scope_hash, expires_at);
