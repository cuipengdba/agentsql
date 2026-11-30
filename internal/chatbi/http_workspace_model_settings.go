package chatbi

import (
	"encoding/json"
	"net/http"
)

func (h *Handler) readWorkspaceModelSettings(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	if err := h.nativeModelAdmin(r, p, token); err != nil {
		failure(w, err)
		return
	}
	id := ID(r.PathValue("id"))
	if !id.Valid() {
		failure(w, ErrNotFound)
		return
	}
	result, err := h.service.Store.workspaceModelSettingsView(r.Context(), p, id)
	if err != nil {
		failure(w, err)
		return
	}
	if err := h.nativeModelAdmin(r, p, token); err != nil {
		failure(w, err)
		return
	}
	okay(w, result)
}

func (h *Handler) saveWorkspaceModelSettings(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	if err := h.nativeModelAdmin(r, p, token); err != nil {
		failure(w, err)
		return
	}
	id := ID(r.PathValue("id"))
	if !id.Valid() {
		failure(w, ErrNotFound)
		return
	}
	var input struct {
		Enabled *bool           `json:"enable_custom_model"`
		Model   json.RawMessage `json:"custom_model"`
	}
	if !readBody(w, r, &input) {
		return
	}
	model, err := optionalQuestionModelID(input.Model)
	if err != nil || input.Enabled == nil {
		failure(w, ErrInvalidAccountChange)
		return
	}
	settings := workspaceModelSettings{Enabled: *input.Enabled}
	if settings.Enabled {
		settings.Model = model
	}
	before, err := h.service.Store.updateWorkspaceModelSettings(r.Context(), p, id, settings)
	if err != nil {
		failure(w, err)
		return
	}
	okay(w, map[string]workspaceModelSettings{"before": before, "after": settings})
}
