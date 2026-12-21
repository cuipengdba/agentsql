package chatbi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

type screenCardInput struct {
	Kind     string `json:"kind"`
	Title    string `json:"title"`
	RecordID ID     `json:"record_id"`
	Span     int    `json:"span"`
}

type screenAppendInput struct {
	Name     string            `json:"name"`
	Revision int64             `json:"revision"`
	Cards    []screenCardInput `json:"cards"`
}

type screenCandidate struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Revision int64           `json:"revision"`
	Cards    []DashboardCard `json:"cards"`
}

func readScreenInput(w http.ResponseWriter, r *http.Request, input any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536))
	decoder.DisallowUnknownFields()
	if decoder.Decode(input) != nil || decoder.Decode(new(any)) != io.EOF {
		failure(w, ErrInvalidDashboard)
		return false
	}
	return true
}

func screenUser(p Principal, token string) bool {
	return p.EmbeddedApp == "" && p.VisitorScope == "" && p.User.Origin == 0 && !strings.HasPrefix(token, "Ask ")
}

func screenTitle(value string) bool {
	return strings.TrimSpace(value) == value && mobileTitle(value)
}

func uniqueScreenRecords(cards []DashboardCard) bool {
	seen := map[ID]bool{}
	for _, c := range cards {
		if !c.RecordID.Valid() || seen[c.RecordID] {
			return false
		}
		seen[c.RecordID] = true
	}
	return true
}

func (s *Service) privateScreen(ctx context.Context, p Principal, id string) (Dashboard, guardedReference, error) {
	var d Dashboard
	k := dashboardKey(p, id)
	revision, digest, err := s.Store.getWithDigest(ctx, k, &d)
	if err != nil || d.ID != id || !mobileScreenLayout(d) || !uniqueScreenRecords(d.Cards) || len(d.Cards) >= 6 {
		return Dashboard{}, guardedReference{}, ErrNotFound
	}
	if _, err := s.Store.get(ctx, dashboardShareKey(p, id), new(DashboardShare)); !errors.Is(err, ErrNotFound) {
		return Dashboard{}, guardedReference{}, ErrNotFound
	}
	if grant, _, err := s.Store.readScreenLink(ctx, p.Workspace, id); err != nil || grant.live(id, revision, digest) {
		return Dashboard{}, guardedReference{}, ErrNotFound
	}
	d.Revision = revision
	return d, guardedReference{k, digest}, nil
}

func (s *Service) screenRecordChecks(ctx context.Context, p Principal, cards []DashboardCard, readData bool, checks *recordReleaseChecks, refs *[]guardedReference) error {
	for _, c := range cards {
		rec, err := s.readRecord(ctx, p, c.RecordID, readData, checks)
		if err != nil || !rec.Finish || rec.Error != "" || rec.SQL == "" || rec.Action != "" || rec.FirstChat {
			return ErrNotFound
		}
		if readData && (rec.Data == nil || rec.Data.AuditID <= 0 || rec.Data.Truncated || len(rec.Data.Data) == 0) {
			return ErrInvalidDashboard
		}
		var chat Chat
		key := chatKey(p, rec.Chat)
		_, digest, err := s.Store.getWithDigest(ctx, key, &chat)
		if err != nil || chat.Origin != 0 || chat.LeaseUntil.After(time.Now()) {
			return ErrNotFound
		}
		approved := false
		for _, r := range chat.Records {
			if r.ID == rec.ID && r.Data != nil && r.Data.AuditID > 0 && !r.Data.Truncated && len(r.Data.Data) > 0 {
				approved = true
				break
			}
		}
		if !approved {
			return ErrNotFound
		}
		if refs != nil {
			*refs = append(*refs, guardedReference{key, digest})
		}
	}
	return nil
}

func checkScreenRelease(checks recordReleaseChecks) error {
	for _, check := range checks {
		if err := check(); err != nil {
			return ErrNotFound
		}
	}
	return nil
}

func (h *Handler) appendableScreens(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	w.Header().Set("Cache-Control", "private, no-store")
	if !screenUser(p, token) {
		failure(w, ErrNotFound)
		return
	}
	ctx := r.Context()
	boards, err := h.service.Dashboards(ctx, p)
	if err != nil {
		failure(w, err)
		return
	}
	result := make([]screenCandidate, 0)
	var checks recordReleaseChecks
	var proofs []guardedReference
	for _, d := range boards {
		current, ref, err := h.service.privateScreen(ctx, p, d.ID)
		if err != nil {
			continue
		}
		var currentChecks recordReleaseChecks
		if h.service.screenRecordChecks(ctx, p, current.Cards, false, &currentChecks, nil) != nil {
			continue
		}
		result = append(result, screenCandidate{current.ID, current.Name, current.Revision, current.Cards})
		checks = append(checks, currentChecks...)
		proofs = append(proofs, ref)
		if len(result) == 50 {
			break
		}
	}
	for _, ref := range proofs {
		if _, now, err := h.service.privateScreen(ctx, p, ref.Key.ID); err != nil || now != ref {
			failure(w, ErrConflict)
			return
		}
	}
	if checkScreenRelease(checks) != nil || h.currentIdentity(ctx, p, token) != nil {
		failure(w, ErrNotFound)
		return
	}
	okay(w, result)
}

func (h *Handler) appendScreen(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	w.Header().Set("Cache-Control", "private, no-store")
	if !screenUser(p, token) {
		failure(w, ErrNotFound)
		return
	}
	var in screenAppendInput
	if !readScreenInput(w, r, &in) {
		return
	}
	if len(in.Cards) < 1 || len(in.Cards) > 6 {
		failure(w, ErrInvalidDashboard)
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	var board Dashboard
	var refs []guardedReference
	action := "screen.append"
	if id == "" {
		if !screenTitle(in.Name) || in.Revision != 0 {
			failure(w, ErrInvalidDashboard)
			return
		}
		generated, err := newDashboardID()
		if err != nil {
			failure(w, err)
			return
		}
		id = generated
		board = Dashboard{ID: id, Name: in.Name, ParentID: "root", Created: time.Now().UTC()}
		action = "screen.create"
	} else {
		if !validDashboardID(id) || in.Name != "" || in.Revision < 1 {
			failure(w, ErrInvalidDashboard)
			return
		}
		existing, ref, err := h.service.privateScreen(ctx, p, id)
		if err != nil {
			failure(w, err)
			return
		}
		if existing.Revision != in.Revision {
			failure(w, ErrConflict)
			return
		}
		refs = append(refs, ref)
		board = existing
	}
	if len(board.Cards)+len(in.Cards) > 6 {
		failure(w, ErrInvalidDashboard)
		return
	}
	for _, card := range in.Cards {
		if !screenTitle(card.Title) || card.Span < 1 || card.Span > 2 || !card.RecordID.Valid() {
			failure(w, ErrInvalidDashboard)
			return
		}
		cid, err := newDashboardID()
		if err != nil {
			failure(w, err)
			return
		}
		board.Cards = append(board.Cards, DashboardCard{ID: cid, RecordID: card.RecordID, Title: card.Title, Kind: card.Kind, Span: card.Span})
	}
	if !mobileScreenLayout(board) || !uniqueScreenRecords(board.Cards) {
		failure(w, ErrInvalidDashboard)
		return
	}
	var checks recordReleaseChecks
	if err := h.service.screenRecordChecks(ctx, p, board.Cards, true, &checks, &refs); err != nil {
		failure(w, err)
		return
	}
	if checkScreenRelease(checks) != nil || h.currentIdentity(ctx, p, token) != nil {
		failure(w, ErrNotFound)
		return
	}
	board.Updated = time.Now().UTC()
	key := dashboardKey(p, id)
	write := screenWrite{key, board, in.Revision}
	absent := []objectKey{dashboardShareKey(p, id)}
	grant, ref, err := h.service.Store.readScreenLink(ctx, p.Workspace, id)
	if err != nil || grant.valid(id) && grant.View.DashboardRevision == in.Revision {
		failure(w, ErrConflict)
		return
	}
	if grant.View.Revision > 0 {
		refs = append(refs, ref)
	} else {
		absent = append(absent, screenLinkKey(p.Workspace, id))
	}
	if err := h.service.Store.screenCommit(ctx, p, []screenWrite{write}, refs, absent, action, id); err != nil {
		failure(w, err)
		return
	}
	if checkScreenRelease(checks) != nil || h.currentIdentity(ctx, p, token) != nil {
		failure(w, ErrNotFound)
		return
	}
	board.Revision++
	okay(w, board)
}
