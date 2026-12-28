package accessreport

import (
	"slices"
	"testing"
	"time"
)

func fixture() (plan, actual []Record) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for n := 1; n <= 2; n++ {
		for _, ch := range []string{"qa", "mcp", "bi"} {
			for i, phase := range []string{"query", "restricted", "reopen", "revoked", "revoked_reopen"} {
				denied := n == 2 && ch == "bi"
				if (ch == "mcp" || denied) && (phase == "reopen" || phase == "revoked_reopen") {
					continue
				}
				row := Record{Case: n, Channel: ch, Phase: phase, Outcome: "deny"}
				if !denied && (phase == "query" || phase == "reopen") {
					row.Outcome = "allow"
					row.Scope = Scope([]int64{1, 2})
				}
				plan = append(plan, row)
				row.At = start.Add(time.Duration(i) * time.Second)
				if row.Outcome == "allow" {
					row.AuditID = int64(1 + len(plan))
				}
				actual = append(actual, row)
			}
		}
	}
	return
}

func TestScope(t *testing.T) {
	order := []int64{23, 1}
	if Scope(order) != Scope([]int64{1, 23}) || order[0] != 23 || Scope(order) == Scope([]int64{12, 3}) || Scope(nil) == "" {
		t.Fatal("set encoding")
	}
	for _, bad := range [][]int64{{1, 1}, {0}, {-4}, make([]int64, 10001)} {
		if Scope(bad) != "" {
			t.Fatal("invalid set")
		}
	}
}

func TestCompare(t *testing.T) {
	plan, actual := fixture()
	for _, db := range []string{"mysql", "postgres"} {
		slices.Reverse(plan)
		got, err := Compare(db, plan, actual)
		if err != nil || !got.Passed || got.Cases != 2 || len(got.Checks) != 24 || got.ExpectedDifferences != 1 || got.Anomalies != 0 || got.Database != db {
			t.Fatal("valid evidence", err)
		}
	}
	actual[0].Outcome = "deny"
	actual[0].Scope = ""
	actual[1].Outcome = "allow"
	actual[1].Scope = Scope(nil)
	actual[1].AuditID = 991
	actual[2].Scope = Scope([]int64{55})
	actual[4].Outcome = "error"
	got, err := Compare("postgres", plan, actual)
	if err != nil || got.Passed || got.Anomalies != 4 {
		t.Fatal("anomaly total", err)
	}
	for i, want := range []string{"unexpected_denial", "unexpected_access", "scope_mismatch", "match", "unverified"} {
		if got.Checks[i].Status != want {
			t.Fatal(i, got.Checks[i].Status)
		}
	}
}

func TestReject(t *testing.T) {
	plan, actual := fixture()
	if _, err := Compare("sqlite", plan, actual); err == nil {
		t.Fatal("unknown database")
	}
	if _, err := Compare("mysql", plan[1:], actual[1:]); err == nil {
		t.Fatal("missing mandatory step")
	}
	if _, err := Compare("mysql", plan, actual[:len(actual)-1]); err == nil {
		t.Fatal("missing event")
	}
	for i, change := range []func([]Record, []Record){
		func(p, a []Record) { a[0] = a[1] },
		func(p, a []Record) { a[0].AuditID = 0 },
		func(p, a []Record) { p[0].At = a[0].At },
		func(p, a []Record) { a[0].At = time.Time{} },
		func(p, a []Record) { a[0].Scope = "not-a-digest" },
		func(p, a []Record) { a[3].At = a[0].At.Add(-time.Second) },
		func(p, a []Record) { a[1].Scope = a[0].Scope },
		func(p, a []Record) { p[3].Outcome = "allow"; p[3].Scope = a[0].Scope },
		func(p, a []Record) { p[2].Scope = Scope(nil) },
		func(p, a []Record) { p[0].Case = 101 },
		func(p, a []Record) { p[0].Channel = "other" },
		func(p, a []Record) { p[0].Phase = "other" },
		func(p, a []Record) { p[0].Outcome = "other" },
	} {
		p, a := slices.Clone(plan), slices.Clone(actual)
		change(p, a)
		if _, err := Compare("mysql", p, a); err == nil {
			t.Fatal(i)
		}
	}
}
