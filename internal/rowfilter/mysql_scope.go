package rowfilter

import (
	"regexp"
	"strings"
)

var mysqlIdentifier = regexp.MustCompile("^[a-z_][a-z0-9_]{0,63}$")

// MySQLScopeName validates the stored policy independently of a datasource.
func MySQLScopeName(name string) bool {
	db, table, ok := strings.Cut(name, ".")
	return mysqlIdentifier.MatchString(db) && (!ok || mysqlIdentifier.MatchString(table))
}

// MySQLScopeTable never treats an omitted qualifier as permission on other databases.
func MySQLScopeTable(name, database string) (string, bool) {
	if !mysqlIdentifier.MatchString(database) || !MySQLScopeName(name) {
		return "", false
	}
	if db, _, ok := strings.Cut(name, "."); ok {
		if db != database {
			return "", false
		}
		return name, true
	}
	return database + "." + name, true
}
