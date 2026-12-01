package chatbi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

type providerModelTransport func(*http.Request) (*http.Response, error)

func (transport providerModelTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return transport(r)
}

func TestProviderModelDiscoveryReadsOnlyIDsAndRejectsRedirects(t *testing.T) {
	const key = "synthetic-provider-key"
	const endpoint = "https://models.example.com/openai/v1/"
	for _, test := range []struct {
		name, body, errorCode string
		status                int
		want                  []string
	}{
		{"known fields only", `{"data":[{"id":"alpha","owner":"synthetic-provider-key"},{"id":"beta"},{"id":"alpha"}]}`, "", 200, []string{"alpha", "beta"}},
		{"empty list", `{"data":[]}`, "", 200, []string{}},
		{"bad credentials", `{"error":"synthetic-provider-key"}`, "credentials", 401, []string{}},
		{"unsupported endpoint", "", "unsupported", 404, []string{}},
		{"redirect", "", "failed", 302, []string{}},
		{"missing data", `{"object":"list"}`, "invalid", 200, []string{}},
		{"reflected credentials", `{"data":[{"id":"synthetic-provider-key"}]}`, "invalid", 200, []string{}},
		{"oversize body", strings.Repeat(" ", modelDiscoveryMaxBody+1), "invalid", 200, []string{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := 0
			transport := providerModelTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Method != http.MethodGet || r.URL.String() != endpoint+"models" ||
					r.Header.Get("Authorization") != "Bearer "+key || r.Body != nil {
					t.Fatal("unexpected provider list request")
				}
				return &http.Response{StatusCode: test.status, Header: http.Header{
					"Location": []string{"https://different.example.com/models"},
				}, Body: io.NopCloser(strings.NewReader(test.body)), Request: r}, nil
			})
			result := fetchProviderModels(context.Background(), endpoint, key, transport)
			if result.ErrorCode != test.errorCode || !slices.Equal(result.Models, test.want) ||
				strings.Contains(result.Error, key) || calls != 1 {
				t.Fatalf("unexpected discovery result: %+v, requests: %d", result, calls)
			}
		})
	}
}

func TestProviderModelDiscoveryValidatesBeforeRequest(t *testing.T) {
	transport := providerModelTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("invalid input reached the provider")
		return nil, nil
	})
	for _, url := range []string{
		"http://models.example.com/v1", "https://127.0.0.1:443/v1", "https://[::ffff:10.0.0.5]/v1",
		"https://models.example.com/v1?", "https://models.example.com:70000/v1", "https://user@models.example.com/v1",
	} {
		if result := fetchProviderModels(context.Background(), url, "", transport); result.ErrorCode != "address" {
			t.Errorf("expected address rejection for %q, got %q", url, result.ErrorCode)
		}
	}
	if result := fetchProviderModels(context.Background(), "https://models.example.com/v1", "bad\nkey", transport); result.ErrorCode != "credentials" {
		t.Fatalf("expected key rejection, got %q", result.ErrorCode)
	}
	if conn, err := dialPublicModelProvider(context.Background(), "tcp", "[::1]:443"); conn != nil || !errors.Is(err, errModelDiscoveryAddress) {
		t.Fatal("loopback reached the network dialer")
	}
}

func TestProviderModelDiscoveryRouteRequiresAdminAndDoesNotExposeInputs(t *testing.T) {
	_, handler, adminToken, memberToken := adminUsersFixture(t)
	const path = "/api/v1/system/aimodel/models"
	const body = `{"api_domain":"https://127.0.0.1/v1","api_key":"synthetic-provider-key"}`
	for _, token := range []string{"", memberToken} {
		response := accountRequest(t, handler, http.MethodPost, path, body, token)
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("discovery was accessible without admin: %d", response.Code)
		}
	}
	response := accountRequest(t, handler, http.MethodPost, path, body, adminToken)
	if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "no-store" ||
		!strings.Contains(response.Body.String(), `"error_code":"address"`) ||
		strings.Contains(response.Body.String(), "synthetic-provider-key") {
		t.Fatalf("unexpected safe error response: %d %s", response.Code, response.Body)
	}
}
