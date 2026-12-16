package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestQAGroupedManifest(t *testing.T) {
	example, err := readQARegression(filepath.Join("..", "..", "examples", "qa-regression-grouped.json"))
	if err != nil || len(example.Cases) != 3 || len(example.Cases[0].Groups) == 0 ||
		len(example.Cases[1].Value) == 0 || example.Cases[2].Expect != "session_rejected" {
		t.Fatalf("invalid mixed example: %v", err)
	}
	const rows = `[{"dimension":"east","value":"3.50"}]`
	const spec = `{"dimension_field":"region","value_field":"cost","rows":` + rows + `}`
	const group = `"expect":"result","groups":` + spec
	many := make([]string, qaMaxGroups+1)
	for i := range many {
		many[i] = fmt.Sprintf(`{"dimension":%d,"value":0}`, i)
	}
	cases := []struct {
		name, expectation string
		valid             bool
	}{
		{"valid", group, true},
		{"scalar", `"expect":"result","value":null`, true},
		{"limit", strings.Replace(group, rows, "["+strings.Join(many[:qaMaxGroups], ",")+"]", 1), true},
		{"over-limit", strings.Replace(group, rows, "["+strings.Join(many, ",")+"]", 1), false},
		{"empty", strings.Replace(group, rows, "[]", 1), false},
		{"null", `"expect":"result","groups":null`, false},
		{"both", group + `,"value":null`, false},
		{"rejected", `"expect":"controlled_query_rejected","groups":` + spec, false},
		{"unknown", strings.Replace(group, `"rows"`, `"extra":true,"rows"`, 1), false},
		{"same-fields", strings.Replace(group, `"region"`, `"cost"`, 1), false},
		{"blank-field", strings.Replace(group, `"region"`, `" "`, 1), false},
		{"missing", strings.Replace(group, rows, `[{"dimension":"east"}]`, 1), false},
		{"extra", strings.Replace(group, rows, `[{"dimension":"east","value":0,"more":1}]`, 1), false},
		{"nested", strings.Replace(group, rows, `[{"dimension":"east","value":[]}]`, 1), false},
		{"oversize", strings.Replace(group, "east", strings.Repeat("a", 255), 1), false},
		{"large-exponent", strings.Replace(group, `"3.50"`, "1e999999999", 1), false},
		{"duplicate-field", strings.Replace(group, rows, `[{"dimension":"east","value":1,"value":2}]`, 1), false},
		{"duplicate-group", strings.Replace(group, rows, `[{"dimension":1,"value":1},{"dimension":1.0,"value":2}]`, 1), false},
	}
	path := filepath.Join(t.TempDir(), "manifest.json")
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			manifest := `{"schema":2,"workspace":"2","datasource":"7","models":{"baseline":"31","candidate":"32"},
                "cases":[{"name":"grouped","user":"3","token_slot":"MEMBER","question":"synthetic",` + tc.expectation + `}]}`
			if err := os.WriteFile(path, []byte(manifest), 0600); err != nil {
				t.Fatal(err)
			}
			_, err := readQARegression(path)
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v error=%v", tc.valid, err)
			}
		})
	}
}

func TestQAGroupedComparison(t *testing.T) {
	expected, ok := readQAGroups(json.RawMessage(`{
        "dimension_field":"region","value_field":"cost","rows":[
            {"dimension":null,"value":true},
            {"dimension":1,"value":9007199254740993.12345678901234567890},
            {"dimension":"1","value":"3.50"}
        ]}`))
	if !ok {
		t.Fatal("valid typed groups rejected")
	}
	const first = `{"region":"1","cost":"3.50"}`
	const second = `{"region":1.00,"cost":9007199254740993.1234567890123456789}`
	const last = `{"region":null,"cost":true}`
	const rows = `[` + first + `,` + second + `,` + last + `]`
	for _, tc := range []struct{ name, data, issue string }{
		{"reordered", rows, ""},
		{"equivalent-exponent", strings.Replace(rows, "1.00", "10e-1", 1), ""},
		{"different-final-digit", strings.Replace(rows, "7890123456789", "7890123456788", 1), "value"},
		{"string-scale", strings.Replace(rows, "3.50", "3.5", 1), "value"},
		{"type-change", strings.Replace(rows, `"3.50"`, "3.50", 1), "value"},
		{"duplicate", strings.Replace(rows, first, second, 1), "duplicate"},
		{"missing", `[` + first + `,` + last + `]`, "count"},
		{"no-rows", "[]", "count"},
		{"extra", strings.Replace(rows, "]", `,{"region":2,"cost":true}]`, 1), "count"},
		{"substituted-group", strings.Replace(rows, "null", `"null"`, 1), "dimension"},
		{"wrong-key", strings.Replace(rows, "region", "other", 1), "shape"},
		{"extra-key", strings.Replace(rows, "true", `true,"extra":null`, 1), "shape"},
		{"invalid-value", strings.Replace(rows, "true", "{}", 1), "shape"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var observed []qaRegressionRow
			if err := json.Unmarshal([]byte(tc.data), &observed); err != nil {
				t.Fatal(err)
			}
			if got := expected.compare([]string{"cost", "region"}, observed); got != tc.issue {
				t.Fatalf("mismatch category = %q, want %q", got, tc.issue)
			}
			for _, fields := range [][]string{{"region", "other"}, {"region", "region"}, {"region"}, {"region", "cost", "other"}} {
				if expected.compare(fields, observed) != "shape" {
					t.Error("unexpected field list accepted")
				}
			}
		})
	}
}

func TestQAGroupedCommandVerifiesCompleteAuditedReplies(t *testing.T) {
	const manifest = `{"schema":1,"workspace":"2","datasource":"7","cases":[
        {"name":"grouped","user":"3","token_slot":"MEMBER","question":"hidden question",
         "metric":"16","metric_version":2,"expect":"result",
         "groups":{"dimension_field":"dimension","value_field":"value",
         "rows":[{"dimension":"hidden region","value":"908765.43"}]}},
        {"name":"denied","user":"3","token_slot":"MEMBER","question":"hidden blocked",
         "expect":"controlled_query_rejected"}
    ]}`
	const complete = `{"finish":true,"chat_id":"12","datasource":"7","sql":"hidden statement",
        "metric":{"id":"16","version":2},"data":{"audit_id":31,"truncated":false,
        "fields":["dimension","value"],"data":[{"dimension":"hidden region","value":"908765.43"}]}}`
	path := filepath.Join(t.TempDir(), "manifest.json")
	if err := os.WriteFile(path, []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(qaRegressionEnv+"FIXTURE", "hidden-fixture")
	t.Setenv(qaRegressionEnv+"MEMBER", "hidden-member")
	for _, tc := range []struct {
		name, response, outcome, issue string
		verified                       bool
	}{
		{"ok", complete, "result", "", true},
		{"wrong-value", strings.Replace(complete, "908765.43", "908765.44", 1), "result", "value", false},
		{"truncated", strings.Replace(complete, "false", "true", 1), "invalid_response", "", false},
		{"unspecified", strings.Replace(complete, `"truncated":false,`, "", 1), "invalid_response", "", false},
		{"unaudited", strings.Replace(complete, "31", "0", 1), "invalid_response", "", false},
		{"wrong-version", strings.Replace(complete, `"version":2`, `"version":1`, 1), "invalid_response", "", false},
		{"duplicate-cell", strings.Replace(complete, `"value":"908765.43"`, `"value":0,"value":"908765.43"`, 1), "invalid_response", "", false},
		{"rejected", "", "controlled_query_rejected", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var cleanups atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				var reply string
				switch r.Method + " " + r.URL.Path {
				case "GET /healthz":
					fmt.Fprint(w, `{"status":"ok","version":"v6.19.0","service":"chatbi"}`)
					return
				case "GET /api/v1/datasource/list":
					reply = `[{"id":"7","oid":"2","type":"pg","name":"AgentSQL QA Fixture Groups"}]`
				case "GET /api/v1/user/info":
					reply = `{"id":"3","oid":"2"}`
				case "POST /api/v1/chat/start":
					reply = `{"id":"12","datasource":"7"}`
				case "POST /api/v1/agentsql/metrics/16/ask":
					var input struct {
						Version int `json:"version"`
					}
					if json.NewDecoder(r.Body).Decode(&input) != nil || input.Version != 2 {
						t.Error("missing metric version")
					}
					reply = tc.response
				case "POST /api/v1/agentsql/chat/ask":
					// Exercise a separate, explicitly expected rejection.
				case "DELETE /api/v1/chat/12":
					cleanups.Add(1)
					reply = `"deleted"`
				default:
					http.NotFound(w, r)
					return
				}
				if reply == "" {
					http.Error(w, "hidden rejection", http.StatusForbidden)
					return
				}
				fmt.Fprintf(w, `{"code":0,"data":%s}`, reply)
			}))
			defer server.Close()
			command := newDoctorQARegressionCommand()
			command.SilenceErrors, command.SilenceUsage = true, true
			command.SetArgs([]string{"--isolated-fixture", "--manifest", path, "--chatbi-url", server.URL, "--expected-version", "v6.19.0"})
			var output bytes.Buffer
			command.SetOut(&output)
			err := command.Execute()
			var report qaRegressionReport
			if (err == nil) != tc.verified || json.Unmarshal(output.Bytes(), &report) != nil ||
				(report.Status == "verified") != tc.verified || len(report.Cases) != 2 || cleanups.Load() != 2 {
				t.Fatalf("unexpected command result or cleanup: %v", err)
			}
			grouped, denied := report.Cases[0], report.Cases[1]
			if grouped.Outcome != tc.outcome || grouped.GroupMismatch != tc.issue || grouped.Match != tc.verified ||
				(grouped.AuditID == 31) != tc.verified || !denied.Match || denied.Outcome != "controlled_query_rejected" {
				t.Fatal("wrong grouped or denial result")
			}
			for _, secret := range []string{"hidden", "908765", "statement", "rejection"} {
				if strings.Contains(output.String(), secret) {
					t.Fatal("report exposed fixture input, credentials or query output")
				}
			}
		})
	}
}
