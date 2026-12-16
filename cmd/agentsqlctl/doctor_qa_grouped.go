package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"math/big"
	"strconv"
	"strings"
	"unicode"
)

const qaMaxGroups = 100

// Read each key exactly once. A plain map would silently let a second
// occurrence replace a dimension or value in either a fixture or a reply.
type qaRegressionRow map[string]json.RawMessage

func (row *qaRegressionRow) UnmarshalJSON(data []byte) error {
	invalid := errors.New("qa-regression requires an object with distinct keys")
	dec := json.NewDecoder(bytes.NewReader(data))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return invalid
	}
	fields := make(qaRegressionRow)
	for dec.More() {
		k, err := dec.Token()
		key, ok := k.(string)
		if err != nil || !ok || fields[key] != nil {
			return invalid
		}
		var cell json.RawMessage
		if dec.Decode(&cell) != nil {
			return invalid
		}
		fields[key] = cell
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return invalid
	}
	*row = fields
	return nil
}

// JSON numbers compare by exact decimal value, including in group keys.
// A PostgreSQL cell encoded as a JSON string keeps its type and spelling.
func qaGroupScalar(raw json.RawMessage) (string, bool) {
	literal, ok := qaScalar(raw)
	if !ok || literal == "" {
		return "", false
	}
	switch literal[0] {
	case '"', 't', 'f', 'n':
		return literal, true
	}
	// Cap the exponent before SetString can allocate a large power of ten.
	if i := strings.IndexAny(literal, "eE"); i >= 0 {
		exp, err := strconv.Atoi(literal[i+1:])
		if err != nil || exp < -512 || exp > 512 {
			return "", false
		}
	}
	n, ok := new(big.Rat).SetString(literal)
	if !ok {
		return "", false
	}
	return n.RatString(), true
}

type qaGroupExpectation struct {
	dimension, value string
	expected         map[string]string
}

func qaGroupedCells(rows []qaRegressionRow, dimension, value string) (map[string]string, string) {
	if len(rows) == 0 || len(rows) > qaMaxGroups {
		return nil, "count"
	}
	cells := make(map[string]string, len(rows))
	for _, row := range rows {
		if len(row) != 2 {
			return nil, "shape"
		}
		key, ok := qaGroupScalar(row[dimension])
		if !ok {
			return nil, "shape"
		}
		if _, duplicate := cells[key]; duplicate {
			return nil, "duplicate"
		}
		cell, ok := qaGroupScalar(row[value])
		if !ok {
			return nil, "shape"
		}
		cells[key] = cell
	}
	return cells, ""
}

func readQAGroups(raw json.RawMessage) (qaGroupExpectation, bool) {
	var g qaGroupExpectation
	var spec qaRegressionRow
	var rows []qaRegressionRow
	validField := func(field string) bool {
		return field != "" && len(field) <= 128 && strings.TrimSpace(field) == field &&
			strings.IndexFunc(field, unicode.IsControl) == -1
	}
	if json.Unmarshal(raw, &spec) != nil || len(spec) != 3 ||
		json.Unmarshal(spec["dimension_field"], &g.dimension) != nil || !validField(g.dimension) ||
		json.Unmarshal(spec["value_field"], &g.value) != nil || !validField(g.value) || g.dimension == g.value ||
		json.Unmarshal(spec["rows"], &rows) != nil {
		return g, false
	}
	var issue string
	g.expected, issue = qaGroupedCells(rows, "dimension", "value")
	return g, issue == ""
}

// Only fixed categories can reach the report. Compare dimension sets before
// values so that a changed key and a changed value give a stable diagnosis.
func (g qaGroupExpectation) compare(fields []string, rows []qaRegressionRow) string {
	if len(fields) != 2 || !((fields[0] == g.dimension && fields[1] == g.value) ||
		(fields[1] == g.dimension && fields[0] == g.value)) {
		return "shape"
	}
	actual, issue := qaGroupedCells(rows, g.dimension, g.value)
	if issue != "" {
		return issue
	}
	if len(actual) != len(g.expected) {
		return "count"
	}
	for key := range g.expected {
		if _, found := actual[key]; !found {
			return "dimension"
		}
	}
	for key, expected := range g.expected {
		if actual[key] != expected {
			return "value"
		}
	}
	return ""
}
