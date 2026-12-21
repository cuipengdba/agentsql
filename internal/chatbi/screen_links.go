package chatbi

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"
)

// A link is an expiring locator for an explicit recipient list, never a
// bearer credential. Rotation changes the random suffix and the CAS revision.
type screenLinkView struct {
	Revision          int64      `json:"revision"`
	Active            bool       `json:"active"`
	LinkID            string     `json:"link_id,omitempty"`
	DashboardRevision int64      `json:"dashboard_revision,omitempty"`
	ExpiresAt         *time.Time `json:"expires_at,omitempty"`
	Viewers           []ID       `json:"viewers"`
}

type screenLink struct {
	View            screenLinkView
	Owner           ID
	DashboardDigest [32]byte
	Pins            []enterprisePin
}

func screenLinkKey(ws ID, id string) objectKey {
	return objectKey{"screen-link", string(ws), "workspace", id}
}
func (l screenLink) valid(id string) bool {
	return l.View.Active && l.View.ExpiresAt != nil && time.Now().Before(*l.View.ExpiresAt) && len(l.View.LinkID) == 64 && l.View.LinkID[:32] == id && validDashboardID(l.View.LinkID[32:])
}
func (l screenLink) live(id string, revision int64, digest [32]byte) bool {
	return l.valid(id) && l.View.DashboardRevision == revision && l.DashboardDigest == digest
}

func (s *Store) readScreenLink(ctx context.Context, ws ID, id string) (screenLink, guardedReference, error) {
	key := screenLinkKey(ws, id)
	var grant screenLink
	revision, digest, err := s.getWithDigest(ctx, key, &grant)
	if errors.Is(err, ErrNotFound) {
		return screenLink{}, guardedReference{}, nil
	}
	if err != nil || revision != grant.View.Revision || !grant.Owner.Valid() {
		return screenLink{}, guardedReference{}, ErrUnavailable
	}
	return grant, guardedReference{key, digest}, nil
}

type screenLinkInput struct {
	Revision          *int64 `json:"revision"`
	DashboardRevision int64  `json:"dashboard_revision"`
	Viewers           []ID   `json:"viewers"`
	TTL               int    `json:"ttl_hours"`
}

type sharedScreenPlan struct {
	pins    []enterprisePin
	checks  recordReleaseChecks
	records []Record
	queries []string
}

func (s *Service) screenSharePlan(ctx context.Context, owner Principal, d Dashboard, viewers []ID) (sharedScreenPlan, error) {
	var plan sharedScreenPlan
	if !mobileScreenLayout(d) || !uniqueScreenRecords(d.Cards) || len(viewers) < 1 || len(viewers) > 8 {
		return plan, ErrInvalidDashboard
	}
	people := []Principal{owner}
	for i, id := range viewers {
		if !id.Valid() || id == owner.User.ID || slices.Contains(viewers[:i], id) {
			return plan, ErrInvalidDashboard
		}
		u, _, err := s.Store.User(ctx, id)
		if err != nil || u.ID != id || u.Origin != 0 || !u.canUse(owner.Workspace) {
			return plan, ErrInvalidDashboard
		}
		people = append(people, Principal{User: u, Workspace: owner.Workspace})
	}
	type source struct{ user, ds ID }
	sources := map[source]enterprisePin{}
	visible := map[source][]Column{}
	for _, card := range d.Cards {
		rec, err := s.readRecord(ctx, owner, card.RecordID, false, &plan.checks)
		if err != nil || !rec.Finish || rec.Action != "" || rec.Error != "" || !s.canShareRecord(ctx, owner, rec) {
			return plan, ErrNotFound
		}
		query, err := sharedDashboardProjection(rec.SQL)
		if err != nil {
			return plan, ErrInvalidDashboard
		}
		var expected enterpriseTarget
		for i, p := range people {
			pair := source{p.User.ID, rec.Datasource}
			pin, found := sources[pair]
			if !found {
				var dialect string
				pin, dialect, err = s.knowledgeBinding(ctx, p, rec.Datasource)
				if err != nil || dialect != "pg" {
					return plan, ErrInvalidDashboard
				}
				b, err := s.binding(ctx, p, rec.Datasource)
				if err != nil {
					return plan, ErrInvalidDashboard
				}
				scoped := context.WithValue(ctx, enterpriseTargetKey{}, pin.Target)
				columns, err := s.semanticSchema(scoped, p, b)
				if err != nil {
					return plan, ErrInvalidDashboard
				}
				visible[pair] = columns
				sources[pair] = pin
				plan.pins = append(plan.pins, pin)
			}
			if _, ok := executionTemplate("pg", query, visible[pair]); !ok {
				return plan, ErrInvalidDashboard
			}
			if i == 0 {
				expected = pin.Target
			}
			if pin.Target.Datasource != expected.Datasource || pin.Target.Schema != expected.Schema {
				return plan, ErrInvalidDashboard
			}
		}
		plan.records = append(plan.records, rec)
		plan.queries = append(plan.queries, query)
	}
	return plan, nil
}

func (s *Service) screenPinsCurrent(ctx context.Context, ws ID, pins []enterprisePin) bool {
	for _, pin := range pins {
		u, _, err := s.Store.User(ctx, pin.User)
		if err != nil || u.ID != pin.User || !u.canUse(ws) || u.Origin != 0 {
			return false
		}
		current, d, err := s.knowledgeBinding(ctx, Principal{User: u, Workspace: ws}, pin.Source)
		if err != nil || d != "pg" || current != pin {
			return false
		}
	}
	return true
}

func screenPinRefs(ws ID, pins []enterprisePin) []guardedReference {
	refs := make([]guardedReference, 0, len(pins)*2)
	for _, pin := range pins {
		p := Principal{User: User{ID: pin.User}, Workspace: ws}
		refs = append(refs, guardedReference{userKey(pin.User), pin.Identity}, guardedReference{bindingKey(p, pin.Source), pin.Local})
	}
	return refs
}

func inactiveScreenLink(owner ID, revision int64) screenLink {
	return screenLink{Owner: owner, View: screenLinkView{Viewers: []ID{}, Revision: revision}}
}

func (h *Handler) dashboardLink(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	w.Header().Set("Cache-Control", "private, no-store")
	id := r.PathValue("id")
	if !screenUser(p, token) || !validDashboardID(id) {
		failure(w, ErrNotFound)
		return
	}
	ctx := r.Context()
	s := h.service
	var d Dashboard
	key := dashboardKey(p, id)
	rev, digest, err := s.Store.getWithDigest(ctx, key, &d)
	if err != nil || d.ID != id {
		failure(w, ErrNotFound)
		return
	}
	old, ref, err := s.Store.readScreenLink(ctx, p.Workspace, id)
	if err != nil || old.Owner != "" && old.Owner != p.User.ID {
		failure(w, ErrNotFound)
		return
	}
	current := old.View.Revision
	grant := inactiveScreenLink(p.User.ID, current+1)
	refs := []guardedReference{{key, digest}}
	if current != 0 {
		refs = append(refs, ref)
	}
	action := "screen.link.revoke"
	switch r.Method {
	case http.MethodGet:
		result := inactiveScreenLink(p.User.ID, current).View
		if old.live(id, rev, digest) {
			result = old.View
		}
		if h.currentIdentity(ctx, p, token) != nil {
			failure(w, ErrUnauthenticated)
			return
		}
		okay(w, result)
		return
	case http.MethodDelete:
		expected, err := strconv.ParseInt(r.URL.Query().Get("revision"), 10, 64)
		if err != nil || expected < 1 || expected != current || !old.View.Active {
			failure(w, ErrConflict)
			return
		}
	case http.MethodPost:
		var input screenLinkInput
		if !readScreenInput(w, r, &input) {
			return
		}
		if input.Revision == nil || *input.Revision != current || input.DashboardRevision != rev {
			failure(w, ErrConflict)
			return
		}
		if input.TTL < 1 || input.TTL > 168 {
			failure(w, ErrInvalidDashboard)
			return
		}
		plan, err := s.screenSharePlan(ctx, p, d, input.Viewers)
		if err != nil {
			failure(w, err)
			return
		}
		nonce, err := newDashboardID()
		if err != nil {
			failure(w, err)
			return
		}
		if checkScreenRelease(plan.checks) != nil || !s.screenPinsCurrent(ctx, p.Workspace, plan.pins) {
			failure(w, ErrNotFound)
			return
		}
		grant.Pins, grant.DashboardDigest = plan.pins, digest
		expires := time.Now().UTC().Add(time.Duration(input.TTL) * time.Hour)
		grant.View.Active, grant.View.LinkID, grant.View.DashboardRevision, grant.View.ExpiresAt, grant.View.Viewers = true, id+nonce, rev, &expires, input.Viewers
		refs = append(refs, screenPinRefs(p.Workspace, plan.pins)...)
		action = "screen.link.issue"
	default:
		failure(w, ErrNotFound)
		return
	}
	write := screenWrite{screenLinkKey(p.Workspace, id), grant, current}
	if h.currentIdentity(ctx, p, token) != nil {
		failure(w, ErrUnauthenticated)
		return
	}
	if err := s.Store.screenCommit(ctx, p, []screenWrite{write}, refs, nil, action, id); err != nil {
		failure(w, err)
		return
	}
	okay(w, grant.View)
}

func (s *Service) resolveScreenLink(ctx context.Context, p Principal, link string) (screenLink, guardedReference, Dashboard, Principal, error) {
	var grant screenLink
	var ref guardedReference
	var d Dashboard
	var owner Principal
	if len(link) != 64 || !validDashboardID(link[:32]) || !validDashboardID(link[32:]) {
		return grant, ref, d, owner, ErrNotFound
	}
	id := link[:32]
	grant, ref, err := s.Store.readScreenLink(ctx, p.Workspace, id)
	if err != nil || grant.View.LinkID != link || !grant.valid(id) || !slices.Contains(grant.View.Viewers, p.User.ID) {
		return grant, ref, d, owner, ErrNotFound
	}
	u, _, err := s.Store.User(ctx, grant.Owner)
	if err != nil || !u.canUse(p.Workspace) || u.Origin != 0 || u.ID != grant.Owner {
		return grant, ref, d, owner, ErrNotFound
	}
	owner = Principal{User: u, Workspace: p.Workspace}
	rev, digest, err := s.Store.getWithDigest(ctx, dashboardKey(owner, id), &d)
	if err != nil || d.ID != id || !grant.live(id, rev, digest) || !mobileScreenLayout(d) {
		return grant, ref, d, owner, ErrNotFound
	}
	d.Revision = rev
	return grant, ref, d, owner, nil
}

func (s *Service) readLinkedScreen(ctx context.Context, p Principal, link string) (SharedDashboardView, error) {
	denied := SharedDashboardView{}
	grant, ref, d, owner, err := s.resolveScreenLink(ctx, p, link)
	if err != nil {
		return denied, ErrNotFound
	}
	gateway, ok := s.Gateway.(*ControlledGateway)
	if !ok {
		return denied, ErrNotFound
	}
	plan, err := s.screenSharePlan(ctx, owner, d, []ID{p.User.ID})
	if err != nil {
		return denied, ErrNotFound
	}
	for _, pin := range plan.pins {
		if !slices.Contains(grant.Pins, pin) {
			return denied, ErrNotFound
		}
	}
	rules, err := s.dataPermissionSnapshot(ctx, p.Workspace)
	if err != nil {
		return denied, ErrNotFound
	}
	variables := s.newRowVariableSnapshot(ctx, p)
	view := SharedDashboardView{DashboardView: DashboardView{Dashboard: Dashboard{ID: d.ID, Name: d.Name, Revision: d.Revision}, Results: make(map[string]QueryData, len(d.Cards))}}
	for i, c := range d.Cards {
		rec := plan.records[i]
		data, valid, err := s.querySharedDashboardCard(ctx, gateway, owner, p, rec, plan.queries[i], variables, plan.pins)
		if err != nil || data.AuditID <= 0 || valid == nil || data.Truncated || len(data.Data) > 100 || len(data.Fields) < 2 || len(data.Fields) > 8 {
			return denied, ErrNotFound
		}
		plan.checks = append(plan.checks, func() error {
			if !valid() {
				return ErrNotFound
			}
			return nil
		})
		view.Cards = append(view.Cards, DashboardCard{ID: c.ID, Title: c.Title, Kind: c.Kind, Span: c.Span})
		view.Results[c.ID] = data
	}
	if checkScreenRelease(plan.checks) != nil || !s.screenPinsCurrent(ctx, p.Workspace, plan.pins) || s.dataPermissionUnchanged(ctx, p.Workspace, rules) != nil || s.rolePrincipalUnchanged(ctx, p, rules) != nil || variables.unchanged(ctx) != nil {
		return denied, ErrNotFound
	}
	if _, now, _, _, err := s.resolveScreenLink(ctx, p, link); err != nil || now != ref {
		return denied, ErrNotFound
	}
	return view, nil
}

func (h *Handler) readScreenLink(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	w.Header().Set("Cache-Control", "private, no-store")
	if !screenUser(p, token) {
		failure(w, ErrNotFound)
		return
	}
	view, err := h.service.readLinkedScreen(r.Context(), p, r.PathValue("link"))
	if err != nil || h.currentIdentity(r.Context(), p, token) != nil {
		failure(w, ErrNotFound)
		return
	}
	okay(w, view)
}
