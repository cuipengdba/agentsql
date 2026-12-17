package chatbi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
)

type mobileRegionModel struct{}

const regionSQL = "SELECT region, amount FROM public.sales LIMIT 10"

func (mobileRegionModel) Generate(context.Context, ModelConfig, string, string, []Column) (SQLGeneration, error) {
	return SQLGeneration{SQL: regionSQL}, nil
}

// This fixture substitutes the remote MCP service, not the ChatBI client.
// A transaction-local projection in a disposable PostgreSQL instance makes
// the authenticated resolver identity observable in the actual query result.
func TestMobileSharedViewerPostgres(t *testing.T) {
	if os.Getenv("AGENTSQL_MOBILE_TEST_POSTGRES") != "isolated" {
		t.Skip("requires isolated PostgreSQL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	conn, err := pgx.Connect(ctx, "host=127.0.0.1 dbname=postgres user=postgres sslmode=disable")
	require.NoError(t, err)
	defer conn.Close(context.Background())
	tx, err := conn.Begin(ctx)
	require.NoError(t, err)
	defer tx.Rollback(context.Background())
	_, err = tx.Exec(ctx, `CREATE VIEW public.sales AS SELECT region,amount FROM (VALUES ('1','owner',99),('2','east',10),('3','south',20)) v(uid,region,amount) WHERE uid=current_setting('fixture.viewer',true)`)
	require.NoError(t, err)
	s, p, _, _, ownerToken := serviceFixture(t)
	s.Model = mobileRegionModel{}
	var queries atomic.Int32
	var revoked atomic.Bool
	var onQuery func()
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/integrations/sqlbot/resolve" {
			var input map[string]string
			if json.NewDecoder(r.Body).Decode(&input) != nil || input["workspace_id"] != "1" {
				http.Error(w, "identity", 403)
				return
			}
			id := input["sqlbot_user_id"]
			if r.Header.Get("Authorization") != "Bearer fixture-connector-"+id {
				http.Error(w, "credential", 403)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": resolvedBinding{ID: input["binding_id"], Revision: 1, Agent: "a" + id, Datasource: "sales", Schema: "public", Dialect: "pg", Token: "SQB1.synthetic-" + id, Expires: time.Now().Add(time.Minute)}})
			return
		}
		uid := strings.TrimPrefix(r.Header.Get("X-AgentSQL-User-Authorization"), "Bearer SQB1.synthetic-")
		if (uid != "1" && uid != "2" && uid != "3") || r.Header.Get("Authorization") != "Bearer fixture-agent-"+uid {
			http.Error(w, "viewer", 403)
			return
		}
		srv := mcp.NewServer(&mcp.Implementation{Name: "scoped", Version: "1"}, nil)
		result := func(data any) (*mcp.CallToolResult, error) {
			body, _ := json.Marshal(map[string]any{"decision": "allow", "data": data})
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
		}
		srv.AddTool(&mcp.Tool{Name: "list_schema", InputSchema: map[string]any{"type": "object"}}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return result([]Column{{"public", "sales", "region", "text"}, {"public", "sales", "amount", "integer"}})
		})
		srv.AddTool(&mcp.Tool{Name: "query", InputSchema: map[string]any{"type": "object"}}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var input map[string]string
			shared, _ := sharedDashboardProjection(regionSQL)
			if json.Unmarshal(req.Params.Arguments, &input) != nil || input["datasource_id"] != "sales" || (uid == "1" && input["sql"] != regionSQL) || (uid != "1" && input["sql"] != shared) {
				return nil, ErrGateway
			}
			if _, err := tx.Exec(ctx, "SELECT set_config('fixture.viewer',$1,true)", uid); err != nil {
				return nil, err
			}
			var region string
			var amount int
			if err := tx.QueryRow(ctx, input["sql"]).Scan(&region, &amount); err != nil {
				return nil, err
			}
			audit := queries.Add(1)
			if revoked.CompareAndSwap(true, false) {
				onQuery()
			}
			return result(map[string]any{"audit_id": audit, "result": map[string]any{"Columns": []string{"region", "amount"}, "Rows": [][]string{{region, fmt.Sprint(amount)}}}})
		})
		mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true}).ServeHTTP(w, r)
	}))
	defer endpoint.Close()
	s.Gateway = &ControlledGateway{Endpoint: endpoint.URL + "/mcp"}
	tokens := map[string]string{"1": ownerToken}
	for _, uid := range []string{"1", "2", "3", "4"} {
		actor := p
		revision := int64(1)
		if uid != "1" {
			revision = 0
			name := "member" + uid
			require.NoError(t, s.Store.CreateUser(ctx, testUser(t, uid, name)))
			_, tokens[uid], err = s.Identity.Login(ctx, name, "Synthetic-password-1")
			require.NoError(t, err)
			actor, err = s.Identity.Verify(ctx, tokens[uid])
			require.NoError(t, err)
		}
		b := Binding{Datasource: "10", Workspace: "1", User: ID(uid), Name: "fixture", Dialect: "pg", BindingID: "binding-" + uid, ConnectorToken: "fixture-connector-" + uid, AgentKey: "fixture-agent-" + uid}
		require.NoError(t, s.Store.put(ctx, bindingKey(actor, "10"), b, revision))
	}
	chat, err := s.Start(ctx, p, "10", "area", 0)
	require.NoError(t, err)
	rec, err := s.Ask(ctx, p, chat.ID, "regional sales", func(ctx context.Context) error { return s.live(ctx, p) }, nil)
	require.NoError(t, err)
	d, err := s.SaveDashboard(ctx, p, Dashboard{Name: "Regional", Cards: []DashboardCard{{ID: "12", Title: "Current sales", Kind: "bar", ChartSelection: &DashboardChartSelection{Dimension: "region", Measures: []string{"amount"}}, RecordID: rec.ID}}})
	require.NoError(t, err)
	h, err := NewHandler(s, "test")
	require.NoError(t, err)
	share := "agentsql/dashboards/" + d.ID + "/share"
	deviceRequest(t, h, ownerToken, "PUT", share, `{"viewers":["2","3"],"revision":0}`, 200)
	path := "agentsql/mobile/shared-screens/" + d.ID
	before := queries.Load()
	deviceRequest(t, h, tokens["4"], "GET", path, "", 404)
	deviceRequest(t, h, "", "GET", path, "", 401)
	east, err := s.Identity.Verify(ctx, tokens["2"])
	require.NoError(t, err)
	other := east
	other.Workspace = "9"
	_, err = s.SharedDashboard(ctx, other, d.ID)
	require.Error(t, err)
	require.Equal(t, before, queries.Load())
	for _, test := range []struct{ uid, allow, deny string }{{"2", "east", "south"}, {"3", "south", "east"}} {
		raw := deviceRequest(t, h, tokens[test.uid], "GET", path, "", 200)
		require.Contains(t, raw, test.allow)
		for _, key := range []string{test.deny, "owner", "SELECT", "record_id", "chart_selection", "fixture-agent"} {
			require.NotContains(t, raw, key)
		}
	}
	require.Equal(t, before+2, queries.Load())
	south, revision, err := s.Store.User(ctx, "3")
	require.NoError(t, err)
	south.Status = 0
	require.NoError(t, s.Store.put(ctx, userKey(south.ID), south, revision))
	deviceRequest(t, h, tokens["3"], "GET", path, "", 401)
	require.Equal(t, before+2, queries.Load())
	onQuery = func() {
		if e := s.Store.delete(ctx, dashboardShareKey(p, d.ID), 1); e != nil {
			t.Error(e)
		}
	}
	revoked.Store(true)
	body := deviceRequest(t, h, tokens["2"], "GET", path, "", 404)
	require.NotContains(t, body, "east")
	deviceRequest(t, h, tokens["2"], "GET", path, "", 404)
	require.Equal(t, before+3, queries.Load())
}
