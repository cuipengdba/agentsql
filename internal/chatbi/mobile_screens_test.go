package chatbi

import (
	"context"
	"github.com/stretchr/testify/require"
	"net/http"
	"strconv"
	"testing"
)

func TestMobileScreenPrivateAtomicRefresh(t *testing.T) {
	ctx := context.Background()
	s, p, g, _, tok := serviceFixture(t)
	h, err := NewHandler(s, "test")
	require.NoError(t, err)
	chat, err := s.Start(ctx, p, "10", "sales", 0)
	require.NoError(t, err)
	r, err := s.Ask(ctx, p, chat.ID, "sales", func(ctx context.Context) error { return s.live(ctx, p) }, nil)
	require.NoError(t, err)
	var cards []DashboardCard
	for i := 1; i <= 6; i++ {
		cards = append(cards, DashboardCard{ID: strconv.Itoa(i), Kind: "table", Title: "Private amount", RecordID: r.ID})
	}
	d, err := s.SaveDashboard(ctx, p, Dashboard{Name: "Operations", Cards: cards})
	require.NoError(t, err)
	special, err := s.SaveDashboard(ctx, p, Dashboard{Name: "Desktop", Cards: []DashboardCard{{ID: "1", Kind: "text", Text: "Internal"}}})
	require.NoError(t, err)
	const path = "agentsql/mobile/screens"
	before := g.queries
	list := deviceRequest(t, h, tok, "GET", path, "", 200)
	require.Contains(t, list, d.ID)
	require.NotContains(t, list, "Private amount")
	require.NotContains(t, list, special.ID)
	deviceRequest(t, h, tok, "GET", path+"/"+special.ID, "", 404)
	require.NoError(t, s.Store.CreateUser(ctx, testUser(t, "2", "bob")))
	_, other, err := s.Identity.Login(ctx, "bob", "Synthetic-password-1")
	require.NoError(t, err)
	require.NotContains(t, deviceRequest(t, h, other, "GET", path, "", 200), d.ID)
	deviceRequest(t, h, other, "GET", path+"/"+d.ID, "", 404)
	require.Equal(t, before, g.queries)
	for i := 1; i <= 2; i++ {
		raw := deviceRequest(t, h, tok, "GET", path+"/"+d.ID, "", 200)
		require.Contains(t, raw, "audit_id")
		require.NotContains(t, raw, "record_id")
		require.NotContains(t, raw, "SELECT")
		require.Equal(t, before+i*6, g.queries)
	}
	g.afterQuery = func() {
		if g.queries == before+18 {
			require.NoError(t, s.Store.delete(ctx, bindingKey(p, "10"), 1))
		}
	}
	resp := accountRequest(t, h, http.MethodGet, "/api/v1/"+path+"/"+d.ID, "", tok)
	require.Equal(t, before+18, g.queries)
	require.Contains(t, []int{403, 404}, resp.Code)
	for _, field := range []string{"Private amount", "audit_id", "SELECT", "cards", "Operations"} {
		require.NotContains(t, resp.Body.String(), field)
	}
}
