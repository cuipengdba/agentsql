package chatbi

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// Trace metadata is sealed separately. Record is also serialized in history,
// embedded pages and exports, so it must never carry internal evidence.
type executionStep struct {
	Stage      string `json:"stage"`
	DurationMS int64  `json:"duration_ms"`
	Status     string `json:"status"`
}

type executionSummary struct {
	RecordID ID              `json:"record_id"`
	Start    time.Time       `json:"start_time"`
	Finish   time.Time       `json:"finish_time"`
	Duration float64         `json:"duration"`
	Tokens   int             `json:"total_tokens"`
	Status   string          `json:"status"`
	Steps    []executionStep `json:"steps"`
}

type executionEvidence struct {
	SQL              *executionSQL
	Summary          executionSummary
	Chat, Datasource ID
	Fingerprint      string
	Schema           [32]byte
	Target           enterpriseTarget
}

type executionObservationKey struct{}

type executionTimer struct {
	evidence executionEvidence
	stage    string
	since    time.Time
}

func executionKey(p Principal, id ID) objectKey {
	return objectKey{"execution-evidence", string(p.Workspace), string(p.User.ID), string(id)}
}

func executionSchema(columns []Column) [32]byte {
	raw, _ := json.Marshal(columns)
	return sha256.Sum256(raw)
}

func (timer *executionTimer) end(status string) {
	timer.evidence.Summary.Steps = append(timer.evidence.Summary.Steps, executionStep{timer.stage, time.Since(timer.since).Milliseconds(), status})
}

func (timer *executionTimer) next(stage string) {
	timer.end("success")
	timer.stage, timer.since = stage, time.Now()
}

func (timer *executionTimer) save(ctx context.Context, s *Store, p Principal, record Record, fingerprint string) error {
	if p.EmbeddedApp != "" || p.VisitorScope != "" || fingerprint == "" || record.FinishedAt == nil {
		return nil
	}
	status := "success"
	if record.Error != "" {
		status = "failed"
	}
	timer.end(status)
	e := &timer.evidence
	e.Chat, e.Datasource, e.Fingerprint = record.Chat, record.Datasource, fingerprint
	e.Summary.RecordID = record.ID
	e.Summary.Start, e.Summary.Finish = record.Created, *record.FinishedAt
	e.Summary.Duration, e.Summary.Tokens, e.Summary.Status = record.Duration, record.TotalTokens, status
	return s.put(ctx, executionKey(p, record.ID), e, 0)
}

func (e executionEvidence) matches(record Record) bool {
	summary := e.Summary
	if !record.Finish || record.FirstChat || record.Action != "" || record.FinishedAt == nil || record.Chat != e.Chat || record.Datasource != e.Datasource ||
		record.ID != summary.RecordID || !record.Created.Equal(summary.Start) || !record.FinishedAt.Equal(summary.Finish) || record.Duration != summary.Duration ||
		record.TotalTokens != summary.Tokens || e.Fingerprint == "" || len(summary.Steps) < 1 || len(summary.Steps) > 6 {
		return false
	}
	status := "success"
	if record.Error != "" {
		status = "failed"
	}
	if summary.Status != status {
		return false
	}
	for i, step := range summary.Steps {
		switch step.Stage {
		case "metadata", "grounding", "model", "metric", "controlled_query", "result_check":
		default:
			return false
		}
		expected := "success"
		if i == len(summary.Steps)-1 {
			expected = status
		}
		if step.Status != expected || step.DurationMS < 0 {
			return false
		}
	}
	return true
}

func (h *Handler) recordExecution(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	w.Header().Set("Cache-Control", "private, no-store")
	id := ID(r.PathValue("id"))
	if !id.Valid() || p.EmbeddedApp != "" || p.VisitorScope != "" || strings.HasPrefix(token, "Ask ") {
		failure(w, ErrNotFound)
		return
	}
	result, err := h.authorizedExecution(r.Context(), p, token, id, strings.HasSuffix(r.URL.Path, "/execution-sql"))
	if err != nil {
		failure(w, ErrNotFound)
		return
	}
	okay(w, result)
}

// No historical data replay. Re-read the owner, current encrypted binding,
// policy fingerprint, visible schema and profile before releasing evidence.
func (h *Handler) authorizedExecution(ctx context.Context, p Principal, token string, id ID, showSQL bool) (any, error) {
	denied := executionSummary{}
	s := h.service
	settings, err := s.Store.ChatSettings(ctx)
	if err != nil || showSQL && !settings.ShowSQL || !showSQL && !settings.ShowLog {
		return denied, ErrNotFound
	}
	var evidence executionEvidence
	if _, err := s.Store.get(ctx, executionKey(p, id), &evidence); err != nil || evidence.Summary.RecordID != id {
		return denied, ErrNotFound
	}
	var chatID ID
	if _, err := s.Store.get(ctx, recordKey(p, id), &chatID); err != nil || chatID != evidence.Chat {
		return denied, ErrNotFound
	}
	chat, chatRevision, err := s.chat(ctx, p, chatID)
	if err != nil || chat.Origin != 0 || chat.Datasource != evidence.Datasource {
		return denied, ErrNotFound
	}
	ctx, err = s.knowledgeContext(ctx, p, chat)
	if err != nil {
		return denied, ErrNotFound
	}
	var record Record
	for _, r := range chat.Records {
		if r.ID == id {
			record = r
			break
		}
	}
	if !evidence.matches(record) {
		return denied, ErrNotFound
	}
	b, revision, digest, err := s.bindingSnapshot(ctx, p, chat.Datasource)
	if err != nil {
		return denied, ErrNotFound
	}
	if evidence.Target.Binding != "" {
		ctx = context.WithValue(ctx, enterpriseTargetKey{}, evidence.Target)
	}
	columns, rules, err := s.semanticSchemaWithPermissionSnapshot(ctx, p, b)
	if err != nil || len(columns) == 0 || executionSchema(columns) != evidence.Schema {
		return denied, ErrNotFound
	}
	if record.Error == "" {
		match, err := s.recordMatchesCurrentPolicy(ctx, p, id, evidence.Fingerprint)
		if err != nil || !match || record.SQL == "" {
			return denied, ErrNotFound
		}
	}
	if showSQL && !evidence.verifiedSQL(record, b.Dialect, columns) {
		return denied, ErrNotFound
	}
	if s.modelContextUnchanged(ctx, p, digest, rules, evidence.Fingerprint) != nil || s.bindingUnchanged(ctx, p, b, revision, digest) != nil ||
		s.dataPermissionUnchanged(ctx, p.Workspace, rules) != nil || s.chatUnchanged(ctx, p, chatID, chatRevision) != nil {
		return denied, ErrNotFound
	}
	settings, err = s.Store.ChatSettings(ctx)
	if err != nil || showSQL && !settings.ShowSQL || !showSQL && !settings.ShowLog || h.currentIdentity(ctx, p, token) != nil {
		return denied, ErrNotFound
	}
	if showSQL {
		return evidence.SQL, nil
	}
	return evidence.Summary, nil
}
