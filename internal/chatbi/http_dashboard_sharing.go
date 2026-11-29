package chatbi

import "net/http"

func (h *Handler) dashboardShareRead(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	grant, err := h.service.DashboardShare(r.Context(), p, r.PathValue("id"))
	if err != nil {
		failure(w, err)
		return
	}
	if err := h.currentIdentity(r.Context(), p, token); err != nil {
		failure(w, err)
		return
	}
	okay(w, grant)
}

func (h *Handler) dashboardShareSave(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	var input struct {
		Viewers  []ID  `json:"viewers"`
		Revision int64 `json:"revision"`
	}
	if !readBody(w, r, &input) {
		return
	}
	if input.Viewers == nil {
		writeJSON(w, 422, "Provide an explicit dashboard viewer list")
		return
	}
	grant, err := h.service.SaveDashboardShare(r.Context(), p, r.PathValue("id"), input.Viewers, input.Revision)
	if err != nil {
		failure(w, err)
		return
	}
	if err := h.currentIdentity(r.Context(), p, token); err != nil {
		failure(w, err)
		return
	}
	okay(w, grant)
}

func (h *Handler) sharedDashboardRead(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	view, err := h.service.SharedDashboard(r.Context(), p, r.PathValue("id"))
	if err != nil {
		failure(w, err)
		return
	}
	if err := h.currentIdentity(r.Context(), p, token); err != nil {
		failure(w, err)
		return
	}
	okay(w, view)
}
