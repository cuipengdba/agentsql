package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestQARegressionUsesLiveIdentityAndRedactsReport(t *testing.T) {
	asks, cleanups := 0, 0
	write := func(w http.ResponseWriter, value any) {
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": value})
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		token := r.Header.Get("X-SQLBOT-TOKEN")
		switch r.Method + " " + r.URL.Path {
		case "GET /healthz":
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok", "version": "v5.15.0", "service": "chatbi"})
		case "GET /api/v1/datasource/list":
			if token != "Bearer fixture-secret" {
				t.Error("fixture verification used a case token")
			}
			write(w, []map[string]string{{"id": "7", "oid": "2", "type": "pg", "name": "AgentSQL QA Fixture Tests"}})
		case "GET /api/v1/user/info":
			if token == "Bearer revoked-secret" {
				http.Error(w, "private", http.StatusUnauthorized)
				return
			}
			user := "3"
			if token == "Bearer foreign-secret" {
				user = "91"
			}
			write(w, map[string]string{"id": user, "oid": "2"})
		case "POST /api/v1/chat/start":
			write(w, map[string]string{"id": "12", "datasource": "7"})
		case "POST /api/v1/agentsql/chat/ask":
			asks++
			if token == "Bearer model-secret" {
				http.Error(w, "private provider failure", http.StatusBadGateway)
				return
			}
			write(w, map[string]any{"finish": true, "chat_id": "12", "datasource": "7", "sql": "private statement",
				"data": map[string]any{"fields": []string{"result"}, "data": []map[string]string{{"result": "116"}}, "audit_id": 31}})
		case "POST /api/v1/agentsql/metrics/16/ask":
			asks++
			http.Error(w, "private changed version", http.StatusConflict)
		case "DELETE /api/v1/chat/12":
			cleanups++
			write(w, "12")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	base, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	api := qaRegressionAPI{client: server.Client(), base: *base}
	manifest := qaRegressionManifest{Schema: 1, Workspace: "2", Datasource: "7", Cases: []qaRegressionCase{
		{Name: "allowed", User: "3", Token: "ALLOWED", Expect: "result", Question: "private question", Value: json.RawMessage(`"116"`)},
		{Name: "model-failure", User: "3", Token: "MODEL", Expect: "controlled_query_rejected", Question: "private question"},
		{Name: "old-metric", User: "3", Token: "ALLOWED", Expect: "version_conflict", Metric: "16", Version: 1, Question: "private question"},
		{Name: "revoked", User: "3", Token: "REVOKED", Expect: "session_rejected", Question: "private question"},
		{Name: "foreign", User: "3", Token: "FOREIGN", Expect: "result", Question: "private question", Value: json.RawMessage(`"116"`)},
	}}
	report := api.run(context.Background(), manifest, map[string]string{
		"FIXTURE": "fixture-secret", "ALLOWED": "allowed-secret", "MODEL": "model-secret", "REVOKED": "revoked-secret", "FOREIGN": "foreign-secret",
	}, "v5.15.0")
	if asks != 3 || cleanups != 3 || report.Status != "mismatch" || len(report.Cases) != 5 {
		t.Fatalf("asks=%d cleanups=%d report=%+v", asks, cleanups, report)
	}
	if !report.Cases[0].Match || report.Cases[0].AuditID != 31 || report.Cases[1].Match || report.Cases[1].Outcome != "model_error" ||
		!report.Cases[2].Match || !report.Cases[3].Match || report.Cases[4].Outcome != "identity_mismatch" {
		t.Fatalf("unexpected classifications: %+v", report.Cases)
	}
	reportJSON, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"private", "secret", "116"} {
		if strings.Contains(string(reportJSON), raw) {
			t.Fatal("report disclosed fixture input, result or credential")
		}
	}
}
