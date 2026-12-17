package adminapi

import (
	"encoding/json"
	"github.com/cuipengdba/agentsql/internal/config"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestMobileTaskBoundPreview(t *testing.T) {
	f := newAdminFixture(t)
	cfg := adminTestConfig("unused")
	cfg.MobilePresenceTemplates = []config.MobilePresenceTemplate{{ID: "count1", TenantID: rbac.DefaultTenantID, UserID: "user-mob", AgentID: f.agent.ID, DatasourceID: f.datasource.ID, Schema: "public", Table: "customers"}}
	var err error
	f.handler, err = NewHandler(Deps{Runtime: f.runtime, Config: cfg, AdminUsername: "admin", AdminPassword: "password", TokenKey: DeriveTokenKey([]byte(adminTestSecret))}, zerolog.Nop())
	require.NoError(t, err)
	token := taskGrantTestToken(t, f, rbac.DefaultTenantID, "mob", []string{rbac.PermissionQueryExecute})
	const path = "/api/v1/mobile/tasks"
	get := func(bearer string) string {
		code, data := f.request(http.MethodGet, path, bearer, "")
		require.Equal(t, 200, code, data)
		return data
	}
	require.NotContains(t, get(f.adminToken), "customers")
	require.Contains(t, get(token), "public.customers")
	post := func(suffix, bearer, input string, want int) string {
		code, body := f.request(http.MethodPost, path+suffix, bearer, input)
		require.Equal(t, want, code, body)
		require.NotContains(t, body, "SELECT")
		require.NotContains(t, body, "ciphertext")
		return body
	}
	const in = `{"template":"count1","ticket":"OPS-73","purpose":"audit","minutes":5}`
	post("/preview", f.adminToken, in, 403)
	post("/preview", token, strings.Replace(in, "5", "31", 1), 422)
	post("/preview", token, strings.Replace(in, "count1", "count2", 1), 403)
	post("/preview", token, strings.Replace(in, "}", `,"sql":"bad"}`, 1), 422)
	var env struct {
		Data struct {
			Input   phoneTask
			Table   string
			Expires int64
		}
	}
	require.NoError(t, json.Unmarshal([]byte(post("/preview", token, in, 200)), &env))
	require.Equal(t, "public.customers", env.Data.Table)
	require.Greater(t, env.Data.Expires, time.Now().Unix())
	raw, err := json.Marshal(env.Data.Input)
	require.NoError(t, err)
	payload := string(raw)
	post("/submit", token, strings.Replace(payload, "OPS-73", "OPS-74", 1), 409)
	post("/submit", f.adminToken, payload, 403)
	receipt := post("/submit", token, payload, 200)
	require.Contains(t, receipt, "pending")
	require.JSONEq(t, receipt, post("/submit", token, payload, 200))
	expired := env.Data.Input
	expired.Issued -= 65
	data, _ := json.Marshal(expired)
	post("/submit", token, string(data), 409)
	require.NoError(t, f.store.Policies().Delete(t.Context(), "policy-1"))
	post("/submit", token, payload, 403)
	require.NotContains(t, get(token), "count1")
}
