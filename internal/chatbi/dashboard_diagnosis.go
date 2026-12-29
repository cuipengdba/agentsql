package chatbi

import (
	"context"
	"errors"
	"net/http"
	"time"
)

type cardHealth struct {
	Status  string     `json:"status"`
	Success *time.Time `json:"last_success,omitempty"`
}

type dashboardHealth struct {
	DashboardView
	Status map[string]cardHealth `json:"card_status"`
}

func classifyCard(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrUnauthenticated), errors.Is(err, ErrGatewaySourceDenied):
		return "restricted"
	case errors.Is(err, ErrConflict), errors.Is(err, ErrInvalidMetric):
		return "changed"
	default:
		return "unavailable"
	}
}

func (s *Service) boardSnapshot(ctx context.Context, p Principal, id string) (Dashboard, []DashboardCard, func() error, error) {
	var board Dashboard
	if !validDashboardID(id) || p.EmbeddedApp != "" {
		return board, nil, nil, ErrNotFound
	}
	if err := s.live(ctx, p); err != nil {
		return board, nil, nil, err
	}
	key := dashboardKey(p, id)
	rev, digest, err := s.Store.getWithDigest(ctx, key, &board)
	if err != nil {
		return Dashboard{}, nil, nil, err
	}
	if board.ID != id {
		return Dashboard{}, nil, nil, ErrUnavailable
	}
	board.Revision = rev
	cards, err := dashboardAllCards(board.Cards)
	return board, cards, func() error {
		next, hash, e := s.Store.getWithDigest(ctx, key, new(Dashboard))
		if e != nil {
			return e
		}
		if next != rev || digest != hash {
			return ErrConflict
		}
		return s.live(ctx, p)
	}, err
}

// The native owner view permits partial results. Presentations, exports,
// shares, embedded clients and mobile keep the stricter atomic contract.
func (s *Service) dashboardHealth(ctx context.Context, p Principal, id string) (dashboardHealth, error) {
	ctx = context.WithValue(ctx, fixtureCardKey{}, true)
	board, cards, guard, err := s.boardSnapshot(ctx, p, id)
	if err != nil {
		return dashboardHealth{}, err
	}
	out := dashboardHealth{DashboardView{Dashboard: board, Results: map[string]QueryData{}, Metrics: map[string]metricRecord{}}, map[string]cardHealth{}}
	checks := map[string]recordReleaseChecks{}
	for _, card := range cards {
		if ctx.Err() != nil {
			return dashboardHealth{}, ctx.Err()
		}
		if card.RecordID == "" {
			continue
		}
		var verify recordReleaseChecks
		record, err := s.readRecord(ctx, p, card.RecordID, true, &verify)
		if err != nil {
			out.Status[card.ID] = cardHealth{Status: classifyCard(err)}
			continue
		}
		if record.Data == nil || record.Data.AuditID <= 0 || record.SQL == "" || record.Error != "" {
			out.Status[card.ID] = cardHealth{Status: "changed"}
			continue
		}
		checks[card.ID] = verify
		out.Results[card.ID] = *record.Data
		if record.Metric != nil {
			out.Metrics[card.ID] = *record.Metric
		}
		at := time.Now().UTC()
		state := "ok"
		if len(record.Data.Data) == 0 {
			state = "empty"
		}
		out.Status[card.ID] = cardHealth{Status: state, Success: &at}
	}
	for id, verify := range checks {
		if err := checkScreenRelease(verify); err != nil {
			delete(out.Results, id)
			delete(out.Metrics, id)
			out.Status[id] = cardHealth{Status: classifyCard(err)}
		}
	}
	if err := guard(); err != nil {
		return dashboardHealth{}, err
	}
	return out, nil
}

// Recheck both origins against current policy without running their SQL.
func (h *Handler) compareCard(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	var req struct {
		Revision int64  `json:"revision"`
		Card     string `json:"card"`
		Answer   ID     `json:"answer"`
	}
	if !readBody(w, r, &req) {
		return
	}
	ctx := r.Context()
	board, cards, guard, err := h.service.boardSnapshot(ctx, p, r.PathValue("id"))
	if err != nil || board.Revision != req.Revision || !req.Answer.Valid() {
		failure(w, ErrNotFound)
		return
	}
	var record ID
	for _, c := range cards {
		if c.ID == req.Card {
			record = c.RecordID
			break
		}
	}
	if !record.Valid() {
		failure(w, ErrNotFound)
		return
	}
	var checks recordReleaseChecks
	var pair [2]Record
	for i, id := range []ID{record, req.Answer} {
		item, e := h.service.readRecord(ctx, p, id, false, &checks)
		if e != nil || item.Metric == nil || item.SQL == "" || !item.Finish || item.Action != "" || item.Error != "" {
			failure(w, ErrNotFound)
			return
		}
		pair[i] = item
	}
	a, b := pair[0], pair[1]
	if a.Metric.ID != b.Metric.ID || a.Datasource != b.Datasource || checkScreenRelease(checks) != nil || guard() != nil || h.currentIdentity(ctx, p, token) != nil {
		failure(w, ErrNotFound)
		return
	}
	okay(w, map[string]any{"source": a.Datasource, "card": a.Metric, "answer": b.Metric})
}
