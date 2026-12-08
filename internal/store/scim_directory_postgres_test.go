package store

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/stretchr/testify/require"
)

func TestSCIMDirectoryPostgresRevokesAcrossStores(t *testing.T) {
	dsn := os.Getenv("AGENTSQL_TEST_SCIM_POSTGRES_DSN")
	ctx := t.Context()
	if dsn == "" {
		if testing.Short() {
			t.Skip("SCIM lifecycle acceptance requires isolated PostgreSQL")
		}
		ctx = dockerTestContext(t)
		dsn = startPostgres18StoreContainer(t, ctx, "agentsql_scim_lifecycle", "scim-fixture-only")
	}
	ctx, err := WithTenant(ctx, DefaultTenantID)
	require.NoError(t, err)
	opts := MetadataOptions{Driver: DialectPostgres, PostgresDSN: dsn, AutoMigrate: true}
	first, err := OpenMetadata(ctx, opts, []byte(testSecret))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, first.Close()) })
	second, err := OpenMetadata(ctx, opts, []byte(testSecret))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, second.Close()) })
	directory := SCIMDirectory{TenantID: DefaultTenantID, ID: "test-directory", Provider: "oidc", BindingSHA256: strings.Repeat("a", 64)}
	_, err = first.RBAC().CreateRole(ctx, model.Role{TenantID: DefaultTenantID, ID: "test-directory-reader", Name: "Directory reader"})
	require.NoError(t, err)
	for _, node := range []*Store{first, second} {
		require.NoError(t, node.HumanAuth().RegisterSCIMDirectory(ctx, directory, []string{"readers"}))
	}
	user, err := first.CreateSCIMUser(ctx, directory, SCIMUser{ID: "test-directory-member", Username: "member", DisplayName: "Member", Subject: "stable-member-subject", Status: "active"})
	require.NoError(t, err)
	group, err := first.ChangeSCIMMembers(ctx, directory, "readers", 1, []string{user.ID}, true,
		map[string][]string{"readers": {"test-directory-reader"}})
	require.NoError(t, err)
	require.EqualValues(t, 2, group.Revision)
	crossNode, err := second.HumanAuth().SCIMGroup(ctx, directory, group.ID)
	require.NoError(t, err)
	require.Equal(t, []string{user.ID}, crossNode.Members)
	_, oldKey, err := GenerateAPIKey()
	require.NoError(t, err)
	agent, err := first.Agents().Create(ctx, model.Agent{ID: "test-directory-agent", Name: "Directory agent", Level: "readonly", Status: "active", APIKeyHash: oldKey})
	require.NoError(t, err)
	_, digest, err := GenerateAPIKey()
	require.NoError(t, err)
	now := time.Now().UTC()
	expiry := now.Add(time.Hour)
	_, err = first.ChangeAgentCredential(ctx, agent.ID, "fixture-admin", AgentCredentialChange{
		Revision: agent.Credential.Revision, KeyDigest: digest, ExpiresAt: &expiry, OwnerUserID: user.ID,
	}, now)
	require.NoError(t, err)
	_, err = second.Agents().GetByAPIKeyHash(ctx, digest)
	require.NoError(t, err)

	_, err = first.metaDB.ExecContext(ctx, `
CREATE FUNCTION fail_scim_status_audit() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN IF NEW.action='external_identity.scim_status' THEN RAISE EXCEPTION 'isolated SCIM audit failure'; END IF; RETURN NEW; END $$`)
	require.NoError(t, err)
	_, err = first.metaDB.ExecContext(ctx, `CREATE TRIGGER fail_scim_status_audit BEFORE INSERT ON management_audit_outbox FOR EACH ROW EXECUTE FUNCTION fail_scim_status_audit()`)
	require.NoError(t, err)
	_, err = second.ChangeSCIMStatus(ctx, directory, user.ID, user.Revision, false, false)
	require.ErrorContains(t, err, "isolated SCIM audit failure")
	unchanged, err := first.HumanAuth().SCIMUser(ctx, directory, user.ID)
	require.NoError(t, err)
	require.Equal(t, "active", unchanged.Status)
	_, err = first.Agents().GetByAPIKeyHash(ctx, digest)
	require.NoError(t, err)
	_, err = first.metaDB.ExecContext(ctx, `DROP TRIGGER fail_scim_status_audit ON management_audit_outbox`)
	require.NoError(t, err)

	disabled, err := second.ChangeSCIMStatus(ctx, directory, user.ID, user.Revision, false, false)
	require.NoError(t, err)
	require.Equal(t, "disabled", disabled.Status)
	_, err = first.Agents().GetByAPIKeyHash(ctx, digest)
	require.ErrorIs(t, err, ErrAgentNotFound)
	_, err = first.ChangeSCIMStatus(ctx, directory, user.ID, user.Revision, true, false)
	require.ErrorIs(t, err, ErrDirectoryRevision)
	_, err = first.ChangeSCIMStatus(ctx, directory, user.ID, disabled.Revision, true, false)
	require.NoError(t, err)
	_, err = second.Agents().GetByAPIKeyHash(ctx, digest)
	require.ErrorIs(t, err, ErrAgentNotFound)
}
