package adminapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/cuipengdba/agentsql/internal/store"
	"github.com/stretchr/testify/require"
)

func TestExternalOffboardingRevokesCredentialsAndPreservesIdentity(t *testing.T) {
	fixture := newAdminFixture(t)
	ctx := context.Background()
	const subject = "directory-subject-fixture"
	user, err := fixture.store.HumanAuth().CreateExternalIdentity(ctx, model.User{
		ID: "offboard-subject", TenantID: rbac.DefaultTenantID, Username: "directory-user", DisplayName: "Directory user",
	}, "oidc", subject)
	require.NoError(t, err)
	require.NoError(t, fixture.store.RBAC().SetUserRoles(ctx, user.TenantID, user.ID, []string{rbac.OperatorRoleID}))
	now := time.Now().UTC()
	family := store.AdminRefreshSession{
		FamilyID: strings.Repeat("a", 32), TokenHash: strings.Repeat("b", 64), TenantID: user.TenantID, UserID: user.ID,
		Username: user.Username, CreatedAt: now, ExpiresAt: now.Add(time.Hour), RequireActiveUser: true,
	}
	require.NoError(t, fixture.store.AdminSessions().CreateRefreshSession(ctx, family))
	principal, err := rbac.NewService(fixture.store.RBAC()).Principal(ctx, user.TenantID, user.ID)
	require.NoError(t, err)
	access, _, err := issuePrincipalSessionToken(DeriveTokenKey([]byte(adminTestSecret)), now, strings.Repeat("c", 32), family.FamilyID, principal)
	require.NoError(t, err)
	status, body := fixture.request(http.MethodGet, "/api/v1/auth/me", "Bearer "+access, "")
	require.Equal(t, http.StatusOK, status, body)
	_, hash, err := store.GenerateAPIKey()
	require.NoError(t, err)
	digest := sha256.Sum256([]byte("SELECT id FROM public.customers"))
	grant, err := fixture.store.TaskReadGrants().Create(ctx, model.TaskReadGrant{
		ID: "offboard-task", TenantID: user.TenantID, AgentID: fixture.agent.ID, DatasourceID: fixture.datasource.ID,
		IssuerUserID: user.ID, KeyHash: hash, SQLSHA256: hex.EncodeToString(digest[:]), ExpiresAt: now.Add(time.Hour),
	})
	require.NoError(t, err)
	pending, err := fixture.store.TaskReadGrantRequests().Create(ctx, model.TaskReadGrantRequest{
		ID: "offboard-pending", TenantID: user.TenantID, AgentID: fixture.agent.ID, DatasourceID: fixture.datasource.ID,
		RequesterUserID: user.ID, SQLSHA256: hex.EncodeToString(digest[:]), SQLCiphertext: "synthetic-encrypted-query",
		IdempotencyKey: "offboard-request-1", ExpiresAt: now.Add(time.Hour),
	})
	require.NoError(t, err)
	path := "/api/v1/users/" + user.ID + "/offboard"
	otherTenant := taskGrantTestToken(t, fixture, "external-other", "external-other-admin", []string{rbac.PermissionUserManage})
	status, _ = fixture.request(http.MethodPost, path+"?tenant_id="+rbac.DefaultTenantID, otherTenant, "")
	require.Equal(t, http.StatusForbidden, status)
	status, body = fixture.request(http.MethodPost, path, fixture.adminToken, "")
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"status":"disabled"`)
	require.Contains(t, body, `"sessions_revoked":1`)
	require.Contains(t, body, `"grants_revoked":1`)
	require.Contains(t, body, `"requests_canceled":1`)
	require.NotContains(t, body, subject)
	status, _ = fixture.request(http.MethodGet, "/api/v1/auth/me", "Bearer "+access, "")
	require.Equal(t, http.StatusUnauthorized, status)
	_, err = fixture.store.AdminSessions().RotateRefreshToken(ctx, family.TokenHash, strings.Repeat("d", 64), now.Add(time.Minute))
	require.ErrorIs(t, err, store.ErrAdminRefreshTokenInvalid)
	family.FamilyID, family.TokenHash = strings.Repeat("e", 32), strings.Repeat("f", 64)
	require.ErrorIs(t, fixture.store.AdminSessions().CreateRefreshSession(ctx, family), store.ErrNotFound)
	retained, err := fixture.store.HumanAuth().UserByExternalSubject(ctx, user.TenantID, "oidc", subject)
	require.NoError(t, err)
	require.Equal(t, user.ID, retained.ID)
	require.Equal(t, "disabled", retained.Status)
	canceled, err := fixture.store.TaskReadGrantRequests().Get(ctx, pending.ID)
	require.NoError(t, err)
	require.Equal(t, "rejected", canceled.Status)
	status, body = fixture.request(http.MethodPost, path, fixture.adminToken, "")
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"sessions_revoked":0`)
	require.Contains(t, body, `"grants_revoked":0`)
	require.Contains(t, body, `"requests_canceled":0`)
	retained.Status = "active"
	_, err = fixture.store.RBAC().UpdateUser(ctx, retained)
	require.NoError(t, err)
	status, _ = fixture.request(http.MethodGet, "/api/v1/auth/me", "Bearer "+access, "")
	require.Equal(t, http.StatusUnauthorized, status, "reactivation must not restore a revoked session")
	stillRevoked, err := fixture.store.TaskReadGrants().Get(ctx, grant.ID)
	require.NoError(t, err)
	require.NotNil(t, stillRevoked.RevokedAt)
}
