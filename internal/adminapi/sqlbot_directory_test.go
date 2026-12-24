package adminapi

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cuipengdba/agentsql/internal/chatbi"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/cuipengdba/agentsql/internal/store"
	"github.com/stretchr/testify/require"
)

func directoryFixture(t *testing.T, dialect string) (*adminFixture, store.SCIMDirectory, store.SCIMUser, store.SQLBotBinding, string) {
	t.Helper()
	ctx := context.Background()
	f := newAdminFixture(t)
	f.agent.Level = "readonly"
	_, err := f.store.Agents().Update(ctx, f.agent)
	require.NoError(t, err)
	schema := "public"
	switch dialect {
	case "mysql":
		f.datasource, err = f.store.Datasources().Create(ctx, model.Datasource{
			ID: "directory-mysql", Name: "MySQL", DBType: "mysql", Host: "db", Port: 3306,
			Database: "app", Username: "reader", ConnLimit: 5, StmtTimeoutMS: 5000, RowLimit: 1000,
		}, "fixture-only")
		require.NoError(t, err)
		schema = f.datasource.Database
	case "pg":
		require.Equal(t, "postgres", f.datasource.DBType)
	default:
		t.Fatalf("unrecognized directory fixture dialect %q", dialect)
	}
	d := store.SCIMDirectory{TenantID: rbac.DefaultTenantID, ID: "directory", Provider: "oidc", BindingSHA256: strings.Repeat("a", 64)}
	require.NoError(t, f.store.HumanAuth().RegisterSCIMDirectory(ctx, d, []string{"readers"}))
	user, err := f.store.CreateSCIMUser(ctx, d, store.SCIMUser{ID: "gateway-person", Username: "gateway-alias", DisplayName: "Fixture", Subject: "synthetic-directory-subject", Status: "active"})
	require.NoError(t, err)
	_, err = f.store.ChangeSCIMMembers(ctx, d, "readers", 1, []string{user.ID}, true, map[string][]string{"readers": {rbac.OperatorRoleID}})
	require.NoError(t, err)
	binding, credential, err := f.store.SQLBotBindings().Create(ctx, store.SQLBotBinding{
		WorkspaceID: "1", SQLBotUserID: "42", DatasourceName: "analytics", AgentSQLUserID: user.ID,
		AgentID: f.agent.ID, DatasourceID: f.datasource.ID, SchemaName: schema, Enabled: true,
	}, rbac.BootstrapUserID)
	require.NoError(t, err)
	return f, d, user, binding, credential
}

func TestSQLBotDirectoryRequiresExactLiveConnector(t *testing.T) {
	for _, dialect := range []string{"mysql", "pg"} {
		t.Run(dialect, func(t *testing.T) { checkLiveDirectoryConnector(t, dialect) })
	}
}

func checkLiveDirectoryConnector(t *testing.T, dialect string) {
	ctx := context.Background()
	f, d, user, b, credential := directoryFixture(t, dialect)
	const path = "/api/v1/integrations/sqlbot/identity-status"
	fields := map[string]string{"workspace_id": b.WorkspaceID, "binding_id": b.ID, "sqlbot_user_id": b.SQLBotUserID, "datasource_name": b.DatasourceName, "challenge": strings.Repeat("9", 32)}
	payload, _ := json.Marshal(fields)
	check := func(expected int, authorization, body string) string {
		t.Helper()
		status, response := f.request(http.MethodPost, path, authorization, body)
		require.Equal(t, expected, status)
		for _, secret := range []string{user.Subject, user.Username, user.ID, credential, f.agentKey, "user_token", "schema", "agent_id"} {
			require.NotContains(t, response, secret)
		}
		return response
	}
	auth := "Bearer " + credential
	response := check(200, auth, string(payload))
	require.Contains(t, response, `"status":"active"`)
	require.Contains(t, response, sqlbotDirectorySubject(b))
	other := b
	other.TenantID = "another"
	require.NotEqual(t, sqlbotDirectorySubject(other), sqlbotDirectorySubject(b))
	check(401, f.adminToken, string(payload))
	check(401, "Bearer "+strings.Repeat("e", 43), string(payload))
	for key, value := range fields {
		fields[key] = "unrelated"
		bad, _ := json.Marshal(fields)
		check(403, auth, string(bad))
		fields[key] = value
	}
	check(403, auth, string(payload)+"{}")
	delete(fields, "challenge")
	fields["expected_subject"] = sqlbotDirectorySubject(b)
	resolve := func(expected int) {
		t.Helper()
		payload, _ := json.Marshal(fields)
		status, _ := f.request(http.MethodPost, "/api/v1/integrations/sqlbot/resolve", auth, string(payload))
		require.Equal(t, expected, status)
	}
	resolve(200)
	fields["expected_subject"] = sqlbotDirectorySubject(other)
	resolve(403)
	_, err := f.store.ChangeSCIMMembers(ctx, d, "readers", 2, []string{user.ID}, false, map[string][]string{"readers": {rbac.OperatorRoleID}})
	require.NoError(t, err)
	check(403, auth, string(payload))
	_, err = f.store.ChangeSCIMStatus(ctx, d, user.ID, user.Revision, false, false)
	require.NoError(t, err)
	response = check(200, auth, string(payload))
	require.Contains(t, response, `"status":"disabled"`)
	b.Enabled = false
	_, err = f.store.SQLBotBindings().Update(ctx, b, rbac.BootstrapUserID)
	require.NoError(t, err)
	check(401, auth, string(payload))
}

func TestSQLBotDirectorySCIMRevokesLiveChatBIAndReviewedSync(t *testing.T) {
	for _, dialect := range []string{"mysql", "pg"} {
		t.Run(dialect, func(t *testing.T) { checkDirectoryRevocation(t, dialect) })
	}
}

func checkDirectoryRevocation(t *testing.T, dialect string) {
	ctx := context.Background()
	f, d, user, b, credential := directoryFixture(t, dialect)
	endpoint := httptest.NewTLSServer(f.handler)
	defer endpoint.Close()
	dir := t.TempDir()
	ca := filepath.Join(dir, "gateway.pem")
	require.NoError(t, os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: endpoint.Certificate().Raw}), 0600))
	cfg := chatbi.Config{SecretEnv: "AGENTSQL_TEST_CHATBI_SECRET", StorePath: filepath.Join(dir, "chat.db"), Gateway: endpoint.URL + "/mcp", GatewayCA: ca}
	t.Setenv(cfg.SecretEnv, adminTestSecret)
	local, err := chatbi.OpenStore(ctx, cfg.StorePath, []byte(adminTestSecret))
	require.NoError(t, err)
	const password = "Synthetic-password-123"
	hash, err := chatbi.HashPassword(password)
	require.NoError(t, err)
	u := chatbi.User{ID: "42", Account: "qa-account", Name: "Q&A fixture", Status: 1, Workspace: "1",
		Memberships:  []chatbi.Membership{{Workspace: "1", Name: "One", Weight: 50}, {Workspace: "2", Name: "Two", Weight: 20}},
		PasswordHash: hash, PasswordFormat: "bcrypt", AuthRevision: 7, AllowLegacyTokens: true}
	// Matching the gateway username must have no effect without a mapping.
	other := u
	other.ID, other.Account = "43", user.Username
	require.NoError(t, local.ImportSnapshot(ctx, chatbi.Snapshot{Keys: chatbi.IdentityKeys{SigningKey: strings.Repeat("q", 32)},
		Users: []chatbi.User{u, other}, Bindings: []chatbi.Binding{{User: u.ID, Workspace: "1", Datasource: "10", Name: b.DatasourceName,
			BindingID: b.ID, ConnectorToken: credential, AgentKey: f.agentKey, Dialect: dialect}}}))
	require.NoError(t, local.Close())
	service, err := chatbi.Assemble(ctx, cfg)
	require.NoError(t, err)
	_, old, err := service.Identity.Login(ctx, u.Account, password)
	require.NoError(t, err)
	plan, err := service.SyncUsers(ctx, true, "")
	require.NoError(t, err)
	require.Equal(t, 1, plan.Changes)
	require.Equal(t, "enroll", plan.Users[0].Action)
	require.Equal(t, "unlinked", plan.Users[1].Action)
	_, err = service.SyncUsers(ctx, true, plan.Digest)
	require.NoError(t, err)
	require.NoError(t, service.Store.Close())
	service, err = chatbi.Assemble(ctx, cfg)
	require.NoError(t, err)
	defer service.Store.Close()
	_, err = service.Identity.Verify(ctx, old)
	require.ErrorIs(t, err, chatbi.ErrUnauthenticated)
	_, live, err := service.Identity.Login(ctx, u.Account, password)
	require.NoError(t, err)
	_, err = service.Identity.Verify(ctx, live)
	require.NoError(t, err)
	disabled, err := f.store.ChangeSCIMStatus(ctx, d, user.ID, user.Revision, false, false)
	require.NoError(t, err)
	_, err = service.Identity.Verify(ctx, live)
	require.ErrorIs(t, err, chatbi.ErrUnauthenticated)
	_, _, err = service.Identity.Login(ctx, u.Account, password)
	require.ErrorIs(t, err, chatbi.ErrUnauthenticated)
	_, _, err = service.Identity.Login(ctx, other.Account, password)
	require.NoError(t, err)
	plan, err = service.SyncUsers(ctx, false, "")
	require.NoError(t, err)
	require.Equal(t, 1, plan.Changes)
	require.Equal(t, "disable", plan.Users[0].Action)
	current, _, err := service.Store.User(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, 1, current.Status)
	_, err = service.SyncUsers(ctx, false, plan.Digest)
	require.NoError(t, err)
	_, err = f.store.ChangeSCIMStatus(ctx, d, user.ID, disabled.Revision, true, false)
	require.NoError(t, err)
	final, err := service.SyncUsers(ctx, false, "")
	require.NoError(t, err)
	require.Zero(t, final.Changes)
	current, _, err = service.Store.User(ctx, u.ID)
	require.NoError(t, err)
	require.Zero(t, current.Status)
	require.Equal(t, u.AuthRevision+2, current.AuthRevision)
	require.False(t, current.AllowLegacyTokens)
	require.Equal(t, u.Memberships, current.Memberships)
	require.Equal(t, u.PasswordHash, current.PasswordHash)
	_, err = service.Identity.Verify(ctx, live)
	require.ErrorIs(t, err, chatbi.ErrUnauthenticated)
}
