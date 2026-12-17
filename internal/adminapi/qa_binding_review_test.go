package adminapi

import (
	"context"
	"encoding/json"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/stretchr/testify/require"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestQAReviewScopedConfirmation(t *testing.T) {
	f := newAdminFixture(t)
	input := sqlbotHTTPBinding(t, f)
	data, err := json.Marshal(input)
	require.NoError(t, err)
	const root = "/api/v1/integrations/sqlbot/bindings/"
	request := func(verb, token, body string, want int) string {
		status, raw := f.request(http.MethodPost, root+verb, token, body)
		require.Equal(t, want, status, "review endpoint status")
		return raw
	}
	request("preview", "", string(data), 401)
	limited := taskGrantTestToken(t, f, rbac.DefaultTenantID, "qa-only-strategy", []string{rbac.PermissionStrategyManage})
	request("preview", limited, string(data), 403)
	input.TenantID = "another"
	foreign, err := json.Marshal(input)
	require.NoError(t, err)
	request("preview", f.adminToken, string(foreign), 422)
	preview := func() string {
		raw := request("preview", f.adminToken, string(data), 200)
		require.Contains(t, raw, "policy-1")
		require.NotContains(t, raw, "connector_token")
		require.NotContains(t, raw, f.agentKey)
		require.NotContains(t, raw, "PasswordEnc")
		var e struct {
			Data struct {
				Ticket string `json:"ticket"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal([]byte(raw), &e))
		require.Len(t, e.Data.Ticket, 64)
		return `{"ticket":"` + e.Data.Ticket + `"}`
	}
	ticket := preview()
	request("confirm", limited, ticket, 403)
	_, err = f.store.Policies().Create(context.Background(), model.Policy{ID: "fresh-policy", AgentID: f.agent.ID, DatasourceID: f.datasource.ID, ObjectType: "table", ObjectName: "public.returns", Action: "deny"})
	require.NoError(t, err)
	request("confirm", f.adminToken, ticket, 412)
	request("confirm", f.adminToken, ticket, 412)
	rows, err := f.store.SQLBotBindings().List(context.Background())
	require.NoError(t, err)
	require.Empty(t, rows)
	ticket = preview()
	raw := request("confirm", f.adminToken, ticket, 200)
	require.Contains(t, raw, `"connector_token"`)
	request("confirm", f.adminToken, ticket, 412)
	rows, err = f.store.SQLBotBindings().List(context.Background())
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.NotContains(t, f.logs.String(), strings.Split(ticket, "\"")[3])
}
func TestQAReviewBoundToOperatorTenantAndTTL(t *testing.T) {
	var c bindingReviewCache
	p := rbac.Principal{TenantID: "one", UserID: "same"}
	ticket, ok := c.add(bindingReview{tenant: "one", operator: "same", until: time.Now().Add(time.Minute)})
	require.True(t, ok)
	for _, wrong := range []rbac.Principal{{TenantID: "two", UserID: "same"}, {TenantID: "one", UserID: "other"}} {
		_, ok = c.take(ticket, wrong)
		require.False(t, ok)
	}
	_, ok = c.take(ticket, p)
	require.True(t, ok)
	_, ok = c.take(ticket, p)
	require.False(t, ok)
	ticket, ok = c.add(bindingReview{tenant: "one", operator: "same", until: time.Now().Add(-time.Second)})
	require.True(t, ok)
	_, ok = c.take(ticket, p)
	require.False(t, ok)
}
