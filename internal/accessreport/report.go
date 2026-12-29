// Package accessreport compares bounded, synthetic checks across Q&A, MCP
// and BI. It never connects to a service and never stores business rows.
package accessreport

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strconv"
	"time"
)

// Case is an ordinal in the synthetic test plan, never an employee ID.
type Record struct {
	Case    int       `json:"case"`
	Channel string    `json:"channel"`
	Phase   string    `json:"phase"`
	Outcome string    `json:"outcome"`
	Scope   string    `json:"scope,omitempty"`
	At      time.Time `json:"at,omitzero"`
	AuditID int64     `json:"audit_id,omitempty"`
}

type Check struct {
	Record
	Expected      string `json:"expected"`
	ExpectedScope string `json:"expected_scope,omitempty"`
	Status        string `json:"status"`
}

type Report struct {
	Database            string  `json:"database"`
	Passed              bool    `json:"passed"`
	Cases               int     `json:"cases"`
	ExpectedDifferences int     `json:"expected_differences"`
	Anomalies           int     `json:"anomalies"`
	Checks              []Check `json:"checks"`
}

// Scope computes a stable set digest from positive, distinct fixture order
// numbers. An empty set has its own digest and is never treated as a denial.
func Scope(ids []int64) string {
	if len(ids) > 10000 {
		return ""
	}
	sorted := slices.Clone(ids)
	slices.Sort(sorted)
	h := sha256.New()
	h.Write([]byte("agentsql:fixture-orders:v1\n"))
	for i, id := range sorted {
		if id <= 0 || (i > 0 && sorted[i-1] == id) {
			return ""
		}
		h.Write(strconv.AppendInt(nil, id, 10))
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil))
}

var invalid = errors.New("incomplete or invalid cross-channel fixture evidence")
var channels = []string{"qa", "mcp", "bi"}
var phases = []string{"query", "restricted", "reopen", "revoked", "revoked_reopen"}

type key struct {
	n              int
	channel, phase string
}

func index(rows []Record, actual bool) (map[key]Record, int, error) {
	n := 0
	entries := make(map[key]Record)
	for _, r := range rows {
		k := key{r.Case, r.Channel, r.Phase}
		if _, exists := entries[k]; exists || r.Case < 1 || r.Case > 100 || !slices.Contains(channels, r.Channel) || !slices.Contains(phases, r.Phase) {
			return nil, 0, invalid
		}
		if actual {
			if r.At.IsZero() || r.AuditID < 0 || (r.Outcome == "allow" && r.AuditID == 0) {
				return nil, 0, invalid
			}
			r.At = r.At.UTC()
		} else if !r.At.IsZero() || r.AuditID != 0 || r.Outcome == "error" || (r.Phase != "query" && r.Phase != "reopen" && r.Outcome != "deny") {
			return nil, 0, invalid
		}
		switch r.Outcome {
		case "allow":
			digest, err := hex.DecodeString(r.Scope)
			if err != nil || len(digest) != sha256.Size || hex.EncodeToString(digest) != r.Scope {
				return nil, 0, invalid
			}
		case "deny", "error":
			if r.Scope != "" {
				return nil, 0, invalid
			}
		default:
			return nil, 0, invalid
		}
		n = max(n, r.Case)
		entries[k] = r
	}
	return entries, n, nil
}

func requiredPhase(channel, phase string, first Record) bool {
	return (phase != "reopen" && phase != "revoked_reopen") || (channel != "mcp" && first.Outcome == "allow")
}

func reopenMatches(phase string, first, want Record) bool {
	return phase != "reopen" || (want.Outcome == first.Outcome && want.Scope == first.Scope)
}

// Compare returns an error for ambiguous input, and a failing report for
// valid evidence that differs from the plan. Input order is immaterial.
func Compare(database string, expected, observed []Record) (Report, error) {
	if (database != "mysql" && database != "postgres") || len(expected) == 0 || len(expected) > 1300 || len(observed) != len(expected) {
		return Report{}, invalid
	}
	plan, n, err := index(expected, false)
	if err != nil {
		return Report{}, err
	}
	events, m, err := index(observed, true)
	if err != nil || m != n {
		return Report{}, invalid
	}
	out := Report{Database: database, Cases: n}
	for who := 1; who <= n; who++ {
		baseline := plan[key{who, "qa", "query"}]
		different := false
		for _, channel := range channels {
			first := plan[key{who, channel, "query"}]
			if first.Outcome != baseline.Outcome || first.Scope != baseline.Scope {
				different = true
			}
			for _, phase := range phases {
				if !requiredPhase(channel, phase, first) {
					continue
				}
				k := key{who, channel, phase}
				want, ok := plan[k]
				got, found := events[k]
				if !ok || !found || !reopenMatches(phase, first, want) {
					return Report{}, invalid
				}
				if phase == "revoked" || phase == "revoked_reopen" {
					for _, prior := range []string{"query", "restricted", "reopen"} {
						if got.At.Before(events[key{who, channel, prior}].At) {
							return Report{}, invalid
						}
					}
				}
				if phase == "reopen" && got.At.Before(events[key{who, channel, "query"}].At) {
					return Report{}, invalid
				}
				result := Check{Record: got, Expected: want.Outcome, ExpectedScope: want.Scope, Status: "match"}
				switch {
				case got.Outcome == "error":
					result.Status = "unverified"
				case got.Outcome != want.Outcome && got.Outcome == "allow":
					result.Status = "unexpected_access"
				case got.Outcome != want.Outcome:
					result.Status = "unexpected_denial"
				case got.Scope != want.Scope:
					result.Status = "scope_mismatch"
				}
				if result.Status != "match" {
					out.Anomalies++
				}
				out.Checks = append(out.Checks, result)
			}
		}
		if different {
			out.ExpectedDifferences++
		}
	}
	if len(out.Checks) != len(plan) {
		return Report{}, invalid
	}
	out.Passed = out.Anomalies == 0
	return out, nil
}
