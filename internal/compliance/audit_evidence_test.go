package compliance

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/stretchr/testify/require"
)

func TestAuditEvidenceProjectsOnlyBoundedWorkspaceEvents(t *testing.T) {
	start := time.Date(2026, 12, 4, 8, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	protectedValue := "private-fixture-field"
	action := "task_read_grant_approve_step"
	details := `{"request_id":"grant-id","sql":"private-fixture-field","model":"private-fixture-field"}`
	log := model.AuditLog{
		ID: 7, TenantID: "workspace_one", TS: start, Decision: "allow", Action: &action,
		SQLRaw: &protectedValue, ClientIP: &protectedValue, ErrorMsg: &protectedValue,
		ActorID: &protectedValue, DetailsJSON: &details,
	}
	archive, scope, err := BuildAuditEvidence(log.TenantID, start, end, end, []model.AuditLog{log})
	require.NoError(t, err)
	parsed, err := VerifyAuditEvidence(archive)
	require.NoError(t, err)
	require.Equal(t, scope, parsed)
	require.Equal(t, 1, parsed.Events)
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	require.NoError(t, err)
	for _, file := range reader.File {
		member, err := file.Open()
		require.NoError(t, err)
		data, err := io.ReadAll(member)
		require.NoError(t, err)
		require.NoError(t, member.Close())
		require.NotContains(t, string(data), protectedValue)
		require.NotContains(t, string(data), "grant-id")
		if file.Name == evidenceEventsName {
			require.Contains(t, string(data), `"category":"task_read_grant_approve_step"`)
			require.Contains(t, string(data), evidenceReference(log.TenantID, "task_grant", "grant-id"))
		}
	}
	other := log
	other.TenantID = "workspace_two"
	_, _, err = BuildAuditEvidence(log.TenantID, start, end, end, []model.AuditLog{other})
	require.Error(t, err)
	other = log
	other.TS = end
	_, _, err = BuildAuditEvidence(log.TenantID, start, end, end, []model.AuditLog{other})
	require.Error(t, err)
	_, _, err = BuildAuditEvidence(log.TenantID, start, end, end, []model.AuditLog{log, log})
	require.Error(t, err)
}

func TestAuditEvidenceRejectsAdditionalEventFieldsAfterRepacking(t *testing.T) {
	start := time.Date(2026, 12, 4, 8, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	events := []byte(`{"id":1,"time":"2026-12-04T08:00:00Z","decision":"allow","category":"query","sql":"private"}` + "\n")
	scope, err := json.Marshal(AuditEvidenceScope{SchemaVersion: AuditEvidenceSchema, Workspace: "workspace",
		From: start, Until: end, Events: 1, EventsSHA256: evidenceDigest(events)})
	require.NoError(t, err)
	archive, _, err := BuildArchive(end, []ArchiveFile{
		{Name: evidenceScopeName, MediaType: "application/json", Data: scope},
		{Name: evidenceEventsName, MediaType: "application/x-ndjson", Data: events},
	})
	require.NoError(t, err)
	_, err = VerifyAuditEvidence(archive)
	require.Error(t, err)
}

func TestAuditEvidenceReconciliationAuthenticatesTransportAndWindow(t *testing.T) {
	start := time.Date(2026, 12, 4, 8, 0, 0, 0, time.UTC)
	middle, end := start.Add(time.Hour), start.Add(2*time.Hour)
	now := end.Add(time.Minute)
	public, key, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	workspace := "workspace_one"
	first, _, err := BuildAuditEvidence(workspace, start, middle, now, nil)
	require.NoError(t, err)
	second, _, err := BuildAuditEvidence(workspace, middle, end, now, nil)
	require.NoError(t, err)
	firstCheckpoint, err := SignAuditEvidence(first, workspace, "", now, key)
	require.NoError(t, err)
	midDigest, err := ArchiveCheckpointDigest(firstCheckpoint)
	require.NoError(t, err)
	secondCheckpoint, err := SignAuditEvidence(second, workspace, midDigest, now, key)
	require.NoError(t, err)
	head, err := ArchiveCheckpointDigest(secondCheckpoint)
	require.NoError(t, err)
	verifier, err := NewAuditEvidenceDeliveryVerifier(public, workspace, start, end, "", head, now, time.Hour)
	require.NoError(t, err)
	require.Error(t, verifier.VerifyNext(second, secondCheckpoint))
	require.NoError(t, verifier.VerifyNext(first, firstCheckpoint))
	_, _, err = verifier.Finish()
	require.Error(t, err)
	require.Error(t, verifier.VerifyNext(first, firstCheckpoint))
	tampered := secondCheckpoint
	tampered.Signature = strings.Repeat("a", len(tampered.Signature))
	require.Error(t, verifier.VerifyNext(second, tampered))
	require.NoError(t, verifier.VerifyNext(second, secondCheckpoint))
	count, events, err := verifier.Finish()
	require.NoError(t, err)
	require.Equal(t, 2, count)
	require.Zero(t, events)
}

func TestAuditEvidenceInventoryDistinguishesSignedWindowFailures(t *testing.T) {
	start := time.Date(2026, 12, 4, 8, 0, 0, 0, time.UTC)
	middle := start.Add(time.Hour)
	end := middle.Add(time.Hour)
	now := end.Add(time.Minute)
	public, key, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	const workspace = "isolated_workspace"
	const otherWorkspace = "other_workspace"
	type packageInput struct {
		archive    []byte
		checkpoint ArchiveCheckpoint
	}
	makePackage := func(tenant string, from, until time.Time, previous string) (packageInput, string) {
		archive, _, err := BuildAuditEvidence(tenant, from, until, now, nil)
		require.NoError(t, err)
		checkpoint, err := SignAuditEvidence(archive, tenant, previous, now, key)
		require.NoError(t, err)
		digest, err := ArchiveCheckpointDigest(checkpoint)
		require.NoError(t, err)
		return packageInput{archive, checkpoint}, digest
	}
	first, firstDigest := makePackage(workspace, start, middle, "")
	second, head := makePackage(workspace, middle, end, firstDigest)
	overlap, _ := makePackage(workspace, middle.Add(-time.Minute), end, firstDigest)
	gap, _ := makePackage(workspace, middle.Add(time.Minute), end, firstDigest)
	foreign, _ := makePackage(otherWorkspace, middle, end, firstDigest)
	tampered := second
	tampered.checkpoint.Signature = strings.Repeat("a", len(second.checkpoint.Signature))

	for _, test := range []struct {
		name     string
		packages []packageInput
		issue    AuditEvidenceIssue
	}{
		{"complete", []packageInput{first, second}, ""},
		{"reverse", []packageInput{second, first}, "out_of_order"},
		{"duplicate", []packageInput{first, first}, "duplicate_window"},
		{"overlap", []packageInput{first, overlap}, "overlapping_window"},
		{"gap", []packageInput{first, gap}, "missing_window"},
		{"missing tail", []packageInput{first}, "missing_window"},
		{"wrong workspace", []packageInput{first, foreign}, "wrong_workspace"},
		{"wrong signature", []packageInput{first, tampered}, "invalid_signature"},
	} {
		t.Run(test.name, func(t *testing.T) {
			verifier, err := NewAuditEvidenceDeliveryVerifier(public, workspace, start, end, "", head, now, time.Hour)
			require.NoError(t, err)
			var windows []VerifiedAuditEvidenceWindow
			for _, entry := range test.packages {
				window, err := verifier.VerifyWindow(entry.archive, entry.checkpoint)
				if err != nil {
					require.ErrorIs(t, err, test.issue)
					return
				}
				windows = append(windows, window)
			}
			_, err = verifier.ReconcileWindows(windows)
			if err == nil {
				_, _, err = verifier.Finish()
			}
			if test.issue == "" {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, test.issue)
			}
		})
	}
}
