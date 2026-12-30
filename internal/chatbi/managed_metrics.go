package chatbi

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var ErrInvalidMetric = errors.New("invalid managed metric definition")

const maxMetricVersions = 50

// A managed metric defines a bounded aggregate over the
// current authorized schema. Every read still goes through the gateway.
type MetricDefinition struct {
	Name              string        `json:"name"`
	Description       string        `json:"description"`
	Schema            string        `json:"schema"`
	Table             string        `json:"table"`
	Column            string        `json:"column,omitempty"`
	Aggregate         string        `json:"aggregate"`
	Dimension         *MetricColumn `json:"dimension,omitempty"`
	Join              *MetricJoin   `json:"join,omitempty"`
	VerifiedQuestions []string      `json:"verified_questions,omitempty"`
}

type MetricColumn struct {
	Schema string `json:"schema"`
	Table  string `json:"table"`
	Name   string `json:"name"`
}

type MetricJoin struct {
	FactColumn string       `json:"fact_column"`
	LookupKey  MetricColumn `json:"lookup_key"`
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
	Window  *metricWindow `json:"window,omitempty"`
	ID      ID            `json:"id"`
	Version int           `json:"version"`
}

type metricRecord struct {
	Aggregate string `json:"aggregate,omitempty"`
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
		!validMetricIdentifier(definition.Table) || !definition.validMetricScope() {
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
	if !databaseBinding(binding) {
		return "", ErrGateway
	}
	if definition.Dimension != nil || definition.Join != nil {
		if binding.Dialect != "pg" {
			return "", ErrGateway
		}
		return definition.authorizedGroupedSQL(binding, columns)
	}
	if binding.Dialect == "mysql" {
		return definition.mysqlSingleTableSQL(columns)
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

// mysqlSingleTableSQL runs only after definition.valid has checked the fixed aggregate set.
// Do not let an unqualified name select a different table in the current database.
func (definition MetricDefinition) mysqlSingleTableSQL(columns []Column) (string, error) {
	quote := func(s string) string { return "`" + strings.ReplaceAll(s, "`", "``") + "`" }
	for _, col := range columns {
		if col.Schema != definition.Schema || col.Table != definition.Table {
			continue
		}
		operand := "*"
		if definition.Aggregate != "count" {
			if col.Name != definition.Column {
				continue
			}
			if !mysqlNumericMetricType(col.DataType) {
				return "", ErrInvalidMetric
			}
			operand = quote(col.Name)
		}
		return "SELECT " + strings.ToUpper(definition.Aggregate) + "(" + operand + ") AS `value` FROM " + quote(col.Schema) + "." + quote(col.Table), nil
	}
	return "", ErrGateway
}

// The gateway reports DATA_TYPE/COLUMN_TYPE when MySQL supplies precision,
// display width or signedness. Neither metadata field is interpolated in SQL.
var mysqlMetricDetail = regexp.MustCompile(`^([a-z]+)(?:\([0-9]{1,3}(?:,[0-9]{1,3})?\))?(?: unsigned)?(?: zerofill)?$`)

func mysqlNumericMetricType(raw string) bool {
	base, detail, hasDetail := strings.Cut(strings.ToLower(raw), "/")
	switch base {
	case "tinyint", "smallint", "mediumint", "int", "integer", "bigint", "decimal", "numeric", "float", "double":
		if !hasDetail {
			return true
		}
		m := mysqlMetricDetail.FindStringSubmatch(detail)
		return m != nil && m[1] == base
	default:
		return false
	}
}
