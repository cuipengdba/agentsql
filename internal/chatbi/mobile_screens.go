package chatbi

import "net/http"

// Match the simple flat boards produced by the desktop BI screen builder.
// Nested tabs, static text and manual chart selections stay on the desktop.
func mobileScreenLayout(d Dashboard) bool {
	if !validDashboardID(d.ID) || len(d.Tabs) != 0 || len(d.Cards) < 1 || len(d.Cards) > 6 {
		return false
	}
	seen := map[string]bool{}
	for _, c := range d.Cards {
		if !c.RecordID.Valid() || (!validDashboardID(c.ID) && !ID(c.ID).Valid()) || seen[c.ID] || c.TabID != "" || c.Text != "" || len(c.TabPages) != 0 || c.ActiveTabID != "" || c.ChartSelection != nil {
			return false
		}
		switch c.Kind {
		case "table", "line", "bar":
		default:
			return false
		}
		seen[c.ID] = true
	}
	return true
}

type mobileScreenInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (h *Handler) mobileScreens(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	if p.EmbeddedApp != "" {
		failure(w, ErrNotFound)
		return
	}
	items, err := h.service.listDashboards(r.Context(), p, true)
	if err != nil {
		failure(w, err)
		return
	}
	out := make([]mobileScreenInfo, 0, len(items))
	for _, d := range items {
		out = append(out, mobileScreenInfo{d.ID, d.Name})
	}
	if err := h.currentIdentity(r.Context(), p, token); err != nil {
		failure(w, err)
		return
	}
	okay(w, out)
}

func (h *Handler) mobileScreen(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	if p.EmbeddedApp != "" {
		failure(w, ErrNotFound)
		return
	}
	view, err := h.service.dashboardView(r.Context(), p, r.PathValue("id"), true, true)
	if err != nil {
		failure(w, err)
		return
	}
	type card struct {
		Title  string        `json:"title"`
		Data   QueryData     `json:"data"`
		Metric *metricRecord `json:"metric,omitempty"`
	}
	cards := make([]card, 0, len(view.Cards))
	for _, c := range view.Cards {
		data, ok := view.Results[c.ID]
		if !ok || data.AuditID <= 0 {
			failure(w, ErrGateway)
			return
		}
		item := card{Title: c.Title, Data: data}
		if metric, ok := view.Metrics[c.ID]; ok {
			item.Metric = &metric
		}
		cards = append(cards, item)
	}
	if err := h.currentIdentity(r.Context(), p, token); err != nil {
		failure(w, err)
		return
	}
	okay(w, map[string]any{"id": view.ID, "name": view.Name, "revision": view.Revision, "cards": cards})
}
