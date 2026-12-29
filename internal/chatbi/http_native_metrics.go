package chatbi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
)

type availableMetric struct {
	CalendarColumns []string `json:"calendar_columns,omitempty"`
	metricRecord
	TimeScope         string   `json:"time_scope"`
	Annual            bool     `json:"annual_dimension,omitempty"`
	Aggregation       string   `json:"aggregation,omitempty"`
	VerifiedQuestions []string `json:"verified_questions,omitempty"`
}

func annualMetric(d MetricDefinition) bool {
	if d.Dimension == nil {
		return false
	}
	switch strings.ToLower(d.Dimension.Name) {
	case "year", "calendar_year", "年度", "年份":
		return true
	}
	return false
}

type nativeMetricSnapshot struct {
	ManagedMetric
	Revision int64 `json:"revision"`
}

func (h *Handler) nativeAvailableMetrics(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	if p.EmbeddedApp != "" {
		failure(w, ErrUnauthenticated)
		return
	}
	datasource := ID(r.PathValue("datasource"))
	if !datasource.Valid() {
		failure(w, ErrNotFound)
		return
	}
	ctx := r.Context()
	binding, revision, digest, err := h.service.bindingSnapshot(ctx, p, datasource)
	if err != nil {
		failure(w, err)
		return
	}
	items := make([]availableMetric, 0)
	if !databaseBinding(binding) {
		okay(w, items)
		return
	}
	objects, err := h.service.Store.list(ctx, "managed-metric", string(p.Workspace), "workspace")
	if err != nil {
		failure(w, err)
		return
	}
	if len(objects) == 0 {
		okay(w, items)
		return
	}
	columns, permissions, err := h.service.semanticSchemaWithPermissionSnapshot(ctx, p, binding)
	if err != nil {
		failure(w, err)
		return
	}
	for _, raw := range objects {
		var metric ManagedMetric
		if json.Unmarshal(raw, &metric) != nil || !metric.ID.Valid() || metric.Active < 0 ||
			metric.Active > len(metric.Versions) {
			failure(w, ErrUnavailable)
			return
		}
		if metric.Datasource != datasource || metric.Active == 0 {
			continue
		}
		version := metric.Versions[metric.Active-1]
		if version.Version != metric.Active {
			failure(w, ErrUnavailable)
			return
		}
		if _, err := version.Definition.authorizedSQL(binding, columns); err == nil {
			items = append(items, availableMetric{
				metricRecord:      metricRecord{metricSelection: metricSelection{ID: metric.ID, Version: metric.Active}, Name: version.Definition.Name},
				CalendarColumns:   version.Definition.calendarColumns(columns),
				TimeScope:         mobileMetricScope,
				Annual:            annualMetric(version.Definition),
				Aggregation:       version.Definition.Aggregate,
				VerifiedQuestions: version.Definition.VerifiedQuestions,
			})
		}
	}
	if err := h.service.bindingUnchanged(ctx, p, binding, revision, digest); err != nil {
		failure(w, err)
		return
	}
	if err := h.service.dataPermissionUnchanged(ctx, p.Workspace, permissions); err != nil {
		failure(w, err)
		return
	}
	if err := h.currentIdentity(ctx, p, token); err != nil {
		failure(w, err)
		return
	}
	okay(w, items)
}

func (h *Handler) nativeMetricList(w http.ResponseWriter, r *http.Request, p Principal, _ string) {
	page, size, search, valid := nativeSemanticPage(r)
	if !valid {
		writeJSON(w, http.StatusUnprocessableEntity, "Invalid pagination")
		return
	}
	ctx := r.Context()
	if err := h.service.semanticAdmin(ctx, p); err != nil {
		failure(w, err)
		return
	}
	objects, err := h.service.Store.list(ctx, "managed-metric", string(p.Workspace), "workspace")
	if err != nil {
		failure(w, err)
		return
	}
	items := make([]map[string]any, 0, len(objects))
	for _, raw := range objects {
		var metric ManagedMetric
		if json.Unmarshal(raw, &metric) != nil || !metric.ID.Valid() || !metric.Datasource.Valid() ||
			metric.Active < 0 || metric.Active > len(metric.Versions) {
			failure(w, ErrUnavailable)
			return
		}
		name := ""
		if metric.Active > 0 {
			name = metric.Versions[metric.Active-1].Definition.Name
		} else if metric.Draft != nil {
			name = metric.Draft.Name
		}
		if search == "" || strings.Contains(strings.ToLower(name), search) {
			items = append(items, map[string]any{
				"id": metric.ID, "datasource": metric.Datasource, "name": name,
				"active_version": metric.Active, "has_draft": metric.Draft != nil,
			})
		}
	}
	if err := h.service.semanticAdmin(ctx, p); err != nil {
		failure(w, err)
		return
	}
	okay(w, pagedSemantics(items, page, size))
}

func (h *Handler) nativeMetricRead(w http.ResponseWriter, r *http.Request, p Principal, _ string) {
	ctx := r.Context()
	if err := h.service.semanticAdmin(ctx, p); err != nil {
		failure(w, err)
		return
	}
	id := ID(r.PathValue("id"))
	if !id.Valid() {
		failure(w, ErrNotFound)
		return
	}
	var metric ManagedMetric
	revision, err := h.service.Store.get(ctx, metricKey(p.Workspace, id), &metric)
	if err != nil {
		failure(w, err)
		return
	}
	if metric.ID != id {
		failure(w, ErrUnavailable)
		return
	}
	if err := h.service.semanticAdmin(ctx, p); err != nil {
		failure(w, err)
		return
	}
	okay(w, nativeMetricSnapshot{metric, revision})
}

func (h *Handler) nativeMetricSave(w http.ResponseWriter, r *http.Request, p Principal, _ string) {
	var input struct {
		ID         ID               `json:"id,omitempty"`
		Datasource ID               `json:"datasource"`
		Revision   int64            `json:"revision"`
		Definition MetricDefinition `json:"definition"`
	}
	if !readBody(w, r, &input) {
		return
	}
	metric, revision, err := h.service.saveMetricDraft(r.Context(), p, input.ID, input.Datasource, input.Revision, input.Definition)
	if err != nil {
		failure(w, err)
		return
	}
	okay(w, nativeMetricSnapshot{metric, revision})
}

func (h *Handler) nativeMetricActivate(w http.ResponseWriter, r *http.Request, p Principal, _ string) {
	var input struct {
		Revision int64 `json:"revision"`
		Restore  int   `json:"restore_version,omitempty"`
	}
	if !readBody(w, r, &input) {
		return
	}
	metric, revision, err := h.service.activateMetric(r.Context(), p, ID(r.PathValue("id")), input.Revision, input.Restore)
	if err != nil {
		failure(w, err)
		return
	}
	okay(w, nativeMetricSnapshot{metric, revision})
}

func (h *Handler) nativeAsk(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	var input struct {
		Chat     ID            `json:"chat_id"`
		Question string        `json:"question"`
		Version  int           `json:"version"`
		Model    *ID           `json:"model_id,omitempty"`
		Window   *metricWindow `json:"window,omitempty"`
	}
	if !readBody(w, r, &input) {
		return
	}
	if p.EmbeddedApp != "" {
		failure(w, ErrUnauthenticated)
		return
	}
	if !input.Chat.Valid() || strings.TrimSpace(input.Question) == "" || len(input.Question) > 16000 ||
		input.Model != nil && !input.Model.Valid() {
		failure(w, ErrInvalidMetric)
		return
	}
	var selection *metricSelection
	if id := r.PathValue("id"); id != "" {
		if input.Model != nil {
			failure(w, ErrInvalidMetric)
			return
		}
		selection = &metricSelection{ID: ID(id), Version: input.Version, Window: input.Window}
	} else if input.Version != 0 || input.Window != nil {
		failure(w, ErrInvalidMetric)
		return
	}
	check := func(ctx context.Context) error {
		return h.currentIdentity(ctx, p, token)
	}
	record, err := h.service.ask(r.Context(), p, input.Chat, input.Question, input.Model, selection, check, nil)
	if err != nil {
		failure(w, err)
		return
	}
	okay(w, struct {
		Record
		Model *ID `json:"model_id,omitempty"`
	}{record, input.Model})
}
