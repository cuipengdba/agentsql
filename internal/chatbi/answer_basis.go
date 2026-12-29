package chatbi

import (
	"regexp"
	"strings"
	"time"
)

// Only classify the first, sole aggregate of a simple query. Never expose
// expressions, operands or values from model SQL or gateway policy predicates.
var basisAggregate = regexp.MustCompile(`(?i)^\s*select\s+(?:pg_catalog\.)?(count|avg|sum|min|max)\s*\(\s*(distinct\s+)?(\*|[a-z_][a-z_0-9.]*)\s*\)\s+(?:(?:as\s+)?[a-z_][a-z_0-9]*\s+)?from\s+[a-z_][a-z_0-9.]*\s*(?:limit\s+[0-9]+\s*)?;?\s*$`)

type answerBasis struct {
	Aggregate string    `json:"aggregate,omitempty"`
	Checked   time.Time `json:"queried_at"`
	Cache     string    `json:"cache"`
}

func currentBasis(record *Record) *answerBasis {
	b := &answerBasis{Checked: time.Now().UTC(), Cache: "live"}
	if record.Metric != nil {
		b.Aggregate = record.Metric.Aggregate
		return b
	}
	match := basisAggregate.FindStringSubmatch(strings.ToLower(record.SQL))
	if match == nil {
		return b
	}
	switch {
	case match[2] != "":
		b.Aggregate = match[1] + "_distinct"
	case match[1] == "count" && match[3] != "*":
		b.Aggregate = "count_values"
	default:
		b.Aggregate = match[1]
	}
	return b
}
