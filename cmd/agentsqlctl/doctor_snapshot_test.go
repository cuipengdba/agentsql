package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDoctorCanaryCaptureAndCompare(t *testing.T) {
	const (
		old    = "v5.11.0"
		next   = "v5.12.0"
		secret = "fixture-raw-probe-must-not-be-archived"
	)
	dir := t.TempDir()
	config := sqliteMigrationCheckConfig(t, filepath.Join(dir, "metadata.db"))
	require.Zero(t, run([]string{"migrate", "--config", config}, io.Discard, io.Discard))
	key := strings.Repeat("ab", 32)
	t.Setenv("AGENTSQL_DOCTOR_SNAPSHOT_KEY", key)

	var upgraded, changedBudget, unavailable atomic.Bool
	newGateway := func(canary bool) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if canary && unavailable.Load() {
				http.Error(w, secret, http.StatusServiceUnavailable)
				return
			}
			if r.URL.Path == "/healthz" {
				version := old
				if canary && upgraded.Load() {
					version = next
				}
				_, _ = fmt.Fprintf(w, `{"status":"ok","version":%q,"internal":%q}`, version, secret)
				return
			}
			budget := "postgres_shared"
			if canary && changedBudget.Load() {
				// An actual Gateway omits the mode in process-local operation.
				_, _ = fmt.Fprintf(w, `{"status":"ready","internal":%q}`, secret)
				return
			}
			_, _ = fmt.Fprintf(w, `{"status":"ready","gateway_query_budget":%q,"internal":%q}`, budget, secret)
		}))
	}
	first, second := newGateway(false), newGateway(true)
	defer first.Close()
	defer second.Close()
	chatbi := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintf(w, `{"status":"ok","version":%q,"service":"chatbi","internal":%q}`, old, secret)
	}))
	defer chatbi.Close()
	save := func(name string, code int, endpoints ...string) string {
		t.Helper()
		path := filepath.Join(dir, name+".json")
		args := []string{"doctor", "--snapshot", path, "--config", config, "--expected-version", old,
			"--require-shared-query-budget", "--chatbi-url", chatbi.URL}
		for _, endpoint := range endpoints {
			args = append(args, "--gateway-url", endpoint)
		}
		var stderr strings.Builder
		require.Equal(t, code, run(args, io.Discard, &stderr), stderr.String())
		raw, err := os.ReadFile(path)
		require.NoError(t, err)
		for _, private := range []string{first.URL, second.URL, chatbi.URL, dir, key, secret, "internal", "action"} {
			require.NotContains(t, string(raw), private)
		}
		return path
	}
	baseline := save("baseline", 0, first.URL, second.URL)
	reordered := save("reordered", 0, second.URL, first.URL)
	wantBytes, err := os.ReadFile(baseline)
	require.NoError(t, err)
	reorderedBytes, err := os.ReadFile(reordered)
	require.NoError(t, err)
	require.Equal(t, wantBytes, reorderedBytes)

	require.Equal(t, 1, run([]string{"doctor", "--snapshot", baseline, "--config", config, "--expected-version", old,
		"--gateway-url", first.URL}, io.Discard, io.Discard))
	preserved, err := os.ReadFile(baseline)
	require.NoError(t, err)
	require.Equal(t, wantBytes, preserved)

	report := runDoctorComparison(t, 0, baseline, reordered)
	require.Equal(t, "unchanged", report.Status)
	require.Empty(t, report.Changes)
	upgraded.Store(true)
	after := save("canary", 1, first.URL, second.URL)
	drift := runDoctorComparison(t, 1, baseline, after)
	require.Equal(t, "blocked", drift.Status)
	require.Len(t, drift.Changes, 1)
	target := drift.Changes[0].Target
	require.Regexp(t, doctorTargetID, target)
	require.Equal(t, next, drift.Changes[0].After.Version)
	require.Equal(t, "unexpected_version", drift.Issues[0].Reason)
	allow := []string{"--allow-version", next, "--allow-target", target}
	planned := runDoctorComparison(t, 0, baseline, after, allow...)
	require.Equal(t, "expected", planned.Status)
	require.True(t, planned.Changes[0].Allowed)

	changedBudget.Store(true)
	budget := runDoctorComparison(t, 1, baseline, save("quota", 1, first.URL, second.URL), allow...)
	require.Contains(t, budget.Issues, doctorComparisonIssue{"gateway_readiness", target, "after", "shared_query_budget_required"})
	changedBudget.Store(false)
	unavailable.Store(true)
	down := save("down", 1, first.URL, second.URL)
	require.Contains(t, runDoctorComparison(t, 1, baseline, down, allow...).Issues, doctorComparisonIssue{"gateway_health", target, "after", "blocked"})
	require.Equal(t, "blocked", runDoctorComparison(t, 1, down, down).Status)
	require.Contains(t, runDoctorComparison(t, 1, baseline, save("removed", 0, first.URL)).Issues, doctorComparisonIssue{"gateway_health", target, "after", "missing_check"})

	unavailable.Store(false)
	localConfig := []string{"doctor", "--config", config, "--gateway-url", second.URL, "--expected-version", next}
	changedBudget.Store(true)
	local := filepath.Join(dir, "local.json")
	require.Zero(t, run(append(localConfig, "--snapshot", local), io.Discard, io.Discard))
	require.Equal(t, "unchanged", runDoctorComparison(t, 0, local, local).Status)

	t.Setenv("AGENTSQL_DOCTOR_SNAPSHOT_KEY", strings.Repeat("fe", 32))
	otherKey := save("other-key", 0, first.URL)
	require.Equal(t, "different_snapshot_keys", runDoctorComparison(t, 2, baseline, otherKey).Error)
}

func TestDoctorCompareRejectsInvalidSnapshotWithoutEchoingInput(t *testing.T) {
	required := false
	current := 1
	valid := doctorSnapshot{
		Schema: 1, KeyID: strings.Repeat("a", 64), ExpectedVersion: "v5.11.0",
		RequireSharedQueryBudget: &required,
		Checks: []doctorSnapshotCheck{
			{Name: "config", Status: "ready"},
			{Name: "metadata_schema", Status: "ready", Driver: "sqlite", Current: &current, Latest: &current},
			{Name: "chatbi_health", Target: strings.Repeat("b", 64), Status: "ready", Version: "v5.11.0"},
		},
	}
	dir := t.TempDir()
	baseline := filepath.Join(dir, "baseline.json")
	require.NoError(t, writeDoctorSnapshot(baseline, valid))
	raw, err := os.ReadFile(baseline)
	require.NoError(t, err)
	original := string(raw)
	wrongTarget := strings.Repeat("c", 64)
	require.Equal(t, "invalid_upgrade_scope", runDoctorComparison(t, 2, baseline, baseline,
		"--allow-version", "v5.12.0", "--allow-target", wrongTarget).Error)
	for name, malformed := range map[string]string{
		"unknown field":      strings.Replace(original, "{", `{"password":"private-marker",`, 1),
		"duplicate field":    strings.Replace(original, `"schema_version":1`, `"SCHEMA_VERSION":1,"schema_version":1`, 1),
		"unsupported schema": strings.Replace(original, `"schema_version":1`, `"schema_version":2`, 1),
		"missing policy":     strings.Replace(original, `"require_shared_query_budget":false,`, "", 1),
		"invalid version":    strings.Replace(original, `"version":"v5.11.0"`, `"version":"private-marker"`, 1),
		"missing check":      strings.Replace(original, `"chatbi_health"`, `"gateway_health"`, 1),
		"truncated":          original[:len(original)/2],
		"multiple objects":   original + original,
		"oversize":           strings.Repeat(" ", 65<<10) + original,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "invalid.json")
			require.NoError(t, os.WriteFile(path, []byte(malformed), 0o600))
			require.Equal(t, "invalid_after", runDoctorComparison(t, 2, baseline, path).Error)
		})
	}
}

func runDoctorComparison(t *testing.T, code int, before, after string, extra ...string) doctorComparison {
	t.Helper()
	args := []string{"doctor", "compare", "--before", before, "--after", after}
	var output, stderr strings.Builder
	require.Equal(t, code, run(append(args, extra...), &output, &stderr), stderr.String())
	require.NotContains(t, output.String()+stderr.String(), "private-marker")
	var report doctorComparison
	require.NoError(t, json.Unmarshal([]byte(output.String()), &report))
	require.Equal(t, doctorSnapshotSchema, report.Schema)
	return report
}
