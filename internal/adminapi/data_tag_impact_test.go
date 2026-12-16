package adminapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/cuipengdba/agentsql/internal/store"
	"github.com/stretchr/testify/require"
)

func TestDataTagImpactHTTP(t *testing.T) {
	f := newAdminFixture(t)
	_, err := f.store.CreateDataTag(context.Background(), "admin", "contact", "Customer details")
	require.NoError(t, err)
	const path = "/api/v1/data-tags/contact/impact"
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.Header.Set("Authorization", f.adminToken)
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Contains(t, w.Header().Get("Cache-Control"), "no-store")
	require.Contains(t, w.Body.String(), `"policies":[]`)
	require.Contains(t, w.Body.String(), `"tag_key":"contact"`)
	for _, tc := range []struct {
		method, path, auth string
		status             int
	}{
		{http.MethodGet, path, "", http.StatusUnauthorized},
		{http.MethodPost, path, f.adminToken, http.StatusMethodNotAllowed},
		{http.MethodGet, path + "?tenant_id=other", f.adminToken, http.StatusBadRequest},
		{http.MethodGet, "/api/v1/data-tags/INVALID/impact", f.adminToken, http.StatusBadRequest},
		{http.MethodGet, "/api/v1/data-tags/unknown/impact", f.adminToken, http.StatusNotFound},
	} {
		status, body := f.request(tc.method, tc.path, tc.auth, "")
		require.Equal(t, tc.status, status, body)
		require.NotContains(t, body, "Customer details")
	}
	require.Zero(t, f.pinger.calls)
}

func TestDataTagImpactNeedsBothManagementPermissions(t *testing.T) {
	const path = "/api/v1/data-tags/contact/impact"
	for _, permission := range []string{rbac.PermissionStrategyManage, rbac.PermissionDatasourceManage} {
		p := rbac.Principal{UserID: "role-check", TenantID: store.DefaultTenantID, Permissions: []string{permission}}
		ctx := context.WithValue(context.Background(), principalContextKey{}, p)
		r := httptest.NewRequest(http.MethodGet, path, nil).WithContext(ctx)
		r.SetPathValue("key", "contact")
		w := httptest.NewRecorder()
		(&Handler{}).dataTagImpact(w, r)
		require.Equal(t, http.StatusForbidden, w.Code)
	}
}
