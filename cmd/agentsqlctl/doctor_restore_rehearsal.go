package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"

	"github.com/spf13/cobra"
)

const (
	backupPairSchema = "agentsql.postgres-backup-pair/v1"
	backupPairDomain = "AgentSQL PostgreSQL backup pair v1\x00"
	maxBackupBytes   = 8 << 30
)

var (
	backupPairName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,62}$`)
	backupFilename = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,120}\.dump$`)
	backupDigest   = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

type postgresBackupPair struct {
	Schema      string             `json:"schema"`
	Pair        string             `json:"pair_id"`
	Version     string             `json:"agentsql_version"`
	Workspace   string             `json:"workspace"`
	Postgres    int                `json:"postgres_major"`
	Metadata    postgresBackupFile `json:"metadata"`
	Audit       postgresBackupFile `json:"audit"`
	Attestation backupAttestation  `json:"attestation"`
}

type postgresBackupFile struct {
	Name      string `json:"name"`
	SHA256    string `json:"sha256"`
	Bytes     int64  `json:"bytes"`
	Migration int    `json:"migration"`
}

type backupAttestation struct {
	Agents       int64 `json:"agents"`
	ActiveAgents int64 `json:"active_agents"`
	Policies     int64 `json:"policies"`
	AuditEvents  int64 `json:"audit_events"`
	LastAuditID  int64 `json:"last_audit_id"`
}

type backupRestoreReport struct {
	Status   string `json:"status"`
	Stage    string `json:"stage"`
	Verified bool   `json:"verified_pair"`
	Restored bool   `json:"restored"`
	Rollback bool   `json:"isolated_target_removed"`
}

func readBackupPair(path string) (postgresBackupPair, []byte, error) {
	data, err := readCheckpointFile(path, 64<<10)
	if err != nil {
		return postgresBackupPair{}, nil, errors.New("backup pair manifest is unavailable")
	}
	var pair postgresBackupPair
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&pair) != nil || decoder.Decode(new(any)) != io.EOF ||
		pair.Schema != backupPairSchema || !backupPairName.MatchString(pair.Pair) || !backupPairName.MatchString(pair.Workspace) ||
		!validSnapshotVersion(pair.Version) || pair.Postgres < 14 || pair.Postgres > 18 ||
		!pair.Metadata.valid() || !pair.Audit.valid() || pair.Metadata.Name == pair.Audit.Name || pair.Metadata.SHA256 == pair.Audit.SHA256 ||
		pair.Attestation.Agents < 0 || pair.Attestation.ActiveAgents < 0 || pair.Attestation.ActiveAgents > pair.Attestation.Agents ||
		pair.Attestation.Policies < 0 || pair.Attestation.AuditEvents < 0 || pair.Attestation.LastAuditID < pair.Attestation.AuditEvents {
		return postgresBackupPair{}, nil, errors.New("backup pair manifest contains an invalid archive, scope or attestation")
	}
	return pair, data, nil
}

func (file postgresBackupFile) valid() bool {
	return backupFilename.MatchString(file.Name) && filepath.IsLocal(file.Name) && backupDigest.MatchString(file.SHA256) &&
		file.Bytes >= 5 && file.Bytes <= maxBackupBytes && file.Migration > 0 && file.Migration < 10000
}

func verifyBackupFile(root *os.Root, expected postgresBackupFile, copyTo io.Writer) error {
	source, err := root.Open(expected.Name)
	if err != nil {
		return err
	}
	defer source.Close()
	info, err := source.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != expected.Bytes {
		return errors.New("backup has unexpected size or type")
	}
	digest := sha256.New()
	stream := io.LimitReader(source, expected.Bytes+1)
	var header [5]byte
	if _, err := io.ReadFull(stream, header[:]); err != nil || string(header[:]) != "PGDMP" {
		return errors.New("backup must have PostgreSQL custom archive format")
	}
	sink := io.MultiWriter(digest, copyTo)
	if _, err := sink.Write(header[:]); err != nil {
		return err
	}
	size, err := io.Copy(sink, stream)
	if err != nil || size+5 != expected.Bytes || hex.EncodeToString(digest.Sum(nil)) != expected.SHA256 {
		return errors.New("backup identity differs from the signed pair")
	}
	return nil
}

func newDoctorBackupPairSignCommand() *cobra.Command {
	var manifest, seedPath, signaturePath string
	command := &cobra.Command{
		Use: "backup-pair-sign", Short: "Sign a PostgreSQL metadata/audit backup pair using a separately held Ed25519 key", Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			pair, data, err := readBackupPair(manifest)
			if err != nil {
				return err
			}
			root, err := os.OpenRoot(filepath.Dir(manifest))
			if err != nil {
				return errors.New("backup pair directory is unavailable")
			}
			defer root.Close()
			if verifyBackupFile(root, pair.Metadata, io.Discard) != nil || verifyBackupFile(root, pair.Audit, io.Discard) != nil {
				return errors.New("backup file verification failed")
			}
			seed, err := readCheckpointKey(seedPath, ed25519.SeedSize)
			if err != nil {
				return errors.New("backup signing seed is unavailable or invalid")
			}
			defer clear(seed)
			key := ed25519.NewKeyFromSeed(seed)
			defer clear(key)
			signature := ed25519.Sign(key, append([]byte(backupPairDomain), data...))
			return writeNewAuditFile(signaturePath, []byte(hex.EncodeToString(signature)+"\n"))
		},
	}
	command.Flags().StringVar(&manifest, "manifest", "", "backup pair manifest")
	command.Flags().StringVar(&seedPath, "private-seed-file", "", "separately held Ed25519 seed in hex")
	command.Flags().StringVar(&signaturePath, "signature", "", "new detached signature file")
	for _, flag := range []string{"manifest", "private-seed-file", "signature"} {
		_ = command.MarkFlagRequired(flag)
	}
	return command
}

func newDoctorRestoreRehearsalCommand() *cobra.Command {
	var manifest, publicPath, signaturePath, image, scratch string
	var isolated, verifyOnly bool
	var timeout time.Duration
	command := &cobra.Command{
		Use: "restore-rehearsal", Short: "Verify a paired backup and rehearse its restoration in a disconnected PostgreSQL container", Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			if timeout <= 0 || timeout > time.Hour || (!verifyOnly && (!isolated || scratch == "")) {
				return errors.New("restore rehearsal requires explicit isolation, local scratch storage and a bounded timeout")
			}
			ctx, cancel := context.WithTimeout(command.Context(), timeout)
			defer cancel()
			report := checkBackupPair(ctx, manifest, publicPath, signaturePath, image, scratch, verifyOnly)
			if err := json.NewEncoder(command.OutOrStdout()).Encode(report); err != nil {
				return err
			}
			if report.Status != "verified" {
				return doctorFailure{code: 1}
			}
			return nil
		},
	}
	command.Flags().StringVar(&manifest, "manifest", "", "path to the signed backup manifest")
	command.Flags().StringVar(&publicPath, "public-key-file", "", "independently trusted raw Ed25519 public key in hex")
	command.Flags().StringVar(&signaturePath, "signature", "", "detached manifest signature in hex")
	command.Flags().StringVar(&image, "postgres-image", "", "locally cached official PostgreSQL image pinned by digest")
	command.Flags().StringVar(&scratch, "scratch-dir", "", "existing private directory for verified backup staging")
	command.Flags().BoolVar(&isolated, "isolated-fixture", false, "allow a disposable Linux Docker container with networking disabled")
	command.Flags().BoolVar(&verifyOnly, "verify-only", false, "validate the signature, roles and hashes without creating a restore target")
	command.Flags().DurationVar(&timeout, "timeout", 20*time.Minute, "total verification and restore timeout")
	for _, flag := range []string{"manifest", "public-key-file", "signature"} {
		_ = command.MarkFlagRequired(flag)
	}
	return command
}

func checkBackupPair(ctx context.Context, manifest, publicPath, signaturePath, image, scratch string, verifyOnly bool) backupRestoreReport {
	report := backupRestoreReport{Status: "blocked", Stage: "manifest"}
	pair, data, err := readBackupPair(manifest)
	if err != nil {
		return report
	}
	report.Stage = "signature"
	public, err := readCheckpointKey(publicPath, ed25519.PublicKeySize)
	if err != nil {
		return report
	}
	signature, err := readCheckpointKey(signaturePath, ed25519.SignatureSize)
	if err != nil || !ed25519.Verify(ed25519.PublicKey(public), append([]byte(backupPairDomain), data...), signature) {
		return report
	}
	report.Stage = "archives"
	root, err := os.OpenRoot(filepath.Dir(manifest))
	if err != nil {
		return report
	}
	defer root.Close()
	if verifyOnly {
		if verifyBackupFile(root, pair.Metadata, io.Discard) != nil || verifyBackupFile(root, pair.Audit, io.Discard) != nil {
			return report
		}
		return backupRestoreReport{Status: "verified", Stage: "pair", Verified: true}
	}
	prefix := "postgres:" + strconv.Itoa(pair.Postgres) + "@sha256:"
	if len(image) != len(prefix)+64 || image[:len(prefix)] != prefix || !backupDigest.MatchString(image[len(prefix):]) || !filepath.IsAbs(scratch) {
		report.Stage = "isolated_target"
		return report
	}
	staged, err := os.MkdirTemp(scratch, "agentsql-restore-rehearsal-")
	if err != nil {
		return report
	}
	// The only files created here are the two verified input copies.
	defer os.Remove(staged)
	paths := make([]string, 0, 2)
	for _, file := range []postgresBackupFile{pair.Metadata, pair.Audit} {
		path := filepath.Join(staged, file.Name)
		copy, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return report
		}
		defer os.Remove(path)
		verifyErr := verifyBackupFile(root, file, copy)
		closeErr := copy.Close()
		if verifyErr != nil || closeErr != nil {
			return report
		}
		paths = append(paths, path)
	}
	report.Verified = true
	return runIsolatedBackupRestore(ctx, pair, image, paths, report)
}

func backupCheckSQL(pair postgresBackupPair) (string, string) {
	// readBackupPair restricts the workspace to a simple identifier.
	workspace := "'" + pair.Workspace + "'"
	meta := fmt.Sprintf(`SELECT
	  (SELECT max(version) FROM schema_migrations) = %d
	  AND to_regclass('public.audit_logs') IS NULL
	  AND (SELECT count(*) FROM agents WHERE tenant_id=%s) = %d
	  AND (SELECT count(*) FROM agents WHERE tenant_id=%s AND status='active' AND to_jsonb(agents)->>'credential_revoked_at' IS NULL) = %d
	  AND (SELECT count(*) FROM policies WHERE tenant_id=%s) = %d`,
		pair.Metadata.Migration, workspace, pair.Attestation.Agents, workspace, pair.Attestation.ActiveAgents, workspace, pair.Attestation.Policies)
	audit := fmt.Sprintf(`SELECT
	  (SELECT max(version) FROM schema_migrations) = %d
	  AND to_regclass('public.agents') IS NULL
	  AND (SELECT count(*) FROM audit_logs WHERE tenant_id=%s) = %d
	  AND (SELECT coalesce(max(id),0) FROM audit_logs WHERE tenant_id=%s) = %d`,
		pair.Audit.Migration, workspace, pair.Attestation.AuditEvents, workspace, pair.Attestation.LastAuditID)
	return meta, audit
}
