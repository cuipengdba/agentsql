package chatbi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

var ErrInvalidDashboard = errors.New("invalid dashboard configuration")

type DashboardChartSelection struct {
	Dimension string   `json:"dimension"`
	Measures  []string `json:"measures"`
}

func (selection DashboardChartSelection) matches(data QueryData, kind string) bool {
	if selection.Dimension == "" || len(selection.Dimension) > 256 || len(selection.Measures) == 0 ||
		len(selection.Measures) > 4 || (kind == "pie" && len(selection.Measures) != 1) {
		return false
	}
	fields := make(map[string]bool, len(data.Fields))
	for _, field := range data.Fields {
		fields[field] = true
	}
	if !fields[selection.Dimension] {
		return false
	}
	delete(fields, selection.Dimension)
	for _, measure := range selection.Measures {
		if measure == "" || len(measure) > 256 || !fields[measure] {
			return false
		}
		delete(fields, measure)
	}
	return true
}

// Dashboard cards retain text, tab layout, and references to owned
// query records. Query rows are never persisted with the canvas.
type DashboardCard struct {
	ID             string                   `json:"id"`
	Kind           string                   `json:"kind"`
	Title          string                   `json:"title"`
	Text           string                   `json:"text,omitempty"`
	RecordID       ID                       `json:"record_id,omitempty"`
	TabID          string                   `json:"tab_id,omitempty"`
	Span           int                      `json:"span,omitempty"`
	X              int                      `json:"x,omitempty"`
	Y              int                      `json:"y,omitempty"`
	SizeX          int                      `json:"size_x,omitempty"`
	SizeY          int                      `json:"size_y,omitempty"`
	ChartSelection *DashboardChartSelection `json:"chart_selection,omitempty"`
	// Legacy SQLBot SQTab pages contain only validated child cards. Query
	// rows and client-supplied SQL are never retained in this structure.
	TabPages    []DashboardTabPage `json:"tab_pages,omitempty"`
	ActiveTabID string             `json:"active_tab_id,omitempty"`
}

type DashboardTabPage struct {
	ID    string          `json:"id"`
	Title string          `json:"title"`
	Cards []DashboardCard `json:"cards,omitempty"`
}

type DashboardTab struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Dashboard struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	ParentID string          `json:"parent_id,omitempty"`
	Tabs     []DashboardTab  `json:"tabs,omitempty"`
	Cards    []DashboardCard `json:"cards"`
	Created  time.Time       `json:"created_at"`
	Updated  time.Time       `json:"updated_at"`
	Revision int64           `json:"revision"`
}

type DashboardView struct {
	Dashboard
	Results map[string]QueryData    `json:"results"`
	Metrics map[string]metricRecord `json:"metrics,omitempty"`
}

func dashboardKey(p Principal, id string) objectKey {
	return objectKey{"dashboard", string(p.Workspace), string(p.User.ID), id}
}

func validDashboardID(id string) bool {
	if len(id) != 32 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil && id == strings.ToLower(id)
}

func validLegacyDashboardTabName(id string) bool {
	if !strings.HasPrefix(id, "tab_") || len(id) < 5 || len(id) > 36 {
		return false
	}
	for _, character := range id[4:] {
		if character < '0' || character > '9' {
			return false
		}
	}
	return true
}

// dashboardAllCards has a fixed depth: one SQTab level with text and chart
// children. It is shared by write validation and fresh read authorization.
func dashboardAllCards(cards []DashboardCard) ([]DashboardCard, error) {
	if len(cards) > 32 {
		return nil, ErrInvalidDashboard
	}
	all := make([]DashboardCard, 0, len(cards))
	for _, card := range cards {
		all = append(all, card)
		if card.Kind != "tab" {
			if len(card.TabPages) != 0 {
				return nil, ErrInvalidDashboard
			}
			continue
		}
		for _, page := range card.TabPages {
			for _, child := range page.Cards {
				if child.Kind == "tab" || len(child.TabPages) != 0 || child.ActiveTabID != "" || child.TabID != "" {
					return nil, ErrInvalidDashboard
				}
				all = append(all, child)
				if len(all) > 32 {
					return nil, ErrInvalidDashboard
				}
			}
		}
	}
	return all, nil
}

func newDashboardID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", ErrUnavailable
	}
	return hex.EncodeToString(raw[:]), nil
}

func (service *Service) dashboardCardsValid(ctx context.Context, p Principal, tabs []DashboardTab, cards []DashboardCard) error {
	allCards, err := dashboardAllCards(cards)
	if err != nil {
		return err
	}
	if len(tabs) > 8 {
		return ErrInvalidDashboard
	}
	tabIDs := make(map[string]bool, len(tabs))
	for _, tab := range tabs {
		if !validDashboardID(tab.ID) || tabIDs[tab.ID] || strings.TrimSpace(tab.Name) == "" || len([]rune(tab.Name)) > 80 {
			return ErrInvalidDashboard
		}
		tabIDs[tab.ID] = true
	}
	seen := make(map[string]bool, len(allCards))
	for _, card := range allCards {
		if !(validDashboardID(card.ID) || ID(card.ID).Valid()) || seen[card.ID] || len([]rune(card.Title)) > 120 || len([]rune(card.Text)) > 4000 || card.Span < 0 || card.Span > 2 || card.X < 0 || card.X > 10000 || card.Y < 0 || card.Y > 10000 || card.SizeX < 0 || card.SizeX > 10000 || card.SizeY < 0 || card.SizeY > 10000 || (card.TabID != "" && !tabIDs[card.TabID]) {
			return ErrInvalidDashboard
		}
		if card.Kind != "tab" && (len(card.TabPages) != 0 || card.ActiveTabID != "") {
			return ErrInvalidDashboard
		}
		seen[card.ID] = true
		if card.ChartSelection != nil && (card.Kind == "text" || card.Kind == "table" || card.Kind == "tab") {
			return ErrInvalidDashboard
		}
		switch card.Kind {
		case "text":
			if card.RecordID != "" {
				return ErrInvalidDashboard
			}
		case "table", "bar", "horizontal", "line", "pie":
			if !card.RecordID.Valid() || card.Text != "" {
				return ErrInvalidDashboard
			}
			// The referenced record must be owned by this user in this workspace
			// and the source must still be available. No result is kept here.
			record, err := service.Record(ctx, p, card.RecordID, card.ChartSelection != nil)
			if err != nil {
				return err
			}
			if card.ChartSelection != nil && (record.Data == nil || record.Data.AuditID <= 0 || !card.ChartSelection.matches(*record.Data, card.Kind)) {
				return ErrInvalidDashboard
			}
			if _, err := service.binding(ctx, p, record.Datasource); err != nil {
				return err
			}
		case "tab":
			if card.RecordID != "" || card.Text != "" || len(card.TabPages) < 1 || len(card.TabPages) > 8 {
				return ErrInvalidDashboard
			}
			pageIDs := make(map[string]bool, len(card.TabPages))
			for _, page := range card.TabPages {
				if !validLegacyDashboardTabName(page.ID) || pageIDs[page.ID] || strings.TrimSpace(page.Title) == "" || len([]rune(page.Title)) > 80 {
					return ErrInvalidDashboard
				}
				pageIDs[page.ID] = true
			}
			if !pageIDs[card.ActiveTabID] {
				return ErrInvalidDashboard
			}
		default:
			return ErrInvalidDashboard
		}
	}
	return nil
}

func (service *Service) Dashboards(ctx context.Context, p Principal) ([]Dashboard, error) {
	return service.listDashboards(ctx, p, false)
}

func (service *Service) listDashboards(ctx context.Context, p Principal, mobile bool) ([]Dashboard, error) {
	if err := service.live(ctx, p); err != nil {
		return nil, err
	}
	items, err := service.Store.list(ctx, "dashboard", string(p.Workspace), string(p.User.ID))
	if err != nil {
		return nil, err
	}
	result := make([]Dashboard, 0, len(items))
	for _, raw := range items {
		var item Dashboard
		if json.Unmarshal(raw, &item) != nil || !validDashboardID(item.ID) {
			return nil, ErrUnavailable
		}
		if mobile && !mobileScreenLayout(item) {
			continue
		}
		item.Cards = nil // The list is metadata only.
		result = append(result, item)
	}
	return result, nil
}

func (service *Service) Dashboard(ctx context.Context, p Principal, id string, withData bool) (DashboardView, error) {
	return service.dashboardView(ctx, p, id, withData, false)
}

func (service *Service) dashboardView(ctx context.Context, p Principal, id string, withData, mobile bool) (DashboardView, error) {
	if err := service.live(ctx, p); err != nil {
		return DashboardView{}, err
	}
	if !validDashboardID(id) {
		return DashboardView{}, ErrNotFound
	}
	var item Dashboard
	key := dashboardKey(p, id)
	revision, digest, err := service.Store.getWithDigest(ctx, key, &item)
	if err != nil {
		return DashboardView{}, err
	}
	if item.ID != id {
		return DashboardView{}, ErrUnavailable
	}
	// Validate the exact revision to be refreshed, before any card queries.
	if mobile && !mobileScreenLayout(item) {
		return DashboardView{}, ErrNotFound
	}
	item.Revision = revision
	ctx = context.WithValue(ctx, fixtureCardKey{}, true)
	view := DashboardView{Dashboard: item, Results: map[string]QueryData{}}
	allCards, err := dashboardAllCards(item.Cards)
	if err != nil {
		return DashboardView{}, err
	}
	checks := make(recordReleaseChecks, 0, len(allCards))
	for _, card := range allCards {
		if card.RecordID == "" {
			continue
		}
		record, err := service.readRecord(ctx, p, card.RecordID, withData, &checks)
		if err != nil {
			return DashboardView{}, err
		}
		if !withData && record.SQL == "" {
			return DashboardView{}, ErrNotFound
		}
		if record.Metric != nil {
			if view.Metrics == nil {
				view.Metrics = make(map[string]metricRecord)
			}
			view.Metrics[card.ID] = *record.Metric
		}
		if withData {
			if record.Data == nil || record.Data.AuditID <= 0 {
				return DashboardView{}, ErrGateway
			}
			view.Results[card.ID] = *record.Data
		}
	}
	// A later card can be slow enough for an earlier source, conversation or
	// row filter to be revoked. Release the complete view or nothing at all.
	for _, check := range checks {
		if err := check(); err != nil {
			return DashboardView{}, err
		}
	}
	latest, latestDigest, err := service.Store.getWithDigest(ctx, key, new(Dashboard))
	if err != nil {
		return DashboardView{}, err
	}
	if latest != revision || latestDigest != digest {
		return DashboardView{}, ErrConflict
	}
	if err := service.live(ctx, p); err != nil {
		return DashboardView{}, err
	}
	return view, nil
}

func (service *Service) SaveDashboard(ctx context.Context, p Principal, item Dashboard) (Dashboard, error) {
	if err := service.live(ctx, p); err != nil {
		return Dashboard{}, err
	}
	item.Name = strings.TrimSpace(item.Name)
	if item.Name == "" || len([]rune(item.Name)) > 120 || item.Revision < 0 {
		return Dashboard{}, ErrInvalidDashboard
	}
	if item.ParentID == "" {
		item.ParentID = "root"
	}
	if item.ParentID != "root" {
		if _, err := service.DashboardFolder(ctx, p, item.ParentID); err != nil {
			return Dashboard{}, err
		}
	}
	if err := service.dashboardCardsValid(ctx, p, item.Tabs, item.Cards); err != nil {
		return Dashboard{}, err
	}
	if item.ID == "" {
		var err error
		item.ID, err = newDashboardID()
		if err != nil {
			return Dashboard{}, err
		}
		item.Created = time.Now().UTC()
		item.Revision = 0
	} else if !validDashboardID(item.ID) || item.Revision < 1 {
		return Dashboard{}, ErrInvalidDashboard
	} else {
		var previous Dashboard
		revision, err := service.Store.get(ctx, dashboardKey(p, item.ID), &previous)
		if err != nil {
			return Dashboard{}, err
		}
		if revision != item.Revision {
			return Dashboard{}, ErrConflict
		}
		item.Created = previous.Created
	}
	item.Updated = time.Now().UTC()
	if err := service.live(ctx, p); err != nil {
		return Dashboard{}, err
	}
	if err := service.Store.put(ctx, dashboardKey(p, item.ID), item, item.Revision); err != nil {
		return Dashboard{}, err
	}
	item.Revision++
	return item, nil
}

func (service *Service) DeleteDashboard(ctx context.Context, p Principal, id string, revision int64) error {
	if err := service.live(ctx, p); err != nil {
		return err
	}
	if !validDashboardID(id) || revision < 1 {
		return ErrInvalidDashboard
	}
	return service.Store.delete(ctx, dashboardKey(p, id), revision)
}
