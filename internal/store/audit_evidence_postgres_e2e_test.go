package store

import (
	"crypto/ed25519"
	"testing"
	"time"

	"github.com/cuipengdba/agentsql/internal/compliance"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/stretchr/testify/require"
)

func TestAuditEvidencePostgresSplitWorkspaceReconciliation(t *testing.T) {
	if testing.Short() {
		t.Skip("real PostgreSQL metadata and audit stores are required")
	}
	ctx := dockerTestContext(t)
	metadataDSN := startPostgres18StoreContainer(t, ctx, "agentsql_evidence_meta", "synthetic-metadata")
	auditDSN := startPostgres18StoreContainer(t, ctx, "agentsql_evidence_audit", "synthetic-audit")
	opened, err := OpenMetadata(ctx, MetadataOptions{
		Driver: DialectPostgres, PostgresDSN: metadataDSN, AutoMigrate: true,
		Audit: AuditOptions{Separate: true, Driver: DialectPostgres, PostgresDSN: auditDSN, AutoMigrate: true},
	}, []byte(testSecret))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, opened.Close()) })
	a, err := WithTenant(ctx, DefaultTenantID)
	require.NoError(t, err)
	b, err := WithTenant(ctx, "synthetic_other_workspace")
	require.NoError(t, err)
	logs := opened.AuditLogs()
	privateFixture := "synthetic-private-audit-content"
	first, err := logs.Insert(a, model.AuditLog{Decision: "allow", SQLRaw: &privateFixture})
	require.NoError(t, err)
	private, err := logs.Insert(b, model.AuditLog{Decision: "deny", SQLRaw: &privateFixture})
	require.NoError(t, err)
	second, err := logs.Insert(a, model.AuditLog{Decision: "deny"})
	require.NoError(t, err)
	start, middle, end := first.TS, second.TS, second.TS.Add(time.Second)
	require.True(t, start.Before(middle))
	generated := end.Add(time.Second)
	firstWindow, err := logs.EvidenceWindow(a, start, middle, 10)
	require.NoError(t, err)
	require.Len(t, firstWindow, 1)
	require.Equal(t, first.ID, firstWindow[0].ID)
	require.Nil(t, firstWindow[0].SQLRaw)
	secondWindow, err := logs.EvidenceWindow(a, middle, end, 10)
	require.NoError(t, err)
	require.Len(t, secondWindow, 1)
	require.Equal(t, second.ID, secondWindow[0].ID)
	otherWindow, err := logs.EvidenceWindow(b, start, end, 10)
	require.NoError(t, err)
	require.Len(t, otherWindow, 1)
	require.Equal(t, private.ID, otherWindow[0].ID)
	_, _, err = compliance.BuildAuditEvidence(DefaultTenantID, start, end, generated, otherWindow)
	require.Error(t, err)

	firstArchive, _, err := compliance.BuildAuditEvidence(DefaultTenantID, start, middle, generated, firstWindow)
	require.NoError(t, err)
	secondArchive, _, err := compliance.BuildAuditEvidence(DefaultTenantID, middle, end, generated, secondWindow)
	require.NoError(t, err)
	public, signing, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	firstSeal, err := compliance.SignAuditEvidence(firstArchive, DefaultTenantID, "", generated, signing)
	require.NoError(t, err)
	predecessor, err := compliance.ArchiveCheckpointDigest(firstSeal)
	require.NoError(t, err)
	secondSeal, err := compliance.SignAuditEvidence(secondArchive, DefaultTenantID, predecessor, generated, signing)
	require.NoError(t, err)
	head, err := compliance.ArchiveCheckpointDigest(secondSeal)
	require.NoError(t, err)
	verifier, err := compliance.NewAuditEvidenceDeliveryVerifier(public, DefaultTenantID, start, end, "", head, generated, time.Hour)
	require.NoError(t, err)
	require.Error(t, verifier.VerifyNext(secondArchive, secondSeal))
	require.NoError(t, verifier.VerifyNext(firstArchive, firstSeal))
	require.NoError(t, verifier.VerifyNext(secondArchive, secondSeal))
	packages, events, err := verifier.Finish()
	require.NoError(t, err)
	require.Equal(t, 2, packages)
	require.Equal(t, 2, events)
}
