package chatbi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"
)

// One summary per authenticated Q&A request. No request bodies, query text,
// identity, raw errors, data source names, addresses, or model responses.
type supportSummary struct {
	Reference  ID              `json:"reference"`
	Route      string          `json:"route"`
	Started    time.Time       `json:"started"`
	DurationMS int64           `json:"duration_ms"`
	Steps      []executionStep `json:"steps"`
	Category   string          `json:"category"`
	DatabaseMS *int64          `json:"database_ms,omitempty"`
	AuditID    int64           `json:"audit_id,omitempty,string"`
}
type supportRun struct {
	supportSummary
	start time.Time
}
type supportKey struct{}

func supportFrom(ctx context.Context) *supportRun {
	run, _ := ctx.Value(supportKey{}).(*supportRun)
	return run
}
func (s *Service) supportWindow() time.Duration {
	days := 7
	if s.supportDays != nil {
		days = *s.supportDays
	}
	if days < 1 || days > 7 {
		return 0
	}
	return time.Duration(days) * 24 * time.Hour
}
func supportObject(workspace, ref ID) objectKey {
	return objectKey{"support-summary", string(workspace), "workspace", string(ref)}
}

// Keep a bounded encrypted history independent of the conversation and
// permission snapshots. Revision is for pruning only. Check the sealed time
// again at read time, including after a configuration change.
func (s *Store) saveSupport(ctx context.Context, workspace ID, summary supportSummary, window time.Duration) error {
	if window <= 0 || !workspace.Valid() || !summary.Reference.Valid() {
		return ErrUnavailable
	}
	key := supportObject(workspace, summary.Reference)
	body, err := s.seal(key, summary)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ErrUnavailable
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `INSERT INTO chatbi_objects(kind,scope,owner,id,revision,body) VALUES(?,?,?,?,?,?)`, key.Kind, key.Scope, key.Owner, key.ID, summary.Started.UnixMilli(), body); err != nil {
		return ErrUnavailable
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM chatbi_objects WHERE kind=? AND scope=? AND owner=? AND
 (revision<=? OR id IN (SELECT id FROM chatbi_objects WHERE kind=? AND scope=? AND owner=? ORDER BY revision DESC,id DESC LIMIT -1 OFFSET 1024))`,
		key.Kind, key.Scope, key.Owner, time.Now().Add(-window).UnixMilli(), key.Kind, key.Scope, key.Owner); err != nil {
		return ErrUnavailable
	}
	return tx.Commit()
}
func (s *Store) pruneSupport(ctx context.Context, window time.Duration) error {
	if window <= 0 {
		_, err := s.db.ExecContext(ctx, `DELETE FROM chatbi_objects WHERE kind='support-summary'`)
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM chatbi_objects WHERE kind='support-summary' AND revision<=?`, time.Now().Add(-window).UnixMilli())
	return err
}

// Preserve streaming capability and ResponseController unwrapping. The
// status only supplies a fallback for requests without a classified error.
type supportWriter struct {
	http.ResponseWriter
	run *supportRun
}

func (w *supportWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *supportWriter) classify(err error) {
	code := questionFailureCode(err)
	if errors.Is(err, context.Canceled) {
		code = "interrupted"
	}
	if code == "" {
		code = "unknown"
	}
	w.run.Category = code
}
func (w *supportWriter) WriteHeader(code int) {
	if w.run.Category == "" {
		if code >= 200 && code < 300 {
			w.run.Category = "completed"
		} else {
			w.run.Category = "unknown"
		}
	}
	w.ResponseWriter.WriteHeader(code)
}
func markSupportError(w http.ResponseWriter, err error) {
	if target, ok := w.(interface{ classify(error) }); ok {
		target.classify(err)
	}
}

func (h *Handler) withSupport(w http.ResponseWriter, r *http.Request, p Principal, token string, next authorizedHandler) {
	run := supportFrom(r.Context())
	window := h.service.supportWindow()
	if run == nil || window == 0 || p.EmbeddedApp != "" || p.VisitorScope != "" || p.mobileProof != "" {
		next(w, r, p, token)
		return
	}
	run.Steps = []executionStep{{"authentication", time.Since(run.start).Milliseconds(), "success"}}
	writer := &supportWriter{w, run}
	var out http.ResponseWriter = writer
	if stream, ok := w.(http.Flusher); ok {
		out = struct {
			*supportWriter
			http.Flusher
		}{writer, stream}
	}
	next(out, r, p, token)
	run.DurationMS = time.Since(run.start).Milliseconds()
	if r.Context().Err() != nil {
		writer.classify(r.Context().Err())
	}
	if run.Category == "" {
		run.Category = "unknown"
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), time.Second)
	defer cancel()
	if err := h.service.Store.saveSupport(ctx, p.Workspace, run.supportSummary, window); err != nil {
		slog.Warn("chatbi support summary unavailable", "reference", run.Reference)
	}
}

// Only local Q&A workspace administrators may retrieve a single summary.
// A reference is never an authorization credential. Reads require a durable
// audit event, including a failed lookup for a valid but unavailable code.
func (h *Handler) supportLookup(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	w.Header().Set("Cache-Control", "private, no-store")
	ctx := r.Context()
	svc := h.service
	if p.mobileProof != "" || p.webProof != "" || p.EmbeddedApp != "" || !p.User.Admin || svc.semanticAdmin(ctx, p) != nil {
		failure(w, ErrNotFound)
		return
	}
	window := svc.supportWindow()
	var input struct {
		Reference ID `json:"reference"`
	}
	if !readBody(w, r, &input) {
		return
	}
	if window <= 0 || !input.Reference.Valid() {
		failure(w, ErrNotFound)
		return
	}
	var summary supportSummary
	_, err := svc.Store.get(ctx, supportObject(p.Workspace, input.Reference), &summary)
	if err != nil && !errors.Is(err, ErrNotFound) {
		failure(w, ErrUnavailable)
		return
	}
	age := time.Since(summary.Started)
	found := err == nil && summary.Reference == input.Reference && age >= 0 && age < window
	if err := h.currentIdentity(ctx, p, token); err != nil {
		failure(w, err)
		return
	}
	id, err := newID()
	if err != nil || svc.Store.put(ctx, objectKey{"management-audit", "system", "system", string(id)}, map[string]any{
		"action": "support.read", "actor": p.User.ID, "workspace": p.Workspace, "reference": input.Reference,
		"found": found, "time": time.Now().UTC(),
	}, 0) != nil {
		failure(w, ErrUnavailable)
		return
	}
	if !found || svc.semanticAdmin(ctx, p) != nil || h.currentIdentity(ctx, p, token) != nil {
		failure(w, ErrNotFound)
		return
	}
	okay(w, map[string]any{"version": h.version, "summary": summary})
}
