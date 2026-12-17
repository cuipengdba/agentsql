package chatbi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestMobileOIDCEnrolledAccountAndLiveGateway(t *testing.T) {
	ctx := context.Background()
	s, _, _, _, _ := serviceFixture(t)
	u := testUser(t, "2", "east")
	require.NoError(t, s.Store.CreateUser(ctx, u))
	_, old, err := s.Identity.Login(ctx, u.Account, "Synthetic-password-1")
	require.NoError(t, err)
	const proof = "opaque-mobile-test"
	code := strings.Repeat("A", 43)
	var revoked, used atomic.Bool
	endpoint := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var args map[string]string
		if json.NewDecoder(r.Body).Decode(&args) != nil || revoked.Load() || args["workspace_id"] != "1" || args["sqlbot_user_id"] != "2" || args["binding_id"] != "trusted" || r.Header.Get("Authorization") != "Bearer synth-connector" {
			w.WriteHeader(403)
			return
		}
		if args["mobile_oidc_proof"] != proof && (args["mobile_oidc_code"] != code || used.Swap(true)) {
			w.WriteHeader(403)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": resolvedBinding{ID: "trusted", Revision: 1, Agent: "a", Datasource: "sales", Schema: "public", Dialect: "pg", Token: "SQB1.synthetic", Expires: time.Now().Add(time.Minute), MobileProof: proof}})
	}))
	defer endpoint.Close()
	gateway := &ControlledGateway{Endpoint: endpoint.URL + "/mcp", Transport: endpoint.Client().Transport}
	s.Identity.mobileGateway = gateway
	s.Gateway = gateway
	s.Identity.mobileAnchors = map[ID]ID{"2": "10"}
	b := Binding{User: "2", Datasource: "10", Workspace: "1", BindingID: "trusted", ConnectorToken: "synth-connector", AgentKey: "synth-agent", Name: "test", Dialect: "pg"}
	p := Principal{User: u, Workspace: "1"}
	require.NoError(t, s.Store.put(ctx, bindingKey(p, "10"), b, 0))
	_, err = s.Identity.Verify(ctx, old)
	require.Error(t, err)
	_, _, err = s.Identity.Login(ctx, u.Account, "Synthetic-password-1")
	require.Error(t, err)
	h, err := NewHandler(s, "v7.10.0")
	require.NoError(t, err)
	body := "{\"username\":\"east\",\"device\":\"android\",\"mobile_oidc_code\":\"" + code + "\"}"
	deviceRequest(t, h, "", "POST", "agentsql/login", strings.Replace(body, "east", "nobody", 1), 400)
	deviceRequest(t, h, "", "POST", "agentsql/login", strings.Replace(body, "android", "browser", 1), 422)
	deviceRequest(t, h, "", "POST", "agentsql/login", strings.Replace(body, "android", "", 1), 400)
	reply := deviceRequest(t, h, "", "POST", "agentsql/login", body, 200)
	var out struct {
		Data struct {
			Access string `json:"access_token"`
			Device string `json:"device_session"`
		}
	}
	require.NoError(t, json.Unmarshal([]byte(reply), &out))
	require.NotEmpty(t, out.Data.Device)
	require.NotContains(t, reply, code)
	require.NotContains(t, reply, "synth-connector")
	deviceRequest(t, h, "", "POST", "agentsql/login", body, 400)
	member, err := s.Identity.Verify(ctx, out.Data.Access)
	require.NoError(t, err)
	require.Equal(t, ID("2"), member.User.ID)
	revoked.Store(true)
	_, err = s.Identity.Verify(ctx, out.Data.Access)
	require.Error(t, err)
	revoked.Store(false)
	s.Identity.mobileAnchors = nil
	_, err = s.Identity.Verify(ctx, out.Data.Access)
	require.Error(t, err)
}
