package store

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/stretchr/testify/require"
)

func TestExternalOffboardingPostgresAuditAndCredentialTransaction(t *testing.T) {
	dsn := os.Getenv("AGENTSQL_TEST_OFFBOARD_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set AGENTSQL_TEST_OFFBOARD_POSTGRES_DSN for an isolated PostgreSQL database")
	}
	ctx := t.Context()
	opened, err := OpenMetadata(ctx, MetadataOptions{Driver: DialectPostgres, PostgresDSN: dsn, AutoMigrate: true}, []byte(testSecret))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, opened.Close()) })
	agent, datasource := createPolicyDependencies(t, opened)
	const subject = "ldap-directory-bound-subject"
	user, err := opened.HumanAuth().CreateExternalIdentity(ctx, model.User{
		ID: "offboard-demo-user", TenantID: DefaultTenantID, Username: "managed-ldap", DisplayName: "Managed LDAP user",
	}, "ldap", subject)
	require.NoError(t, err)
	now := time.Now().UTC()
	family := AdminRefreshSession{
		FamilyID: strings.Repeat("a", 32), TokenHash: strings.Repeat("b", 64), TenantID: user.TenantID, UserID: user.ID,
		Username: user.Username, CreatedAt: now, ExpiresAt: now.Add(time.Hour), RequireActiveUser: true,
	}
	require.NoError(t, opened.AdminSessions().CreateRefreshSession(ctx, family))
	digest := sha256.Sum256([]byte("SELECT id FROM public.orders"))
	request, err := opened.TaskReadGrantRequests().Create(ctx, model.TaskReadGrantRequest{
		ID: "offboard-demo-request", TenantID: user.TenantID, RequesterUserID: user.ID,
		AgentID: agent.ID, DatasourceID: datasource.ID, IdempotencyKey: "offboard-demo-case",
		SQLSHA256: hex.EncodeToString(digest[:]), SQLCiphertext: "synthetic-fixture", ExpiresAt: now.Add(time.Hour),
	})
	require.NoError(t, err)
	_, err = opened.metaDB.ExecContext(ctx, `CREATE FUNCTION interrupt_offboard_audit() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN IF NEW.action='external_identity.offboard' THEN RAISE EXCEPTION 'fixture audit outage'; END IF; RETURN NEW; END $$`)
	require.NoError(t, err)
	_, err = opened.metaDB.ExecContext(ctx, `CREATE TRIGGER interrupt_offboard_audit BEFORE INSERT ON management_audit_outbox FOR EACH ROW EXECUTE FUNCTION interrupt_offboard_audit()`)
	require.NoError(t, err)
	_, err = opened.OffboardExternalUser(ctx, user.TenantID, user.ID, "fixture-admin")
	require.ErrorContains(t, err, "fixture audit outage")
	active, err := opened.HumanAuth().UserByExternalSubject(ctx, user.TenantID, "ldap", subject)
	require.NoError(t, err)
	require.Equal(t, "active", active.Status)
	valid, err := opened.AdminSessions().ValidateAccessToken(ctx, "fixture-jti", family.FamilyID, now)
	require.NoError(t, err)
	require.True(t, valid)
	pending, err := opened.TaskReadGrantRequests().Get(ctx, request.ID)
	require.NoError(t, err)
	require.Equal(t, "pending", pending.Status)
	_, err = opened.metaDB.ExecContext(ctx, `DROP TRIGGER interrupt_offboard_audit ON management_audit_outbox`)
	require.NoError(t, err)
	result, err := opened.OffboardExternalUser(ctx, user.TenantID, user.ID, "fixture-admin")
	require.NoError(t, err)
	require.EqualValues(t, 1, result.SessionsRevoked)
	require.EqualValues(t, 1, result.RequestsCanceled)
	valid, err = opened.AdminSessions().ValidateAccessToken(ctx, "fixture-jti", family.FamilyID, now)
	require.NoError(t, err)
	require.False(t, valid)
	var audit string
	require.NoError(t, opened.metaDB.QueryRowContext(ctx, `SELECT details_json FROM management_audit_outbox WHERE action='external_identity.offboard'`).Scan(&audit))
	require.Contains(t, audit, user.ID)
	require.NotContains(t, audit, subject)
}
