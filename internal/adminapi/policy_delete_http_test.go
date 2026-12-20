package adminapi

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPolicyDeleteHTTPRequiresExactRevision(t *testing.T) {
	fixture := newAdminFixture(t)
	server := httptest.NewServer(fixture.handler)
	defer server.Close()
	do := func(method, path, payload, revision string, want int) string {
		t.Helper()
		req, err := http.NewRequest(method, server.URL+"/api/v1/policies"+path, strings.NewReader(payload))
		require.NoError(t, err)
		req.Header.Set("Authorization", fixture.adminToken)
		req.Header.Set("Content-Type", "application/json")
		if revision != "" {
			req.Header.Set("If-Match", revision)
		}
		response, err := server.Client().Do(req)
		require.NoError(t, err)
		defer response.Body.Close()
		data, err := io.ReadAll(response.Body)
		require.NoError(t, err)
		require.Equal(t, want, response.StatusCode)
		if method == http.MethodDelete && want == http.StatusOK {
			require.Contains(t, string(data), `"deleted":true`)
		}
		return response.Header.Get("ETag")
	}

	const path = "/policy-1"
	original := do(http.MethodGet, path, "", "", http.StatusOK)
	require.Equal(t, policyETag("policy-1", 1), original)
	do(http.MethodDelete, path, "", "", http.StatusPreconditionRequired)
	do(http.MethodDelete, path, "", "W/"+original, http.StatusBadRequest)
	do(http.MethodDelete, path, "", policyETag("other", 1), http.StatusBadRequest)
	require.Equal(t, original, do(http.MethodGet, path, "", "", http.StatusOK))

	const edit = `{"agent_id":"agent-1","datasource_id":"ds-1","object_name":"public.customers","object_type":"table","action":"deny"}`
	changed := do(http.MethodPut, path, edit, original, http.StatusOK)
	require.NotEqual(t, original, changed)
	do(http.MethodDelete, path, "", original, http.StatusPreconditionFailed)
	require.Equal(t, changed, do(http.MethodGet, path, "", "", http.StatusOK))
	do(http.MethodDelete, path, "", changed, http.StatusOK)
	do(http.MethodGet, path, "", "", http.StatusNotFound)
}
