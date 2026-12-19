package chatbi

import (
	"context"
	"regexp"
	"strconv"
	"strings"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/parser"
)

// This receipt describes the query submitted to the controlled gateway. The
// database or gateway can apply additional rewrites; this is not a server log.
type executionSQL struct {
	RecordID     ID     `json:"record_id"`
	AuditID      ID     `json:"audit_id"`
	Origin       string `json:"origin"`
	SubmittedSQL string `json:"submitted_sql"`
	GatewaySQL   string `json:"gateway_sql"`
	Rewritten    bool   `json:"rewritten"`
}

type executionReceiptKey struct{}

// The raw request exists only for the duration of the verified gateway call.
// Persist the parser-normalized representation, never the injected filter.
type executionSubmission struct {
	actual string
	target enterpriseTarget
	audit  int64
}

var (
	// Vitess adds type-only comments after normalized bind parameters.
	// Source comments were already refused above normalization.
	mysqlBindingType  = regexp.MustCompile(` /\* (VARCHAR|VARBINARY|INT64|UINT64|FLOAT64|DECIMAL|TIMESTAMP|DATETIME|DATE|TIME) \*/`)
	remainingSQLValue = regexp.MustCompile("(?i)(^|[^a-z_0-9$])[0-9]|\\b(true|false)\\b")
	countRowsOnly     = regexp.MustCompile("(?i)\\bcount\\s*\\(\\s*\\*\\s*\\)")
)

func executionTemplate(dialect, sql string, visible []Column) (string, bool) {
	if len(sql) == 0 || len(sql) > 8192 || strings.ContainsAny(sql, ";#") || strings.Contains(sql, "--") || strings.Contains(sql, "/*") || strings.Contains(sql, "*/") {
		return "", false
	}
	var d model.DBDialect
	switch dialect {
	case "pg":
		d = model.DialectPostgres
	case "mysql":
		d = model.DialectMySQL
	default:
		return "", false
	}
	approved, err := parser.NewParser(d)
	if err != nil {
		return "", false
	}
	ast, err := approved.Parse(sql)
	if err != nil || ast == nil || ast.StmtType != "SELECT" || ast.IsMulti || len(ast.Tables) != 1 {
		return "", false
	}
	text := strings.TrimSpace(ast.Normalized)
	if dialect == "mysql" {
		text = mysqlBindingType.ReplaceAllString(text, "")
	}
	if text == "" || len(text) > 8192 || strings.ContainsAny(text, "'\\;#") || strings.Contains(text, "$$") ||
		strings.Contains(text, "--") || strings.Contains(text, "/*") || strings.Contains(text, "*/") ||
		dialect == "mysql" && strings.Contains(text, "\"") || remainingSQLValue.MatchString(text) {
		return "", false
	}
	table := ast.Tables[0]
	fields := map[string]bool{}
	for _, col := range visible {
		if col.Schema == table.Schema && col.Table == table.Table {
			fields[col.Name] = true
		}
	}
	if len(fields) == 0 {
		return "", false
	}
	references := ast.Columns
	if d == model.DialectPostgres && ast.ReferencedColumns != nil {
		references = ast.ReferencedColumns
	}
	hasCount := countRowsOnly.MatchString(text)
	if len(references) == 0 && !hasCount || strings.Contains(countRowsOnly.ReplaceAllString(text, ""), "*") {
		return "", false
	}
	for _, ref := range references {
		if ref == "*" && hasCount {
			continue
		}
		if !fields[ref] {
			return "", false
		}
	}
	return text, true
}

func (s *executionSubmission) receipt(e *executionEvidence, origin, dialect, submitted string, columns []Column, audit int64) *executionSQL {
	if s.audit <= 0 || s.audit != audit || s.target.Binding == "" || s.target != e.Target {
		return nil
	}
	proposed, ok := executionTemplate(dialect, submitted, columns)
	if !ok {
		return nil
	}
	actual, ok := executionTemplate(dialect, s.actual, columns)
	if !ok {
		return nil
	}
	return &executionSQL{AuditID: ID(strconv.FormatInt(audit, 10)), Origin: origin, SubmittedSQL: proposed, GatewaySQL: actual, Rewritten: s.actual != submitted}
}

func (e *executionEvidence) verifiedSQL(record Record, dialect string, columns []Column) bool {
	detail := e.SQL
	if detail == nil || e.Target.Binding == "" || record.Error != "" || e.Summary.Status != "success" || record.Data == nil || record.Data.AuditID <= 0 ||
		detail.RecordID != record.ID || detail.AuditID != ID(strconv.FormatInt(record.Data.AuditID, 10)) || detail.GatewaySQL == "" ||
		(detail.Origin != "model" && detail.Origin != "metric") || (detail.Origin == "metric") != (record.Metric != nil) {
		return false
	}
	proposal, ok := executionTemplate(dialect, record.SQL, columns)
	return ok && proposal == detail.SubmittedSQL
}

// Re-check the display setting on delivery, including legacy clients that do
// not implement the native, on-demand SQL drawer.
func (s *Service) applySQLDisplay(ctx context.Context, record *Record) {
	settings, err := s.Store.ChatSettings(ctx)
	if err != nil || !settings.ShowSQL {
		record.SQL, record.SQLAnswer = "", ""
	}
}
