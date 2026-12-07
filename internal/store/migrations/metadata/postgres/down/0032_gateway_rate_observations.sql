DROP TABLE gateway_rate_observations;
DROP INDEX gateway_rate_leases_workspace;
ALTER TABLE gateway_rate_leases
    DROP COLUMN observation_workspace,
    DROP COLUMN observation_agent,
    DROP COLUMN observation_instance;
