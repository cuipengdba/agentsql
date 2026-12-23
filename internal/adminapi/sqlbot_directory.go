package adminapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"

	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/cuipengdba/agentsql/internal/store"
)

// This stable pseudonym is an equality check, never a credential. Names,
// external login subjects and tenant identifiers stay in the gateway.
func sqlbotDirectorySubject(b store.SQLBotBinding) string {
	raw, _ := json.Marshal([]string{"agentsql:chatbi:directory:v1", b.TenantID, b.AgentSQLUserID})
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}

// The connector can inspect only its explicitly mapped person's status.
// Never issue a delegation or interpret an access failure as offboarding.
func (handler *Handler) sqlbotIdentityStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	deny := func() { handler.fail(w, http.StatusForbidden, "SQLBot identity unavailable") }
	credential, ok := adminBearerToken(r.Header.Get("Authorization"))
	if len(r.Header.Values("Authorization")) != 1 || !ok || len(credential) != 43 {
		handler.fail(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	repo := handler.deps.Runtime.Store.SQLBotBindings()
	b, err := repo.ResolveConnector(r.Context(), credential)
	if err != nil {
		handler.fail(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var input struct {
		BindingID  string `json:"binding_id"`
		Workspace  string `json:"workspace_id"`
		Datasource string `json:"datasource_name"`
		User       string `json:"sqlbot_user_id"`
		Challenge  string `json:"challenge"`
	}
	if decodeJSON(w, r, &input) != nil || input.BindingID != b.ID || input.Workspace != b.WorkspaceID ||
		input.Datasource != b.DatasourceName || input.User != b.SQLBotUserID || b.ParentBindingID != "" ||
		b.AgentSQLUserID == rbac.BootstrapUserID || len(input.Challenge) != 32 {
		deny()
		return
	}
	if _, err := hex.DecodeString(input.Challenge); err != nil {
		deny()
		return
	}
	ctx, err := store.WithTenant(r.Context(), b.TenantID)
	if err != nil {
		deny()
		return
	}
	status, err := repo.SQLBotIdentityStatus(ctx, b)
	if err != nil {
		deny()
		return
	}
	if status == "active" {
		if _, err := handler.rbac.Authorize(ctx, b.TenantID, b.AgentSQLUserID, rbac.PermissionQueryExecute); err != nil {
			deny()
			return
		}
	}
	handler.ok(w, map[string]any{"challenge": input.Challenge, "subject": sqlbotDirectorySubject(b), "revision": b.Revision, "status": status})
}
