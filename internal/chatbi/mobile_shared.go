package chatbi

import "net/http"

// The share link only identifies a board. SharedDashboard authorizes the
// invitation and executes as the viewer, including row and column rules.
// Do not forward partial results, record references or chart configurations.
func (h *Handler) mobileSharedScreen(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	view, err := h.service.SharedDashboard(r.Context(), p, r.PathValue("id"))
	if err != nil {
		failure(w, err)
		return
	}
	if len(view.Unavailable) != 0 || len(view.Cards) == 0 || len(view.Results) != len(view.Cards) {
		failure(w, ErrNotFound)
		return
	}
	type card struct {
		Title string    `json:"title"`
		Data  QueryData `json:"data"`
	}
	cards := make([]card, 0, len(view.Cards))
	for _, c := range view.Cards {
		data, found := view.Results[c.ID]
		if !found || data.AuditID <= 0 {
			failure(w, ErrNotFound)
			return
		}
		cards = append(cards, card{c.Title, data})
	}
	if err := h.currentIdentity(r.Context(), p, token); err != nil {
		failure(w, err)
		return
	}
	okay(w, map[string]any{"id": view.ID, "name": view.Name, "revision": view.Revision, "cards": cards})
}
