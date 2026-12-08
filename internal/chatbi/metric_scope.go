package chatbi

import (
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxVerifiedMetricQuestions = 5

func (column MetricColumn) valid() bool {
	return validMetricIdentifier(column.Schema) && validMetricIdentifier(column.Table) && validMetricIdentifier(column.Name)
}

func (column MetricColumn) matches(visible Column) bool {
	return column.Schema == visible.Schema && column.Table == visible.Table && column.Name == visible.Name
}

func (definition MetricDefinition) validMetricScope() bool {
	if len(definition.VerifiedQuestions) > maxVerifiedMetricQuestions {
		return false
	}
	seen := make(map[string]bool, len(definition.VerifiedQuestions))
	for _, question := range definition.VerifiedQuestions {
		if len(question) > 200 || !utf8.ValidString(question) || question == "" || question != strings.TrimSpace(question) ||
			strings.IndexFunc(question, unicode.IsControl) >= 0 {
			return false
		}
		folded := strings.ToLower(question)
		if seen[folded] {
			return false
		}
		seen[folded] = true
	}
	join := definition.Join
	if join != nil && (!validMetricIdentifier(join.FactColumn) || !join.LookupKey.valid() ||
		join.LookupKey.Schema == definition.Schema && join.LookupKey.Table == definition.Table) {
		return false
	}
	dimension := definition.Dimension
	if dimension == nil {
		return true
	}
	if !dimension.valid() {
		return false
	}
	return dimension.Schema == definition.Schema && dimension.Table == definition.Table ||
		join != nil && dimension.Schema == join.LookupKey.Schema && dimension.Table == join.LookupKey.Table
}

func (definition MetricDefinition) authorizedGroupedSQL(binding Binding, columns []Column) (string, error) {
	fact := metricIdentifier(definition.Schema) + "." + metricIdentifier(definition.Table)
	factVisible := false
	for _, column := range columns {
		if column.Schema == definition.Schema && column.Table == definition.Table {
			factVisible = true
			break
		}
	}
	if !factVisible {
		return "", ErrGateway
	}
	from := fact + ` AS "fact"`
	if join := definition.Join; join != nil {
		factKey := MetricColumn{Schema: definition.Schema, Table: definition.Table, Name: join.FactColumn}
		if err := requireMetricJoin(binding, columns, factKey, join.LookupKey); err != nil {
			return "", err
		}
		lookup := metricIdentifier(join.LookupKey.Schema) + "." + metricIdentifier(join.LookupKey.Table)
		from += ` INNER JOIN ` + lookup + ` AS "lookup" ON "fact".` + metricIdentifier(join.FactColumn) +
			` = "lookup".` + metricIdentifier(join.LookupKey.Name)
	}

	value := `pg_catalog.count(*) AS "value"`
	if definition.Aggregate != "count" {
		column := MetricColumn{Schema: definition.Schema, Table: definition.Table, Name: definition.Column}
		var found bool
		for _, candidate := range columns {
			if !column.matches(candidate) {
				continue
			}
			switch strings.ToLower(candidate.DataType) {
			case "smallint", "integer", "bigint", "numeric", "decimal", "real", "double precision":
				found = true
			default:
				return "", ErrInvalidMetric
			}
			break
		}
		if !found {
			return "", ErrGateway
		}
		value = "pg_catalog." + definition.Aggregate + `("fact".` + metricIdentifier(column.Name) + `) AS "value"`
	}
	if definition.Dimension == nil {
		return "SELECT " + value + " FROM " + from, nil
	}
	dimension := *definition.Dimension
	for _, candidate := range columns {
		if !dimension.matches(candidate) {
			continue
		}
		alias := `"fact"`
		if dimension.Schema != definition.Schema || dimension.Table != definition.Table {
			alias = `"lookup"`
		}
		projection := alias + "." + metricIdentifier(dimension.Name)
		return "SELECT " + projection + ` AS "dimension", ` + value + " FROM " + from +
			" GROUP BY " + projection + " ORDER BY " + projection, nil
	}
	return "", ErrGateway
}

func requireMetricJoin(binding Binding, columns []Column, factKey, lookupKey MetricColumn) error {
	var registered []relationInputCell
	if binding.TableRelations == "" || json.Unmarshal([]byte(binding.TableRelations), &registered) != nil {
		return ErrGateway
	}
	_, relations, err := relationGraph(binding, columns, registered)
	if err != nil {
		return err
	}
	for _, relation := range relations {
		if factKey.matches(relation.source) && lookupKey.matches(relation.target) ||
			factKey.matches(relation.target) && lookupKey.matches(relation.source) {
			return nil
		}
	}
	return ErrGateway
}
