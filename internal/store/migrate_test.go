package store

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/stretchr/testify/require"
)

func TestMigrateIsIdempotentAndMatchesFrozenSchema(t *testing.T) {
	opened := openTestStore(t)
	ctx := context.Background()

	require.NoError(t, Migrate(ctx, opened.metaDB, DialectSQLite))
	require.NoError(t, Migrate(ctx, opened.metaDB, DialectSQLite))

	migrationErrors := make(chan error, 2)
	for range 2 {
		go func() {
			migrationErrors <- Migrate(ctx, opened.metaDB, DialectSQLite)
		}()
	}
	for range 2 {
		require.NoError(t, <-migrationErrors)
	}

	var migrationCount int
	require.NoError(t, opened.metaDB.QueryRowContext(
		ctx,
		"SELECT COUNT(*) FROM schema_migrations WHERE version = 1",
	).Scan(&migrationCount))
	require.Equal(t, 1, migrationCount)

	var foreignKeysEnabled int
	require.NoError(t, opened.metaDB.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeysEnabled))
	require.Equal(t, 1, foreignKeysEnabled)

	expectedColumns := map[string][]string{
		"agents": {
			"id", "name", "owner", "status", "api_key_hash", "level", "expires_at",
			"created_at", "updated_at", "tenant_id", "credential_revision", "credential_expires_at",
			"credential_revoked_at", "previous_api_key_hash", "previous_api_key_expires_at", "credential_owner_user_id",
		},
		"datasources": {
			"id", "name", "db_type", "host", "port", "database", "username",
			"password_enc", "conn_limit", "stmt_timeout_ms", "row_limit", "created_at",
			"updated_at", "tenant_id", "tls_mode", "tls_server_name", "tls_ca_file",
			"trust_server_certificate", "read_control_json",
		},
		"policies": {
			"id", "agent_id", "datasource_id", "object_type", "object_name", "columns",
			"row_filter", "action", "created_at", "updated_at", "relation_binding_id", "revision", "legacy_unrepresentable", "tenant_id",
		},
		"policy_bundle_proposals":          {"id", "tenant_id", "base_digest", "desired_digest", "desired_json", "author_user_id", "reviewer_user_id", "status", "created_at", "reviewed_at", "applied_at"},
		"policy_bundle_baselines":          {"tenant_id", "digest", "proposal_id", "updated_at"},
		"sqlbot_bindings":                  {"id", "tenant_id", "workspace_id", "datasource_name", "sqlbot_user_id", "agentsql_user_id", "agent_id", "datasource_id", "schema_name", "numeric_columns", "agent_key_env", "connector_token_env", "connector_token_hash", "enabled", "revision", "created_at", "updated_at", "parent_binding_id", "parent_binding_revision"},
		"managed_file_imports":             {"id", "tenant_id", "binding_id", "binding_revision", "workspace_id", "owner_user_id", "agent_id", "datasource_id", "file_sha256", "request_key", "selection_sha256", "file_bytes", "sheet_count", "status", "revision", "created_at", "updated_at"},
		"managed_file_tables":              {"id", "operation_id", "tenant_id", "sheet_index", "table_name", "row_count", "policy_id"},
		"relation_policy_bindings":         {"id", "policy_id", "datasource_id", "schema_name", "relation_name", "stable_object_id", "catalog_fingerprint", "status", "revision", "created_at", "updated_at", "tenant_id"},
		"policy_column_permission_staging": {"policy_id", "token_ordinal", "legacy_token", "requested_usage", "source_csv_sha256", "bind_status", "error_code", "tenant_id"},
		"policy_column_permissions":        {"policy_id", "relation_enrollment_id", "column_ordinal", "column_name", "column_type_digest", "usage", "parent_revision", "tenant_id"},
		"control_plane_compat":             {"fence_key", "min_reader_protocol", "max_writer_protocol", "fence_epoch", "state", "revision", "updated_at"},
		"runtime_instances":                {"instance_id", "protocol_version", "artifact_digest", "status", "last_heartbeat_at", "lease_expires_at", "revision"},
		"rules": {
			"id", "db_type", "title", "risk_level", "pattern_type", "definition",
			"enabled", "builtin", "created_at", "updated_at", "tenant_id",
		},
		"mask_rules": {
			"id", "datasource_id", "table_name", "column_name", "sensitive_type", "algo",
			"created_at", "updated_at", "enabled", "range_bucket_width",
			"range_bucket_offset", "range_granularity", "schema_name", "tenant_id",
		},
		"audit_logs": {
			"id", "ts", "agent_id", "datasource_id", "session_id", "conversation_id",
			"mcp_tool", "db_type", "sql_raw", "sql_norm", "stmt_type", "objects",
			"decision", "rule_hits", "risk_level", "est_rows", "rows_returned",
			"latency_ms", "client_ip", "model_name", "error_msg",
			"action", "actor_type", "actor_id", "details_json", "error_code", "event_uuid",
			"chain_seq", "prev_hash", "self_hash", "chain_key_version", "chain_format_version", "tenant_id",
		},
		"audit_stream_state":  {"tenant_id", "next_seq"},
		"audit_stream_events": {"tenant_id", "seq", "audit_id"},
		"chain_state": {
			"tenant_id", "chain_id", "chain_instance_id", "status", "mode", "head_seq", "head_id",
			"head_hash", "genesis_at", "protected_since_id", "build_owner", "build_lease_until",
			"build_epoch", "last_built_id", "last_built_seq", "last_built_hash", "updated_at",
		},
		"chain_verification": {
			"tenant_id", "chain_id", "observed_instance_id", "observed_head_hash", "result",
			"last_verified_head_seq", "last_verified_at", "break_seq", "break_id", "break_reason",
		},
		"approvals": {
			"id", "audit_id", "agent_id", "sql_raw", "reason", "status", "approver",
			"decided_at", "created_at", "updated_at", "tenant_id", "datasource_id",
			"datasource_fingerprint", "sql_norm", "request_reason", "decision_comment",
			"expires_at", "seal", "claimed_at", "finished_at", "execution_audit_id", "outcome_code", "requester_user_id",
		},
		"notification_settings": {
			"tenant_id", "id", "enabled", "queue_size", "created_at", "updated_at",
		},
		"notification_channels": {
			"tenant_id", "id", "position", "enabled", "kind", "decisions", "include_sql",
			"allow_private_endpoints", "webhook_present", "webhook_template",
			"webhook_url_enc", "webhook_bearer_token_enc", "webhook_headers_enc",
			"webhook_secret_enc", "syslog_present", "syslog_host", "syslog_port",
			"syslog_transport", "syslog_facility", "created_at", "updated_at", "reliable_enabled",
		},
		"notification_delivery_cursors": {
			"tenant_id", "channel_id", "last_seq", "config_digest", "lease_token",
			"lease_until_ms", "failures", "retry_after_ms", "dead_letter",
			"last_error_reason", "updated_at",
		},
		"redaction_key_versions": {
			"id", "state", "commitment", "label", "config_revision", "created_at",
			"updated_at", "activated_at", "retired_at", "tenant_id",
		},
		"management_audit_outbox": {
			"event_uuid", "action", "actor_type", "actor_id", "details_json", "created_at",
			"attempts", "claimed_by", "claimed_at", "last_error", "next_attempt_at", "delivered_at", "tenant_id",
		},
		"cas_event_receipts":              {"event_key", "tenant_id", "payload_hash", "result", "recorded_at"},
		"cas_login_sessions":              {"session_key", "tenant_id", "subject_key", "account_epoch", "status", "session_until"},
		"cas_subject_state":               {"subject_key", "tenant_id", "account_epoch", "status"},
		"admin_access_revocations":        {"jti", "expires_at", "revoked_at"},
		"admin_refresh_families":          {"family_id", "tenant_id", "user_id", "username", "expires_at", "revoked_at", "created_at"},
		"admin_refresh_tokens":            {"token_hash", "family_id", "expires_at", "state", "replaced_by_hash", "created_at", "used_at", "revoked_at"},
		"data_tags":                       {"tenant_id", "tag_key", "display_name", "created_at"},
		"data_tag_policy_columns":         {"tenant_id", "tag_key", "policy_id", "column_ordinal", "column_name", "column_type_digest", "relation_binding_id", "catalog_fingerprint", "policy_revision", "created_at"},
		"scim_directories":                {"tenant_id", "id", "provider", "binding_sha256"},
		"scim_directory_users":            {"tenant_id", "directory_id", "user_id", "revision", "administratively_disabled", "deleted_at"},
		"scim_group_members":              {"tenant_id", "directory_id", "group_id", "user_id"},
		"scim_groups":                     {"tenant_id", "directory_id", "id", "revision", "created_at", "updated_at"},
		"auth_identities":                 {"tenant_id", "user_id", "provider", "subject", "created_at", "updated_at"},
		"auth_login_challenges":           {"challenge_hash", "tenant_id", "user_id", "username", "expires_at", "used_at", "created_at"},
		"login_attempt_budgets":           {"key_hash", "started_at", "attempts"},
		"oidc_auth_requests":              {"state_hash", "nonce", "pkce_verifier", "return_to", "expires_at", "used_at", "created_at"},
		"tenants":                         {"id", "name", "status", "created_at", "updated_at", "agent_access_mode", "agent_access_revision"},
		"users":                           {"id", "tenant_id", "username", "display_name", "password_hash", "status", "auth_provider", "external_subject", "created_at", "updated_at"},
		"task_read_grants":                {"id", "tenant_id", "issuer_user_id", "agent_id", "datasource_id", "sql_sha256", "key_hash", "expires_at", "revoked_at", "created_at", "max_uses", "used_count"},
		"task_read_grant_requests":        {"id", "tenant_id", "requester_user_id", "agent_id", "datasource_id", "sql_sha256", "sql_ciphertext", "request_digest", "idempotency_key", "expires_at", "status", "reviewer_user_id", "reviewed_at", "issued_at", "grant_id", "created_at", "max_uses", "review_policy_revision", "required_approvals", "risk_level", "reviewer_role_id", "ticket_reference"},
		"task_read_grant_review_policies": {"tenant_id", "datasource_id", "revision", "required_approvals", "max_validity_seconds", "max_uses", "updated_by", "updated_at", "risk_level", "reviewer_role_id"},
		"task_read_grant_review_steps":    {"tenant_id", "request_id", "step", "reviewer_user_id", "request_digest", "decision", "created_at"},
		"user_mfa":                        {"tenant_id", "user_id", "secret_ciphertext", "status", "last_counter", "created_at", "updated_at"},
		"user_mfa_recovery_codes":         {"tenant_id", "user_id", "code_hash", "used_at", "created_at"},
		"permissions":                     {"code", "description"},
		"roles":                           {"id", "tenant_id", "name", "description", "builtin", "created_at", "updated_at"},
		"user_roles":                      {"tenant_id", "user_id", "role_id"},
		"role_permissions":                {"tenant_id", "role_id", "permission_code"},
		"role_inheritance":                {"tenant_id", "role_id", "parent_role_id"},
		"b5_sessions":                     {"session_id", "agent_id", "tenant_id", "principal_id", "owner_instance_id", "owner_epoch", "continuation_schema_id", "continuation_schema_version", "continuation_key_ciphertext", "continuation_hmac_digest", "sticky_route", "status", "idle_expires_at", "absolute_expires_at", "created_at", "updated_at", "revision"},
		"b5_transactions":                 {"transaction_id", "session_id", "datasource_id", "status", "phase", "plan_digest", "approval_id", "owner_epoch", "idle_deadline", "wall_deadline", "statement_deadline", "backend_pid", "backend_secret_digest", "backend_started_at", "connection_generation", "lease_generation", "statement_count", "transaction_seq", "previous_tx_event_digest", "created_at", "updated_at", "revision", "tenant_id"},
		"b5_dml_grants":                   {"grant_id", "policy_id", "policy_revision", "principal_id", "datasource_id", "effect", "grant_element", "action", "database_oid", "relation_oid", "relation_kind", "schema_name", "relation_name", "catalog_fingerprint", "write_target_kind", "column_attnum", "column_name", "column_type_oid", "column_type_modifier", "column_collation_oid", "reference_kind", "proof_schema_id", "proof_schema_version", "proof_digest", "created_at", "updated_at", "revision", "tenant_id"},
		"b5_result_receipts":              {"session_id", "request_id", "event_uuid", "attempt_generation", "schema_id", "schema_version", "business_event_digest", "wal_append_receipt_digest", "reported_durability", "append_confirmation", "reconciliation", "delivery_status", "created_at", "updated_at", "revision", "tenant_id"},
		"b5_tx_events":                    {"transaction_id", "transaction_seq", "event_uuid", "event_type", "event_schema_id", "event_schema_version", "previous_tx_event_digest", "event_digest", "canonical_event", "terminal_evidence_text", "disposition_proof_text", "audit_log_id", "created_at", "tenant_id"},
		"mcp_stream_event_cursors":        {"session_id", "stream_id", "next_event_index", "updated_at"},
		"mcp_stream_events":               {"session_id", "stream_id", "event_index", "data", "created_at"},
	}

	actualTables := businessTableNames(t, opened.metaDB)
	expectedTables := make([]string, 0, len(expectedColumns))
	for table := range expectedColumns {
		expectedTables = append(expectedTables, table)
	}
	sort.Strings(expectedTables)
	require.Equal(t, expectedTables, actualTables)

	for table, columns := range expectedColumns {
		t.Run(table+" columns", func(t *testing.T) {
			require.Equal(t, columns, tableColumnNames(t, opened.metaDB, table))
		})
	}

	require.Equal(t, []string{
		"agents_directory_credential_owner",
		"data_tag_policy_columns_policy",
		"idx_admin_access_revocations_expiry",
		"idx_admin_refresh_families_expiry",
		"idx_admin_refresh_tokens_family",
		"idx_agents_keyhash",
		"idx_agents_previous_keyhash",
		"idx_agents_tenant",
		"idx_approvals_execution",
		"idx_approvals_requester_user",
		"idx_approvals_status",
		"idx_approvals_tenant",
		"idx_audit_agent_ts",
		"idx_audit_decision",
		"idx_audit_logs_tenant",
		"idx_audit_ts",
		"idx_auth_challenges_expiry",
		"idx_auth_identities_user",
		"idx_b5_dml_grants_identity",
		"idx_b5_dml_grants_lookup",
		"idx_b5_dml_grants_tenant",
		"idx_b5_result_receipts_delivery",
		"idx_b5_result_receipts_event",
		"idx_b5_result_receipts_reconcile",
		"idx_b5_result_receipts_tenant",
		"idx_b5_sessions_owner",
		"idx_b5_sessions_tenant",
		"idx_b5_sessions_ttl",
		"idx_b5_transactions_datasource",
		"idx_b5_transactions_deadline",
		"idx_b5_transactions_one_live_session",
		"idx_b5_transactions_tenant",
		"idx_b5_tx_events_audit",
		"idx_b5_tx_events_tenant",
		"idx_chain_state_tenant",
		"idx_chain_verification_tenant",
		"idx_datasources_tenant",
		"idx_login_attempt_budgets_started",
		"idx_managed_file_imports_open",
		"idx_managed_file_imports_owner",
		"idx_management_audit_outbox_tenant",
		"idx_mask_rules_tenant",
		"idx_mcp_stream_event_cursors_updated_at",
		"idx_mcp_stream_events_created_at",
		"idx_mcp_stream_events_session",
		"idx_notification_channels_tenant",
		"idx_notification_delivery_due",
		"idx_notification_settings_tenant",
		"idx_oidc_requests_expiry",
		"idx_policies_agent_ds",
		"idx_policies_tenant",
		"idx_policy_bundle_proposals_tenant",
		"idx_policy_column_permission_staging_tenant",
		"idx_policy_column_permissions_policy",
		"idx_policy_column_permissions_tenant",
		"idx_redaction_key_versions_tenant",
		"idx_relation_policy_bindings_datasource",
		"idx_relation_policy_bindings_tenant",
		"idx_role_permissions_role",
		"idx_roles_tenant",
		"idx_rules_tenant",
		"idx_runtime_instances_lease",
		"idx_sqlbot_bindings_agent",
		"idx_sqlbot_bindings_parent",
		"idx_sqlbot_bindings_tenant",
		"idx_task_read_grant_requests_tenant_status",
		"idx_task_read_grants_agent",
		"idx_task_read_grants_tenant",
		"idx_user_roles_user",
		"idx_users_tenant",
		"scim_group_members_user",
		"ux_audit_logs_event_uuid",
		"ux_managed_file_import_active_owner",
		"ux_managed_file_import_request",
		"ux_managed_file_tables_policy",
		"ux_mask_rules_scope_column",
		"ux_redaction_key_versions_active",
		"ux_task_grant_agents_tenant",
		"ux_task_grant_datasources_tenant",
		"ux_task_read_grant_request_tenant_id",
		"ux_task_read_grant_requests_idempotency",
	}, businessIndexNames(t, opened.metaDB))
	for _, index := range []string{"ux_redaction_key_versions_active", "ux_audit_logs_event_uuid"} {
		var definition string
		require.NoError(t, opened.metaDB.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type='index' AND name=?`, index).Scan(&definition))
		require.Contains(t, strings.ToUpper(definition), " WHERE ", index)
	}
}

func TestSQLiteMigrationClaimRollsBackWithDDL(t *testing.T) {
	opened := openTestStore(t)
	ctx := context.Background()

	err := applyMigration(ctx, opened.metaDB, DialectSQLite, 999, `
CREATE TABLE migration_should_rollback (id INTEGER PRIMARY KEY);
CREATE TABL invalid_syntax (id INTEGER PRIMARY KEY);`)
	require.Error(t, err)

	var tableCount int
	require.NoError(t, opened.metaDB.QueryRowContext(
		ctx,
		"SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'migration_should_rollback'",
	).Scan(&tableCount))
	require.Zero(t, tableCount)

	var migrationCount int
	require.NoError(t, opened.metaDB.QueryRowContext(
		ctx,
		"SELECT COUNT(*) FROM schema_migrations WHERE version = 999",
	).Scan(&migrationCount))
	require.Zero(t, migrationCount)
}

func TestSQLiteAuditErrorCodeMigrationFromV5(t *testing.T) {
	ctx := context.Background()
	database := openSQLiteMigrationTestDB(t)
	migrateSQLiteThroughVersion(t, ctx, database, "migrations/sqlite", 5)
	_, err := database.ExecContext(ctx, `INSERT INTO audit_logs(decision, error_msg) VALUES('error', 'safe legacy message')`)
	require.NoError(t, err)

	require.NoError(t, Migrate(ctx, database, DialectSQLite))
	current, latest, err := MetadataMigrationVersions(ctx, database, DialectSQLite, false)
	require.NoError(t, err)
	require.Equal(t, 36, current)
	require.Equal(t, 36, latest)
	require.Contains(t, tableColumnNames(t, database, "audit_logs"), "error_code")

	var legacyCode sql.NullString
	require.NoError(t, database.QueryRowContext(ctx, `SELECT error_code FROM audit_logs LIMIT 1`).Scan(&legacyCode))
	require.False(t, legacyCode.Valid)
	repository := &AuditLogRepository{repositoryBase: repositoryBase{db: database, dialect: DialectSQLite}}
	inserted, err := repository.Insert(ctx, model.AuditLog{
		Decision: "error", ErrorCode: stringPointerStoreTest("DB_OBJECT_NOT_FOUND"),
	})
	require.NoError(t, err)
	require.Equal(t, "DB_OBJECT_NOT_FOUND", *inserted.ErrorCode)
	page, err := repository.Page(ctx, 1, 10)
	require.NoError(t, err)
	require.Len(t, page.List, 2)
	require.Equal(t, "DB_OBJECT_NOT_FOUND", *page.List[0].ErrorCode)
	require.Nil(t, page.List[1].ErrorCode)
}

func TestNativeReadControlMigrationFromV360(t *testing.T) {
	for _, testCase := range []struct {
		name, directory string
		old, next       int
		migrate         func(context.Context, *sql.DB) error
	}{
		{name: "combined", directory: "migrations/sqlite", old: 26, next: 27, migrate: func(ctx context.Context, db *sql.DB) error { return Migrate(ctx, db, DialectSQLite) }},
		{name: "separate", directory: "migrations/metadata/sqlite", old: 24, next: 25, migrate: func(ctx context.Context, db *sql.DB) error { return MigrateMetadata(ctx, db, DialectSQLite, true) }},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			ctx := context.Background()
			db := openSQLiteMigrationTestDB(t)
			migrateSQLiteThroughVersion(t, ctx, db, testCase.directory, testCase.old)
			_, err := db.ExecContext(ctx, `INSERT INTO datasources(id,name,db_type,host,port,database,username,password_enc) VALUES('v360-ds','v360','mongodb','mongo1',27017,'app','reader','encrypted')`)
			require.NoError(t, err)
			require.NoError(t, testCase.migrate(ctx, db))
			var profile string
			require.NoError(t, db.QueryRowContext(ctx, `SELECT read_control_json FROM datasources WHERE id='v360-ds'`).Scan(&profile))
			require.Equal(t, "{}", profile)
			current, _, err := MetadataMigrationVersions(ctx, db, DialectSQLite, testCase.name == "separate")
			require.NoError(t, err)
			for version := current; version > testCase.next; version-- {
				require.NoError(t, RollbackMetadataMigration(ctx, db, DialectSQLite, testCase.name == "separate", version))
			}
			require.NoError(t, RollbackMetadataMigration(ctx, db, DialectSQLite, testCase.name == "separate", testCase.next))
			require.NotContains(t, tableColumnNames(t, db, "datasources"), "read_control_json")
			require.NoError(t, testCase.migrate(ctx, db))
			require.NoError(t, db.QueryRowContext(ctx, `SELECT read_control_json FROM datasources WHERE id='v360-ds'`).Scan(&profile))
			require.Equal(t, "{}", profile)
		})
	}
}

func TestSQLiteSeparatedMetadataMigrationOmitsAuditAndApprovalForeignKey(t *testing.T) {
	ctx := context.Background()
	database, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "metadata.db"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, database.Close()) })
	database.SetMaxOpenConns(1)
	database.SetMaxIdleConns(1)

	require.NoError(t, MigrateMetadata(ctx, database, DialectSQLite, true))
	require.NoError(t, MigrateMetadata(ctx, database, DialectSQLite, true))
	require.Equal(t, []string{
		"admin_access_revocations", "admin_refresh_families", "admin_refresh_tokens", "agents", "approvals", "auth_identities", "auth_login_challenges", "b5_dml_grants", "b5_result_receipts", "b5_sessions", "b5_transactions", "b5_tx_events", "cas_event_receipts", "cas_login_sessions", "cas_subject_state", "chain_state", "chain_verification", "control_plane_compat", "data_tag_policy_columns", "data_tags", "datasources", "login_attempt_budgets", "managed_file_imports", "managed_file_tables", "management_audit_outbox", "mask_rules",
		"mcp_stream_event_cursors", "mcp_stream_events", "notification_channels", "notification_delivery_cursors", "notification_settings", "oidc_auth_requests", "permissions", "policies", "policy_bundle_baselines", "policy_bundle_proposals", "policy_column_permission_staging", "policy_column_permissions", "redaction_key_versions", "relation_policy_bindings", "role_inheritance", "role_permissions", "roles", "rules", "runtime_instances", "scim_directories", "scim_directory_users", "scim_group_members", "scim_groups", "sqlbot_bindings", "task_read_grant_requests", "task_read_grant_review_policies", "task_read_grant_review_steps", "task_read_grants", "tenants", "user_mfa", "user_mfa_recovery_codes", "user_roles", "users",
	}, businessTableNames(t, database))
	require.Equal(t, []string{
		"agents_directory_credential_owner",
		"data_tag_policy_columns_policy",
		"idx_admin_access_revocations_expiry", "idx_admin_refresh_families_expiry", "idx_admin_refresh_tokens_family",
		"idx_agents_keyhash", "idx_agents_previous_keyhash", "idx_agents_tenant", "idx_approvals_execution", "idx_approvals_requester_user", "idx_approvals_status", "idx_approvals_tenant", "idx_auth_challenges_expiry", "idx_auth_identities_user", "idx_b5_dml_grants_identity", "idx_b5_dml_grants_lookup", "idx_b5_dml_grants_tenant", "idx_b5_result_receipts_delivery", "idx_b5_result_receipts_event", "idx_b5_result_receipts_reconcile", "idx_b5_result_receipts_tenant", "idx_b5_sessions_owner", "idx_b5_sessions_tenant", "idx_b5_sessions_ttl", "idx_b5_transactions_datasource", "idx_b5_transactions_deadline", "idx_b5_transactions_one_live_session", "idx_b5_transactions_tenant", "idx_b5_tx_events_audit", "idx_b5_tx_events_tenant",
		"idx_chain_state_tenant", "idx_chain_verification_tenant", "idx_datasources_tenant", "idx_login_attempt_budgets_started", "idx_managed_file_imports_open", "idx_managed_file_imports_owner", "idx_management_audit_outbox_tenant", "idx_mask_rules_tenant",
		"idx_mcp_stream_event_cursors_updated_at", "idx_mcp_stream_events_created_at", "idx_mcp_stream_events_session",
		"idx_notification_channels_tenant", "idx_notification_delivery_due", "idx_notification_settings_tenant", "idx_oidc_requests_expiry", "idx_policies_agent_ds", "idx_policies_tenant", "idx_policy_bundle_proposals_tenant", "idx_policy_column_permission_staging_tenant", "idx_policy_column_permissions_policy", "idx_policy_column_permissions_tenant", "idx_redaction_key_versions_tenant", "idx_relation_policy_bindings_datasource", "idx_relation_policy_bindings_tenant", "idx_role_permissions_role", "idx_roles_tenant", "idx_rules_tenant", "idx_runtime_instances_lease", "idx_sqlbot_bindings_agent", "idx_sqlbot_bindings_parent", "idx_sqlbot_bindings_tenant", "idx_task_read_grant_requests_tenant_status", "idx_task_read_grants_agent", "idx_task_read_grants_tenant", "idx_user_roles_user", "idx_users_tenant",
		"scim_group_members_user",
		"ux_managed_file_import_active_owner", "ux_managed_file_import_request", "ux_managed_file_tables_policy", "ux_mask_rules_scope_column", "ux_redaction_key_versions_active", "ux_task_grant_agents_tenant", "ux_task_grant_datasources_tenant", "ux_task_read_grant_request_tenant_id", "ux_task_read_grant_requests_idempotency",
	}, businessIndexNames(t, database))

	rows, err := database.QueryContext(ctx, "PRAGMA foreign_key_list(approvals)")
	require.NoError(t, err)
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
	require.NoError(t, rows.Close())

	current, latest, err := MetadataMigrationVersions(ctx, database, DialectSQLite, true)
	require.NoError(t, err)
	require.Equal(t, 34, current)
	require.Equal(t, 34, latest)
	require.NoError(t, VerifyMetadataSchema(ctx, database, DialectSQLite, true))
}

func TestSQLiteDiscoveryDraftMigrationFromV2(t *testing.T) {
	for _, testCase := range []struct {
		name      string
		directory string
		hasAudit  bool
		migrate   func(context.Context, *sql.DB) error
	}{
		{name: "combined", directory: "migrations/sqlite", hasAudit: true, migrate: func(ctx context.Context, db *sql.DB) error {
			return Migrate(ctx, db, DialectSQLite)
		}},
		{name: "metadata", directory: "migrations/metadata/sqlite", migrate: func(ctx context.Context, db *sql.DB) error {
			return MigrateMetadata(ctx, db, DialectSQLite, true)
		}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			ctx := context.Background()
			database := openSQLiteMigrationTestDB(t)
			migrateSQLiteThroughVersion(t, ctx, database, testCase.directory, 2)
			_, err := database.ExecContext(ctx, `
INSERT INTO mask_rules(id,datasource_id,table_name,column_name,sensitive_type,algo)
VALUES('legacy','ds-1','users',' Email ','email','mask')`)
			require.NoError(t, err)
			if testCase.hasAudit {
				_, err = database.ExecContext(ctx, `INSERT INTO audit_logs(decision) VALUES('allow')`)
				require.NoError(t, err)
			}

			require.NoError(t, testCase.migrate(ctx, database))
			var current, enabled int
			require.NoError(t, database.QueryRowContext(ctx, "SELECT MAX(version) FROM schema_migrations").Scan(&current))
			if testCase.hasAudit {
				require.Equal(t, 36, current)
			} else {
				require.Equal(t, 34, current)
			}
			require.NoError(t, database.QueryRowContext(ctx, "SELECT enabled FROM mask_rules WHERE id='legacy'").Scan(&enabled))
			require.Equal(t, 1, enabled)
			var schemaName, tableName string
			require.NoError(t, database.QueryRowContext(ctx, "SELECT schema_name, table_name FROM mask_rules WHERE id='legacy'").Scan(&schemaName, &tableName))
			require.Empty(t, schemaName)
			require.Empty(t, tableName, "0005 preserves the pre-upgrade global-column runtime semantics")
			_, err = database.ExecContext(ctx, "UPDATE mask_rules SET enabled=2 WHERE id='legacy'")
			require.Error(t, err)
			var indexSQL string
			require.NoError(t, database.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type='index' AND name='ux_mask_rules_scope_column'`).Scan(&indexSQL))
			require.Contains(t, strings.ToUpper(indexSQL), "UNIQUE INDEX")
			require.Contains(t, indexSQL, "schema_name")
			require.Contains(t, indexSQL, "table_name")
			_, err = database.ExecContext(ctx, `
INSERT INTO mask_rules(id,datasource_id,schema_name,table_name,column_name,sensitive_type,algo)
VALUES('duplicate',' ds-1 ','','','email','email','mask')`)
			require.Error(t, err)
			_, err = database.ExecContext(ctx, `
INSERT INTO mask_rules(id,datasource_id,schema_name,table_name,column_name,sensitive_type,algo)
VALUES('different-table',' ds-1 ','','other','email','email','mask')`)
			require.NoError(t, err)
			if testCase.hasAudit {
				var action, actorType, actorID, detailsJSON sql.NullString
				require.NoError(t, database.QueryRowContext(ctx, `
SELECT action, actor_type, actor_id, details_json FROM audit_logs LIMIT 1`).Scan(
					&action, &actorType, &actorID, &detailsJSON,
				))
				require.False(t, action.Valid)
				require.False(t, actorType.Valid)
				require.False(t, actorID.Valid)
				require.False(t, detailsJSON.Valid)
			}
		})
	}
}

func TestSQLiteRangeMigrationFromV3SupportsRepositoryScan(t *testing.T) {
	for _, testCase := range []struct {
		name      string
		directory string
		hasAudit  bool
		migrate   func(context.Context, *sql.DB) error
	}{
		{name: "combined", directory: "migrations/sqlite", hasAudit: true, migrate: func(ctx context.Context, db *sql.DB) error {
			return Migrate(ctx, db, DialectSQLite)
		}},
		{name: "metadata", directory: "migrations/metadata/sqlite", migrate: func(ctx context.Context, db *sql.DB) error {
			return MigrateMetadata(ctx, db, DialectSQLite, true)
		}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			ctx := context.Background()
			database := openSQLiteMigrationTestDB(t)
			migrateSQLiteThroughVersion(t, ctx, database, testCase.directory, 3)
			_, err := database.ExecContext(ctx, `
INSERT INTO mask_rules(id,datasource_id,table_name,column_name,sensitive_type,algo,enabled)
VALUES('legacy-v3','ds-1','users','phone','phone','mask',1)`)
			require.NoError(t, err)

			require.NoError(t, testCase.migrate(ctx, database))
			var current int
			require.NoError(t, database.QueryRowContext(ctx, "SELECT MAX(version) FROM schema_migrations").Scan(&current))
			if testCase.hasAudit {
				require.Equal(t, 36, current)
			} else {
				require.Equal(t, 34, current)
			}
			require.Equal(t, []string{
				"id", "datasource_id", "table_name", "column_name", "sensitive_type", "algo",
				"created_at", "updated_at", "enabled", "range_bucket_width",
				"range_bucket_offset", "range_granularity", "schema_name", "tenant_id",
			}, tableColumnNames(t, database, "mask_rules"))

			repository := &MaskRuleRepository{repositoryBase: repositoryBase{db: database, dialect: DialectSQLite}}
			stored, err := repository.Get(ctx, "legacy-v3")
			require.NoError(t, err)
			require.Nil(t, stored.RangeBucketWidth)
			require.Nil(t, stored.RangeBucketOffset)
			require.Nil(t, stored.RangeGranularity)
			require.Empty(t, stored.SchemaName)
			require.Empty(t, stored.TableName)
		})
	}
}

func TestRangeMigrationFilesAreByteIdentical(t *testing.T) {
	paths := []string{
		"migrations/sqlite/0004_range_redaction.sql",
		"migrations/postgres/0004_range_redaction.sql",
		"migrations/metadata/sqlite/0004_range_redaction.sql",
		"migrations/metadata/postgres/0004_range_redaction.sql",
	}
	want := "ALTER TABLE mask_rules ADD COLUMN range_bucket_width INTEGER;\n" +
		"ALTER TABLE mask_rules ADD COLUMN range_bucket_offset INTEGER;\n" +
		"ALTER TABLE mask_rules ADD COLUMN range_granularity TEXT;"
	for _, name := range paths {
		contents, err := fs.ReadFile(migrationFiles, name)
		require.NoError(t, err)
		require.Equal(t, want, strings.TrimSuffix(string(contents), "\n"), name)
	}
}

func TestMaskRuleScopeMigrationFilesMatchEachDialect(t *testing.T) {
	for _, pair := range [][2]string{
		{"migrations/sqlite/0005_mask_rule_scope.sql", "migrations/metadata/sqlite/0005_mask_rule_scope.sql"},
		{"migrations/postgres/0005_mask_rule_scope.sql", "migrations/metadata/postgres/0005_mask_rule_scope.sql"},
	} {
		combined, err := fs.ReadFile(migrationFiles, pair[0])
		require.NoError(t, err)
		metadata, err := fs.ReadFile(migrationFiles, pair[1])
		require.NoError(t, err)
		require.Equal(t, string(combined), string(metadata), pair)
	}
}

func TestSQLiteDiscoveryDraftMigrationRejectsDuplicateNormalizedKeys(t *testing.T) {
	for _, testCase := range []struct {
		name      string
		directory string
		migrate   func(context.Context, *sql.DB) error
	}{
		{name: "combined", directory: "migrations/sqlite", migrate: func(ctx context.Context, db *sql.DB) error {
			return Migrate(ctx, db, DialectSQLite)
		}},
		{name: "metadata", directory: "migrations/metadata/sqlite", migrate: func(ctx context.Context, db *sql.DB) error {
			return MigrateMetadata(ctx, db, DialectSQLite, true)
		}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			ctx := context.Background()
			database := openSQLiteMigrationTestDB(t)
			migrateSQLiteThroughVersion(t, ctx, database, testCase.directory, 2)
			for _, values := range [][]any{
				{"dup-a", "ds-1", " Email "},
				{"dup-b", " ds-1 ", "email"},
			} {
				_, err := database.ExecContext(ctx, `
INSERT INTO mask_rules(id,datasource_id,table_name,column_name,sensitive_type,algo)
VALUES(?,?, 'users', ?, 'email', 'mask')`, values...)
				require.NoError(t, err)
			}

			err := testCase.migrate(ctx, database)
			require.ErrorContains(t, err, `scope="ds-1" column="email" row_ids=[dup-a,dup-b]`)
			var current int
			require.NoError(t, database.QueryRowContext(ctx, "SELECT MAX(version) FROM schema_migrations").Scan(&current))
			require.Equal(t, 2, current)
			require.NotContains(t, tableColumnNames(t, database, "mask_rules"), "enabled")
		})
	}
}

func openSQLiteMigrationTestDB(t *testing.T) *sql.DB {
	t.Helper()
	database, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "migration.db"))
	require.NoError(t, err)
	database.SetMaxOpenConns(1)
	database.SetMaxIdleConns(1)
	t.Cleanup(func() { require.NoError(t, database.Close()) })
	return database
}

func migrateSQLiteThroughVersion(
	t *testing.T,
	ctx context.Context,
	database *sql.DB,
	directory string,
	maximum int,
) {
	t.Helper()
	require.NoError(t, enableSQLiteForeignKeys(ctx, database))
	_, err := database.ExecContext(ctx, sqliteSchemaMigrationsDDL)
	require.NoError(t, err)
	directoryFS, err := fs.Sub(migrationFiles, directory)
	require.NoError(t, err)
	filenames, err := fs.Glob(directoryFS, "*.sql")
	require.NoError(t, err)
	sort.Strings(filenames)
	for _, filename := range filenames {
		version, err := migrationVersion(filename)
		require.NoError(t, err)
		if version > maximum {
			continue
		}
		contents, err := fs.ReadFile(directoryFS, filename)
		require.NoError(t, err)
		require.NoError(t, applyMigration(ctx, database, DialectSQLite, version, string(contents)))
	}
}

func businessTableNames(t *testing.T, database *sql.DB) []string {
	t.Helper()
	rows, err := database.Query(`
SELECT name
FROM sqlite_master
WHERE type = 'table'
  AND name NOT LIKE 'sqlite_%'
  AND name <> 'schema_migrations'
ORDER BY name`)
	require.NoError(t, err)

	var names []string
	for rows.Next() {
		var name string
		require.NoError(t, rows.Scan(&name))
		names = append(names, name)
	}
	require.NoError(t, rows.Err())
	require.NoError(t, rows.Close())
	return names
}

func tableColumnNames(t *testing.T, database *sql.DB, table string) []string {
	t.Helper()
	rows, err := database.Query(fmt.Sprintf("PRAGMA table_info(%q)", table))
	require.NoError(t, err)

	var names []string
	for rows.Next() {
		var columnID, notNull, primaryKey int
		var name, columnType string
		var defaultValue sql.NullString
		require.NoError(t, rows.Scan(
			&columnID,
			&name,
			&columnType,
			&notNull,
			&defaultValue,
			&primaryKey,
		))
		names = append(names, name)
	}
	require.NoError(t, rows.Err())
	require.NoError(t, rows.Close())
	return names
}

func businessIndexNames(t *testing.T, database *sql.DB) []string {
	t.Helper()
	rows, err := database.Query(`
SELECT name
FROM sqlite_master
WHERE type = 'index'
  AND name NOT LIKE 'sqlite_%'
ORDER BY name`)
	require.NoError(t, err)

	var names []string
	for rows.Next() {
		var name string
		require.NoError(t, rows.Scan(&name))
		names = append(names, name)
	}
	require.NoError(t, rows.Err())
	require.NoError(t, rows.Close())
	return names
}

func rollbackMetadataFixture(t *testing.T, ctx context.Context, database *sql.DB, dialect Dialect, separate bool, target int) {
	t.Helper()
	current, _, err := MetadataMigrationVersions(ctx, database, dialect, separate)
	require.NoError(t, err)
	require.GreaterOrEqual(t, current, target)
	for version := current; version > target; version-- {
		require.NoError(t, RollbackMetadataMigration(ctx, database, dialect, separate, version))
	}
}
