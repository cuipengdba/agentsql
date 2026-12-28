package accessreport

import (
	"bytes"
	"encoding/json"
)

const MaxBytes = 1 << 20

type strictObject map[string]json.RawMessage

func (row *strictObject) UnmarshalJSON(data []byte) error {

	dec := json.NewDecoder(bytes.NewReader(data))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return invalid
	}
	fields := make(strictObject)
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

// Decode reads one plan or observation file. Never include input in an error.
func Decode(data []byte, actual bool) (string, []Record, error) {
	var file strictObject
	if len(data) > MaxBytes || json.Unmarshal(data, &file) != nil || len(file) != 2 {
		return "", nil, invalid
	}
	var database string
	var rows []json.RawMessage
	if json.Unmarshal(file["database"], &database) != nil || json.Unmarshal(file["records"], &rows) != nil || len(rows) == 0 || len(rows) > 1300 {
		return "", nil, invalid
	}
	records := make([]Record, len(rows))
	for i, data := range rows {
		var row strictObject
		if json.Unmarshal(data, &row) != nil || json.Unmarshal(data, &records[i]) != nil {
			return "", nil, invalid
		}
		for name, value := range row {
			if bytes.Equal(value, []byte("null")) {
				return "", nil, invalid
			}
			switch name {
			case "case", "channel", "phase", "outcome":
			case "scope":
				if records[i].Outcome != "allow" {
					return "", nil, invalid
				}
			case "at", "audit_id":
				if !actual {
					return "", nil, invalid
				}
			default:
				return "", nil, invalid
			}
		}
	}
	if database != "mysql" && database != "postgres" {
		return "", nil, invalid
	}
	entries, n, err := index(records, actual)
	if err != nil {
		return "", nil, invalid
	}
	if !actual {
		required := 0
		for i := 1; i <= n; i++ {
			for _, channel := range channels {
				first := entries[key{i, channel, "query"}]
				for _, phase := range phases {
					if !requiredPhase(channel, phase, first) {
						continue
					}
					required++
					want, ok := entries[key{i, channel, phase}]
					if !ok || !reopenMatches(phase, first, want) {
						return "", nil, invalid
					}
				}
			}
		}
		if required != len(entries) {
			return "", nil, invalid
		}
	}
	return database, records, nil
}
