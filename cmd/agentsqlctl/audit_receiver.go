package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/cuipengdba/agentsql/internal/compliance"
)

// The receiver owns this private directory. No path comes from a catalog.
// A receipt describes a completed verification. It is not a signature.
type auditBatchReceipt struct {
	Schema    string    `json:"schema"`
	Workspace string    `json:"workspace"`
	KeyID     string    `json:"public_key_sha256"`
	From      time.Time `json:"from"`
	Until     time.Time `json:"until"`
	Previous  string    `json:"previous_checkpoint_sha256"`
	Head      string    `json:"checkpoint_sha256"`
	Packages  int       `json:"archives"`
	Events    int       `json:"events"`
}

func recordAuditBatch(dir string, first bool, limit int, key []byte, workspace string, from, until time.Time, previous, head string, packages, events int) error {
	if dir == "" || limit <= 0 || events < 0 || packages < 1 || previous == head || !until.After(from) {
		return compliance.AuditEvidenceIssue("invalid_receiver_options")
	}
	if events > limit {
		return compliance.AuditEvidenceIssue("event_limit_exceeded")
	}
	sum := sha256.Sum256(key)
	r := auditBatchReceipt{"agentsql.audit-receiver/v1", workspace, hex.EncodeToString(sum[:]), from.UTC(), until.UTC(), previous, head, packages, events}
	stat, err := os.Lstat(dir)
	if err != nil || !stat.IsDir() || stat.Mode()&os.ModeSymlink != 0 {
		return compliance.AuditEvidenceIssue("receiver_unavailable")
	}
	dest := filepath.Join(dir, "last-verified.json")
	// Serialize receipt comparison and replacement across cooperating receivers.
	// A leftover lock following an interruption requires operator inspection.
	lockName := filepath.Join(dir, ".receiving")
	lock, err := os.OpenFile(lockName, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return compliance.AuditEvidenceIssue("receiver_busy")
	}
	defer os.Remove(lockName)
	if lock.Close() != nil {
		return compliance.AuditEvidenceIssue("receiver_unavailable")
	}
	st, err := os.Lstat(dest)
	if first {
		if !os.IsNotExist(err) {
			return compliance.AuditEvidenceIssue("receiver_already_initialized")
		}
	} else {
		var old auditBatchReceipt
		if err != nil || !st.Mode().IsRegular() || decodeAuditChainJSON(dest, 4096, &old) != nil ||
			old.Schema != r.Schema || old.Workspace != workspace || old.KeyID != r.KeyID ||
			old.Packages < 1 || old.Events < 0 || !old.Until.After(old.From) || !old.Until.Equal(from) ||
			old.Head == "" || old.Head != previous {
			return compliance.AuditEvidenceIssue("receiver_chain_mismatch")
		}
	}
	if err := writeAuditCursor(dir, dest, r); err != nil {
		return compliance.AuditEvidenceIssue("receiver_write_failed")
	}
	return nil
}

func writeAuditCursor(dir, dest string, r auditBatchReceipt) error {
	tmp, err := os.CreateTemp(dir, ".verified-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	writeErr := json.NewEncoder(tmp).Encode(r)
	if err := errors.Join(writeErr, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dest)
}
