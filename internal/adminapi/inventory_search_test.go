package adminapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/stretchr/testify/require"
)

func TestInventorySearchBeforePagination(t *testing.T) {
	f := newAdminFixture(t)
	ctx := context.Background()
	for i := 1; i <= 101; i++ {
		_, err := f.store.Policies().Create(ctx, model.Policy{ID: fmt.Sprintf("batch-%03d", i), AgentID: f.agent.ID, DatasourceID: f.datasource.ID, ObjectType: "table", ObjectName: fmt.Sprintf("public.item_%03d", i), Action: "allow"})
		require.NoError(t, err)
	}
	ds := f.datasource
	ds.ID = "ds-2"
	ds.Name = "财务_100%账单"
	_, err := f.store.Datasources().Create(ctx, ds, "private-search-value")
	require.NoError(t, err)
	_, err = f.store.Policies().Create(ctx, model.Policy{ID: "other", AgentID: f.agent.ID, DatasourceID: ds.ID, ObjectType: "table", ObjectName: "public.item_999", Action: "deny"})
	require.NoError(t, err)

	check := func(path string, total int, ids ...string) {
		t.Helper()
		status, body := f.request(http.MethodGet, "/api/v1/"+path, f.adminToken, "")
		require.Equal(t, http.StatusOK, status, body)
		var resp struct {
			Data struct {
				Total int
				List  []struct{ ID string }
			}
		}
		require.NoError(t, json.Unmarshal([]byte(body), &resp))
		require.NotNil(t, resp.Data.List)
		require.Equal(t, total, resp.Data.Total, path)
		require.Len(t, resp.Data.List, len(ids), path)
		for i, id := range ids {
			require.Equal(t, id, resp.Data.List[i].ID)
		}
		require.NotContains(t, body, f.agentKey)
		require.NotContains(t, body, "private-search-value")
	}
	check("agents?q=+aGENT-1+", 1, "agent-1")
	check("agents?q="+url.QueryEscape(f.agent.APIKeyHash), 0)
	check("datasources?q="+url.QueryEscape("财务_100%"), 1, "ds-2")
	check("datasources?q=private-search-value", 0)
	check("datasources?q=ds-1", 1, "ds-1")
	check("policies?agent_id=agent-1&datasource_id=ds-1&q=ITEM_&page_size=100&page=2", 101, "batch-101")
	check("policies?datasource_id=ds-2&q=ITEM_", 1, "other")
	check("policies?q=batch-101", 1, "batch-101")
	check("policies?agent_id=agent-1&datasource_id=ds-1&q=999", 0)
	check("policies?q=customer", 1, "policy-1")
	check("policies?q=%25", 0)
	check("policies?page_size=100&page="+strconv.Itoa(int(^uint(0)>>1)), 103)
	require.Zero(t, f.pinger.calls)
}

func TestInventorySearchRejectsInvalidQueries(t *testing.T) {
	f := newAdminFixture(t)
	for _, route := range []string{"agents", "datasources", "policies"} {
		for _, query := range []string{"q=a&q=b", "q=%ff", "q=x%00y", "q=%zz", "q=" + url.QueryEscape(strings.Repeat("界", 129)), "datasource_id=ds-1&datasource_id=ds-2"} {
			status, body := f.request(http.MethodGet, "/api/v1/"+route+"?"+query, f.adminToken, "")
			require.Equal(t, http.StatusBadRequest, status, route, query, body)
		}
		status, _ := f.request(http.MethodGet, "/api/v1/"+route+"?q="+url.QueryEscape(strings.Repeat("界", 128)), f.adminToken, "")
		require.Equal(t, http.StatusOK, status)
		status, _ = f.request(http.MethodGet, "/api/v1/"+route+"?q=probe", "", "")
		require.Equal(t, http.StatusUnauthorized, status)
	}
}
