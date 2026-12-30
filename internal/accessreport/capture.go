package accessreport

import (
	"os"
	"strconv"
	"strings"
)

// This opt-in applies only to the named isolated tenant, Agent and data
// source. The reserved test relation and column are also mandatory.
func FixtureEnabled(tenant, agent, source string) bool {
	value := os.Getenv("AGENTSQL_SYNTHETIC_REVIEW")
	return targetName.MatchString(tenant) && targetName.MatchString(agent) && targetName.MatchString(source) && value == tenant+"/"+agent+"/"+source
}

const FixtureTable = "agentsql_access_fixture"
const FixtureColumn = "fixture_order_id"
const ChannelHeader = "X-AgentSQL-Fixture-Channel"

type AuditFixture struct {
	Channel string `json:"channel"`
	Scope   string `json:"scope,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

func (f *AuditFixture) Summarize(columns []string, rows [][]string, truncated bool) {
	f.Scope = ""
	if truncated {
		f.Detail = "truncated"
		return
	}
	f.Detail = "indeterminate"
	if len(columns) != 1 || columns[0] != FixtureColumn || len(rows) > 10000 {
		return
	}
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		if len(row) != 1 || len(row[0]) > 5 || strings.TrimSpace(row[0]) != row[0] {
			return
		}
		v, err := strconv.ParseInt(row[0], 10, 64)
		if err != nil || v <= 0 || v > 10000 || strconv.FormatInt(v, 10) != row[0] {
			return
		}
		ids = append(ids, v)
	}
	if f.Scope = Scope(ids); f.Scope != "" {
		f.Detail = ""
	}
}

func ValidReceiptMeta(db, plan, round, baseline string) bool {
	if len(plan) != 64 || (db != "postgres" && db != "mysql") || !label.MatchString(round) || !label.MatchString(baseline) {
		return false
	}
	for _, c := range plan {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return false
		}
	}
	return true
}

func (r Receipt) ValidateCapture() bool {
	if len(r.Records) != 1 || r.Format != ReceiptFormat || !ValidReceiptMeta(r.Database, r.Plan, r.Round, r.Baseline) {
		return false
	}
	row := r.Records[0]
	return row.Origin == "entry" && row.valid()
}
