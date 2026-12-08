package adminapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/cuipengdba/agentsql/internal/store"
)

func (handler *Handler) agentsRotate(writer http.ResponseWriter, request *http.Request) {
	var input struct {
		Revision     int64      `json:"revision"`
		GraceSeconds int        `json:"grace_seconds"`
		ExpiresAt    *time.Time `json:"expires_at,omitempty"`
		OwnerUserID  string     `json:"owner_user_id,omitempty"`
	}
	principal, ok := requestPrincipal(request)
	if !ok {
		handler.fail(writer, http.StatusUnauthorized, "unauthorized")
		return
	}
	id := request.PathValue("id")
	if request.ContentLength == 0 {
		// Existing clients expect immediate rotation with an empty body.
		agent, err := handler.deps.Runtime.Store.Agents().Get(request.Context(), id)
		if err != nil {
			handler.credentialFailure(writer, err)
			return
		}
		input.Revision = agent.Credential.Revision
	} else if decodeJSON(writer, request, &input) != nil || input.Revision < 1 || input.GraceSeconds < 0 || input.GraceSeconds > 3600 {
		handler.fail(writer, http.StatusUnprocessableEntity, "a credential revision and a grace window of at most 3600 seconds are required")
		return
	}
	if input.OwnerUserID != "" && !principal.Has(rbac.PermissionUserManage) {
		handler.fail(writer, http.StatusForbidden, "user management permission is required to bind a workload credential")
		return
	}
	plain, hash, err := store.GenerateAPIKey()
	if err != nil {
		handler.internal(writer, err)
		return
	}
	updated, err := handler.deps.Runtime.Store.ChangeAgentCredential(request.Context(), id, principal.UserID, store.AgentCredentialChange{
		Revision: input.Revision, KeyDigest: hash, ExpiresAt: input.ExpiresAt, Grace: time.Duration(input.GraceSeconds) * time.Second,
		OwnerUserID: input.OwnerUserID,
	}, time.Now().UTC())
	if err != nil {
		handler.credentialFailure(writer, err)
		return
	}
	writer.Header().Set("Cache-Control", "no-store")
	handler.ok(writer, agentToView(updated, plain))
}

func (handler *Handler) agentsRevokeKey(writer http.ResponseWriter, request *http.Request) {
	principal, ok := requestPrincipal(request)
	if !ok {
		handler.fail(writer, http.StatusUnauthorized, "unauthorized")
		return
	}
	var input struct {
		Revision int64  `json:"revision"`
		Scope    string `json:"scope"`
	}
	if decodeJSON(writer, request, &input) != nil || input.Revision < 1 || (input.Scope != "all" && input.Scope != "previous") {
		handler.fail(writer, http.StatusUnprocessableEntity, "a credential revision and a scope of all or previous are required")
		return
	}
	updated, err := handler.deps.Runtime.Store.ChangeAgentCredential(request.Context(), request.PathValue("id"), principal.UserID, store.AgentCredentialChange{
		Revision: input.Revision, Revoke: input.Scope,
	}, time.Now().UTC())
	if err != nil {
		handler.credentialFailure(writer, err)
		return
	}
	handler.ok(writer, agentToView(updated, ""))
}

func (handler *Handler) credentialFailure(writer http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		handler.notFound(writer)
	case errors.Is(err, store.ErrCredentialConflict):
		handler.fail(writer, http.StatusConflict, "credential state changed; reload the Agent")
	case errors.Is(err, store.ErrCredentialWindow):
		handler.fail(writer, http.StatusUnprocessableEntity, "invalid credential validity or grace window")
	case errors.Is(err, store.ErrCredentialOwner):
		handler.fail(writer, http.StatusUnprocessableEntity, "workload key requires an active directory owner in this workspace")
	case errors.Is(err, store.ErrCredentialRevokeAudit):
		handler.logger.Error().Msg("Agent credential revoked; audit persistence failed")
		handler.fail(writer, http.StatusServiceUnavailable, "credential revoked; audit could not be recorded")
	default:
		handler.internal(writer, err)
	}
}
