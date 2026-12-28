package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cuipengdba/agentsql/internal/accessreport"
)

func TestDoctorAccessReport(t *testing.T) {
	dir := t.TempDir()
	write := func(name, data string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	var plan, events []accessreport.Record
	for _, channel := range []string{"qa", "mcp", "bi"} {
		for _, phase := range []string{"query", "restricted", "revoked"} {
			r := accessreport.Record{Case: 1, Channel: channel, Phase: phase, Outcome: "deny"}
			plan = append(plan, r)
			r.At = time.Unix(1900000000, 0).UTC()
			events = append(events, r)
		}
	}
	encode := func(rows []accessreport.Record) string {
		t.Helper()
		data, err := json.Marshal(map[string]any{"database": "mysql", "records": rows})
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	spec, actual := encode(plan), encode(events)
	execute := func(left, right string) (string, error) {
		cmd := newDoctorAccessReportCommand()
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		var b bytes.Buffer
		cmd.SetOut(&b)
		cmd.SetArgs([]string{"--plan", write("plan.json", left), "--observations", write("actual.json", right)})
		err := cmd.Execute()
		return b.String(), err
	}
	out, err := execute(spec, actual)
	var got accessreport.Report
	if err != nil || json.Unmarshal([]byte(out), &got) != nil || !got.Passed || got.Cases != 1 {
		t.Fatal("valid", err)
	}
	events[0].Outcome = "error"
	out, err = execute(spec, encode(events))
	if err == nil || json.Unmarshal([]byte(out), &got) != nil || got.Passed || got.Anomalies != 1 {
		t.Fatal("fault counted as denial", err)
	}
	for _, bad := range []string{
		actual + "{}", strings.Repeat(" ", 1<<20) + actual,
		strings.Replace(actual, "mysql", "postgres", 1),
		strings.Replace(actual, `"records":`, `"database":"mysql","records":`, 1),
		strings.Replace(actual, `"case":`, `"case":1,"case":`, 1),
		strings.Replace(actual, `"case":`, `"Case":`, 1),
		strings.Replace(actual, `"case":`, `"audit_id":null,"case":`, 1),
		strings.Replace(actual, `"case":`, `"sql":"private-example","case":`, 1),
	} {
		out, err = execute(spec, bad)
		if err == nil || out != "" || strings.Contains(err.Error(), "private-example") {
			t.Fatal("invalid input accepted or echoed")
		}
	}
	if out, err = execute(actual, actual); err == nil || out != "" {
		t.Fatal("observations cannot serve as the plan")
	}
}
