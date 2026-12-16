package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
	"runtime"

	"github.com/spf13/cobra"
)

const (
	rolloutSchema = "agentsql.doctor-rollout/v1"
	rolloutDomain = "AgentSQL doctor rollout Ed25519 v1\x00"
)

var (
	rolloutStageNames  = [3]string{"before", "upgraded", "recovered"}
	rolloutIdentifier  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
	errRolloutEvidence = errors.New("invalid signed rollout evidence, scope, stage or predecessor")
	errRolloutKey      = errors.New("invalid rollout key file: use a dedicated operations key pair and keep the private seed owner-only")
	errRolloutOutput   = errors.New("rollout output requires a new writable file")
)

// The signed payload embeds the validated snapshot. Verification never reopens
// a separate snapshot after authenticating it. The fresh nonce distinguishes
// repeated attestations even when a restart yields identical observations.
type rolloutPayload struct {
	Schema     string         `json:"schema"`
	Deployment string         `json:"deployment_id"`
	Rollout    string         `json:"rollout_id"`
	Stage      string         `json:"stage"`
	Nonce      string         `json:"nonce"`
	Previous   string         `json:"previous_sha256"`
	Snapshot   doctorSnapshot `json:"snapshot"`
}

type rolloutEnvelope struct {
	Payload   rolloutPayload `json:"payload"`
	Signature string         `json:"signature"`
}

func (payload rolloutPayload) message() ([]byte, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, errRolloutEvidence
	}
	return append([]byte(rolloutDomain), data...), nil
}

func readRolloutFile(path string, limit int64, private bool) ([]byte, error) {
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() || before.Size() < 1 || before.Size() > limit {
		return nil, errRolloutEvidence
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errRolloutEvidence
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(before, info) ||
		(private && runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0) {
		return nil, errRolloutEvidence
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) != info.Size() || info.Size() > limit {
		clear(data)
		return nil, errRolloutEvidence
	}
	return data, nil
}

func readRolloutKey(path string, private bool) ([]byte, error) {
	data, err := readRolloutFile(path, 128, private)
	if err != nil {
		return nil, errRolloutKey
	}
	defer clear(data)
	encoded := bytes.TrimSpace(data)
	if len(encoded) != 2*ed25519.SeedSize {
		return nil, errRolloutKey
	}
	key := make([]byte, ed25519.SeedSize)
	if _, err := hex.Decode(key, encoded); err != nil {
		clear(key)
		return nil, errRolloutKey
	}
	return key, nil
}

func saveRolloutKey(path string, key []byte) error {
	data := make([]byte, hex.EncodedLen(len(key))+1)
	defer clear(data)
	hex.Encode(data, key)
	data[len(data)-1] = '\n'
	if writeNewAuditFile(path, data) != nil {
		return errRolloutOutput
	}
	return nil
}

func newRolloutKeygenCommand() *cobra.Command {
	var seedPath, publicPath string
	cmd := &cobra.Command{Use: "keygen", Short: "Create a dedicated Ed25519 operations key pair for rollout evidence", Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if seedPath == "" || publicPath == "" || seedPath == publicPath {
				return errRolloutOutput
			}
			for _, name := range []string{seedPath, publicPath} {
				if _, err := os.Lstat(name); !errors.Is(err, os.ErrNotExist) {
					return errRolloutOutput
				}
			}
			public, private, err := ed25519.GenerateKey(rand.Reader)
			if err != nil {
				return errRolloutKey
			}
			defer clear(private)
			seed := private.Seed()
			defer clear(seed)
			if err := saveRolloutKey(seedPath, seed); err != nil {
				return err
			}
			return saveRolloutKey(publicPath, public)
		}}
	cmd.Flags().StringVar(&seedPath, "private-seed-out", "", "new private seed file kept only by operations")
	cmd.Flags().StringVar(&publicPath, "public-key-out", "", "new public key file for independent distribution")
	return cmd
}

type rolloutVerifier struct {
	public     ed25519.PublicKey
	deployment string
	rollout    string
	previous   string
}

func newRolloutVerifier(path, deployment, rollout string) (rolloutVerifier, error) {
	if path == "" || !rolloutIdentifier.MatchString(deployment) || !rolloutIdentifier.MatchString(rollout) {
		return rolloutVerifier{}, errors.New("signed rollout requires --public-key, --deployment-id and --rollout-id")
	}
	public, err := readRolloutKey(path, false)
	if err != nil {
		return rolloutVerifier{}, err
	}
	return rolloutVerifier{public: ed25519.PublicKey(public), deployment: deployment, rollout: rollout}, nil
}

// A single canonical encoding prevents duplicate fields, unknown fields,
// alternative casing and trailing JSON from changing the evidence on disk.
func (v *rolloutVerifier) readStage(path, stage string) (rolloutPayload, string, error) {
	data, err := readRolloutFile(path, 128<<10, false)
	var doc rolloutEnvelope
	if err != nil || json.Unmarshal(data, &doc) != nil {
		return rolloutPayload{}, "", errRolloutEvidence
	}
	encoded, err := json.Marshal(doc)
	if err != nil || !bytes.Equal(data, append(encoded, '\n')) {
		return rolloutPayload{}, "", errRolloutEvidence
	}
	payload := doc.Payload
	if payload.Schema != rolloutSchema || payload.Deployment != v.deployment || payload.Rollout != v.rollout ||
		payload.Stage != stage || !doctorTargetID.MatchString(payload.Nonce) ||
		(stage == "before" && payload.Previous != "") || (stage != "before" && !doctorTargetID.MatchString(payload.Previous)) {
		return rolloutPayload{}, "", errRolloutEvidence
	}
	signature, err := hex.DecodeString(doc.Signature)
	if err != nil || len(signature) != ed25519.SignatureSize || hex.EncodeToString(signature) != doc.Signature {
		return rolloutPayload{}, "", errRolloutEvidence
	}
	message, err := payload.message()
	if err != nil || len(v.public) != ed25519.PublicKeySize || !ed25519.Verify(v.public, message, signature) || validateDoctorSnapshot(payload.Snapshot) != nil {
		return rolloutPayload{}, "", errRolloutEvidence
	}
	digest := sha256.Sum256(data)
	return payload, hex.EncodeToString(digest[:]), nil
}

func (v *rolloutVerifier) accept(path, stage string) (doctorSnapshot, error) {
	payload, digest, err := v.readStage(path, stage)
	if err != nil || payload.Previous != v.previous {
		return doctorSnapshot{}, errRolloutEvidence
	}
	v.previous = digest
	return payload.Snapshot, nil
}

func newRolloutSignCommand() *cobra.Command {
	var seedPath, snapshotPath, previousPath, outPath string
	var payload rolloutPayload
	cmd := &cobra.Command{Use: "sign", Short: "Sign one sanitized snapshot and link it to the previous signed stage", Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if !rolloutIdentifier.MatchString(payload.Deployment) || !rolloutIdentifier.MatchString(payload.Rollout) ||
				snapshotPath == "" || outPath == "" {
				return errRolloutEvidence
			}
			priorStage := ""
			switch payload.Stage {
			case "before":
				if previousPath != "" {
					return errRolloutEvidence
				}
			case "upgraded":
				priorStage = "before"
			case "recovered":
				priorStage = "upgraded"
			default:
				return errRolloutEvidence
			}
			if priorStage != "" && previousPath == "" {
				return errRolloutEvidence
			}
			info, err := os.Lstat(snapshotPath)
			if err != nil || !info.Mode().IsRegular() {
				return errInvalidDoctorSnapshot
			}
			snapshot, err := readDoctorSnapshot(snapshotPath)
			if err != nil {
				return errInvalidDoctorSnapshot
			}
			seed, err := readRolloutKey(seedPath, true)
			if err != nil {
				return err
			}
			defer clear(seed)
			private := ed25519.NewKeyFromSeed(seed)
			defer clear(private)
			payload.Schema = rolloutSchema
			payload.Snapshot = snapshot
			payload.Previous = ""
			if priorStage != "" {
				verifier := rolloutVerifier{public: private.Public().(ed25519.PublicKey), deployment: payload.Deployment, rollout: payload.Rollout}
				previous, digest, err := verifier.readStage(previousPath, priorStage)
				if err != nil || snapshot.KeyID != previous.Snapshot.KeyID ||
					(payload.Stage == "upgraded" && !newerRolloutVersion(previous.Snapshot.ExpectedVersion, snapshot.ExpectedVersion)) {
					return errRolloutEvidence
				}
				payload.Previous = digest
			}
			var nonce [32]byte
			if _, err := rand.Read(nonce[:]); err != nil {
				return errRolloutEvidence
			}
			payload.Nonce = hex.EncodeToString(nonce[:])
			message, err := payload.message()
			if err != nil {
				return err
			}
			doc := rolloutEnvelope{Payload: payload, Signature: hex.EncodeToString(ed25519.Sign(private, message))}
			data, err := json.Marshal(doc)
			if err != nil || writeNewAuditFile(outPath, append(data, '\n')) != nil {
				return errRolloutOutput
			}
			return nil
		}}
	cmd.Flags().StringVar(&payload.Deployment, "deployment-id", "", "expected deployment ID")
	cmd.Flags().StringVar(&payload.Rollout, "rollout-id", "", "unique maintenance run ID")
	cmd.Flags().StringVar(&payload.Stage, "stage", "", "before, upgraded or recovered")
	cmd.Flags().StringVar(&snapshotPath, "snapshot", "", "sanitized doctor snapshot for this stage")
	cmd.Flags().StringVar(&previousPath, "previous", "", "previous signed stage, required after the baseline")
	cmd.Flags().StringVar(&seedPath, "private-seed", "", "dedicated operations Ed25519 private seed file")
	cmd.Flags().StringVar(&outPath, "out", "", "new signed stage file")
	return cmd
}
