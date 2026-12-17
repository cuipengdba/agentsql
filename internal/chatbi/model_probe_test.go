package chatbi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestNativeModelFormTokenLimitsAndPermissions(t *testing.T) {
	for _, supplier := range []int{4, 7} {
		for _, tc := range []struct {
			limit, status int
		}{{100, 422}, {0, 200}, {127, 422}, {128, 200}, {2048, 200}, {16384, 200}, {16385, 422}} {
			t.Run(fmt.Sprintf("%d/%d", supplier, tc.limit), func(t *testing.T) {
				service, handler, admin, member := adminUsersFixture(t)
				ctx := context.Background()
				key := objectKey{"model", "1", "workspace", "default"}
				if _, err := service.Store.db.ExecContext(ctx, "DELETE FROM chatbi_objects WHERE kind=? AND scope=? AND owner=? AND id=?",
					key.Kind, key.Scope, key.Owner, key.ID); err != nil {
					t.Fatal(err)
				}
				body := fmt.Sprintf(`{"revision":0,"supplier":%d,"name":"demo","base_model":"demo","api_domain":"https://example.invalid/v1","max_tokens":%d,"temperature":1.06,"enable_thinking":null}`, supplier, tc.limit)
				path := "/api/v1/agentsql/model"
				if got := accountRequest(t, handler, http.MethodPost, path, body, member).Code; got != 401 {
					t.Fatalf("member got %d", got)
				}
				if got := accountRequest(t, handler, http.MethodPost, path, body, admin).Code; got != tc.status {
					t.Fatalf("admin got %d, want %d", got, tc.status)
				}
				var stored ModelConfig
				_, err := service.Store.get(ctx, key, &stored)
				if tc.status == 200 {
					if err != nil || stored.MaxTokens != tc.limit {
						t.Fatal("saved limit mismatch")
					}
				} else if !errors.Is(err, ErrNotFound) {
					t.Fatal("rejected form must not persist")
				}
			})
		}
	}
}

func TestModelProbeDiagnosticsAreBoundedAndAdminOnly(t *testing.T) {
	service, handler, admin, member := adminUsersFixture(t)
	gateway := service.Gateway.(*fakeGateway)
	before := gateway.queries
	const path = "/api/v1/agentsql/model/check"
	const private = "private-upstream-response"
	for _, tc := range []struct {
		status int
		issue  string
	}{{401, "credentials"}, {403, "credentials"}, {404, "endpoint"}, {429, "quota"}, {504, "timeout"}, {0, "network"}, {200, "format"}, {500, ""}} {
		calls := 0
		service.Model = OpenAIModel{Transport: providerModelTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			if tc.status == 0 {
				return nil, errors.New(private)
			}
			return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(private))}, nil
		})}
		if got := accountRequest(t, handler, http.MethodPost, path, "", member); got.Code != 401 || calls != 0 || got.Header().Get("X-AgentSQL-Model-Issue") != "" {
			t.Fatal("unexpected probe by member")
		}
		got := accountRequest(t, handler, http.MethodPost, path, "", admin)
		if got.Code != 502 || calls != 1 || got.Header().Get("X-AgentSQL-Model-Issue") != tc.issue ||
			strings.Contains(got.Body.String(), private) || gateway.queries != before {
			t.Fatalf("unexpected probe outcome for %d: HTTP %d, issue %q, calls %d", tc.status, got.Code, got.Header().Get("X-AgentSQL-Model-Issue"), calls)
		}
		if modelStatusFailure(context.Background(), tc.status) != ErrModel {
			t.Fatal("provider diagnostics must stay out of ordinary answers")
		}
	}
}
