package chatbi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Published menu entries retain an exact, already-authorized link revision.
// Approval is discovery only. No menu entry ever adds a recipient.
type screenEvent struct {
	Action string    `json:"action"`
	Actor  ID        `json:"actor_id"`
	Time   time.Time `json:"time"`
	Reason string    `json:"reason"`
}
type screenPublication struct {
	Dashboard         string        `json:"dashboard_id"`
	Name              string        `json:"name,omitempty"`
	Owner             ID            `json:"owner_id,omitempty"`
	Revision          int64         `json:"revision"`
	DashboardRevision int64         `json:"dashboard_revision,omitempty"`
	LinkRevision      int64         `json:"link_revision,omitempty"`
	Expires           *time.Time    `json:"expires_at,omitempty"`
	Status            string        `json:"status"`
	Reason            string        `json:"reason,omitempty"`
	Updated           *time.Time    `json:"updated_at,omitempty"`
	Events            []screenEvent `json:"events"`
}
type screenDecision struct {
	Action            string `json:"action"`
	Revision          *int64 `json:"revision"`
	DashboardRevision int64  `json:"dashboard_revision"`
	LinkRevision      int64  `json:"link_revision"`
	Reason            string `json:"reason"`
}
type screenMenuItem struct {
	Dashboard string     `json:"dashboard_id"`
	Name      string     `json:"name"`
	Expires   *time.Time `json:"expires_at"`
}

func publicationKey(ws ID, id string) objectKey {
	return objectKey{"screen-publication", string(ws), "workspace", id}
}
func (s *Store) publication(ctx context.Context, ws ID, id string) (screenPublication, guardedReference, error) {
	var pub screenPublication
	key := publicationKey(ws, id)
	rev, digest, err := s.getWithDigest(ctx, key, &pub)
	if errors.Is(err, ErrNotFound) {
		return screenPublication{Dashboard: id, Status: "none", Events: []screenEvent{}}, guardedReference{}, nil
	}
	if err != nil || pub.Dashboard != id || pub.Revision != rev || !pub.Owner.Valid() {
		return screenPublication{}, guardedReference{}, ErrUnavailable
	}
	return pub, guardedReference{key, digest}, nil
}

func (h *Handler) screenPublication(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	w.Header().Set("Cache-Control", "private, no-store")
	id := r.PathValue("id")
	review := strings.HasPrefix(r.URL.Path, "/api/v1/agentsql/screen-reviews/")
	s := h.service
	ctx := r.Context()
	if !validDashboardID(id) || !screenUser(p, token) || review && s.semanticAdmin(ctx, p) != nil {
		failure(w, ErrNotFound)
		return
	}
	pub, prior, err := s.Store.publication(ctx, p.Workspace, id)
	if err != nil {
		failure(w, err)
		return
	}
	if review {
		if pub.Revision == 0 || pub.Owner == p.User.ID {
			failure(w, ErrNotFound)
			return
		}
	} else if pub.Owner != "" && pub.Owner != p.User.ID {
		failure(w, ErrNotFound)
		return
	}
	if !review && pub.Revision == 0 {
		var board Dashboard
		if _, err := s.Store.get(ctx, dashboardKey(p, id), &board); err != nil || board.ID != id {
			failure(w, ErrNotFound)
			return
		}
	}
	if r.Method == http.MethodGet {
		if h.currentIdentity(ctx, p, token) != nil {
			failure(w, ErrUnauthenticated)
			return
		}
		okay(w, pub)
		return
	}
	var input screenDecision
	if !readScreenInput(w, r, &input) {
		return
	}
	if input.Revision == nil || *input.Revision != pub.Revision {
		failure(w, ErrConflict)
		return
	}
	reason := strings.TrimSpace(input.Reason)
	if reason == "" || len([]rune(reason)) > 200 || strings.IndexFunc(reason, func(c rune) bool { return unicode.IsControl(c) || unicode.Is(unicode.Cf, c) }) >= 0 {
		failure(w, ErrInvalidDashboard)
		return
	}
	refs := []guardedReference{}
	if pub.Revision > 0 {
		refs = append(refs, prior)
	}
	grant, grantRef, err := s.Store.readScreenLink(ctx, p.Workspace, id)
	if err != nil {
		failure(w, err)
		return
	}
	var revoke *screenWrite
	switch input.Action {
	case "submit", "approve":
		if input.Action == "submit" {
			if review || pub.Status == "pending" || pub.Status == "published" {
				failure(w, ErrConflict)
				return
			}
			pub.Owner, pub.DashboardRevision, pub.LinkRevision = p.User.ID, input.DashboardRevision, input.LinkRevision
			pub.Status = "pending"
		} else {
			if !review || pub.Status != "pending" {
				failure(w, ErrConflict)
				return
			}
			pub.Status = "published"
		}
		if grant.Owner != pub.Owner || grant.View.Revision != pub.LinkRevision || !grant.valid(id) {
			failure(w, ErrConflict)
			return
		}
		user, _, err := s.Store.User(ctx, pub.Owner)
		if err != nil || user.ID != pub.Owner || !user.canUse(p.Workspace) {
			failure(w, ErrNotFound)
			return
		}
		owner := Principal{User: user, Workspace: p.Workspace}
		key := dashboardKey(owner, id)
		var d Dashboard
		rev, digest, err := s.Store.getWithDigest(ctx, key, &d)
		if err != nil || d.ID != id || rev != pub.DashboardRevision || !grant.live(id, rev, digest) {
			failure(w, ErrConflict)
			return
		}
		plan, err := s.screenSharePlan(ctx, owner, d, grant.View.Viewers)
		if err != nil || !slices.Equal(plan.pins, grant.Pins) || checkScreenRelease(plan.checks) != nil || !s.screenPinsCurrent(ctx, p.Workspace, plan.pins) {
			failure(w, ErrNotFound)
			return
		}
		refs = append(refs, grantRef, guardedReference{key, digest})
		refs = append(refs, screenPinRefs(p.Workspace, plan.pins)...)
		pub.Name, pub.Expires = d.Name, grant.View.ExpiresAt
	case "reject":
		if !review || pub.Status != "pending" {
			failure(w, ErrConflict)
			return
		}
		pub.Status = "rejected"
	case "withdraw", "offline":
		if input.Action == "withdraw" && (review || pub.Status != "pending" && pub.Status != "published") ||
			input.Action == "offline" && (!review || pub.Status != "published") {
			failure(w, ErrConflict)
			return
		}
		if pub.Status == "published" && grant.Owner == pub.Owner && grant.View.Revision == pub.LinkRevision {
			refs = append(refs, grantRef)
			revoke = &screenWrite{screenLinkKey(p.Workspace, id), inactiveScreenLink(pub.Owner, pub.LinkRevision+1), pub.LinkRevision}
		}
		pub.Status = "withdrawn"
		if review {
			pub.Status = "offline"
		}
	default:
		failure(w, ErrInvalidDashboard)
		return
	}
	now := time.Now().UTC()
	if pub.Status == "published" && (pub.Expires == nil || !now.Before(*pub.Expires)) {
		failure(w, ErrConflict)
		return
	}
	pub.Revision++
	pub.Updated, pub.Reason = &now, reason
	pub.Events = append(pub.Events, screenEvent{input.Action, p.User.ID, now, reason})
	if len(pub.Events) > 32 {
		pub.Events = pub.Events[len(pub.Events)-32:]
	}
	writes := []screenWrite{{publicationKey(p.Workspace, id), pub, pub.Revision - 1}}
	if revoke != nil {
		writes = append(writes, *revoke)
	}
	if h.currentIdentity(ctx, p, token) != nil || review && s.semanticAdmin(ctx, p) != nil {
		failure(w, ErrUnauthenticated)
		return
	}
	if err := s.Store.screenCommit(ctx, p, writes, refs, nil, "screen.publication."+input.Action, id); err != nil {
		failure(w, err)
		return
	}
	okay(w, pub)
}

func (h *Handler) screenCatalog(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	w.Header().Set("Cache-Control", "private, no-store")
	s := h.service
	ctx := r.Context()
	review := r.URL.Path == "/api/v1/agentsql/screen-reviews"
	if !screenUser(p, token) || review && s.semanticAdmin(ctx, p) != nil {
		failure(w, ErrNotFound)
		return
	}
	raw, err := s.Store.list(ctx, "screen-publication", string(p.Workspace), "workspace")
	if err != nil {
		failure(w, err)
		return
	}
	reviews := make([]screenPublication, 0)
	menu := make([]screenMenuItem, 0)
	var checks recordReleaseChecks
	for _, item := range raw {
		var pub screenPublication
		if json.Unmarshal(item, &pub) != nil || !validDashboardID(pub.Dashboard) {
			failure(w, ErrUnavailable)
			return
		}
		if review {
			reviews = append(reviews, pub)
			continue
		}
		if pub.Status != "published" || pub.Expires == nil || !time.Now().Before(*pub.Expires) {
			continue
		}
		link, check, err := s.menuLink(ctx, p, pub.Dashboard, pub.Revision)
		if err != nil || link == "" {
			continue
		}
		checks = append(checks, check)
		menu = append(menu, screenMenuItem{pub.Dashboard, pub.Name, pub.Expires})
	}
	if checkScreenRelease(checks) != nil || h.currentIdentity(ctx, p, token) != nil || review && s.semanticAdmin(ctx, p) != nil {
		failure(w, ErrNotFound)
		return
	}
	if review {
		okay(w, reviews)
		return
	}
	okay(w, menu)
}

func (s *Service) menuLink(ctx context.Context, p Principal, id string, revision int64) (string, func() error, error) {
	if !validDashboardID(id) {
		return "", nil, ErrNotFound
	}
	pub, pubRef, err := s.Store.publication(ctx, p.Workspace, id)
	if err != nil || revision != 0 && pub.Revision != revision || pub.Status != "published" || pub.Expires == nil || !time.Now().Before(*pub.Expires) {
		return "", nil, ErrNotFound
	}
	grant, ref, err := s.Store.readScreenLink(ctx, p.Workspace, id)
	if err != nil || grant.Owner != pub.Owner || grant.View.Revision != pub.LinkRevision || grant.View.DashboardRevision != pub.DashboardRevision {
		return "", nil, ErrNotFound
	}
	link := grant.View.LinkID
	_, current, d, owner, err := s.resolveScreenLink(ctx, p, link)
	if err != nil || current != ref || d.Name != pub.Name {
		return "", nil, ErrNotFound
	}
	rules, err := s.dataPermissionSnapshot(ctx, p.Workspace)
	if err != nil {
		return "", nil, ErrNotFound
	}
	plan, err := s.screenSharePlan(ctx, owner, d, []ID{p.User.ID})
	if err != nil {
		return "", nil, ErrNotFound
	}
	for _, pin := range plan.pins {
		if !slices.Contains(grant.Pins, pin) {
			return "", nil, ErrNotFound
		}
	}
	check := func() error {
		if checkScreenRelease(plan.checks) != nil || !s.screenPinsCurrent(ctx, p.Workspace, plan.pins) || s.dataPermissionUnchanged(ctx, p.Workspace, rules) != nil || s.rolePrincipalUnchanged(ctx, p, rules) != nil {
			return ErrNotFound
		}
		if _, current, _, _, err := s.resolveScreenLink(ctx, p, link); err != nil || current != ref {
			return ErrNotFound
		}
		if _, current, err := s.Store.publication(ctx, p.Workspace, id); err != nil || current != pubRef {
			return ErrNotFound
		}
		return nil
	}
	return link, check, nil
}

func (h *Handler) readScreenMenu(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	w.Header().Set("Cache-Control", "private, no-store")
	ctx := r.Context()
	if !screenUser(p, token) {
		failure(w, ErrNotFound)
		return
	}
	id := r.PathValue("id")
	if !validDashboardID(id) {
		failure(w, ErrNotFound)
		return
	}
	pub, proof, err := h.service.Store.publication(ctx, p.Workspace, id)
	if err != nil || pub.Status != "published" || pub.Expires == nil || !time.Now().Before(*pub.Expires) {
		failure(w, ErrNotFound)
		return
	}
	grant, _, err := h.service.Store.readScreenLink(ctx, p.Workspace, id)
	if err != nil || grant.Owner != pub.Owner || grant.View.Revision != pub.LinkRevision || grant.View.DashboardRevision != pub.DashboardRevision || !grant.valid(id) {
		failure(w, ErrNotFound)
		return
	}
	// Reuse the actual viewer read. A second discovery pass would repeat every
	// delegated schema lookup and consume the same gateway rate budget.
	view, err := h.service.readLinkedScreen(ctx, p, grant.View.LinkID)
	_, current, readErr := h.service.Store.publication(ctx, p.Workspace, id)
	if err != nil || readErr != nil || current != proof || view.Name != pub.Name || !time.Now().Before(*pub.Expires) || h.currentIdentity(ctx, p, token) != nil {
		failure(w, ErrNotFound)
		return
	}
	okay(w, view)
}
