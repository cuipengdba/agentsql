package chatbi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"time"
	"unicode"
)

type mobileSourceItem struct {
	ID       ID     `json:"record_id"`
	Question string `json:"question"`
	Audit    int64  `json:"audit_id"`
}
type mobileSourceList struct {
	Chat     ID                 `json:"chat_id"`
	Revision int64              `json:"revision"`
	Items    []mobileSourceItem `json:"items"`
}

// Join the original audit receipt with a fresh, policy-checked projection.
// Neither SQL nor saved data leaves the service while composing a screen.
func (s *Service) screenSources(ctx context.Context, p Principal, id ID) (mobileSourceList, error) {
	var out mobileSourceList
	if p.EmbeddedApp != "" || !id.Valid() {
		return out, ErrNotFound
	}
	raw, rev, err := s.chat(ctx, p, id)
	if err != nil {
		return out, err
	}
	if raw.Origin != 0 || !raw.Datasource.Valid() {
		return out, ErrNotFound
	}
	if raw.LeaseUntil.After(time.Now()) {
		return out, ErrConflict
	}
	safe, err := s.ReadChat(ctx, p, id, false)
	if err != nil {
		return out, err
	}
	if len(raw.Records) != len(safe.Records) {
		return out, ErrConflict
	}
	items := []mobileSourceItem{}
	for i := len(raw.Records) - 1; i >= 0; i-- {
		a, b := raw.Records[i], safe.Records[i]
		if a.ID != b.ID {
			return out, ErrConflict
		}
		if a.Chat != id || !a.ID.Valid() || a.Datasource != raw.Datasource || !b.Finish || b.Error != "" || b.Action != "" || b.SQL == "" || a.Data == nil || a.Data.Truncated || a.Data.AuditID <= 0 || len(a.Data.Data) == 0 || len(a.Data.Fields) == 0 {
			continue
		}
		q := []rune(strings.TrimSpace(b.Question))
		if len(q) > 120 {
			q = q[:120]
		}
		if len(q) > 0 {
			items = append(items, mobileSourceItem{a.ID, string(q), a.Data.AuditID})
		}
	}
	if err := s.chatUnchanged(ctx, p, id, rev); err != nil {
		return out, err
	}
	return mobileSourceList{id, rev, items}, nil
}

func (h *Handler) screenSources(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	out, err := h.service.screenSources(r.Context(), p, ID(r.PathValue("chat")))
	if err == nil {
		err = h.currentIdentity(r.Context(), p, token)
	}
	if err != nil {
		failure(w, err)
		return
	}
	okay(w, out)
}

func mobileTitle(v string) bool {
	return strings.TrimSpace(v) != "" && len([]rune(v)) <= 120 && strings.IndexFunc(v, func(c rune) bool { return unicode.IsControl(c) || unicode.Is(unicode.Cf, c) }) < 0
}

func (h *Handler) createMobileScreen(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	var req struct {
		Chat     ID     `json:"chat_id"`
		Revision int64  `json:"revision"`
		Key      string `json:"request_id"`
		Name     string `json:"name"`
		Cards    []struct {
			Record ID     `json:"record_id"`
			Title  string `json:"title"`
		} `json:"cards"`
	}
	if !readBody(w, r, &req) {
		return
	}
	if !validMobileRequestID(req.Key) || !req.Chat.Valid() || req.Revision < 1 || !mobileTitle(req.Name) || len(req.Cards) < 1 || len(req.Cards) > 6 {
		failure(w, ErrInvalidDashboard)
		return
	}
	ctx := r.Context()
	service := h.service
	sources, err := service.screenSources(ctx, p, req.Chat)
	if err != nil {
		failure(w, err)
		return
	}
	if sources.Revision != req.Revision {
		failure(w, ErrConflict)
		return
	}
	allowed := map[ID]bool{}
	for _, item := range sources.Items {
		allowed[item.ID] = true
	}
	sum := sha256.Sum256([]byte("mobile-screen/v1\x00" + string(p.Workspace) + "\x00" + string(p.User.ID) + "\x00" + req.Key))
	now := time.Now().UTC()
	d := Dashboard{ID: hex.EncodeToString(sum[:16]), Name: strings.TrimSpace(req.Name), ParentID: "root", Created: now, Updated: now}
	for _, c := range req.Cards {
		if !allowed[c.Record] || !mobileTitle(c.Title) {
			failure(w, ErrInvalidDashboard)
			return
		}
		delete(allowed, c.Record)
		d.Cards = append(d.Cards, DashboardCard{ID: string(c.Record), Kind: "table", Title: strings.TrimSpace(c.Title), RecordID: c.Record})
	}
	if err = service.dashboardCardsValid(ctx, p, nil, d.Cards); err != nil {
		failure(w, err)
		return
	}
	var checks recordReleaseChecks
	for _, c := range d.Cards {
		v, e := service.readRecord(ctx, p, c.RecordID, false, &checks)
		if e != nil {
			failure(w, e)
			return
		}
		if v.Chat != req.Chat || v.SQL == "" {
			failure(w, ErrConflict)
			return
		}
	}
	for _, check := range checks {
		if e := check(); e != nil {
			failure(w, e)
			return
		}
	}
	if err = h.currentIdentity(ctx, p, token); err != nil {
		failure(w, err)
		return
	}
	if err = service.Store.insertMobileScreen(ctx, p, d, req.Chat, req.Revision); err != nil {
		failure(w, err)
		return
	}
	if err = h.currentIdentity(ctx, p, token); err != nil {
		failure(w, err)
		return
	}
	okay(w, mobileScreenInfo{d.ID, d.Name})
}
