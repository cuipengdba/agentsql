package chatbi

import (
	"encoding/json"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestTransferEffectsUseMembershipNotJustCounts(t *testing.T) {
	create := func(dept string) *enterpriseState {
		p := testEnterprisePolicy()
		p.Members[1].Department = dept
		p.Grants[0].Scope = "department"
		rules, err := p.compile()
		require.NoError(t, err)
		return &enterpriseState{Policy: p, Rules: rules, Pins: []enterprisePin{{User: "2", Source: "10", Target: enterpriseTarget{Binding: "verified-private-pin"}}}}
	}
	east, west := create("east"), create("west")
	same := transferEffects(east, east)
	require.Equal(t, "same", same[0].State)
	rows := transferEffects(east, west)
	require.Len(t, rows, 2)
	require.Equal(t, "transfer", rows[0].State)
	require.Equal(t, 1, rows[0].Removed)
	require.Equal(t, 1, rows[0].Added)
	out, _ := json.Marshal(rows)
	require.NotContains(t, string(out), "east")
	require.NotContains(t, string(out), "verified-private-pin")
	west.Pins[0].Target.Revision++
	require.Equal(t, "review", transferEffects(east, west)[0].State)
	require.Equal(t, "revoked", transferEffects(east, &enterpriseState{})[0].State)
	require.Equal(t, "added", transferEffects(nil, east)[0].State)
}

func TestTransferEffectsPreviewRequiresWorkspaceAdministrator(t *testing.T) {
	_, h, admin, user, _ := enterpriseFixture(t)
	rev := int64(0)
	req := enterpriseInput{Revision: &rev, Policy: testEnterprisePolicy()}
	enterpriseRequest(t, h, user, "/preview", req, 401)
	res := enterpriseRequest(t, h, admin, "/preview", req, 200)
	require.Contains(t, res.Body.String(), `"binding_confirmed":true`)
	require.NotContains(t, res.Body.String(), "SELECT")
}
