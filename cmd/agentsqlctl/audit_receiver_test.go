package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cuipengdba/agentsql/internal/compliance"
	"github.com/stretchr/testify/require"
)

func TestAuditReceiverCLI(t *testing.T) {
	dir, receiver := t.TempDir(), t.TempDir()
	pub, private, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	key := filepath.Join(dir, "pub.hex")
	require.NoError(t, os.WriteFile(key, []byte(hex.EncodeToString(pub)), 0600))
	now := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
	start := now.Add(-3 * time.Hour)
	path := filepath.Join(receiver, "last-verified.json")
	read := func() []byte { t.Helper(); b, e := os.ReadFile(path); require.NoError(t, e); return b }
	runBatch := func(from time.Time, prev string, init, tamper bool, want string) string {
		t.Helper()
		until := from.Add(time.Hour)
		zip, _, err := compliance.BuildAuditEvidence("workspace_one", from, until, now, nil)
		require.NoError(t, err)
		cp, err := compliance.SignAuditEvidence(zip, "workspace_one", prev, now, private)
		require.NoError(t, err)
		head, err := compliance.ArchiveCheckpointDigest(cp)
		require.NoError(t, err)
		if tamper {
			zip[0] ^= 1
		}
		raw, err := json.Marshal(cp)
		require.NoError(t, err)
		catalog, err := json.Marshal(map[string]any{"schema_version": auditChainCatalogSchema, "entries": []map[string]string{{"archive": "a.zip", "checkpoint": "c.json"}}})
		require.NoError(t, err)
		for name, data := range map[string][]byte{"a.zip": zip, "c.json": raw, "list.json": catalog} {
			require.NoError(t, os.WriteFile(filepath.Join(dir, name), data, 0600))
		}
		args := []string{"audit", "evidence-reconcile", "--format", "json", "--workspace", "workspace_one", "--catalog", filepath.Join(dir, "list.json"), "--public-key-file", key, "--from", from.Format(time.RFC3339), "--until", until.Format(time.RFC3339), "--trusted-predecessor", prev, "--expected-head", head, "--max-age", "24h", "--max-events", "10", "--receiver-dir", receiver}
		if init {
			args = append(args, "--initialize-receiver")
		}
		var output, stderr bytes.Buffer
		code := run(args, &output, &stderr)
		if want == "" {
			require.Zero(t, code, output.String()+stderr.String())
			require.Contains(t, string(read()), head)
		} else {
			require.NotZero(t, code)
			require.Contains(t, output.String(), want)
			require.NotContains(t, output.String(), dir)
		}
		return head
	}
	first := runBatch(start, "", true, false, "")
	saved := read()
	runBatch(start, "", true, false, "receiver_already_initialized")
	runBatch(start.Add(2*time.Hour), first, false, false, "receiver_chain_mismatch")
	runBatch(start.Add(time.Hour), first, false, true, "rejected")
	require.Equal(t, saved, read())
	second := runBatch(start.Add(time.Hour), first, false, false, "")
	require.NotEqual(t, first, second)
	runBatch(start.Add(time.Hour), first, false, false, "receiver_chain_mismatch")
	require.Contains(t, string(read()), second)
}
func TestAuditReceiverBudgetAndConcurrentWriters(t *testing.T) {
	d := t.TempDir()
	now := time.Now().UTC()
	accept := func(count int) error {
		return recordAuditBatch(d, true, 2, make([]byte, 32), "workspace_one", now, now.Add(time.Hour), "", "head", 1, count)
	}
	require.ErrorIs(t, accept(3), compliance.AuditEvidenceIssue("event_limit_exceeded"))
	require.NoFileExists(t, filepath.Join(d, "last-verified.json"))
	outcomes := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() { outcomes <- accept(2) }()
	}
	first, second := <-outcomes, <-outcomes
	require.NotEqual(t, first == nil, second == nil)
}
