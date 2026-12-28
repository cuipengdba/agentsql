package chatbi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type testFileProbe struct {
	*fakeGateway
	online, allowed bool
}

func (g *testFileProbe) fileGatewayReady(context.Context) bool { return g.online }
func (g *testFileProbe) fileProvisionerReady(_ context.Context, _ Principal, b Binding) bool {
	return g.allowed && b.BindingID == "binding"
}

func TestFileLibraryFirstRunAndRevocation(t *testing.T) {
	ctx := context.Background()
	svc, p, g, _, token := serviceFixture(t)
	probe := &testFileProbe{fakeGateway: g}
	svc.Gateway = probe
	h, err := NewHandler(svc, "test")
	require.NoError(t, err)
	send := func(path, body string, status int) string {
		method := "POST"
		if body == "" {
			method = "GET"
		}
		r := httptest.NewRequest(method, "/api/v1/agentsql/files/"+path, strings.NewReader(body))
		r.Header.Set("X-SQLBOT-TOKEN", "Bearer "+token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		require.Equal(t, status, w.Code, w.Body.String())
		return w.Body.String()
	}
	inspect := func(status int) string {
		return deviceRequest(t, h, token, "GET", "agentsql/preflight/files", "", status)
	}
	inspect(404)
	setup := `{"mode":"personal"}`
	require.Contains(t, send("setup", "", 200), `"admin":false`)
	send("setup", setup, 403)
	user, rev, err := svc.Store.User(ctx, p.User.ID)
	require.NoError(t, err)
	user.Admin = true
	require.NoError(t, svc.Store.put(ctx, userKey(user.ID), user, rev))
	p, err = svc.Identity.Verify(ctx, token)
	require.NoError(t, err)
	require.Contains(t, send("setup", "", 200), `"gateway":false`)
	require.Contains(t, inspect(200), `"gateway":"offline"`)
	send("setup", setup, 403)
	probe.online = true
	send("setup", `{"mode":"managed","datasource":"10"}`, 422)
	require.Contains(t, send("setup", setup, 200), `"ready":true`)
	send("setup", setup, 200)
	require.Contains(t, inspect(200), `"model":"skip"`)
	require.Contains(t, inspect(200), `"mode":"personal"`)
	stage := fileStage{FilePath: "agentsql-file-123.csv", Original: "report.csv", Data: []byte("region,amount\neast,10.10\nwest,20\n"), Expires: time.Now().Add(time.Hour)}
	sheets, err := parseFileImport(stage.Original, stage.Data)
	require.NoError(t, err)
	require.NoError(t, svc.saveFileStage(ctx, p, stage, sheets))
	request := `{"name":"交易","filePath":"agentsql-file-123.csv","sheets":[{"sheetName":"Sheet1","fields":[{"fieldName":"region","fieldType":"string"},{"fieldName":"amount","fieldType":"int"}]}]}`
	send("save", request, 422) // fractional amount cannot be labeled as an integer
	request = strings.Replace(request, "int", "float", 1)
	send("save", strings.Replace(request, "region", "unknown", 1), 422)
	_, err = svc.Store.db.ExecContext(ctx, `CREATE TRIGGER reject_file_audit BEFORE INSERT ON chatbi_objects WHEN NEW.kind='management-audit' BEGIN SELECT RAISE(ABORT,'audit offline'); END`)
	require.NoError(t, err)
	send("save", request, 503)
	require.NotContains(t, send("setup", "", 200), "交易")
	_, err = svc.Store.db.ExecContext(ctx, "DROP TRIGGER reject_file_audit")
	require.NoError(t, err)
	var saved struct {
		Data personalFileCard `json:"data"`
	}
	require.NoError(t, json.Unmarshal([]byte(send("save", request, 200)), &saved))
	require.True(t, saved.Data.ID.Valid())
	_, err = svc.Store.get(ctx, fileStageKey(p), &fileStage{})
	require.ErrorIs(t, err, ErrNotFound)
	send("save", request, 409)
	probe.allowed = true
	send("setup", `{"mode":"managed","datasource":"10"}`, 409)
	id := string(saved.Data.ID)
	ask := `{"id":"` + id + `","sheet":"Sheet1","question":"总计多少条数据"}`
	a := send("ask", ask, 200)
	require.Contains(t, a, `"audit_id"`)
	require.Contains(t, a, `"2"`)
	send("ask", strings.Replace(ask, "总计多少条数据", "select * from customers", 1), 422)
	send("ask", strings.Replace(ask, id, "999999", 1), 404)
	other := p
	other.User.ID = "2"
	_, err = svc.Store.get(ctx, personalKey(other, saved.Data.ID), &[]personalSheetData{})
	require.ErrorIs(t, err, ErrNotFound)
	probe.online = false
	require.NotContains(t, send("setup", "", 200), "交易")
	send("ask", ask, 403)
	probe.online = true
	svc.ManagedFileDatasource = "10"
	require.NotContains(t, send("setup", "", 200), "交易")
	send("ask", ask, 403)
	svc.ManagedFileDatasource = ""
	var guard = enterpriseKeyFor(p.Workspace, "enterprise-lock")
	require.NoError(t, svc.Store.put(ctx, guard, enterpriseLock{Revision: 1}, 0))
	send("ask", ask, 403)
	require.NoError(t, svc.Store.delete(ctx, guard, 1))
	lib, old, err := svc.Store.library(ctx, p)
	require.NoError(t, err)
	send("delete", `{"id":"`+id+`"}`, 200)
	_, err = svc.Store.applyFileChange(ctx, p, old, lib, fileChange{action: "personal-file.ask", file: saved.Data.ID})
	require.ErrorIs(t, err, ErrConflict)
	send("ask", ask, 404)
	require.Contains(t, send("setup", `{"mode":"managed","datasource":"10"}`, 200), `"provisioner":true`)
	require.Equal(t, ID("10"), svc.managedFileID(ctx, p))
	require.Contains(t, inspect(200), `"managed":"ok"`)
	probe.allowed = false
	require.Contains(t, inspect(200), `"managed":"offline"`)
	svc.ManagedFileDatasource = "111"
	require.Contains(t, inspect(200), `"source":"unbound"`)
	svc.ManagedFileDatasource = ""
	require.Contains(t, send("setup", "", 200), `"ready":false`)
	send("setup", setup, 409)
}

func TestFileProbesRejectRedirectsAndRequireDelegatedPreflight(t *testing.T) {
	good := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/readyz":
			if r.Header.Get("Authorization") != "" {
				t.Error("unexpected credential")
			}
			if !good {
				http.Redirect(w, r, "/ok", 302)
				return
			}
			fallthrough
		case "/ok":
			_, _ = w.Write([]byte(`{"status":"ready"}`))
		case "/api/v1/integrations/sqlbot/resolve":
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"binding_id": "binding", "revision": 1, "agent_id": "agent", "datasource_id": "read", "schema": "agentsql_files", "dialect": "pg", "user_token": "SQB1.test", "expires_at": time.Now().Add(time.Hour)}})
		case "/api/v1/integrations/sqlbot/managed-files/check":
			if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer agent" || r.Header.Get("X-AgentSQL-User-Authorization") != "Bearer SQB1.test" {
				w.WriteHeader(403)
				return
			}
			_, _ = w.Write([]byte(`{"code":0,"data":{"ready":true}}`))
		default:
			t.Error("unexpected route")
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	gateway := &ControlledGateway{Endpoint: server.URL + "/mcp", AllowHTTP: true}
	ctx := context.Background()
	require.False(t, gateway.fileGatewayReady(ctx))
	good = true
	require.True(t, gateway.fileGatewayReady(ctx))
	p := Principal{User: User{ID: "1"}, Workspace: "1"}
	b := Binding{User: "1", Workspace: "1", Datasource: "10", Name: "demo", ConnectorToken: "fixture", Dialect: "pg", AgentKey: "agent", BindingID: "binding"}
	require.True(t, gateway.fileProvisionerReady(ctx, p, b))
	b.AgentKey = "disabled"
	require.False(t, gateway.fileProvisionerReady(ctx, p, b))
}
