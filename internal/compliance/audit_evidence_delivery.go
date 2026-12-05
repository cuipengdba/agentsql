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
		previous: previous, expectedHead: expectedHead, now: now.UTC(), maxAge: maxAge,
	}, nil
}

func (verifier *AuditEvidenceDeliveryVerifier) VerifyNext(archive []byte, checkpoint ArchiveCheckpoint) error {
	scope, err := VerifyAuditEvidence(archive)
	if err != nil {
		return err
	}
	if scope.Workspace != verifier.workspace || !scope.From.Equal(verifier.next) || scope.Until.After(verifier.end) ||
		checkpoint.ChainID != evidenceChainID(verifier.workspace) || checkpoint.HeadSeq != 0 ||
		checkpoint.SignedAt.Before(verifier.lastSigned) {
		return errors.New("audit evidence workspace, time window, or checkpoint order differs")
	}
	if err := VerifyArchiveCheckpoint(archive, checkpoint, verifier.key, verifier.previous, verifier.now, verifier.maxAge); err != nil {
		return err
	}
	digest, err := ArchiveCheckpointDigest(checkpoint)
	if err != nil {
		return err
	}
	verifier.previous = digest
	verifier.next = scope.Until
	verifier.lastSigned = checkpoint.SignedAt
	verifier.packages++
	verifier.events += scope.Events
	return nil
}

func (verifier *AuditEvidenceDeliveryVerifier) Finish() (packages, events int, err error) {
	if verifier.packages == 0 || !verifier.next.Equal(verifier.end) || verifier.previous != verifier.expectedHead {
		return 0, 0, errors.New("audit evidence windows or final receipt are incomplete")
	}
	return verifier.packages, verifier.events, nil
}
