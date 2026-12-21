package rowfilter

import (
	"strings"
	"testing"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/stretchr/testify/require"
)

const scopeRule = mcpPrefix + `{"tenant_column":"company","tenant_value":"ACME","owner_column":"owner_id","roles":[{"role_id":"sales","scope":"self"},{"role_id":"lead","scope":"fixed","column":"region","value":"EAST"},{"role_id":"supervisor","scope":"fixed","column":"region","value":"EAST"}],"users":[{"user_id":"alice","value":"E101","restrict":true},{"user_id":"bob","value":"E102"}]}`

func TestMCPScopePredicate(t *testing.T) {
	cfg, err := ParseMCPScope(scopeRule)
	require.NoError(t, err)
	for _, tc := range []struct {
		user  string
		roles []string
		want  []string
	}{
		{"alice", []string{"sales"}, []string{"owner_id = 'E101'"}},
		{"bob", []string{"sales"}, []string{"owner_id = 'E102'"}},
		{"alice", []string{"lead"}, []string{"region = 'EAST'", "owner_id = 'E101'"}},
		{"manager", []string{"lead", "supervisor"}, []string{"region = 'EAST'"}},
		{"alice", []string{"lead", "sales"}, nil},
		{"missing", []string{"sales"}, nil},
		{"alice", []string{"root"}, nil},
		{"", []string{"lead"}, nil},
	} {
		filter, columns, err := cfg.Predicate(tc.user, tc.roles)
		if tc.want == nil {
			require.ErrorIs(t, err, ErrUnsupported)
			require.Empty(t, filter)
			continue
		}
		require.NoError(t, err)
		require.Len(t, columns, len(tc.want)+1)
		require.Contains(t, filter, "company = 'ACME'")
		for _, match := range tc.want {
			require.Contains(t, filter, match)
		}
		q, digest, err := RewriteSingleTable("SELECT id FROM app.orders WHERE id=1 OR id=2 ORDER BY id LIMIT 2", "app", "orders", []string{"active = 1", filter})
		require.NoError(t, err)
		require.Len(t, digest, 64)
		require.Contains(t, q, "(id = 1 OR id = 2) AND active = 1 AND")
		require.Contains(t, q, "LIMIT 2")
	}
	raw := scopeRule
	_, _, _, err = CompileForPolicies("SELECT id FROM app.orders", "a", "d", []model.Policy{{ObjectName: "app.orders", ObjectType: "table", Action: "allow", RowFilter: &raw}})
	require.ErrorIs(t, err, ErrUnsupported, "unresolved scope cannot be executed")
}

func TestMCPScopeRejectsAmbiguousConfig(t *testing.T) {
	for _, bad := range [][2]string{
		{"E102", "E101"}, {"bob", "alice"}, {"supervisor", "lead"}, {"ACME", "ACME' OR true"}, {"ACME", ""},
		{"company", "owner_id"}, {"region", "company"}, {"region", "a.b"}, {"company", strings.Repeat("a", 64)},
		{"\"restrict\":true", "\"restrict\":null"}, {"\"restrict\":true", "\"restrict\":true,\"restrict\":false"},
		{"tenant_column", "TENANT_COLUMN"}, {"tenant_value", "unrecognized"}, {"\"scope\":\"self\"", "\"scope\":\"self\",\"value\":\"E1\""},
		{"\"role_id\"", "\"role_id\":\"duplicate\",\"role_id\""}, {"sales", "*"}, {"E101", strings.Repeat("A", 16400)},
	} {
		_, err := ParseMCPScope(strings.Replace(scopeRule, bad[0], bad[1], 1))
		require.ErrorIs(t, err, ErrUnsupported, bad[0])
	}
	empty, err := ParseMCPScope(mcpPrefix + `{"tenant_column":"company","tenant_value":"ACME","owner_column":"owner_id","roles":[],"users":[]}`)
	require.NoError(t, err)
	_, _, err = empty.Predicate("alice", []string{"sales"})
	require.ErrorIs(t, err, ErrUnsupported)
}
