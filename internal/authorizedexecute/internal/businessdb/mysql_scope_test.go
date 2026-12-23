package businessdb

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestMySQLScopeTypeAndExactCode(t *testing.T) {
	for _, c := range []struct {
		typ, charset, value string
		expected            bool
	}{
		{"varchar(32)", "utf8mb4", "E01", true}, {"varchar(2)", "ascii", "ABC", false}, {"varchar(15)", "utf16", "E01", false},
		{"char(32)", "ascii", "E01", false}, {"varbinary(6)", "", "123456", true}, {"int", "", "001", false}, {"int", "", "-42", true},
		{"bigint unsigned", "", "18446744073709551615", true}, {"bigint unsigned", "", "18446744073709551616", false},
		{"int unsigned", "", "-1", false}, {"tinyint(1)", "", "128", false}, {"decimal(8,2)", "", "123.45", false}, {"bigint zerofill", "", "7", false},
		{"varbinary(32)", "", "S1 ", false}, {"varchar(32)", "utf8mb3", "a'b", false}, {"varchar(64)", "utf8mb4", "A_B-02", true},
	} {
		k := mysqlScopeType(c.typ, c.charset)
		col := MySQLBoundColumn{scopeType: k, MCPScopeSafe: k != ""}
		require.Equal(t, c.expected, col.AcceptsScopeValue(c.value), "%+v", c)
	}
}
