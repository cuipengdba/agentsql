package adminapi

import (
	"errors"
	"net/http"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/store"
)

func (handler *Handler) agentAccessGet(writer http.ResponseWriter, request *http.Request) {
	settings, err := handler.deps.Runtime.Store.AgentAccess(request.Context())
	if err != nil {
		handler.internal(writer, err)
		return
	}
	handler.ok(writer, settings)
}

func (handler *Handler) agentAccessUpdate(writer http.ResponseWriter, request *http.Request) {
	principal, ok := requestPrincipal(request)
	if !ok {
		handler.fail(writer, http.StatusUnauthorized, "unauthorized")
		return
	}
	var input struct {
		Mode     model.AgentAccessMode `json:"mode"`
		Revision *int64                `json:"revision"`
	}
	if decodeJSON(writer, request, &input) != nil || !input.Mode.Valid() || input.Revision == nil || *input.Revision < 0 {
		handler.fail(writer, http.StatusBadRequest, "valid access mode and revision are required")
		return
	}
	settings, err := handler.deps.Runtime.Store.UpdateAgentAccess(request.Context(), input.Mode, *input.Revision, principal.UserID)
	if errors.Is(err, store.ErrAgentAccessRevision) {
		handler.fail(writer, http.StatusConflict, "agent access ceiling changed; reload and retry")
		return
	}
	if err != nil {
		handler.internal(writer, err)
		return
	}
	handler.ok(writer, settings)
}
