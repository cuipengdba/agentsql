package main

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cuipengdba/agentsql/internal/chatbi"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

func TestChatBISyncUsersOperatorWorkflow(t *testing.T) {
	ctx := context.Background()
	var disabled atomic.Bool
	credential := strings.Repeat("a", 43)
	gateway := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input map[string]string
		if r.Method != "POST" || r.URL.Path != "/api/v1/integrations/sqlbot/identity-status" ||
			r.Header.Get("Authorization") != "Bearer "+credential ||
			json.NewDecoder(r.Body).Decode(&input) != nil || input["sqlbot_user_id"] != "42" {
			w.WriteHeader(403)
			return
		}
		status := "active"
		if disabled.Load() {
			status = "disabled"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{
			"challenge": input["challenge"], "subject": strings.Repeat("f", 64), "status": status, "revision": 1}})
	}))
	defer gateway.Close()
	dir := t.TempDir()
	path, ca, config := filepath.Join(dir, "qa.db"), filepath.Join(dir, "ca.pem"), filepath.Join(dir, "chatbi.yaml")
	require.NoError(t, os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: gateway.Certificate().Raw}), 0600))
	yaml := "store_path: " + filepath.ToSlash(path) + "\nsecret_env: AGENTSQL_DIRECTORY_TEST_SECRET\ngateway: " + gateway.URL + "/mcp\ngateway_ca_file: " + filepath.ToSlash(ca) + "\n"
	require.NoError(t, os.WriteFile(config, []byte(yaml), 0600))
	secret := strings.Repeat("w", 32)
	t.Setenv("AGENTSQL_DIRECTORY_TEST_SECRET", secret)
	run := func(shouldPass bool, args ...string) chatbi.DirectoryReport {
		t.Helper()
		var output bytes.Buffer
		cmd := newChatBICommand(zerolog.Nop())
		cmd.SetOut(&output)
		cmd.SetErr(io.Discard)
		cmd.SetArgs(append([]string{"sync-users", "--config", config}, args...))
		err := cmd.Execute()
		var report chatbi.DirectoryReport
		if !shouldPass {
			require.Error(t, err)
			return report
		}
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(output.Bytes(), &report))
		for _, s := range []string{credential, secret, "local-only", "gateway-binding", "agent-private", "private-name"} {
			require.NotContains(t, output.String(), s)
		}
		return report
	}
	run(false)
	_, err := os.Stat(path)
	require.ErrorIs(t, err, os.ErrNotExist)
	db, err := chatbi.OpenStore(ctx, path, []byte(secret))
	require.NoError(t, err)
	hash, err := chatbi.HashPassword("Synthetic-account-password")
	require.NoError(t, err)
	user := chatbi.User{ID: "42", Name: "private-name", Account: "local-only", Status: 1, AuthRevision: 2, PasswordHash: hash, PasswordFormat: "bcrypt",
		Workspace: "1", Memberships: []chatbi.Membership{{Workspace: "1", Name: "One"}}}
	b := chatbi.Binding{User: "42", Workspace: "1", Datasource: "10", Dialect: "mysql", Name: "analytics", ConnectorToken: credential, AgentKey: "agent-private", BindingID: "gateway-binding"}
	require.NoError(t, db.ImportSnapshot(ctx, chatbi.Snapshot{Keys: chatbi.IdentityKeys{SigningKey: strings.Repeat("j", 32)}, Users: []chatbi.User{user}, Bindings: []chatbi.Binding{b}}))
	require.NoError(t, db.Close())
	unchanged := run(true)
	require.Empty(t, unchanged.Users)
	require.Empty(t, unchanged.Digest)
	run(false, "--enroll", "--user", "1")
	run(false, "--enroll", "--user", "42", "--user", "42")
	run(false, "--enroll", "--apply=")
	preview := run(true, "--enroll", "--user", "42")
	require.Equal(t, 1, preview.Changes)
	require.False(t, preview.Applied)
	run(false, "--apply", preview.Digest)
	run(false, "--enroll", "--apply", preview.Digest)
	applied := run(true, "--enroll", "--user", "42", "--apply", preview.Digest)
	require.True(t, applied.Applied)
	disabled.Store(true)
	preview = run(true)
	require.Equal(t, "disable", preview.Users[0].Action)
	run(false, "--apply", strings.Repeat("0", 64))
	applied = run(true, "--apply", preview.Digest)
	require.True(t, applied.Applied)
	run(false, "--apply", preview.Digest)
	require.Equal(t, "local_disabled", run(true).Users[0].Action)
}
