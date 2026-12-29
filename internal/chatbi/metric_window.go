package chatbi

import (
	"sort"
	"strings"
	"time"
)

// Half-open calendar boundaries are interpreted in the database session's
// time zone. The wire format cannot carry expressions or raw predicates.
type metricWindow struct {
	Column string `json:"column"`
	Start  string `json:"start"`
	End    string `json:"end"`
}

func calendarType(raw string) bool {
	base, _, _ := strings.Cut(strings.ToLower(raw), "/")
	base, _, _ = strings.Cut(strings.TrimSpace(base), "(")
	switch base {
	case "date", "timestamp", "timestamp with time zone", "timestamp without time zone", "timestamptz", "datetime":
		return true
	}
	return false
}

func (definition MetricDefinition) calendarColumns(columns []Column) []string {
	var out []string
	if definition.Join != nil || definition.Dimension != nil {
		return out
	}
	for _, col := range columns {
		if col.Schema == definition.Schema && col.Table == definition.Table && calendarType(col.DataType) && validMetricIdentifier(col.Name) {
			out = append(out, col.Name)
		}
	}
	sort.Strings(out)
	return out
}

func (definition MetricDefinition) scopedSQL(b Binding, columns []Column, window *metricWindow) (string, error) {
	sql, err := definition.authorizedSQL(b, columns)
	if err != nil || window == nil {
		return sql, err
	}
	a, e1 := time.Parse(time.DateOnly, window.Start)
	z, e2 := time.Parse(time.DateOnly, window.End)
	if e1 != nil || e2 != nil || a.Year() < 1000 || !a.Before(z) || z.After(a.AddDate(5, 0, 0)) {
		return "", ErrInvalidMetric
	}
	for _, name := range definition.calendarColumns(columns) {
		if name != window.Column {
			continue
		}
		field := metricIdentifier(name)
		if b.Dialect == "mysql" {
			field = "`" + strings.ReplaceAll(name, "`", "``") + "`"
		}
		return sql + " WHERE " + field + " >= '" + a.Format(time.DateOnly) + "' AND " + field + " < '" + z.Format(time.DateOnly) + "'", nil
	}
	return "", ErrInvalidMetric
}
