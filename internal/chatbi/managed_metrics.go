package chatbi

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var ErrInvalidMetric = errors.New("invalid managed metric definition")

const maxMetricVersions = 50

// A managed metric is a bounded aggregate over one currently authorized
// PostgreSQL table. It is not a stored SQL statement or an access grant.
type MetricDefinition struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Schema      string `json:"schema"`
	Table       string `json:"table"`
	Column      string `json:"column,omitempty"`
	Aggregate   string `json:"aggregate"`
}

type MetricVersion struct {
	Version    int              `json:"version"`
	Definition MetricDefinition `json:"definition"`
	Actor      ID               `json:"actor"`
	Published  time.Time        `json:"published_at"`
}

type ManagedMetric struct {
	ID         ID                `json:"id"`
	Datasource ID                `json:"datasource"`
	Draft      *MetricDefinition `json:"draft,omitempty"`
	Active     int               `json:"active_version"`
	Versions   []MetricVersion   `json:"versions"`
}

type metricSelection struct {
	ID      ID  `json:"id"`
	Version int `json:"version"`
}

type metricRecord struct {
	metricSelection
	Name string `json:"name"`
}

func (service *Service) activeMetric(ctx context.Context, p Principal, datasource ID, selection metricSelection) (MetricVersion, int64, error) {
	if !selection.ID.Valid() || selection.Version <= 0 {
		return MetricVersion{}, 0, ErrInvalidMetric
	}
	var metric ManagedMetric
	revision, err := service.Store.get(ctx, metricKey(p.Workspace, selection.ID), &metric)
	if err != nil {
		return MetricVersion{}, 0, err
	}
	if metric.ID != selection.ID || metric.Datasource != datasource {
		return MetricVersion{}, 0, ErrNotFound
	}
	if metric.Active != selection.Version {
		return MetricVersion{}, 0, ErrConflict
	}
	if metric.Active > len(metric.Versions) || metric.Versions[metric.Active-1].Version != metric.Active {
		return MetricVersion{}, 0, ErrUnavailable
	}
	return metric.Versions[metric.Active-1], revision, nil
}

func metricKey(workspace, id ID) objectKey {
	return objectKey{"managed-metric", string(workspace), "workspace", string(id)}
}

func validMetricIdentifier(value string) bool {
	return value != "" && len(value) <= 63 && utf8.ValidString(value) &&
		strings.IndexFunc(value, unicode.IsControl) == -1
}

func (definition MetricDefinition) valid() bool {
	if strings.TrimSpace(definition.Name) == "" || len(definition.Name) > 200 ||
		len(definition.Description) > 4000 || !validMetricIdentifier(definition.Schema) ||
		!validMetricIdentifier(definition.Table) {
		return false
	}
	switch definition.Aggregate {
	case "count":
		return definition.Column == ""
	case "sum", "avg", "min", "max":
		return validMetricIdentifier(definition.Column)
	default:
		return false
	}
}

func (definition MetricDefinition) authorizedSQL(binding Binding, columns []Column) (string, error) {
	if !definition.valid() {
		return "", ErrInvalidMetric
	}
	if !databaseBinding(binding) || binding.Dialect != "pg" {
		return "", ErrGateway
	}
	for _, column := range columns {
		if column.Schema != definition.Schema || column.Table != definition.Table {
			continue
		}
		from := metricIdentifier(column.Schema) + "." + metricIdentifier(column.Table)
		if definition.Aggregate == "count" {
			return `SELECT pg_catalog.count(*) AS "value" FROM ` + from, nil
		}
		if column.Name != definition.Column {
			continue
		}
		switch strings.ToLower(column.DataType) {
		case "smallint", "integer", "bigint", "numeric", "decimal", "real", "double precision":
			return "SELECT pg_catalog." + definition.Aggregate + "(" + metricIdentifier(column.Name) +
				`) AS "value" FROM ` + from, nil
		default:
			return "", ErrInvalidMetric
		}
	}
	return "", ErrGateway
}

func metricIdentifier(value string) string {
	return `"` + strings.ReplaceAll(value, `"`, `""`) + `"`
}

func (service *Service) saveMetricDraft(ctx context.Context, p Principal, id, datasource ID, expected int64, definition MetricDefinition) (ManagedMetric, int64, error) {
	if err := service.semanticAdmin(ctx, p); err != nil {
		return ManagedMetric{}, 0, err
	}
	if !datasource.Valid() || !definition.valid() || expected < 0 || expected == 0 && id != "" ||
		expected > 0 && !id.Valid() {
		return ManagedMetric{}, 0, ErrInvalidMetric
	}
	var metric ManagedMetric
	if expected == 0 {
		var err error
		id, err = newID()
		if err != nil {
			return ManagedMetric{}, 0, err
		}
		metric = ManagedMetric{ID: id, Datasource: datasource, Versions: []MetricVersion{}}
	} else {
		revision, err := service.Store.get(ctx, metricKey(p.Workspace, id), &metric)
		if err != nil {
			return ManagedMetric{}, 0, err
		}
		if revision != expected || metric.ID != id || metric.Datasource != datasource {
			return ManagedMetric{}, 0, ErrConflict
		}
	}
	if err := service.validateMetricManagement(ctx, p, datasource, definition); err != nil {
		return ManagedMetric{}, 0, err
	}
	metric.Draft = &definition
	if err := service.Store.writeSemanticWithDetails(ctx, metricKey(p.Workspace, id), metric, expected,
		"metric_draft_saved", map[string]any{"actor": p.User.ID, "datasource": datasource}); err != nil {
		return ManagedMetric{}, 0, err
	}
	return metric, expected + 1, nil
}

// An explicit historical version switches the active pointer. A publication
// consumes the current draft and appends an immutable version.
func (service *Service) activateMetric(ctx context.Context, p Principal, id ID, expected int64, historical int) (ManagedMetric, int64, error) {
	if err := service.semanticAdmin(ctx, p); err != nil {
		return ManagedMetric{}, 0, err
	}
	if !id.Valid() || expected <= 0 || historical < 0 {
		return ManagedMetric{}, 0, ErrInvalidMetric
	}
	key := metricKey(p.Workspace, id)
	var metric ManagedMetric
	revision, err := service.Store.get(ctx, key, &metric)
	if err != nil {
		return ManagedMetric{}, 0, err
	}
	if revision != expected || metric.ID != id {
		return ManagedMetric{}, 0, ErrConflict
	}

	previous := metric.Active
	action := "metric_version_published"
	if historical == 0 {
		if metric.Draft == nil || len(metric.Versions) >= maxMetricVersions {
			return ManagedMetric{}, 0, ErrInvalidMetric
		}
		metric.Active = len(metric.Versions) + 1
		metric.Versions = append(metric.Versions, MetricVersion{
			Version: metric.Active, Definition: *metric.Draft, Actor: p.User.ID, Published: time.Now().UTC(),
		})
		metric.Draft = nil
	} else {
		if historical > len(metric.Versions) || historical == previous {
			return ManagedMetric{}, 0, ErrInvalidMetric
		}
		metric.Active = historical
		action = "metric_version_restored"
	}
	version := metric.Versions[metric.Active-1]
	if version.Version != metric.Active {
		return ManagedMetric{}, 0, ErrUnavailable
	}
	if err := service.validateMetricManagement(ctx, p, metric.Datasource, version.Definition); err != nil {
		return ManagedMetric{}, 0, err
	}
	if err := service.Store.writeSemanticWithDetails(ctx, key, metric, expected, action, map[string]any{
		"actor": p.User.ID, "datasource": metric.Datasource, "previous_version": previous, "active_version": metric.Active,
	}); err != nil {
		return ManagedMetric{}, 0, err
	}
	return metric, expected + 1, nil
}

func (service *Service) validateMetricManagement(ctx context.Context, p Principal, datasource ID, definition MetricDefinition) error {
	binding, revision, digest, err := service.bindingSnapshot(ctx, p, datasource)
	if err != nil {
		return err
	}
	columns, permissions, err := service.semanticSchemaWithPermissionSnapshot(ctx, p, binding)
	if err != nil {
		return err
	}
	if _, err := definition.authorizedSQL(binding, columns); err != nil {
		return err
	}
	if err := service.bindingUnchanged(ctx, p, binding, revision, digest); err != nil {
		return err
	}
	if err := service.dataPermissionUnchanged(ctx, p.Workspace, permissions); err != nil {
		return err
	}
	return service.semanticAdmin(ctx, p)
}
