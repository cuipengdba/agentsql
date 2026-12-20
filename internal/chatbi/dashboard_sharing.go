package chatbi

import (
	"context"
	"errors"
	"slices"
)

// DashboardShare is an explicit grant to current members of one workspace.
// It holds no SQL, authorization credentials, or query results.
type DashboardShare struct {
	Owner     ID    `json:"owner"`
	Viewers   []ID  `json:"viewers"`
	Revision  int64 `json:"revision"`
	Dashboard int64 `json:"dashboard_revision"`
}

type SharedDashboardView struct {
	DashboardView
	Unavailable []string `json:"unavailable_cards,omitempty"`
}

type sharedGatewayScope struct {
	datasource string
	schema     string
	dialect    string
}

type sharedGatewayScopeKey struct{}

func (r resolvedBinding) sharedScope() sharedGatewayScope {
	return sharedGatewayScope{r.Datasource, r.Schema, r.Dialect}
}

func dashboardShareKey(p Principal, id string) objectKey {
	return objectKey{"dashboard-share", string(p.Workspace), "workspace", id}
}

func (service *Service) DashboardShare(ctx context.Context, p Principal, id string) (DashboardShare, error) {
	if p.EmbeddedApp != "" || p.VisitorScope != "" || !validDashboardID(id) {
		return DashboardShare{}, ErrNotFound
	}
	if err := service.live(ctx, p); err != nil {
		return DashboardShare{}, err
	}
	var owned Dashboard
	if _, err := service.Store.get(ctx, dashboardKey(p, id), &owned); err != nil || owned.ID != id {
		return DashboardShare{}, ErrNotFound
	}
	var grant DashboardShare
	revision, err := service.Store.get(ctx, dashboardShareKey(p, id), &grant)
	if errors.Is(err, ErrNotFound) {
		return DashboardShare{Owner: p.User.ID, Viewers: []ID{}}, nil
	}
	if err != nil || grant.Owner != p.User.ID {
		return DashboardShare{}, ErrNotFound
	}
	grant.Revision = revision
	return grant, nil
}

func (service *Service) SaveDashboardShare(ctx context.Context, p Principal, id string, viewers []ID, revision int64) (DashboardShare, error) {
	current, err := service.DashboardShare(ctx, p, id)
	if err != nil {
		return DashboardShare{}, err
	}
	if revision != current.Revision {
		return DashboardShare{}, ErrConflict
	}
	if len(viewers) > 8 {
		return DashboardShare{}, ErrInvalidDashboard
	}
	key := dashboardShareKey(p, id)
	if len(viewers) == 0 {
		if revision > 0 {
			if err := service.Store.delete(ctx, key, revision); err != nil {
				return DashboardShare{}, err
			}
		}
		return DashboardShare{Owner: p.User.ID, Viewers: []ID{}}, nil
	}
	view, err := service.Dashboard(ctx, p, id, false)
	if err != nil {
		return DashboardShare{}, err
	}
	if len(view.Tabs) != 0 || len(view.Cards) < 1 || len(view.Cards) > 8 {
		return DashboardShare{}, ErrInvalidDashboard
	}
	for _, card := range view.Cards {
		if card.ChartSelection == nil || !card.RecordID.Valid() {
			return DashboardShare{}, ErrInvalidDashboard
		}
		record, err := service.Record(ctx, p, card.RecordID, false)
		if err != nil || !record.Finish || record.Error != "" || record.Action != "" || !service.canShareRecord(ctx, p, record) {
			return DashboardShare{}, ErrInvalidDashboard
		}
		if _, err := sharedDashboardProjection(record.SQL); err != nil {
			return DashboardShare{}, err
		}
	}
	for index, id := range viewers {
		if !id.Valid() || id == p.User.ID || slices.Contains(viewers[:index], id) {
			return DashboardShare{}, ErrInvalidDashboard
		}
		user, _, err := service.Store.User(ctx, id)
		if err != nil || !user.canUse(p.Workspace) || user.Origin != 0 {
			return DashboardShare{}, ErrInvalidDashboard
		}
	}
	grant := DashboardShare{Owner: p.User.ID, Viewers: viewers, Dashboard: view.Revision}
	if err := service.live(ctx, p); err != nil {
		return DashboardShare{}, err
	}
	if err := service.Store.put(ctx, key, grant, revision); err != nil {
		return DashboardShare{}, err
	}
	grant.Revision = revision + 1
	return grant, nil
}

func (service *Service) SharedDashboard(ctx context.Context, viewer Principal, id string) (SharedDashboardView, error) {
	if viewer.EmbeddedApp != "" || viewer.VisitorScope != "" || viewer.User.Origin != 0 || !validDashboardID(id) {
		return SharedDashboardView{}, ErrNotFound
	}
	if err := service.live(ctx, viewer); err != nil {
		return SharedDashboardView{}, err
	}
	var grant DashboardShare
	key := dashboardShareKey(viewer, id)
	revision, digest, err := service.Store.getWithDigest(ctx, key, &grant)
	if err != nil || !slices.Contains(grant.Viewers, viewer.User.ID) {
		return SharedDashboardView{}, ErrNotFound
	}
	user, _, err := service.Store.User(ctx, grant.Owner)
	if err != nil || !user.canUse(viewer.Workspace) {
		return SharedDashboardView{}, ErrNotFound
	}
	owner := Principal{User: user, Workspace: viewer.Workspace}
	dashboard, err := service.Dashboard(ctx, owner, id, false)
	if err != nil || dashboard.Revision != grant.Dashboard || len(dashboard.Tabs) != 0 ||
		len(dashboard.Cards) < 1 || len(dashboard.Cards) > 8 {
		return SharedDashboardView{}, ErrNotFound
	}
	gateway, ok := service.Gateway.(*ControlledGateway)
	if !ok {
		return SharedDashboardView{}, ErrGateway
	}
	rules, err := service.dataPermissionSnapshot(ctx, viewer.Workspace)
	if err != nil {
		return SharedDashboardView{}, err
	}
	variables := service.newRowVariableSnapshot(ctx, viewer)
	view := SharedDashboardView{DashboardView: DashboardView{
		Dashboard: Dashboard{ID: dashboard.ID, Name: dashboard.Name, Revision: dashboard.Revision},
		Results:   make(map[string]QueryData, len(dashboard.Cards)),
	}}
	type evaluatedCard struct {
		card   DashboardCard
		result QueryData
		valid  func() bool
	}
	evaluated := make([]evaluatedCard, 0, len(dashboard.Cards))
	for _, card := range dashboard.Cards {
		if card.ChartSelection == nil || !card.RecordID.Valid() {
			return SharedDashboardView{}, ErrInvalidDashboard
		}
		record, err := service.Record(ctx, owner, card.RecordID, false)
		if err != nil || !record.Finish || record.Error != "" || record.Action != "" || !service.canShareRecord(ctx, owner, record) {
			return SharedDashboardView{}, ErrNotFound
		}
		query, err := sharedDashboardProjection(record.SQL)
		if err != nil {
			return SharedDashboardView{}, err
		}
		visible := DashboardCard{ID: card.ID, Kind: card.Kind, Title: card.Title, Span: card.Span, ChartSelection: card.ChartSelection}
		entry := evaluatedCard{card: visible}
		data, valid, err := service.querySharedDashboardCard(ctx, gateway, owner, viewer, record, query, variables, nil)
		if err == nil && data.AuditID > 0 && card.ChartSelection.matches(data, card.Kind) {
			entry.result, entry.valid = data, valid
		}
		evaluated = append(evaluated, entry)
	}
	for _, item := range evaluated {
		view.Cards = append(view.Cards, item.card)
		if item.valid == nil || !item.valid() {
			view.Unavailable = append(view.Unavailable, item.card.ID)
			continue
		}
		view.Results[item.card.ID] = item.result
	}
	if err := service.dataPermissionUnchanged(ctx, viewer.Workspace, rules); err != nil {
		return SharedDashboardView{}, err
	}
	if err := service.rolePrincipalUnchanged(ctx, viewer, rules); err != nil {
		return SharedDashboardView{}, err
	}
	if err := variables.unchanged(ctx); err != nil {
		return SharedDashboardView{}, err
	}
	var check DashboardShare
	now, hash, err := service.Store.getWithDigest(ctx, key, &check)
	if err != nil || now != revision || hash != digest {
		return SharedDashboardView{}, ErrNotFound
	}
	var latest Dashboard
	finalRevision, err := service.Store.get(ctx, dashboardKey(owner, id), &latest)
	if err != nil || finalRevision != grant.Dashboard || service.live(ctx, owner) != nil {
		return SharedDashboardView{}, ErrNotFound
	}
	if err := service.live(ctx, viewer); err != nil {
		return SharedDashboardView{}, err
	}
	return view, nil
}

func (service *Service) querySharedDashboardCard(ctx context.Context, gateway *ControlledGateway, owner, viewer Principal, record Record, query string, variables *rowVariableSnapshot, pins []enterprisePin) (QueryData, func() bool, error) {
	ownerBinding, ownerRevision, ownerDigest, err := service.bindingSnapshot(ctx, owner, record.Datasource)
	if err != nil || ownerBinding.Dialect != "pg" || ownerBinding.ManagedFileID != "" {
		return QueryData{}, nil, ErrGateway
	}
	expected, err := gateway.resolve(ctx, owner, ownerBinding)
	if err != nil {
		return QueryData{}, nil, err
	}
	binding, revision, digest, err := service.bindingSnapshot(ctx, viewer, record.Datasource)
	if err != nil || binding.Dialect != "pg" || binding.ManagedFileID != "" {
		return QueryData{}, nil, ErrGateway
	}
	// Enforce the owner-approved source at the actual query resolution point.
	// The query executes only as the viewer with current row and column policy.
	scoped := context.WithValue(ctx, sharedGatewayScopeKey{}, expected.sharedScope())
	if pins != nil {
		// Expiring links also bind both identities to their exact native and
		// delegated binding revisions. Recheck the recipient's target at the
		// real gateway call, including when enterprise rules pin a target.
		var source, recipient enterpriseTarget
		for _, pin := range pins {
			if pin.Source != record.Datasource {
				continue
			}
			if pin.User == owner.User.ID && pin.Local == ownerDigest {
				source = pin.Target
			}
			if pin.User == viewer.User.ID && pin.Local == digest {
				recipient = pin.Target
			}
		}
		if source != expected.enterpriseTarget() || recipient.Binding == "" {
			return QueryData{}, nil, ErrGateway
		}
		scoped = context.WithValue(scoped, executionObservationKey{}, &recipient)
	}
	data, err := service.queryWithVariables(scoped, viewer, binding, query, variables)
	if err != nil {
		return QueryData{}, nil, err
	}
	return data, func() bool {
		if service.bindingUnchanged(ctx, owner, ownerBinding, ownerRevision, ownerDigest) != nil ||
			service.bindingUnchanged(ctx, viewer, binding, revision, digest) != nil {
			return false
		}
		latest, err := service.Record(ctx, owner, record.ID, false)
		return err == nil && latest.SQL == record.SQL && latest.Finish && latest.Error == ""
	}, nil
}
