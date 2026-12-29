package accessreport

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"time"
)

const BatchMaxBytes = 8 * MaxBytes
const ReceiptFormat = "agentsql-observations-v2"

var ErrBaseline = errors.New("plan, round, target or authorization baseline changed; repeat the complete plan")
var label = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)
var targetName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:@-]{0,127}$`)

// The plan hash is independent of file order, whitespace and object key order.
func PlanDigest(db string, records []Record) string {
	ordered := slices.Clone(records)
	sort.Slice(ordered, func(i, j int) bool {
		a, b := ordered[i], ordered[j]
		if a.Case != b.Case {
			return a.Case < b.Case
		}
		if a.Channel != b.Channel {
			return a.Channel < b.Channel
		}
		return a.Phase < b.Phase
	})
	body, _ := json.Marshal([]any{"agentsql-access-plan-v2", db, ordered})
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

type Observation struct {
	Case    int       `json:"case"`
	Channel string    `json:"channel"`
	Phase   string    `json:"phase"`
	Outcome string    `json:"outcome"`
	Scope   string    `json:"scope,omitempty"`
	At      time.Time `json:"at"`
	AuditID int64     `json:"audit_id,omitempty,string"`
	Agent   string    `json:"agent_id,omitempty"`
	Source  string    `json:"datasource_id,omitempty"`
	Origin  string    `json:"origin"`
	Detail  string    `json:"detail,omitempty"`
}

func (o Observation) Record() Record {
	return Record{o.Case, o.Channel, o.Phase, o.Outcome, o.Scope, o.At.UTC(), o.AuditID}
}

type Receipt struct {
	Format   string        `json:"format"`
	Database string        `json:"database"`
	Plan     string        `json:"plan_sha256"`
	Round    string        `json:"round"`
	Baseline string        `json:"baseline"`
	Records  []Observation `json:"records"`
}

type Batch struct {
	Plan          json.RawMessage   `json:"plan"`
	Round         string            `json:"round"`
	Baseline      string            `json:"baseline"`
	Files         []json.RawMessage `json:"files"`
	PriorRound    string            `json:"prior_round,omitempty"`
	Prior         []json.RawMessage `json:"prior,omitempty"`
	ConfirmLegacy bool              `json:"confirm_legacy,omitempty"`
}

type Finding struct {
	Case    int          `json:"case"`
	Channel string       `json:"channel"`
	Phase   string       `json:"phase"`
	Status  string       `json:"status"`
	Trend   string       `json:"trend"`
	Sample  *Observation `json:"observation,omitempty"`
	Audit   string       `json:"audit,omitempty"`
}

type BatchReport struct {
	Database   string    `json:"database"`
	Plan       string    `json:"plan_sha256"`
	Round      string    `json:"round"`
	Baseline   string    `json:"baseline"`
	Total      int       `json:"total"`
	Observed   int       `json:"observed"`
	Matched    int       `json:"matched"`
	Conflicts  int       `json:"conflicts"`
	Duplicates int       `json:"duplicates"`
	Passed     bool      `json:"passed"`
	Legacy     bool      `json:"legacy"`
	Findings   []Finding `json:"findings"`
}

func exactFields(raw []byte, names ...string) bool {
	var fields strictObject
	if json.Unmarshal(raw, &fields) != nil {
		return false
	}
	for name, value := range fields {
		if !slices.Contains(names, name) || bytes.Equal(value, []byte("null")) {
			return false
		}
	}
	return true
}
func DecodeBatch(raw []byte) (Batch, error) {
	var b Batch
	if len(raw) > BatchMaxBytes || !exactFields(raw, "plan", "round", "baseline", "files", "prior_round", "prior", "confirm_legacy") || json.Unmarshal(raw, &b) != nil {
		return Batch{}, invalid
	}
	return b, nil
}

func (o Observation) valid() bool {
	if o.Origin != "entry" && o.Origin != "manual" {
		return false
	}
	if o.Origin == "entry" && (!targetName.MatchString(o.Agent) || !targetName.MatchString(o.Source)) {
		return false
	}
	if (o.Agent != "" || o.Source != "") && (!targetName.MatchString(o.Agent) || !targetName.MatchString(o.Source)) {
		return false
	}
	if o.Detail != "" && (o.Outcome != "error" || !slices.Contains([]string{"truncated", "timeout", "unavailable", "indeterminate"}, o.Detail)) {
		return false
	}
	_, _, err := index([]Record{o.Record()}, true)
	return err == nil
}

func readReceipt(data []byte, db, plan, round, baseline string, legacy bool) ([]Observation, error) {
	if len(data) > MaxBytes {
		return nil, invalid
	}
	var head strictObject
	if json.Unmarshal(data, &head) != nil {
		return nil, invalid
	}
	if len(head) == 2 && legacy {
		engine, items, err := Decode(data, true)
		if err != nil || db != engine {
			return nil, ErrBaseline
		}
		out := make([]Observation, 0, len(items))
		for _, x := range items {
			out = append(out, Observation{Case: x.Case, Channel: x.Channel, Phase: x.Phase, Outcome: x.Outcome, Scope: x.Scope, At: x.At.UTC(), AuditID: x.AuditID, Origin: "legacy"})
		}
		return out, nil
	}
	var f Receipt
	if len(head) != 6 || !exactFields(data, "format", "database", "plan_sha256", "round", "baseline", "records") || json.Unmarshal(data, &f) != nil || f.Format != ReceiptFormat || f.Database != db || f.Plan != plan || f.Round != round || f.Baseline != baseline {
		return nil, ErrBaseline
	}
	var rows []json.RawMessage
	if json.Unmarshal(head["records"], &rows) != nil || len(rows) < 1 || len(rows) > 1300 {
		return nil, invalid
	}
	for i, row := range rows {
		if !exactFields(row, "case", "channel", "phase", "outcome", "scope", "at", "audit_id", "agent_id", "datasource_id", "origin", "detail") || !f.Records[i].valid() {
			return nil, invalid
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal(row, &fields) != nil {
			return nil, invalid
		}
		if id, ok := fields["audit_id"]; ok && (f.Records[i].AuditID <= 0 || string(id) != strconv.Quote(strconv.FormatInt(f.Records[i].AuditID, 10))) {
			return nil, invalid
		}
		f.Records[i].At = f.Records[i].At.UTC()
	}
	return f.Records, nil
}

func (b Batch) merge(want []Record, db, round string, files []json.RawMessage, now time.Time) (BatchReport, error) {
	result := BatchReport{Database: db, Plan: PlanDigest(db, want), Round: round, Baseline: b.Baseline, Total: len(want)}
	expected, _, err := index(want, false)
	if err != nil {
		return BatchReport{}, err
	}
	entries := map[key]map[Observation]bool{}
	byRef := map[int64]key{}
	reused := map[key]bool{}
	for _, file := range files {
		rows, err := readReceipt(file, db, result.Plan, round, b.Baseline, b.ConfirmLegacy)
		if err != nil {
			return BatchReport{}, err
		}
		for _, o := range rows {
			k := key{o.Case, o.Channel, o.Phase}
			if _, valid := expected[k]; !valid {
				return BatchReport{}, invalid
			}
			if o.Origin == "legacy" {
				result.Legacy = true
			}
			if entries[k] == nil {
				entries[k] = map[Observation]bool{}
			}
			if entries[k][o] {
				result.Duplicates++
			}
			entries[k][o] = true
			if o.AuditID > 0 {
				if other, ok := byRef[o.AuditID]; ok && k != other {
					reused[other] = true
					reused[k] = true
				}
				byRef[o.AuditID] = k
			}
		}
	}
	// Detect a reopen predating its query, or a revocation predating any
	// pre-revocation check. Absent checks stay absent for targeted retests.
	for _, target := range want {
		k := key{target.Case, target.Channel, target.Phase}
		item := Finding{Case: target.Case, Channel: target.Channel, Phase: target.Phase, Status: "missing"}
		switch {
		case len(entries[k]) > 1 || reused[k]:
			item.Status = "conflict"
			result.Conflicts++
		case len(entries[k]) == 1:
			var row Observation
			for v := range entries[k] {
				row = v
			}
			item.Sample = &row
			result.Observed++
			ordered := true
			for _, prior := range []string{"query", "restricted", "reopen"} {
				if target.Phase == "reopen" && prior == "query" || target.Phase == "revoked" || target.Phase == "revoked_reopen" {
					for other := range entries[key{target.Case, target.Channel, prior}] {
						if row.At.Before(other.At) {
							ordered = false
						}
					}
				}
			}
			switch {
			case row.At.After(now.Add(time.Minute)) || !ordered:
				item.Status = "sequence"
			case now.Sub(row.At) > 7*24*time.Hour:
				item.Status = "expired"
			case row.Outcome == "error":
				item.Status = "unverified"
			case row.Outcome != target.Outcome && row.Outcome == "allow":
				item.Status = "unexpected_access"
			case row.Outcome != target.Outcome:
				item.Status = "unexpected_denial"
			case row.Scope != target.Scope:
				item.Status = "scope_mismatch"
			default:
				item.Status = "match"
				result.Matched++
			}
		}
		result.Findings = append(result.Findings, item)
	}
	result.Passed = result.Matched == result.Total
	return result, nil
}

func trend(current, prior string) string {
	switch current {
	case "expired":
		return "expired"
	case "missing":
		return "not_retested"
	case "unverified", "conflict", "sequence":
		return "unverified"
	}
	known := slices.Contains([]string{"unexpected_access", "unexpected_denial", "scope_mismatch"}, prior)
	if current == "match" {
		if known {
			return "resolved"
		}
		return "match"
	}
	if known {
		return "persistent"
	}
	if prior == "match" {
		return "new"
	}
	return "observed"
}

func (b Batch) Compare(now time.Time) (BatchReport, error) {
	if !label.MatchString(b.Round) || !label.MatchString(b.Baseline) || len(b.Files) < 1 || len(b.Files)+len(b.Prior) > 256 ||
		(len(b.Prior) > 0 && (!label.MatchString(b.PriorRound) || b.PriorRound == b.Round)) || len(b.Prior) == 0 && b.PriorRound != "" {
		return BatchReport{}, invalid
	}
	total := len(b.Plan)
	for _, parts := range [][]json.RawMessage{b.Files, b.Prior} {
		for _, f := range parts {
			total += len(f)
		}
	}
	if total > BatchMaxBytes {
		return BatchReport{}, invalid
	}
	db, want, err := Decode(b.Plan, false)
	if err != nil {
		return BatchReport{}, err
	}
	out, err := b.merge(want, db, b.Round, b.Files, now)
	if err != nil {
		return BatchReport{}, err
	}
	previous, err := b.merge(want, db, b.PriorRound, b.Prior, now)
	if err != nil {
		return BatchReport{}, err
	}
	priorIDs := make(map[int64]bool)
	for _, old := range previous.Findings {
		if old.Sample != nil && old.Sample.AuditID > 0 {
			priorIDs[old.Sample.AuditID] = true
		}
	}
	for i := range out.Findings {
		x := &out.Findings[i]
		old := previous.Findings[i]
		if x.Sample != nil && old.Sample != nil && x.Sample.Agent != "" && old.Sample.Agent != "" && (x.Sample.Agent != old.Sample.Agent || x.Sample.Source != old.Sample.Source) {
			return BatchReport{}, ErrBaseline
		}
		if x.Sample != nil && ((old.Sample != nil && !x.Sample.At.After(old.Sample.At)) || priorIDs[x.Sample.AuditID]) {
			if x.Status == "match" {
				out.Matched--
			}
			x.Status = "sequence"
			out.Passed = false
		}
		x.Trend = trend(x.Status, old.Status)
	}
	return out, nil
}
