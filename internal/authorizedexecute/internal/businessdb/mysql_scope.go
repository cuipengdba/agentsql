package businessdb

import (
	"context"
	"regexp"
	"strconv"
	"strings"

	"github.com/cuipengdba/agentsql/internal/parser"
)

// These facts are derived from the same COLUMN_TYPE / CHARACTER_SET_NAME
// covered by TypeDigest. They do not change existing enrollment fingerprints.
var (
	scopeText    = regexp.MustCompile("^(varbinary|varchar)\\(([1-9][0-9]{0,4})\\)$")
	scopeInteger = regexp.MustCompile("^(tinyint|smallint|mediumint|int|bigint)(\\([0-9]+\\))?( unsigned)?$")
	scopeCode    = regexp.MustCompile("^[A-Za-z0-9_-]{1,64}$")
)

func mysqlScopeType(t, charset string) string {
	if scopeInteger.MatchString(t) && charset == "" {
		return t
	}
	if scopeText.MatchString(t) {
		if strings.HasPrefix(t, "varbinary(") && charset == "" {
			return t
		}
		if strings.HasPrefix(t, "varchar(") && (charset == "utf8mb4" || charset == "utf8mb3" || charset == "ascii") {
			return t
		}
	}
	return ""
}

// AcceptsScopeValue refuses numeric coercion, leading zeros on integers,
// and codes which cannot be represented by the exact enrolled column.
func (col MySQLBoundColumn) AcceptsScopeValue(value string) bool {
	if !col.MCPScopeSafe || !scopeCode.MatchString(value) {
		return false
	}
	if parts := scopeText.FindStringSubmatch(col.scopeType); parts != nil {
		limit, err := strconv.Atoi(parts[2])
		return err == nil && len(value) <= limit
	}
	parts := scopeInteger.FindStringSubmatch(col.scopeType)
	if parts == nil {
		return false
	}
	bits := map[string]int{"tinyint": 8, "smallint": 16, "mediumint": 24, "int": 32, "bigint": 64}[parts[1]]
	if parts[3] != "" {
		n, err := strconv.ParseUint(value, 10, bits)
		return err == nil && strconv.FormatUint(n, 10) == value
	}
	n, err := strconv.ParseInt(value, 10, bits)
	return err == nil && strconv.FormatInt(n, 10) == value
}

// PrepareMySQLScopedSelect keeps the statement and its positional arguments
// together on the same read-only transaction as the catalog and post-check.
func (executor *MySQLExecutor) PrepareMySQLScopedSelect(ctx context.Context, sqlText string, shape parser.MySQLColumnSelectShape, inspector *MySQLColumnIdentityInspector, values []string) (*PreparedMySQLColumnSelect, error) {
	if len(values) < 2 || len(values) > 3 {
		return nil, NewCapabilityFailure("AUTH_ROW_FILTER_UNSUPPORTED")
	}
	p, err := executor.PrepareMySQLColumnSelect(ctx, sqlText, shape, inspector)
	if err != nil {
		return nil, err
	}
	for _, value := range values {
		p.scopeArgs = append(p.scopeArgs, value)
	}
	return p, nil
}
