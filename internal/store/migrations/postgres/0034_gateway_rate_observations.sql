ALTER TABLE gateway_rate_leases
    ADD COLUMN observation_workspace TEXT NOT NULL DEFAULT '',
    ADD COLUMN observation_agent TEXT NOT NULL DEFAULT '',
    ADD COLUMN observation_instance TEXT NOT NULL DEFAULT '';
CREATE INDEX gateway_rate_leases_workspace ON gateway_rate_leases (observation_workspace, expires_at);

CREATE TABLE gateway_rate_observations (
    workspace TEXT NOT NULL,
    agent TEXT NOT NULL,
    instance TEXT NOT NULL,
    hour BIGINT NOT NULL,
    admitted BIGINT NOT NULL DEFAULT 0,
    qps_denied BIGINT NOT NULL DEFAULT 0,
    concurrency_denied BIGINT NOT NULL DEFAULT 0,
    admission_wait_us BIGINT NOT NULL DEFAULT 0,
    maximum_wait_us BIGINT NOT NULL DEFAULT 0,
    PRIMARY KEY (workspace, agent, instance, hour)
);
CREATE INDEX gateway_rate_observations_window ON gateway_rate_observations(workspace, hour);
