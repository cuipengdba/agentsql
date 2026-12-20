package model

import "regexp"

// KeyMetricValue accepts one fixed-point scalar. Preserve its original string
// representation, so a client does not silently round a large integer.
var keyMetricDecimal = regexp.MustCompile(`^-?(?:0|[1-9][0-9]{0,37})(?:\.[0-9]{1,18})?$`)

func KeyMetricValue(q QueryResult) (string, bool) {
	if q.Truncated || q.RowCount != 1 || len(q.Columns) != 1 || q.Columns[0] != "value" ||
		len(q.Rows) != 1 || len(q.Rows[0]) != 1 || len(q.NullBitmap) != 0 || !keyMetricDecimal.MatchString(q.Rows[0][0]) {
		return "", false
	}
	return q.Rows[0][0], true
}
