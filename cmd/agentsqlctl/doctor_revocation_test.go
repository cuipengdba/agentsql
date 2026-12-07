package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDoctorRevocationRequiresScopedAuditsAndAuthenticatedRejection(t *testing.T) {
	for _, test := range []struct {
		name  string
		fault string
		stage string
	}{
		{name: "verified"},
		{name: "wrong workspace", fault: "workspace", stage: "baseline_scope"},
		{name: "missing audit", fault: "audit", stage: "baseline_probe_or_audit"},
		{name: "unavailable node", fault: "unavailable", stage: "old_sessions"},
		{name: "grant readable after restoration", fault: "grant", stage: "restored_scope_or_audit"},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := revocationTestGateway{fault: test.fault, sessions: make(map[string]string)}
			one := httptest.NewServer(fixture.serve("a"))
			defer one.Close()
			two := httptest.NewServer(fixture.serve("b"))
			defer two.Close()
			bases, err := doctorLiveOrigins([]string{one.URL, two.URL}, "revocation")
			require.NoError(t, err)
			report := checkRevocation(context.Background(), one.Client(), bases, revocationSelection{
				workspace: "fixture", agent: "probe-agent", datasource: "probe-db", grant: "probe-grant", release: "v5.13.0",
			}, revocationTokens{agent: "agent-token", grant: "grant-token", audit: "audit-token"}, fixture.advance)
			require.Equal(t, test.stage, report.FailedCheck)
			if test.stage != "" {
				require.Equal(t, "blocked", report.Status)
				return
			}
			require.Equal(t, "verified", report.Status)
			require.Equal(t, int64(90), report.RevocationAuditID)
			for _, node := range report.Nodes {
				require.True(t, node.AgentDenied && node.GrantDenied && node.GrantStayed)
				require.NotZero(t, node.AgentRestored)
			}
			snapshot, err := json.Marshal(report)
			require.NoError(t, err)
			for _, value := range []string{one.URL, two.URL, revocationSQL, revocationMarker, "agent-token", "grant-token", "probe-agent", "probe-grant"} {
				require.NotContains(t, string(snapshot), value)
			}
		})
	}
}

type revocationTestGateway struct {
	mu       sync.Mutex
	phase    string
	fault    string
	used     int
	seq      int
	sessions map[string]string
	audit    []revocationAudit
}

func (fixture *revocationTestGateway) advance(phase, _ string) bool {
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	fixture.phase = phase
	return true
}

func (fixture *revocationTestGateway) serve(node string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		fixture.mu.Lock()
		defer fixture.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/mcp" {
			fixture.serveMCP(node, w, r)
			return
		}
		switch r.URL.Path {
		case "/healthz":
			fmt.Fprint(w, `{"status":"ok","version":"v5.13.0"}`)
		case "/api/v1/auth/me":
			workspace := "fixture"
			if node == "b" && fixture.fault == "workspace" {
				workspace = "unrelated"
			}
			fmt.Fprintf(w, `{"data":{"tenant_id":%q}}`, workspace)
		case "/api/v1/agents/probe-agent":
			status := "active"
			if fixture.phase == "revoked" {
				status = "disabled"
			}
			fmt.Fprintf(w, `{"data":{"id":"probe-agent","level":"readonly","status":%q}}`, status)
		case "/api/v1/datasources/probe-db":
			fmt.Fprint(w, `{"data":{"id":"probe-db","db_type":"postgres"}}`)
		case "/api/v1/task-read-grants/probe-grant":
			revoked := "null"
			if fixture.phase != "" {
				revoked = `"2026-12-07T01:00:00Z"`
			}
			fmt.Fprintf(w, `{"data":{"id":"probe-grant","tenant_id":"fixture","agent_id":"probe-agent","datasource_id":"probe-db","issuer_user_id":"requester","max_uses":5,"used_count":%d,"expires_at":"2099-01-01T00:00:00Z","revoked_at":%s}}`, fixture.used, revoked)
		case "/api/v1/audit":
			if r.URL.Query().Get("action") == "task_read_grant_revoke" && fixture.phase != "" {
				fmt.Fprint(w, `{"data":{"list":[{"id":90,"agent_id":"probe-agent","datasource_id":"probe-db","action":"task_read_grant_revoke","decision":"allow","actor_type":"user","actor_id":"reviewer","details_json":"{\"grant_id\":\"probe-grant\",\"issuer_user_id\":\"requester\"}"}]}}`)
				return
			}
			logs := fixture.audit
			if node == "b" && fixture.fault == "audit" {
				logs = nil
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"list": logs}})
		default:
			http.NotFound(w, r)
		}
	}
}

func (fixture *revocationTestGateway) serveMCP(node string, w http.ResponseWriter, r *http.Request) {
	key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if fixture.phase == "revoked" && node == "b" && fixture.fault == "unavailable" {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if fixture.phase == "revoked" || (fixture.phase == "restored" && key == "grant-token" && fixture.fault != "grant") {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if r.Method == http.MethodDelete {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var frame struct {
		ID     int    `json:"id"`
		Method string `json:"method"`
		Params struct {
			Arguments map[string]string `json:"arguments"`
		} `json:"params"`
	}
	if json.NewDecoder(r.Body).Decode(&frame) != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	session := r.Header.Get("Mcp-Session-Id")
	if frame.Method == "initialize" {
		fixture.seq++
		session = fmt.Sprintf("session-%s-%d", node, fixture.seq)
		fixture.sessions[session] = key
		w.Header().Set("Mcp-Session-Id", session)
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"protocolVersion":"2025-06-18"}}`, frame.ID)
		return
	}
	if fixture.sessions[session] != key {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if frame.Method == "notifications/initialized" {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if frame.Params.Arguments["sql"] != revocationSQL || frame.Params.Arguments["datasource_id"] != "probe-db" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	audit := revocationAudit{ID: int64(len(fixture.audit) + 1), Agent: "probe-agent", Datasource: "probe-db", Tool: "query", Decision: "allow"}
	if key == "grant-token" {
		fixture.used++
		audit.Details = `{"task_grant_id":"probe-grant","task_grant_issuer_id":"requester"}`
	}
	fixture.audit = append(fixture.audit, audit)
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprintf(w, "data:"+`{"jsonrpc":"2.0","id":%d,"result":{"structuredContent":{"decision":"allow","data":{"audit_id":%d,"result":{"Columns":["marker"],"Rows":[[%q]],"RowCount":1}}}}}`+"\n\n", frame.ID, audit.ID, revocationMarker)
}
