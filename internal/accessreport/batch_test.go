package accessreport

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func encoded(t *testing.T, x any) json.RawMessage {
	t.Helper()
	raw, e := json.Marshal(x)
	require.NoError(t, e)
	return raw
}

func testBatch(t *testing.T, db string) (Batch, Receipt, time.Time) {
	expected, actual := fixture()
	now := actual[0].At.Add(time.Hour)
	receipt := Receipt{Format: ReceiptFormat, Database: db, Plan: PlanDigest(db, expected), Round: "current", Baseline: "policy-1"}
	for _, r := range actual {
		receipt.Records = append(receipt.Records, Observation{Case: r.Case, Channel: r.Channel, Phase: r.Phase, Outcome: r.Outcome, Scope: r.Scope, At: r.At, AuditID: r.AuditID, Origin: "entry", Agent: "fixture", Source: "source"})
	}
	slices.Reverse(expected)
	return Batch{Plan: encoded(t, map[string]any{"database": db, "records": expected}), Round: "current", Baseline: "policy-1"}, receipt, now
}

func TestAccessBatchEvidenceBothDatabases(t *testing.T) {
	for _, db := range []string{"mysql", "postgres"} {
		b, file, now := testBatch(t, db)
		file.Records[0].AuditID = 9007199254740993
		a, z := file, file
		a.Records = file.Records[:3]
		z.Records = file.Records[3:]
		b.Files = []json.RawMessage{encoded(t, z), encoded(t, a), encoded(t, a)}
		got, e := b.Compare(now)
		require.NoError(t, e)
		require.True(t, got.Passed)
		require.Equal(t, 3, got.Duplicates)
		require.Contains(t, string(encoded(t, got)), `"audit_id":"9007199254740993"`)
		a.Records[0].Outcome = "deny"
		a.Records[0].Scope = ""
		b.Files = append(b.Files, encoded(t, a))
		got, e = b.Compare(now)
		require.NoError(t, e)
		require.False(t, got.Passed)
		require.Equal(t, 1, got.Conflicts)
		a.Database = "sqlite"
		b.Files = []json.RawMessage{encoded(t, a)}
		_, e = b.Compare(now)
		require.ErrorIs(t, e, ErrBaseline)
		a.Database = db
		a.Baseline = "new"
		b.Files = []json.RawMessage{encoded(t, a)}
		_, e = b.Compare(now)
		require.ErrorIs(t, e, ErrBaseline)
	}
}

func TestAccessBatchPartialRetestCannotInheritPass(t *testing.T) {
	b, f, now := testBatch(t, "mysql")
	previous := f
	previous.Round = "last"
	previous.Records = slices.Clone(f.Records)
	for i := range previous.Records {
		previous.Records[i].At = previous.Records[i].At.Add(-time.Hour)
		previous.Records[i].AuditID += 100
	}
	previous.Records[0].Outcome = "deny"
	previous.Records[0].Scope = ""
	b.PriorRound = previous.Round
	b.Prior = []json.RawMessage{encoded(t, previous)}
	f.Records = f.Records[:3]
	b.Files = []json.RawMessage{encoded(t, f)}
	result, e := b.Compare(now)
	require.NoError(t, e)
	require.False(t, result.Passed)
	require.Equal(t, 3, result.Matched)
	var resolved, skipped int
	for _, r := range result.Findings {
		if r.Trend == "resolved" {
			resolved++
		}
		if r.Trend == "not_retested" {
			skipped++
		}
	}
	require.Equal(t, 1, resolved)
	require.Equal(t, result.Total-3, skipped)
	result, e = b.Compare(now.Add(8 * 24 * time.Hour))
	require.NoError(t, e)
	require.Zero(t, result.Matched)
	require.Equal(t, "new", trend("unexpected_access", "match"))
	require.Equal(t, "persistent", trend("scope_mismatch", "unexpected_access"))
}
func TestAccessBatchRejectsUnattributedLegacyAndDuplicateKeys(t *testing.T) {
	b, _, now := testBatch(t, "mysql")
	_, actual := fixture()
	b.Files = []json.RawMessage{encoded(t, map[string]any{"database": "mysql", "records": actual})}
	_, err := b.Compare(now)
	require.Error(t, err)
	b.ConfirmLegacy = true
	got, err := b.Compare(now)
	require.NoError(t, err)
	require.True(t, got.Legacy)
	_, err = DecodeBatch([]byte(`{"round":"one","round":"two"}`))
	require.Error(t, err)
}
func TestFixtureProjectionNeverReturnsInput(t *testing.T) {
	var f AuditFixture
	cols := []string{FixtureColumn}
	f.Summarize(cols, nil, false)
	require.Equal(t, Scope(nil), f.Scope)
	f.Summarize(cols, [][]string{{"101"}, {"102"}}, false)
	require.Equal(t, Scope([]int64{101, 102}), f.Scope)
	f.Summarize(cols, [][]string{{"101"}}, true)
	require.Empty(t, f.Scope)
	require.Equal(t, "truncated", f.Detail)
	for _, raw := range []string{"secret", "0001", "0", "10001", "-5", "1.1"} {
		f.Summarize(cols, [][]string{{raw}}, false)
		require.Empty(t, f.Scope)
		require.Equal(t, "indeterminate", f.Detail)
	}
	require.True(t, ValidReceiptMeta("postgres", strings.Repeat("f", 64), "trial", "baseline"))
}

func TestAccessBatchRequiresConsistentTargetAndCanonicalID(t *testing.T) {
	b, r, now := testBatch(t, "mysql")
	r.Records[0].AuditID = 808
	raw := string(encoded(t, r))
	for _, changed := range []string{strings.Replace(raw, `"audit_id":"808"`, `"audit_id":"0808"`, 1), strings.Replace(raw, `"round"`, `"ROUND"`, 1)} {
		b.Files = []json.RawMessage{json.RawMessage(changed)}
		_, err := b.Compare(now)
		require.Error(t, err)
	}
	b.Files = []json.RawMessage{json.RawMessage(raw)}
	r.Round = "prior"
	r.Records[0].Source = "different"
	b.PriorRound = r.Round
	b.Prior = []json.RawMessage{encoded(t, r)}
	_, err := b.Compare(now)
	require.ErrorIs(t, err, ErrBaseline)
}

func TestAccessBatchFullScaleAndLegacyLimits(t *testing.T) {
	plan, records := fixture()
	for _, db := range []string{"mysql", "postgres"} {
		var full []Record
		receipt := Receipt{Format: ReceiptFormat, Database: db, Round: "first", Baseline: "grants"}
		for n := 1; n <= 100; n++ {
			for j, r := range records[:13] {
				p := plan[j]
				p.Case = n
				full = append(full, p)
				receipt.Records = append(receipt.Records, Observation{Case: n, Channel: r.Channel, Phase: r.Phase, Outcome: r.Outcome, Scope: r.Scope, At: r.At, AuditID: int64(9007199254740993 + len(full)), Agent: "fixture", Source: "db", Origin: "entry"})
			}
		}
		receipt.Plan = PlanDigest(db, full)
		slices.Reverse(receipt.Records)
		b := Batch{Plan: encoded(t, map[string]any{"database": db, "records": full}), Round: receipt.Round, Baseline: receipt.Baseline, Files: []json.RawMessage{encoded(t, receipt)}}
		now := records[0].At.Add(time.Minute)
		start := time.Now()
		report, err := b.Compare(now)
		require.NoError(t, err)
		require.True(t, report.Passed)
		require.Equal(t, 1300, report.Matched)
		t.Logf("BATCH_SCALE db=%s checks=%d bytes=%d elapsed=%v", db, report.Matched, len(b.Plan)+len(b.Files[0]), time.Since(start))
		require.Less(t, len(b.Plan), MaxBytes)
		exact := append(slices.Clone(b.Plan), []byte(strings.Repeat(" ", MaxBytes-len(b.Plan)))...)
		_, _, err = Decode(exact, false)
		require.NoError(t, err)
		_, _, err = Decode(append(exact, ' '), false)
		require.Error(t, err)
		receipt.Records = append(receipt.Records, receipt.Records[0])
		b.Files[0] = encoded(t, receipt)
		_, err = b.Compare(now)
		require.Error(t, err)
	}
}
func TestAccessBatchErrorAndEqualSizeDifferentScope(t *testing.T) {
	b, r, now := testBatch(t, "postgres")
	r.Records[0].Scope = Scope([]int64{1, 3})
	r.Records[1].Outcome = "error"
	r.Records[1].Detail = "timeout"
	b.Files = []json.RawMessage{encoded(t, r)}
	report, err := b.Compare(now)
	require.NoError(t, err)
	require.False(t, report.Passed)
	statuses := map[string]int{}
	for _, entry := range report.Findings {
		statuses[entry.Status]++
	}
	require.Equal(t, 1, statuses["scope_mismatch"])
	require.Equal(t, 1, statuses["unverified"])
}
