package main

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/cuipengdba/agentsql/internal/compliance"
	"github.com/spf13/cobra"
)

func newAuditSignEvidenceCommand() *cobra.Command {
	var archive, output, secret, workspace, previous string
	command := &cobra.Command{
		Use: "evidence-sign", Short: "Sign workspace audit evidence with a separately held Ed25519 key", Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			data, err := readCheckpointFile(archive, compliance.MaximumEvidenceArchiveBytes)
			if err != nil {
				return fmt.Errorf("read audit evidence: %w", err)
			}
			seed, err := readCheckpointKey(secret, ed25519.SeedSize)
			if err != nil {
				return fmt.Errorf("read audit signing seed: %w", err)
			}
			defer clear(seed)
			checkpoint, err := compliance.SignAuditEvidence(data, workspace, previous, time.Now().UTC(), ed25519.NewKeyFromSeed(seed))
			if err != nil {
				return err
			}
			encoded, err := json.MarshalIndent(checkpoint, "", "  ")
			if err != nil {
				return err
			}
			if err := writeNewAuditFile(output, append(encoded, '\n')); err != nil {
				return err
			}
			digest, err := compliance.ArchiveCheckpointDigest(checkpoint)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(command.OutOrStdout(), "audit evidence signed workspace=%s checkpoint_sha256=%s\n", workspace, digest)
			return err
		},
	}
	command.Flags().StringVar(&archive, "in", "", "workspace evidence ZIP")
	command.Flags().StringVar(&output, "out", "", "new checkpoint JSON file")
	command.Flags().StringVar(&secret, "private-seed-file", "", "external Ed25519 seed file in hex")
	command.Flags().StringVar(&workspace, "workspace", "", "expected workspace identifier")
	command.Flags().StringVar(&previous, "previous-sha256", "", "previous checkpoint digest")
	for _, option := range []string{"in", "out", "private-seed-file", "workspace"} {
		_ = command.MarkFlagRequired(option)
	}
	return command
}

func readEvidenceCatalogMember(directory *os.Root, name string, limit int64) ([]byte, error) {
	if !filepath.IsLocal(name) || filepath.Clean(name) == "." {
		return nil, errors.New("audit evidence catalog member must be a relative file")
	}
	file, err := directory.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > limit {
		return nil, errors.New("invalid audit evidence catalog member size or type")
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if int64(len(data)) > limit {
		return nil, errors.New("audit evidence catalog member exceeds its limit")
	}
	return data, err
}

type auditEvidenceReconciliation struct {
	Status         string `json:"status"`
	Issue          string `json:"issue,omitempty"`
	Entry          int    `json:"entry,omitempty"`
	Verified       int    `json:"independently_verified_archives"`
	Packages       int    `json:"contiguous_archives,omitempty"`
	Events         int    `json:"events,omitempty"`
	CheckpointHash string `json:"checkpoint_sha256,omitempty"`
}

func newAuditReconcileEvidenceCommand() *cobra.Command {
	var catalogPath, public, workspace, first, last, previous, expectedHead, format, receiver string
	var initialize bool
	var maxEvents int
	var maxAge time.Duration
	command := &cobra.Command{
		Use: "evidence-reconcile", Short: "Reconcile signed archive windows against an external audit receipt", Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			if format != "text" && format != "json" {
				return errors.New("audit reconciliation format must be text or json")
			}
			report := auditEvidenceReconciliation{Status: "rejected"}
			reject := func(entry int, issue compliance.AuditEvidenceIssue) error {
				report.Issue, report.Entry = string(issue), entry
				if format == "json" {
					if err := json.NewEncoder(command.OutOrStdout()).Encode(report); err != nil {
						return err
					}
					return issue
				}
				if entry > 0 {
					return fmt.Errorf("reconcile evidence entry %d: %w", entry, issue)
				}
				return issue
			}
			receiving := command.Flags().Changed("receiver-dir")
			if receiving && (receiver == "" || maxEvents < 1) || !receiving && (command.Flags().Changed("max-events") || command.Flags().Changed("initialize-receiver")) {
				return reject(0, "invalid_receiver_options")
			}
			from, err := time.Parse(time.RFC3339Nano, first)
			if err != nil {
				return reject(0, "invalid_start")
			}
			until, err := time.Parse(time.RFC3339Nano, last)
			if err != nil {
				return reject(0, "invalid_end")
			}
			key, err := readCheckpointKey(public, ed25519.PublicKeySize)
			if err != nil {
				return reject(0, "invalid_trusted_key")
			}
			verifier, err := compliance.NewAuditEvidenceDeliveryVerifier(ed25519.PublicKey(key), workspace,
				from, until, previous, expectedHead, time.Now().UTC(), maxAge)
			if err != nil {
				return reject(0, "invalid_expected_receipt")
			}
			var catalog auditChainCatalog
			if err := decodeAuditChainJSON(catalogPath, 256<<10, &catalog); err != nil ||
				catalog.SchemaVersion != auditChainCatalogSchema || len(catalog.Entries) == 0 || len(catalog.Entries) > maxAuditChainEntries {
				return reject(0, "invalid_catalog")
			}
			directory, err := os.OpenRoot(filepath.Dir(catalogPath))
			if err != nil {
				return reject(0, "catalog_root_unavailable")
			}
			defer directory.Close()
			windows := make([]compliance.VerifiedAuditEvidenceWindow, 0, len(catalog.Entries))
			for index, entry := range catalog.Entries {
				archive, err := readEvidenceCatalogMember(directory, entry.Archive, compliance.MaximumEvidenceArchiveBytes)
				if err != nil {
					return reject(index+1, "archive_unavailable")
				}
				encoded, err := readEvidenceCatalogMember(directory, entry.Checkpoint, 4096)
				if err != nil {
					return reject(index+1, "checkpoint_unavailable")
				}
				var checkpoint compliance.ArchiveCheckpoint
				if err := json.Unmarshal(encoded, &checkpoint); err != nil {
					return reject(index+1, "invalid_checkpoint")
				}
				window, err := verifier.VerifyWindow(archive, checkpoint)
				if err != nil {
					return reject(index+1, evidenceIssue(err))
				}
				report.Verified++
				windows = append(windows, window)
			}
			if stop, err := verifier.ReconcileWindows(windows); err != nil {
				return reject(stop, evidenceIssue(err))
			}
			packages, events, err := verifier.Finish()
			if err != nil {
				return reject(0, evidenceIssue(err))
			}
			if receiving {
				if err := recordAuditBatch(receiver, initialize, maxEvents, key, workspace, from, until, previous, expectedHead, packages, events); err != nil {
					return reject(0, evidenceIssue(err))
				}
			}
			if format == "json" {
				report.Status, report.Packages, report.Events, report.CheckpointHash = "verified", packages, events, expectedHead
				return json.NewEncoder(command.OutOrStdout()).Encode(report)
			}
			_, err = fmt.Fprintf(command.OutOrStdout(), "audit evidence reconciled workspace=%s packages=%d events=%d checkpoint_sha256=%s\n",
				workspace, packages, events, expectedHead)
			return err
		},
	}
	command.Flags().StringVar(&catalogPath, "catalog", "", "ordered catalog of relative evidence and checkpoint paths")
	command.Flags().StringVar(&public, "public-key-file", "", "trusted external Ed25519 public key in hex")
	command.Flags().StringVar(&workspace, "workspace", "", "trusted workspace identifier")
	command.Flags().StringVar(&first, "from", "", "expected inclusive start in RFC3339")
	command.Flags().StringVar(&last, "until", "", "expected exclusive end in RFC3339")
	command.Flags().StringVar(&previous, "trusted-predecessor", "", "trusted checkpoint digest preceding the catalog")
	command.Flags().StringVar(&expectedHead, "expected-head", "", "externally pinned final checkpoint digest")
	command.Flags().DurationVar(&maxAge, "max-age", 0, "maximum accepted age of each verified checkpoint and archive")
	command.Flags().StringVar(&receiver, "receiver-dir", "", "private receiver directory outside the evidence catalog")
	command.Flags().BoolVar(&initialize, "initialize-receiver", false, "create the first receipt only if absent")
	command.Flags().IntVar(&maxEvents, "max-events", 0, "positive verified event budget per received batch")
	command.Flags().StringVar(&format, "format", "text", "report format: text or JSON")
	for _, option := range []string{"catalog", "public-key-file", "workspace", "from", "until", "expected-head", "max-age"} {
		_ = command.MarkFlagRequired(option)
	}
	return command
}

func evidenceIssue(err error) compliance.AuditEvidenceIssue {
	var issue compliance.AuditEvidenceIssue
	if errors.As(err, &issue) {
		return issue
	}
	return "verification_failed"
}
