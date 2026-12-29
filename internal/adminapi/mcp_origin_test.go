package adminapi

import (
	"encoding/json"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/cuipengdba/agentsql/internal/rowfilter"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestPolicyOriginNeverMixesIdentitiesOrPrintsScopeValues(t *testing.T) {
	rule, e := rowfilter.ParseMCPScope(migrationFixtureFilter)
	require.NoError(t, e)
	first := originSummary{Application: "a"}
	second := originSummary{Application: "b"}
	user := rbac.Principal{UserID: "alice", RoleIDs: []string{"east"}, Permissions: []string{rbac.PermissionQueryExecute}}
	first.addSubject(user.UserID, user, []string{"east"}, rule)
	user.RoleIDs = []string{"sales"}
	second.addSubject(user.UserID, user, nil, rule)
	require.Equal(t, []string{"east"}, first.Subjects[0].Direct)
	require.Equal(t, []string{"sales"}, second.Subjects[0].Inherited)
	require.Contains(t, first.Subjects[0].Filters, "region")
	require.NotContains(t, second.Subjects[0].Filters, "region")
	raw, _ := json.Marshal([]originSummary{first, second})
	for _, value := range []string{"T01", "EAST", "S001", "S002"} {
		require.NotContains(t, string(raw), value)
	}
	user.RoleIDs = []string{"sales", "east"}
	first.addSubject("conflict", user, nil, rule)
	require.Equal(t, "review", first.Subjects[1].State)
}
