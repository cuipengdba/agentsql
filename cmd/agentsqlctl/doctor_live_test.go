package main

import (
	"encoding/json"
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

func TestDoctorChecksLiveReleaseAndMetadataWithoutWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "metadata.db")
	config := sqliteMigrationCheckConfig(t, path)
	require.Equal(t, 0, run([]string{"migrate", "--config", config}, io.Discard, io.Discard))
	before, err := os.ReadFile(path)
	require.NoError(t, err)
	var requests atomic.Int32
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		switch r.URL.Path {
		case "/healthz":
			_, _ = io.WriteString(w, `{"status":"ok","version":"v5.10.0"}`)
		case "/readyz":
			_, _ = io.WriteString(w, `{"status":"ready"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer gateway.Close()
	chatbi := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodGet || r.URL.Path != "/healthz" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, `{"status":"ok","version":"v5.10.0","service":"chatbi"}`)
	}))
	defer chatbi.Close()
	args := []string{"doctor", "--config", config, "--gateway-url", gateway.URL, "--chatbi-url", chatbi.URL, "--expected-version", "v5.10.0"}
	var output, stderr strings.Builder
	require.Equal(t, 0, run(args, &output, &stderr), stderr.String())
	var report doctorReport
	require.NoError(t, json.Unmarshal([]byte(output.String()), &report))
	require.True(t, report.ReadOnly)
	require.Equal(t, "ready", report.Status)
	require.GreaterOrEqual(t, len(report.Checks), 5)
	require.Equal(t, []doctorCheck{
		{Name: "gateway_health", Status: "ready"},
		{Name: "gateway_readiness", Status: "ready"},
		{Name: "chatbi_health", Status: "ready"},
	}, report.Checks[len(report.Checks)-3:])
	require.EqualValues(t, 3, requests.Load())
	args[len(args)-1] = "v5.9.0"
	output.Reset()
	stderr.Reset()
	require.Equal(t, 1, run(args, &output, &stderr))
	require.NoError(t, json.Unmarshal([]byte(output.String()), &report))
	require.Equal(t, "blocked", report.Status)
	require.Equal(t, "blocked", report.Checks[len(report.Checks)-3].Status)
	require.Equal(t, "ready", report.Checks[len(report.Checks)-2].Status)
	require.Equal(t, "blocked", report.Checks[len(report.Checks)-1].Status)
	after, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, before, after)
}

func TestDoctorLiveChecksDoNotFollowRedirectsOrEchoURLCredentials(t *testing.T) {
	secret := "live-doctor-fixture-secret"
	var followed atomic.Int32
	redirected := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		followed.Add(1)
		_, _ = io.WriteString(w, `{"status":"ok","version":"v5.10.0"}`)
	}))
	defer redirected.Close()
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, redirected.URL+"/"+secret, http.StatusTemporaryRedirect)
	}))
	defer gateway.Close()
	targets, err := doctorLiveTargets(gateway.URL, "", "v5.10.0", false)
	require.NoError(t, err)
	report := doctorReport{Status: "ready", ReadOnly: true}
	inspectLiveDeployment(t.Context(), &report, targets)
	require.Equal(t, "blocked", report.Status)
	require.EqualValues(t, 0, followed.Load())
	encoded, err := json.Marshal(report)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), secret)
	_, err = doctorLiveTargets(strings.Replace(gateway.URL, "://", "://"+secret+"@", 1), "", "v5.10.0", false)
	require.Error(t, err)
	require.NotContains(t, err.Error(), secret)
}

func TestDoctorRequiresSharedAdmissionWhenRequested(t *testing.T) {
	var shared atomic.Bool
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			_, _ = io.WriteString(w, `{"status":"ok","version":"v5.10.0"}`)
			return
		}
		if shared.Load() {
			_, _ = io.WriteString(w, `{"status":"ready","gateway_query_budget":"postgres_shared"}`)
		} else {
			_, _ = io.WriteString(w, `{"status":"ready"}`)
		}
	}))
	defer gateway.Close()
	targets, err := doctorLiveTargets(gateway.URL, "", "v5.10.0", true)
	require.NoError(t, err)
	report := doctorReport{Status: "ready", ReadOnly: true}
	inspectLiveDeployment(t.Context(), &report, targets)
	require.Equal(t, "blocked", report.Status)
	require.Equal(t, "blocked", report.Checks[1].Status)
	shared.Store(true)
	report = doctorReport{Status: "ready", ReadOnly: true}
	inspectLiveDeployment(t.Context(), &report, targets)
	require.Equal(t, "ready", report.Status)
	_, err = doctorLiveTargets("", gateway.URL, "v5.10.0", true)
	require.ErrorContains(t, err, "--gateway-url")
}
