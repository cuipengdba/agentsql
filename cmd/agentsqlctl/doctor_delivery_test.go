package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDeliveryRequiresActualControlledQueryAndSessionCleanup(t *testing.T) {
	for _, test := range []struct {
		name   string
		status string
		stage  string
	}{
		{"verified", "verified", "complete"},
		{"stale-version", "blocked", "gateway_health"},
		{"cleanup-failed", "blocked", "gateway_session_cleanup"},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := revocationTestGateway{sessions: make(map[string]string)}
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch request.URL.Path {
				case "/healthz":
					if test.name == "stale-version" {
						_, _ = w.Write([]byte(`{"status":"ok","version":"v5.19.0"}`))
						return
					}
					_, _ = w.Write([]byte(`{"status":"ok","version":"v5.20.0"}`))
				case "/readyz":
					_, _ = w.Write([]byte(`{"status":"ready"}`))
				case "/mcp":
					if request.Method == http.MethodDelete && test.name == "cleanup-failed" {
						w.WriteHeader(http.StatusServiceUnavailable)
						return
					}
					fixture.serve("delivery").ServeHTTP(w, request)
				default:
					http.NotFound(w, request)
				}
			}))
			defer gateway.Close()
			base, err := deliveryOrigin(gateway.URL)
			require.NoError(t, err)
			report := verifyDelivery(context.Background(), gateway.Client(), "gateway", "v5.20.0",
				base, "probe-db", "agent-token", url.URL{}, qaRegressionManifest{}, nil)
			require.Equal(t, test.status, report.Status)
			require.Equal(t, test.stage, report.Stage)
			if test.name == "stale-version" {
				require.Zero(t, report.GatewayAuditID)
				require.Empty(t, fixture.audit)
			} else {
				require.Positive(t, report.GatewayAuditID)
			}
		})
	}
}
