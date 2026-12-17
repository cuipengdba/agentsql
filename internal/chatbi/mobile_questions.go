package chatbi

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const mobileMetricScope = "all_authorized"

var mobileRequestPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

func validMobileRequestID(id string) bool {
	return mobileRequestPattern.MatchString(id)
}

func (h *Handler) mobileAsk(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	var input struct {
		Chat      ID     `json:"chat_id"`
		Question  string `json:"question"`
		RequestID string `json:"request_id"`
		Metric    *struct {
			ID        ID     `json:"id"`
			Version   int    `json:"version"`
			TimeScope string `json:"time_scope"`
		} `json:"metric,omitempty"`
	}
	if !readBody(w, r, &input) {
		return
	}
	if !validMobileRequestID(input.RequestID) || !input.Chat.Valid() ||
		strings.TrimSpace(input.Question) == "" || len(input.Question) > 16000 {
		writeJSON(w, http.StatusUnprocessableEntity, "Invalid question request")
		return
	}
	check := func(ctx context.Context) error { return h.currentIdentity(ctx, p, token) }
	var selected *metricSelection
	if m := input.Metric; m != nil {
		if !m.ID.Valid() || m.Version < 1 || m.Version > maxMetricVersions || m.TimeScope != mobileMetricScope {
			writeJSON(w, http.StatusUnprocessableEntity, "Invalid metric selection")
			return
		}
		selected = &metricSelection{ID: m.ID, Version: m.Version}
	}
	record, err := h.service.askTracked(r.Context(), p, input.Chat, input.Question, nil, selected, check, nil, input.RequestID)
	if err != nil {
		failure(w, err)
		return
	}
	if record.MobileRequestID != input.RequestID || record.Chat != input.Chat ||
		!record.Finish || record.Error != "" || record.Data == nil || record.Data.AuditID <= 0 {
		failure(w, ErrUnavailable)
		return
	}
	if selected != nil && (record.Metric == nil || record.Metric.metricSelection != *selected) {
		failure(w, ErrUnavailable)
		return
	}
	okay(w, map[string]any{
		"metric":     record.Metric,
		"request_id": record.MobileRequestID, "chat_id": record.Chat, "datasource": record.Datasource,
		"finish": true, "error": "", "data": record.Data,
	})
}

// Reading a receipt cannot run the original SQL. Never reflect the question,
// SQL, stored rows or raw provider errors into this response.
func (h *Handler) mobileQuestionStatus(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	ctx := r.Context()
	id, nonce := ID(r.PathValue("chat")), r.PathValue("request")
	if p.EmbeddedApp != "" || !id.Valid() || !validMobileRequestID(nonce) {
		failure(w, ErrNotFound)
		return
	}
	chat, rev, err := h.service.chat(ctx, p, id)
	if err != nil || chat.Origin != 0 {
		if err == nil {
			err = ErrNotFound
		}
		failure(w, err)
		return
	}
	state := "missing"
	for _, rec := range chat.Records {
		if rec.MobileRequestID != nonce {
			continue
		}
		switch {
		case !rec.Finish && chat.LeaseUntil.After(time.Now()):
			state = "running"
		case !rec.Finish:
			state = "interrupted"
		case rec.Error != "":
			state = "failed"
		default:
			current, err := h.service.Record(ctx, p, rec.ID, false)
			if err != nil {
				failure(w, err)
				return
			}
			if current.SQL == "" || current.Error != "" || current.Chat != id || current.MobileRequestID != nonce {
				failure(w, ErrNotFound)
				return
			}
			state = "completed"
		}
		break
	}
	if err := h.service.chatUnchanged(ctx, p, id, rev); err != nil {
		failure(w, err)
		return
	}
	if err := h.currentIdentity(ctx, p, token); err != nil {
		failure(w, err)
		return
	}
	okay(w, map[string]any{"chat_id": id, "request_id": nonce, "state": state})
}
