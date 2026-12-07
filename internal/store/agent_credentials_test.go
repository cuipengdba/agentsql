package store

import (
	"io/fs"
	"testing"
	"time"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/stretchr/testify/require"
)

func TestAgentCredentialMigrationExistsInEveryMetadataLayout(t *testing.T) {
	for _, layout := range []struct {
		directory string
		version   int
	}{
		{"migrations/sqlite", 32}, {"migrations/postgres", 33},
		{"migrations/metadata/sqlite", 30}, {"migrations/metadata/postgres", 31},
	} {
		t.Run(layout.directory, func(t *testing.T) {
			files, err := fs.Glob(migrationFiles, layout.directory+"/*.sql")
			require.NoError(t, err)
			versions := make(map[int]string, len(files))
			for _, file := range files {
				version, err := migrationVersion(file)
				require.NoError(t, err)
				require.NotContains(t, versions, version)
				versions[version] = file
			}
			contents, err := fs.ReadFile(migrationFiles, versions[layout.version])
			require.NoError(t, err)
			require.Contains(t, string(contents), "ADD COLUMN credential_revision")
		})
	}
	database := openSQLiteMigrationTestDB(t)
	migrateSQLiteThroughVersion(t, t.Context(), database, "migrations/metadata/sqlite", 29)
	require.NoError(t, MigrateMetadata(t.Context(), database, DialectSQLite, true))
	require.Contains(t, tableColumnNames(t, database, "agents"), "previous_api_key_expires_at")
}

func TestAgentCredentialLifecycleByDialect(t *testing.T) {
	forEachStore(t, func(t *testing.T, opened *Store) {
		ctx := t.Context()
		now := time.Now().UTC().Truncate(time.Second)
		oldKey, oldDigest, err := GenerateAPIKey()
		require.NoError(t, err)
		newKey, newDigest, err := GenerateAPIKey()
		require.NoError(t, err)
		agent, err := opened.Agents().Create(ctx, model.Agent{ID: "rolling-fixture", Name: "Rollout", Level: "readonly", Status: "active", APIKeyHash: oldDigest})
		require.NoError(t, err)
		require.EqualValues(t, 1, agent.Credential.Revision)
		_, err = opened.RBAC().CreateTenant(ctx, model.Tenant{ID: "second-workspace", Name: "Second workspace", Status: "active"})
		require.NoError(t, err)
		other, err := WithTenant(ctx, "second-workspace")
		require.NoError(t, err)
		deadline := now.Add(12 * time.Hour)
		change := AgentCredentialChange{Revision: 1, KeyDigest: newDigest, Grace: 5 * time.Minute, ExpiresAt: &deadline}
		_, err = opened.ChangeAgentCredential(other, agent.ID, "reviewer", change, now)
		require.ErrorIs(t, err, ErrNotFound)
		rotated, err := opened.ChangeAgentCredential(ctx, agent.ID, "operator", change, now)
		require.NoError(t, err)
		require.EqualValues(t, 2, rotated.Credential.Revision)
		require.Equal(t, now.Add(5*time.Minute), *rotated.Credential.PreviousExpiresAt)
		for digest, expiry := range map[string]time.Time{oldDigest: now.Add(5 * time.Minute), newDigest: deadline} {
			found, err := opened.Agents().GetByAPIKeyHash(ctx, digest)
			require.NoError(t, err)
			require.Equal(t, digest, found.APIKeyHash)
			require.Equal(t, expiry, *found.ExpiresAt)
		}
		agent.Name = "Stale parallel update"
		_, err = opened.Agents().Update(ctx, agent)
		require.ErrorIs(t, err, ErrCredentialConflict)
		_, err = opened.ChangeAgentCredential(ctx, agent.ID, "operator", change, now)
		require.ErrorIs(t, err, ErrCredentialConflict)
		_, err = opened.ChangeAgentCredential(ctx, agent.ID, "operator", AgentCredentialChange{Revision: 2, Revoke: "previous"}, now)
		require.NoError(t, err)
		_, err = opened.Agents().GetByAPIKeyHash(ctx, oldDigest)
		require.ErrorIs(t, err, ErrAgentNotFound)
		_, err = opened.Agents().GetByAPIKeyHash(ctx, newDigest)
		require.NoError(t, err)
		_, err = opened.ChangeAgentCredential(ctx, agent.ID, "operator", AgentCredentialChange{Revision: 3, Revoke: "all"}, now)
		require.NoError(t, err)
		_, err = opened.Agents().GetByAPIKeyHash(ctx, newDigest)
		require.ErrorIs(t, err, ErrAgentNotFound)
		for action, count := range map[string]int{"agent_credential_rotate": 1, "agent_credential_revoke": 2} {
			logs, err := opened.AuditLogs().FilteredPage(ctx, model.AuditFilter{AgentID: &agent.ID, Action: &action}, 1, 20)
			require.NoError(t, err)
			require.Len(t, logs.List, count)
			for _, entry := range logs.List {
				require.Equal(t, "operator", *entry.ActorID)
				for _, sensitive := range []string{oldKey, newKey, oldDigest, newDigest} {
					require.NotContains(t, *entry.DetailsJSON, sensitive)
				}
			}
		}
	})
}

func TestAgentCredentialAuditFaultKeepsPreviousKeyOnRotationAndDeniesItOnRevocation(t *testing.T) {
	opened := openTestStore(t)
	ctx := t.Context()
	_, original, err := GenerateAPIKey()
	require.NoError(t, err)
	_, replacement, err := GenerateAPIKey()
	require.NoError(t, err)
	agent, err := opened.Agents().Create(ctx, model.Agent{ID: "audit-fault-agent", Name: "Audit fixture", Level: "readonly", Status: "active", APIKeyHash: original})
	require.NoError(t, err)
	_, err = opened.metaDB.ExecContext(ctx, `
CREATE TRIGGER deny_credential_audit BEFORE INSERT ON audit_logs
WHEN NEW.action IN ('agent_credential_rotate','agent_credential_revoke')
BEGIN SELECT RAISE(ABORT, 'audit unavailable'); END`)
	require.NoError(t, err)
	_, err = opened.ChangeAgentCredential(ctx, agent.ID, "operator", AgentCredentialChange{Revision: 1, KeyDigest: replacement}, time.Now())
	require.Error(t, err)
	_, err = opened.Agents().GetByAPIKeyHash(ctx, replacement)
	require.ErrorIs(t, err, ErrAgentNotFound)
	_, err = opened.Agents().GetByAPIKeyHash(ctx, original)
	require.NoError(t, err)
	_, err = opened.ChangeAgentCredential(ctx, agent.ID, "operator", AgentCredentialChange{Revision: 1, Revoke: "all"}, time.Now())
	require.ErrorIs(t, err, ErrCredentialRevokeAudit)
	_, err = opened.Agents().GetByAPIKeyHash(ctx, original)
	require.ErrorIs(t, err, ErrAgentNotFound)
}
