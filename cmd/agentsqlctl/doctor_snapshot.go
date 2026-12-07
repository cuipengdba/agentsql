package main

import (
	"bytes"
	"cmp"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const doctorSnapshotSchema = 1

var (
	errInvalidDoctorSnapshot = errors.New("invalid doctor snapshot")
	doctorTargetID           = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

type doctorSnapshot struct {
	Schema                   int                   `json:"schema_version"`
	KeyID                    string                `json:"key_id"`
	ExpectedVersion          string                `json:"expected_version"`
	RequireSharedQueryBudget *bool                 `json:"require_shared_query_budget"`
	Checks                   []doctorSnapshotCheck `json:"checks"`
}

type doctorSnapshotCheck struct {
	Name    string `json:"name"`
	Target  string `json:"target,omitempty"`
	Status  string `json:"status"`
	Version string `json:"version,omitempty"`
	Budget  string `json:"query_budget,omitempty"`
	Driver  string `json:"driver,omitempty"`
	Current *int   `json:"current,omitempty"`
	Latest  *int   `json:"latest,omitempty"`
}

type doctorCheckID struct {
	name, target string
}

func (check doctorSnapshotCheck) id() doctorCheckID {
	return doctorCheckID{check.Name, check.Target}
}

func orderDoctorChecks(a, b doctorCheckID) int {
	return cmp.Or(cmp.Compare(a.name, b.name), cmp.Compare(a.target, b.target))
}

func validSnapshotVersion(value string) bool {
	return len(value) <= 32 && formalDoctorVersion.MatchString(value)
}

func doctorSnapshotKey() ([]byte, error) {
	encoded := os.Getenv("AGENTSQL_DOCTOR_SNAPSHOT_KEY")
	if len(encoded) != 64 {
		return nil, errors.New("AGENTSQL_DOCTOR_SNAPSHOT_KEY must contain 32 random bytes encoded as 64 hex characters")
	}
	key, err := hex.DecodeString(encoded)
	if err != nil {
		clear(key)
		return nil, errors.New("AGENTSQL_DOCTOR_SNAPSHOT_KEY must contain 32 random bytes encoded as 64 hex characters")
	}
	return key, nil
}

func doctorSnapshotID(key []byte, domain, value string) string {
	mac := hmac.New(sha256.New, key)
	_, _ = io.WriteString(mac, "agentsql-doctor-snapshot/v1\x00"+domain+"\x00"+value)
	return hex.EncodeToString(mac.Sum(nil))
}

func captureDoctorSnapshot(report doctorReport, targets []doctorLiveTarget, observations []doctorLiveObservation, key []byte, expectedVersion string, requireShared bool) doctorSnapshot {
	snapshot := doctorSnapshot{
		Schema: doctorSnapshotSchema, KeyID: doctorSnapshotID(key, "key", ""),
		ExpectedVersion: expectedVersion, RequireSharedQueryBudget: &requireShared,
	}
	localCount := len(report.Checks) - len(targets)
	for _, check := range report.Checks[:localCount] {
		snapshot.Checks = append(snapshot.Checks, doctorSnapshotCheck{
			Name: check.Name, Status: check.Status, Driver: check.Driver, Current: check.Current, Latest: check.Latest,
		})
	}
	for i, target := range targets {
		observation := observations[i]
		role, _, _ := strings.Cut(target.name, "_")
		port := target.base.Port()
		if port == "" {
			port = "80"
			if target.base.Scheme == "https" {
				port = "443"
			}
		}
		origin := target.base.Scheme + "://" + net.JoinHostPort(strings.ToLower(target.base.Hostname()), port)
		status := observation.status
		if target.version != "" && observation.version == "" {
			status = "blocked"
		}
		snapshot.Checks = append(snapshot.Checks, doctorSnapshotCheck{
			Name: target.name, Target: doctorSnapshotID(key, role, origin),
			Status: status, Version: observation.version, Budget: observation.budget,
		})
	}
	slices.SortFunc(snapshot.Checks, func(a, b doctorSnapshotCheck) int { return orderDoctorChecks(a.id(), b.id()) })
	return snapshot
}

func writeDoctorSnapshot(path string, snapshot doctorSnapshot) error {
	if err := validateDoctorSnapshot(snapshot); err != nil {
		return err
	}
	parent, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return errors.New("cannot open doctor snapshot output directory")
	}
	defer parent.Close()
	file, err := parent.OpenFile(filepath.Base(path), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return errors.New("doctor snapshot output must be a new file")
	}
	writeErr := json.NewEncoder(file).Encode(snapshot)
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil {
		return errors.New("cannot write doctor snapshot")
	}
	return nil
}

func readDoctorSnapshot(path string) (doctorSnapshot, error) {
	data, err := readDiagnosticConfig(path)
	if err != nil || len(data) > 64<<10 || !uniqueDoctorJSON(json.NewDecoder(bytes.NewReader(data)), 0) {
		return doctorSnapshot{}, errInvalidDoctorSnapshot
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var snapshot doctorSnapshot
	if decoder.Decode(&snapshot) != nil || decoder.Decode(new(any)) != io.EOF {
		return doctorSnapshot{}, errInvalidDoctorSnapshot
	}
	return snapshot, validateDoctorSnapshot(snapshot)
}

// JSON decoders otherwise silently accept duplicate object fields. Reject
// those, including case variants of Go's case-insensitive field matches.
func uniqueDoctorJSON(decoder *json.Decoder, depth int) bool {
	if depth > 8 {
		return false
	}
	token, err := decoder.Token()
	if err != nil {
		return false
	}
	open, container := token.(json.Delim)
	if !container {
		return true
	}
	keys := make(map[string]bool)
	for decoder.More() {
		if open == '{' {
			field, err := decoder.Token()
			key, ok := field.(string)
			key = strings.ToLower(key)
			if err != nil || !ok || keys[key] {
				return false
			}
			keys[key] = true
		}
		if !uniqueDoctorJSON(decoder, depth+1) {
			return false
		}
	}
	_, err = decoder.Token()
	return err == nil
}

func validateDoctorSnapshot(snapshot doctorSnapshot) error {
	if snapshot.Schema != doctorSnapshotSchema || !doctorTargetID.MatchString(snapshot.KeyID) ||
		!validSnapshotVersion(snapshot.ExpectedVersion) || snapshot.RequireSharedQueryBudget == nil ||
		len(snapshot.Checks) > 2*maxDoctorLiveOrigins+3 {
		return errInvalidDoctorSnapshot
	}
	checks := make(map[doctorCheckID]doctorSnapshotCheck, len(snapshot.Checks))
	gateways, chatbis := 0, 0
	for _, check := range snapshot.Checks {
		if _, duplicate := checks[check.id()]; duplicate || !validDoctorSnapshotCheck(check) {
			return errInvalidDoctorSnapshot
		}
		checks[check.id()] = check
		switch check.Name {
		case "gateway_health":
			gateways++
		case "chatbi_health":
			chatbis++
		}
	}
	configCheck, hasConfig := checks[doctorCheckID{name: "config"}]
	_, hasMetadata := checks[doctorCheckID{name: "metadata_schema"}]
	_, hasAudit := checks[doctorCheckID{name: "audit_schema"}]
	if !hasConfig || hasMetadata != (configCheck.Status == "ready") || (hasAudit && !hasMetadata) ||
		gateways+chatbis == 0 || gateways+chatbis > maxDoctorLiveOrigins ||
		(*snapshot.RequireSharedQueryBudget && gateways == 0) {
		return errInvalidDoctorSnapshot
	}
	for id := range checks {
		switch id.name {
		case "gateway_health":
			if _, exists := checks[doctorCheckID{"gateway_readiness", id.target}]; !exists {
				return errInvalidDoctorSnapshot
			}
		case "gateway_readiness":
			if _, exists := checks[doctorCheckID{"gateway_health", id.target}]; !exists {
				return errInvalidDoctorSnapshot
			}
		}
	}
	return nil
}

func validDoctorSnapshotCheck(check doctorSnapshotCheck) bool {
	if (check.Status != "ready" && check.Status != "blocked" && check.Status != "pending") ||
		(check.Driver != "" && check.Driver != "postgres" && check.Driver != "sqlite") ||
		(check.Current == nil) != (check.Latest == nil) {
		return false
	}
	if check.Current != nil && (check.Driver == "" || *check.Current < 0 || *check.Latest < 1) {
		return false
	}
	local := check.Target == "" && check.Version == "" && check.Budget == ""
	live := doctorTargetID.MatchString(check.Target) && check.Driver == "" && check.Current == nil
	switch check.Name {
	case "config":
		return local && check.Status != "pending" && check.Driver == "" && check.Current == nil
	case "metadata_schema", "audit_schema":
		return local && (check.Status == "blocked" ||
			(check.Current != nil && ((check.Status == "ready" && *check.Current == *check.Latest) ||
				(check.Status == "pending" && *check.Current < *check.Latest))))
	case "gateway_health", "chatbi_health":
		return live && check.Budget == "" &&
			((check.Status == "ready" && validSnapshotVersion(check.Version)) ||
				(check.Status == "blocked" && check.Version == ""))
	case "gateway_readiness":
		return live && check.Version == "" &&
			((check.Status == "ready" && (check.Budget == "local" || check.Budget == "postgres_shared" || check.Budget == "unreported")) ||
				(check.Status == "blocked" && check.Budget == ""))
	default:
		return false
	}
}
