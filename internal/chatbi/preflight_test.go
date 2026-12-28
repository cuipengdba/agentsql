package chatbi

import (
	"context"
	"errors"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPreflightReadOnly(t *testing.T) {
	s, _, g, _, token := serviceFixture(t)
	h, err := NewHandler(s, "test")
	require.NoError(t, err)
	for _, tc := range []struct {
		id   string
		err  error
		part string
	}{
		{"10", nil, `"tables":"ok"`}, {"11", nil, `"source":"unbound"`}, {"10", ErrGatewaySourceDenied, `"source":"denied"`},
		{"10", errors.New("secret cause"), `"tables":"unknown"`},
	} {
		g.schemaErr = tc.err
		got := deviceRequest(t, h, token, "GET", "agentsql/preflight/"+tc.id, "", 200)
		require.Contains(t, got, tc.part)
		for _, sensitive := range []string{"fixture", "secret", "orders", "private", "api_key", "connector_token"} {
			require.NotContains(t, got, sensitive)
		}
	}
	require.Zero(t, g.queries)
	require.Equal(t, 3, g.schemaCalls)
	g.schemaErr = nil
	g.columns = []Column{}
	none := deviceRequest(t, h, token, "GET", "agentsql/preflight/10", "", 200)
	require.Contains(t, none, `"tables":"empty"`)
	require.Contains(t, none, `"model":"key_optional"`)
	require.Zero(t, g.queries)
	deviceRequest(t, h, token, "GET", "agentsql/preflight/bad", "", 404)
}
func TestSupportReferenceAndCategories(t *testing.T) {
	for err, want := range map[error]string{errPendingApproval: "pending_approval", errQueryDenied: "access_denied", ErrGatewaySourceDenied: "access_denied", context.DeadlineExceeded: "timed_out"} {
		w := httptest.NewRecorder()
		supportRef("question", func(w http.ResponseWriter, r *http.Request) { supportFailure(w, Principal{}, err) })(w, httptest.NewRequest("POST", "/", strings.NewReader("never-return")))
		require.True(t, ID(w.Header().Get("X-AgentSQL-Reference")).Valid())
		require.Equal(t, want, w.Header().Get("X-AgentSQL-Question-Issue"))
		require.Empty(t, w.Body.String())
	}
}
