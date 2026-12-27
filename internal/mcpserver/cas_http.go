package mcpserver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cuipengdba/agentsql/internal/bootstrap"
	"github.com/cuipengdba/agentsql/internal/pipeline"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const casAssertionHeader = "X-AgentSQL-CAS-Assertion"

type casScopeKey struct{}
type casScope struct{ datasource, session string }

// Do not forward an assertion to OAuth, the admin API or static handlers.
// On the ordinary endpoints, the Agent must independently select the bridge.
func casAssertionRouteGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		event := len(r.Header.Values(casSessionEventHeader)) != 0
		if event || r.URL.Path == casSessionEventsPath {
			w.Header().Set("Cache-Control", "no-store")
		}
		if (event && (r.URL.Path != casSessionEventsPath || r.Method != http.MethodPost)) ||
			(len(r.Header.Values(casAssertionHeader)) != 0 && r.URL.Path != "/mcp" && r.URL.Path != modernMCPPath) ||
			(len(r.Header.Values(casExchangeHeader)) != 0 && (r.URL.Path != casExchangePath || r.Method != http.MethodPost)) {
			writeHTTPError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func casBridgeMiddleware(runtime *bootstrap.Runtime, bridges casRoutes, next, ordinary http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		identity, ok := identityFromContext(r.Context())
		if !ok {
			writeHTTPError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		values := r.Header.Values(casAssertionHeader)
		a := identity.agent
		verifier := bridges[a.ID]
		if !runtime.Pipeline.IsCASBridgeAgent(a.ID) && len(values) == 0 {
			ordinary.ServeHTTP(w, r)
			return
		}
		// Reserved Agents cannot use OAuth, SQLBot, a task grant or a
		// locally-issued delegation instead of their application assertion.
		if verifier == nil || next == nil || len(values) != 1 || len(r.Header.Values("Authorization")) != 1 ||
			len(r.Header.Values(humanDelegationHeader)) != 0 || len(r.Header.Values(oauthAgentHeader)) != 0 ||
			len(r.Header.Values("X-AgentSQL-Managed-Preview")) != 0 || r.URL.RawQuery != "" ||
			a.ID != verifier.cfg.AgentID || a.TenantID != verifier.cfg.TenantID || a.Level != "readonly" || a.TaskGrantID != "" {
			writeHTTPError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		token, valid := bearerKey(values[0])
		if !valid || values[0] != "Bearer "+token {
			writeHTTPError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		principal, claims, err := verifier.authenticate(r.Context(), token, a.ID)
		if err != nil {
			casAuthError(w, err)
			return
		}
		employee := claims.EmployeeID
		verifiedAt := time.Now()
		ds := verifier.cfg.DatasourceID
		if !casRPCAllowed(r, ds) {
			writeHTTPError(w, http.StatusForbidden, "forbidden")
			return
		}
		ctx := verifiedHumanContext(r.Context(), verifier, token, a.ID, principal)
		issued := ""
		if verifier.cfg.ExchangeAudience != "" {
			issued = token
		} else if verifier.cfg.KeyRotation != nil {
			runtime.RecordCASKeyUse(a.TenantID, a.ID, ds, claims.nextKey, verifiedAt)
		}
		ctx = withQueryTrace(ctx, w, a.TenantID, a.ID, issued)
		ctx = pipeline.WithMCPBridge(ctx, a.ID, a.TenantID, ds, principal.UserID, employee)
		// A fresh token can continue a session only for the same employee
		// and effective roles. Neither the assertion nor the employee code
		// goes into the session registry.
		binding := []any{ds, employee, principal.RoleIDs}
		if verifier.cfg.SessionEvents != nil {
			// Only the digest is retained. A new source login cannot resume
			// a transport session belonging to a previous sign-in.
			binding = append(binding, claims.SID, claims.AccountEpoch)
		}
		facts, _ := json.Marshal(binding)
		sum := sha256.Sum256(facts)
		ctx = context.WithValue(ctx, casScopeKey{}, casScope{datasource: ds, session: hex.EncodeToString(sum[:])})
		req := r.WithContext(ctx)
		req.Header = r.Header.Clone()
		req.Header.Del(casAssertionHeader)
		next.ServeHTTP(w, req)
	})
}

func casFields(raw []byte, allowed ...string) (map[string]json.RawMessage, bool) {
	fields, duplicate, ok := uniqueJSONObject(raw)
	if !ok || duplicate {
		return nil, false
	}
	for key := range fields {
		if !slices.Contains(allowed, key) {
			return nil, false
		}
	}
	return fields, true
}

// Allow only single-request JSON RPC. Reject event replay and batch or
// ambiguous envelopes before the SDK sees them, even on a live session.
func casRPCAllowed(r *http.Request, ds string) bool {
	if len(r.Header.Values("Last-Event-ID")) != 0 || len(r.Header.Values("Mcp-Session-Id")) > 1 ||
		r.URL.Path == modernMCPPath && len(r.Header.Values("Mcp-Session-Id")) != 0 {
		return false
	}
	if r.Method == http.MethodDelete {
		return r.URL.Path == "/mcp" && r.Header.Get("Mcp-Session-Id") != "" && r.ContentLength == 0
	}
	if r.Method != http.MethodPost || r.Body == nil {
		return false
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxMCPRequestBodyBytes+1))
	_ = r.Body.Close()
	if err != nil || len(raw) > maxMCPRequestBodyBytes || !utf8.Valid(raw) {
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	envelope, ok := casFields(raw, "jsonrpc", "id", "method", "params")
	var method string
	if !ok || json.Unmarshal(envelope["method"], &method) != nil {
		return false
	}
	switch method {
	case "initialize", "notifications/initialized":
		return r.URL.Path == "/mcp"
	case "server/discover":
		return r.URL.Path == modernMCPPath
	case "ping", "tools/list":
		return true
	case "tools/call":
		params, ok := casFields(envelope["params"], "_meta", "name", "arguments")
		var name, target, sql string
		if !ok || json.Unmarshal(params["name"], &name) != nil || name != "query" {
			return false
		}
		args, ok := casFields(params["arguments"], "datasource_id", "sql")
		return ok && json.Unmarshal(args["datasource_id"], &target) == nil && target == ds &&
			json.Unmarshal(args["sql"], &sql) == nil && strings.TrimSpace(sql) != ""
	default:
		return false
	}
}

// Register only query, including on deployments which enable B5. This also
// makes tools/list reflect the actual capabilities of the dedicated Agent.
func registerCASQuery(server *mcp.Server, handlers *toolHandlers) {
	addAgentTool(server, handlers, &mcp.Tool{Name: "query", Description: "在受信应用绑定的数据源上，按当前人员和角色权限执行单条只读查询。"},
		func(ctx context.Context, _ *mcp.CallToolRequest, input sqlInput) (*mcp.CallToolResult, ToolResponse, error) {
			scope, ok := ctx.Value(casScopeKey{}).(casScope)
			if !ok || scope.datasource != input.DatasourceID {
				response := denyToolResponse("查询范围不匹配", "请核对应用授权的数据源")
				return protocolResult(response), response, nil
			}
			response := handlers.query(ctx, input.DatasourceID, input.SQL)
			return protocolResult(response), response, nil
		})
}
