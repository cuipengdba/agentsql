package compliance

import (
	"crypto/ed25519"
	"errors"
	"time"
)

func evidenceChainID(workspace string) string {
	return "workspace-evidence:" + workspace
}

func SignAuditEvidence(archive []byte, workspace string, previous string, now time.Time, key ed25519.PrivateKey) (ArchiveCheckpoint, error) {
	scope, err := VerifyAuditEvidence(archive)
	if err != nil {
		return ArchiveCheckpoint{}, err
	}
	if scope.Workspace != workspace || now.Before(scope.Until) {
		return ArchiveCheckpoint{}, errors.New("audit evidence signing scope differs")
	}
	return SignArchiveCheckpoint(archive, evidenceChainID(workspace), 0, "", previous, now, key)
}

// AuditEvidenceDeliveryVerifier checks contiguous export windows against a
// separately trusted public key, predecessor, and final checkpoint receipt.
type AuditEvidenceDeliveryVerifier struct {
	key          ed25519.PublicKey
	workspace    string
	next         time.Time
	end          time.Time
	previous     string
	expectedHead string
	now          time.Time
	maxAge       time.Duration
	packages     int
	events       int
	lastSigned   time.Time
	seen         map[string]struct{}
}

func NewAuditEvidenceDeliveryVerifier(key ed25519.PublicKey, workspace string, from, until time.Time,
	previous, expectedHead string, now time.Time, maxAge time.Duration) (*AuditEvidenceDeliveryVerifier, error) {
	if len(key) != ed25519.PublicKeySize || !evidenceWorkspace.MatchString(workspace) ||
		from.IsZero() || !from.Before(until) || until.After(now) || now.IsZero() || maxAge <= 0 ||
		!validCheckpointDigest(previous, true) || !validCheckpointDigest(expectedHead, false) {
		return nil, errors.New("invalid audit evidence reconciliation input")
	}
	return &AuditEvidenceDeliveryVerifier{
		key: append(ed25519.PublicKey(nil), key...), workspace: workspace, next: from.UTC(), end: until.UTC(),
		previous: previous, expectedHead: expectedHead, now: now.UTC(), maxAge: maxAge, seen: make(map[string]struct{}),
	}, nil
}

// AuditEvidenceIssue identifies a rejection without exposing archive paths or event details.
type AuditEvidenceIssue string

func (issue AuditEvidenceIssue) Error() string {
	return "audit evidence reconciliation: " + string(issue)
}

type VerifiedAuditEvidenceWindow struct {
	verifier   *AuditEvidenceDeliveryVerifier
	scope      AuditEvidenceScope
	checkpoint ArchiveCheckpoint
	digest     string
}

// VerifyWindow authenticates a package independently of its position in the catalog.
func (verifier *AuditEvidenceDeliveryVerifier) VerifyWindow(archive []byte, checkpoint ArchiveCheckpoint) (VerifiedAuditEvidenceWindow, error) {
	scope, err := VerifyAuditEvidence(archive)
	if err != nil {
		return VerifiedAuditEvidenceWindow{}, AuditEvidenceIssue("invalid_archive")
	}
	if err := VerifyArchiveCheckpoint(archive, checkpoint, verifier.key, checkpoint.PreviousSHA256, verifier.now, verifier.maxAge); err != nil {
		if errors.Is(err, ErrArchiveCheckpointSignature) {
			return VerifiedAuditEvidenceWindow{}, AuditEvidenceIssue("invalid_signature")
		}
		return VerifiedAuditEvidenceWindow{}, AuditEvidenceIssue("invalid_checkpoint")
	}
	if scope.Workspace != verifier.workspace || checkpoint.ChainID != evidenceChainID(verifier.workspace) {
		return VerifiedAuditEvidenceWindow{}, AuditEvidenceIssue("wrong_workspace")
	}
	if checkpoint.HeadSeq != 0 || checkpoint.SignedAt.Before(scope.Until) {
		return VerifiedAuditEvidenceWindow{}, AuditEvidenceIssue("invalid_checkpoint")
	}
	digest, err := ArchiveCheckpointDigest(checkpoint)
	if err != nil {
		return VerifiedAuditEvidenceWindow{}, AuditEvidenceIssue("invalid_checkpoint")
	}
	return VerifiedAuditEvidenceWindow{verifier, scope, checkpoint, digest}, nil
}

// ReconcileWindows preserves catalog order after independently authenticating the archives.
func (verifier *AuditEvidenceDeliveryVerifier) ReconcileWindows(windows []VerifiedAuditEvidenceWindow) (int, error) {
	seen := make(map[string]struct{}, len(windows))
	for index, window := range windows {
		if window.verifier != verifier {
			return index + 1, AuditEvidenceIssue("invalid_window")
		}
		if _, duplicate := seen[window.checkpoint.ArchiveSHA256]; duplicate {
			return index + 1, AuditEvidenceIssue("duplicate_window")
		}
		seen[window.checkpoint.ArchiveSHA256] = struct{}{}
		if index > 0 && (window.scope.From.Before(windows[index-1].scope.From) ||
			window.checkpoint.SignedAt.Before(windows[index-1].checkpoint.SignedAt)) {
			return index + 1, AuditEvidenceIssue("out_of_order")
		}
	}
	for index, window := range windows {
		if err := verifier.acceptWindow(window); err != nil {
			return index + 1, err
		}
	}
	return 0, nil
}

func (verifier *AuditEvidenceDeliveryVerifier) VerifyNext(archive []byte, checkpoint ArchiveCheckpoint) error {
	window, err := verifier.VerifyWindow(archive, checkpoint)
	if err != nil {
		return err
	}
	return verifier.acceptWindow(window)
}

func (verifier *AuditEvidenceDeliveryVerifier) acceptWindow(window VerifiedAuditEvidenceWindow) error {
	if _, duplicate := verifier.seen[window.checkpoint.ArchiveSHA256]; duplicate {
		return AuditEvidenceIssue("duplicate_window")
	}
	if window.checkpoint.SignedAt.Before(verifier.lastSigned) {
		return AuditEvidenceIssue("out_of_order")
	}
	if window.scope.From.Before(verifier.next) {
		return AuditEvidenceIssue("overlapping_window")
	}
	if window.scope.From.After(verifier.next) {
		return AuditEvidenceIssue("missing_window")
	}
	if window.scope.Until.After(verifier.end) {
		return AuditEvidenceIssue("outside_expected_window")
	}
	if window.checkpoint.PreviousSHA256 != verifier.previous {
		return AuditEvidenceIssue("wrong_predecessor")
	}
	verifier.seen[window.checkpoint.ArchiveSHA256] = struct{}{}
	verifier.previous = window.digest
	verifier.next = window.scope.Until
	verifier.lastSigned = window.checkpoint.SignedAt
	verifier.packages++
	verifier.events += window.scope.Events
	return nil
}

func (verifier *AuditEvidenceDeliveryVerifier) Finish() (packages, events int, err error) {
	if verifier.packages == 0 || !verifier.next.Equal(verifier.end) {
		return 0, 0, AuditEvidenceIssue("missing_window")
	}
	if verifier.previous != verifier.expectedHead {
		return 0, 0, AuditEvidenceIssue("wrong_final_receipt")
	}
	return verifier.packages, verifier.events, nil
}
