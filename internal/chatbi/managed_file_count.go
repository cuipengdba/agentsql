package chatbi

import (
	"errors"
	"strconv"
	"strings"
)

// Only the gateway can establish the current visible rows. Imported row totals,
// the model, and earlier chat results cannot serve as cardinality evidence.
const managedCountSentinel = 1000
const managedCountMarker = "agentsql_visible_row"
const managedCountPrefix = "SELECT 1 AS " + managedCountMarker + " FROM "
const managedCountIncompleteCode = "file_count_incomplete"
const managedCountIncompleteMessage = "Cannot verify a complete row count. The file count supports at most 999 visible rows or the lower gateway row limit."

var errManagedCountIncomplete = errors.New(managedCountIncompleteMessage)

// The extra row is a sentinel, never a count. A query with an explicit
// LIMIT can be incomplete even when PostgreSQL returned every requested row.
func managedCountSQL(table string) string {
	return managedCountPrefix + "agentsql_files." + table + " LIMIT " + strconv.Itoa(managedCountSentinel)
}

// Keep the fast path narrowly scoped to a first, unfiltered count request.
// No new SQL syntax is authorized and no imported column value is requested.
func firstManagedCount(binding Binding, columns []Column, question string) string {
	if binding.Type != "excel" || binding.Dialect != "pg" || len(columns) == 0 {
		return ""
	}
	switch strings.ToLower(strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(question), "？"), "?")) {
	case "请统计「" + columns[0].Table + "」的总行数", "count rows in " + columns[0].Table, "总计多少条数据", "一共有多少条数据", "总共有多少条数据", "有多少条数据", "一共有多少行", "总行数", "how many rows", "how many rows are there", "total row count":
	default:
		return ""
	}
	selected, err := managedFileSelectedTables(binding)
	table := columns[0].Table
	if err != nil || len(selected) != 1 || !selected[table] || !managedFileNamePattern.MatchString(table) {
		return ""
	}
	for _, col := range columns {
		if col.Schema != "agentsql_files" || col.Table != table || col.Name == "" {
			return ""
		}
	}
	return managedCountSQL(table)
}

func managedCountResult(result QueryData) (QueryData, error) {
	if result.AuditID <= 0 || len(result.Fields) != 1 || result.Fields[0] != managedCountMarker {
		return QueryData{}, ErrGateway
	}
	if result.Truncated || len(result.Data) >= managedCountSentinel {
		return QueryData{}, errManagedCountIncomplete
	}
	for _, row := range result.Data {
		value, ok := row[managedCountMarker].(string)
		if !ok || value != "1" || len(row) != 1 {
			return QueryData{}, ErrGateway
		}
	}
	return QueryData{
		AuditID:        result.AuditID,
		AuditReference: result.AuditID,
		Fields:         []string{"total"},
		FieldsInfo:     []FieldInfo{{Name: "total", Numeric: true}},
		Data:           []map[string]any{{"total": strconv.Itoa(len(result.Data))}},
	}, nil
}
