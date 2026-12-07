package main

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBackupPairRejectsMissingSignatureAndMixedFiles(t *testing.T) {
	directory := t.TempDir()
	makeComponent := func(name, contents string, migration int) postgresBackupFile {
		t.Helper()
		body := []byte("PGDMP" + contents)
		digest := sha256.Sum256(body)
		require.NoError(t, os.WriteFile(filepath.Join(directory, name), body, 0o600))
		return postgresBackupFile{name, hex.EncodeToString(digest[:]), int64(len(body)), migration}
	}
	pair := postgresBackupPair{
		Schema: backupPairSchema, Pair: "independent-fixture", Version: "v5.19.0", Workspace: "tenant_fixture", Postgres: 16,
		Metadata: makeComponent("metadata.dump", "-fixture-metadata", 34),
		Audit:    makeComponent("audit.dump", "-fixture-audit000", 7),
	}
	manifest, err := json.Marshal(pair)
	require.NoError(t, err)
	manifestPath := filepath.Join(directory, "pair.json")
	signaturePath := filepath.Join(directory, "pair.sig")
	publicPath := filepath.Join(directory, "audit-public.hex")
	pub, key, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(publicPath, []byte(hex.EncodeToString(pub)), 0o600))
	require.NoError(t, os.WriteFile(manifestPath, manifest, 0o600))
	check := func() backupRestoreReport {
		return checkBackupPair(context.Background(), manifestPath, publicPath, signaturePath, "", "", true)
	}
	report := check()
	require.Equal(t, "signature", report.Stage)
	require.False(t, report.Verified)
	signed := ed25519.Sign(key, append([]byte(backupPairDomain), manifest...))
	require.NoError(t, os.WriteFile(signaturePath, []byte(hex.EncodeToString(signed)), 0o600))
	report = check()
	require.Equal(t, "verified", report.Status)
	require.True(t, report.Verified)
	require.False(t, report.Restored)
	makeComponent("audit.dump", "-fixture-audit999", 7)
	report = check()
	require.Equal(t, "archives", report.Stage)
	require.False(t, report.Verified)
}
