package adminapi

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/cuipengdba/agentsql/internal/config"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/cuipengdba/agentsql/internal/store"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

func testReviewCode(t *testing.T, f *adminFixture, user string) string {
	t.Helper()
	c, err := encryptMFASecret(DeriveTokenKey([]byte(adminTestSecret)), "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ")
	require.NoError(t, err)
	auth := f.store.HumanAuth()
	_, hashes, err := generateRecoveryCodes(8)
	require.NoError(t, err)
	require.NoError(t, auth.PutPendingMFA(context.Background(), store.MFARecord{TenantID: rbac.DefaultTenantID, UserID: user, SecretCiphertext: c}, hashes))
	counter := time.Now().Unix() / totpPeriod
	require.NoError(t, auth.EnableMFA(context.Background(), rbac.DefaultTenantID, user, counter-2))
	mac := hmac.New(sha1.New, []byte("12345678901234567890"))
	require.NoError(t, binary.Write(mac, binary.BigEndian, uint64(counter)))
	sum := mac.Sum(nil)
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(sum[sum[len(sum)-1]&15:])&0x7fffffff)%1000000)
}
func phoneReviewFixture(t *testing.T) (*adminFixture, string, string) {
	t.Helper()
	f := newAdminFixture(t)
	cfg := adminTestConfig("unused")
	cfg.Auth.MFA.Enabled = true
	cfg.Auth.MFA.Issuer = "AgentSQL"
	cfg.MobilePresenceTemplates = []config.MobilePresenceTemplate{{ID: "customers", TenantID: rbac.DefaultTenantID, UserID: "user-creator", AgentID: f.agent.ID, DatasourceID: f.datasource.ID, Schema: "public", Table: "customers"}}
	var err error
	f.handler, err = NewHandler(Deps{Runtime: f.runtime, Config: cfg, AdminUsername: "admin", AdminPassword: "password", TokenKey: DeriveTokenKey([]byte(adminTestSecret))}, zerolog.Nop())
	require.NoError(t, err)
	perms := []string{rbac.PermissionQueryExecute, rbac.PermissionStrategyManage}
	return f, taskGrantTestToken(t, f, rbac.DefaultTenantID, "creator", perms), taskGrantTestToken(t, f, rbac.DefaultTenantID, "checker", perms)
}
func phoneReviewPost(t *testing.T, f *adminFixture, who, path string, body any, want int) map[string]any {
	t.Helper()
	b, err := json.Marshal(body)
	require.NoError(t, err)
	code, raw := f.request("POST", "/api/v1/mobile/"+path, who, string(b))
	require.Equal(t, want, code)
	require.NotContains(t, raw, "SELECT")
	require.NotContains(t, raw, "ciphertext")
	if want != 200 {
		return nil
	}
	var out struct{ Data map[string]any }
	require.NoError(t, json.Unmarshal([]byte(raw), &out))
	return out.Data
}
func phonePending(t *testing.T, f *adminFixture, who, ticket string) string {
	t.Helper()
	offer := phoneReviewPost(t, f, who, "tasks/preview", map[string]any{"template": "customers", "minutes": 5, "ticket": ticket, "purpose": "check"}, 200)
	receipt := phoneReviewPost(t, f, who, "tasks/submit", offer["input"], 200)
	return receipt["id"].(string)
}
func TestMobileDecisionRequiresBoundScopeAndFreshIdentity(t *testing.T) {
	for _, action := range []string{"approve", "reject"} {
		t.Run(action, func(t *testing.T) {
			f, creator, checker := phoneReviewFixture(t)
			first := phonePending(t, f, creator, "OPS-13")
			second := phonePending(t, f, creator, "OPS-14")
			inspect := map[string]any{"action": "inspect", "id": first}
			phoneReviewPost(t, f, creator, "review", inspect, 404)
			d := phoneReviewPost(t, f, checker, "review", inspect, 200)
			require.Equal(t, "public.customers", d["table"])
			require.Equal(t, "user-creator", d["requester"])
			require.Equal(t, "standard", d["risk"])
			input := map[string]any{"action": action, "id": first, "issued": d["issued"], "receipt": d["receipt"], "code": "000000"}
			phoneReviewPost(t, f, checker, "review", input, 403)
			input["code"] = testReviewCode(t, f, "user-checker")
			input["id"] = second
			phoneReviewPost(t, f, checker, "review", input, 409)
			input["id"] = first
			result := phoneReviewPost(t, f, checker, "review", input, 200)
			want := "approved"
			if action == "reject" {
				want = "rejected"
			}
			require.Equal(t, want, result["status"])
			phoneReviewPost(t, f, checker, "review", input, 409)
			require.Equal(t, want, phoneReviewPost(t, f, checker, "review", map[string]any{"action": "status", "id": first}, 200)["status"])
			inspect["id"] = second
			d = phoneReviewPost(t, f, checker, "review", inspect, 200)
			input["id"] = second
			input["receipt"] = d["receipt"]
			input["issued"] = d["issued"]
			phoneReviewPost(t, f, checker, "review", input, 403)
			require.NoError(t, f.store.Policies().Delete(t.Context(), "policy-1"))
			phoneReviewPost(t, f, checker, "review", input, 409)
		})
	}
}

func TestMobileDecisionTwoReviewersRace(t *testing.T) {
	f, creator, checker := phoneReviewFixture(t)
	other := taskGrantTestToken(t, f, rbac.DefaultTenantID, "other-checker", []string{rbac.PermissionStrategyManage, rbac.PermissionQueryExecute})
	id := phonePending(t, f, creator, "OPS-76")
	ready := make(chan struct{})
	results := make(chan int, 2)
	for _, actor := range []struct{ token, name, action string }{{checker, "user-checker", "approve"}, {other, "user-other-checker", "reject"}} {
		d := phoneReviewPost(t, f, actor.token, "review", map[string]any{"action": "inspect", "id": id}, 200)
		body, err := json.Marshal(map[string]any{"id": id, "action": actor.action, "code": testReviewCode(t, f, actor.name), "issued": d["issued"], "receipt": d["receipt"]})
		require.NoError(t, err)
		go func(token, b string) {
			<-ready
			code, _ := f.request("POST", "/api/v1/mobile/review", token, b)
			results <- code
		}(actor.token, string(body))
	}
	close(ready)
	require.ElementsMatch(t, []int{200, 409}, []int{<-results, <-results})
	result := phoneReviewPost(t, f, checker, "review", map[string]any{"action": "status", "id": id}, 200)
	require.Contains(t, []string{"approved", "rejected"}, result["status"])
}
