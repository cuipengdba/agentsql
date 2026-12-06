package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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
	targets, err := doctorLiveTargets([]string{gateway.URL}, nil, "v5.10.0", false)
	require.NoError(t, err)
	report := doctorReport{Status: "ready", ReadOnly: true}
	inspectLiveDeployment(t.Context(), &report, targets)
	require.Equal(t, "blocked", report.Status)
	require.EqualValues(t, 0, followed.Load())
	encoded, err := json.Marshal(report)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), secret)
	_, err = doctorLiveTargets([]string{strings.Replace(gateway.URL, "://", "://"+secret+"@", 1)}, nil, "v5.10.0", false)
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
	targets, err := doctorLiveTargets([]string{gateway.URL}, nil, "v5.10.0", true)
	require.NoError(t, err)
	report := doctorReport{Status: "ready", ReadOnly: true}
	inspectLiveDeployment(t.Context(), &report, targets)
	require.Equal(t, "blocked", report.Status)
	require.Equal(t, "blocked", report.Checks[1].Status)
	shared.Store(true)
	report = doctorReport{Status: "ready", ReadOnly: true}
	inspectLiveDeployment(t.Context(), &report, targets)
	require.Equal(t, "ready", report.Status)
	_, err = doctorLiveTargets(nil, []string{gateway.URL}, "v5.10.0", true)
	require.ErrorContains(t, err, "--gateway-url")
}

func TestDoctorChecksEveryConfiguredInstance(t *testing.T) {
	config := sqliteMigrationCheckConfig(t, filepath.Join(t.TempDir(), "metadata.db"))
	require.Equal(t, 0, run([]string{"migrate", "--config", config}, io.Discard, io.Discard))
	var outdated atomic.Bool
	newGateway := func(mayDrift bool) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			drifted := mayDrift && outdated.Load()
			switch r.URL.Path {
			case "/healthz":
				if drifted {
					_, _ = io.WriteString(w, `{"status":"ok","version":"v5.10.0"}`)
					return
				}
				_, _ = io.WriteString(w, `{"status":"ok","version":"v5.11.0"}`)
			case "/readyz":
				if drifted {
					_, _ = io.WriteString(w, `{"status":"ready","gateway_query_budget":"local"}`)
					return
				}
				_, _ = io.WriteString(w, `{"status":"ready","gateway_query_budget":"postgres_shared"}`)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
	}
	first, second := newGateway(false), newGateway(true)
	defer first.Close()
	defer second.Close()
	chatbi := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/healthz" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, `{"status":"ok","version":"v5.11.0","service":"chatbi"}`)
	}))
	defer chatbi.Close()

	args := []string{"doctor", "--config", config, "--gateway-url", first.URL,
		"--gateway-url", second.URL, "--chatbi-url", chatbi.URL, "--expected-version", "v5.11.0",
		"--require-shared-query-budget"}
	var output, stderr strings.Builder
	expected := []doctorCheck{
		{Name: "gateway_health", Target: "gateway-1", Status: "ready"},
		{Name: "gateway_readiness", Target: "gateway-1", Status: "ready"},
		{Name: "gateway_health", Target: "gateway-2", Status: "ready"},
		{Name: "gateway_readiness", Target: "gateway-2", Status: "ready"},
		{Name: "chatbi_health", Target: "chatbi-1", Status: "ready"},
	}
	var report doctorReport
	require.Equal(t, 0, run(args, &output, &stderr), stderr.String())
	require.NoError(t, json.Unmarshal([]byte(output.String()), &report))
	require.Equal(t, "ready", report.Status)
	require.Equal(t, expected, report.Checks[len(report.Checks)-len(expected):])

	outdated.Store(true)
	output.Reset()
	stderr.Reset()
	require.Equal(t, 1, run(args, &output, &stderr))
	require.NoError(t, json.Unmarshal([]byte(output.String()), &report))
	require.Equal(t, "blocked", report.Status)
	expected[2].Status, expected[2].Action = "blocked", "verify that the service runs the expected release"
	expected[3].Status, expected[3].Action = "blocked", "verify that the gateway is using PostgreSQL shared query admission"
	require.Equal(t, expected, report.Checks[len(report.Checks)-len(expected):])
	for _, base := range []string{first.URL, second.URL, chatbi.URL} {
		require.NotContains(t, output.String()+stderr.String(), base)
	}

	output.Reset()
	stderr.Reset()
	require.Equal(t, 1, run(append(args, "--format", "text"), &output, &stderr))
	require.Contains(t, output.String(), "check name=gateway_health status=blocked driver= target=gateway-2")
}

func TestDoctorSlowTargetDoesNotMaskOtherResults(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer slow.Close()
	ready := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"status":"ok","version":"v5.11.0","service":"chatbi"}`)
	}))
	defer ready.Close()
	targets, err := doctorLiveTargets(nil, []string{slow.URL, ready.URL}, "v5.11.0", false)
	require.NoError(t, err)
	report := doctorReport{Status: "pending", ReadOnly: true}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	inspectLiveDeployment(ctx, &report, targets)
	require.Equal(t, "blocked", report.Status)
	require.Equal(t, []doctorCheck{
		{Name: "chatbi_health", Target: "chatbi-1", Status: "blocked", Action: "check listener availability and certificates"},
		{Name: "chatbi_health", Target: "chatbi-2", Status: "ready"},
	}, report.Checks)
}

func TestDoctorValidatesAllOriginsBeforeProbes(t *testing.T) {
	_, err := doctorLiveTargets([]string{"http://gateway.invalid", "http://GATEWAY.invalid:80/"}, nil, "v5.11.0", false)
	require.ErrorContains(t, err, "gateway origin 2 duplicates")
	_, err = doctorLiveTargets(nil, []string{"http://chatbi.invalid", ""}, "v5.11.0", false)
	require.ErrorContains(t, err, "chatbi origin 2")
	_, err = doctorLiveTargets(make([]string, maxDoctorLiveOrigins+1), nil, "v5.11.0", false)
	require.ErrorContains(t, err, "at most 32 live origins")

	var called atomic.Bool
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called.Store(true)
	}))
	defer gateway.Close()
	var output, stderr strings.Builder
	args := []string{"doctor", "--gateway-url", gateway.URL, "--gateway-url",
		"https://test-credential@gateway.invalid/", "--expected-version", "v5.11.0"}
	require.NotZero(t, run(args, &output, &stderr))
	require.False(t, called.Load())
	require.NotContains(t, output.String()+stderr.String(), "test-credential")
}
