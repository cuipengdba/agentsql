package chatbi

import (
	"math"
	"strconv"
	"strings"
)

// Only the uploading administrator receives this summary. Never derive the
// file's cardinality from a user's later, potentially row-filtered query.
type sheetReview struct {
	Read     int   `json:"read"`
	Empty    int   `json:"empty"`
	RiskRows int   `json:"riskRows"`
	Mixed    []int `json:"mixed,omitempty"`
	Leading  []int `json:"leading,omitempty"`
}

// Keep blank-row handling local to Q&A. The user directory, glossary and SQL
// training importers have their own definitions of a row. All Q&A paths,
// including the gateway, independently rebuild the same selection from bytes.
func parseQuestionFile(filename string, data []byte) ([]FileSheet, error) {
	sheets, err := parseFileImport(filename, data)
	if err != nil {
		return nil, err
	}
	for i, s := range sheets {
		review := sheetReview{Read: s.Count + 1 + s.skipped, Empty: s.skipped}
		if review.Read > maxFileRows+1 {
			return nil, errFileImport
		}
		width := len(s.Fields)
		headers := make([]string, width)
		for col, field := range s.Fields {
			headers[col] = field.Name
		}
		rows := [][]string{headers}
		type profile struct{ numeric, other, zero bool }
		columns := make([]profile, width)
		for _, row := range s.Rows {
			empty := true
			for j, raw := range row {
				if raw != "" {
					empty = false
				}
				v := strings.TrimSpace(raw)
				if v == "" {
					continue
				}
				p := &columns[j]
				if numericCell(v) {
					p.numeric = true
				} else {
					p.other = true
				}
				if paddedID(v) {
					p.zero = true
				}
			}
			if empty {
				review.Empty++
				continue
			}
			rows = append(rows, row)
		}
		if review.Empty > s.skipped {
			s, err = fileSheetFromRows(s.Name, rows)
			if err != nil {
				return nil, err
			}
		}
		for j, p := range columns {
			if p.zero {
				review.Leading = append(review.Leading, j+1)
				s.Fields[j].Type = "string"
				for n, item := range s.Preview {
					item[headers[j]] = filePreviewValue("string", s.Rows[n][j])
				}
			}
			if p.numeric && p.other {
				review.Mixed = append(review.Mixed, j+1)
			}
		}
		// A row can have multiple warnings but contributes only once. Warnings
		// never silently discard rows and repeated identifiers are not deduplicated.
		for _, row := range s.Rows {
			for j, raw := range row {
				p := columns[j]
				v := strings.TrimSpace(raw)
				if (p.zero && paddedID(v)) || (p.numeric && p.other && v != "" && !numericCell(v)) {
					review.RiskRows++
					break
				}
			}
		}
		s.Review = &review
		sheets[i] = s
	}
	return sheets, nil
}

func numericCell(v string) bool {
	n, err := strconv.ParseFloat(v, 64)
	return err == nil && !math.IsInf(n, 0) && !math.IsNaN(n)
}
func paddedID(v string) bool {
	if len(v) > 0 && (v[0] == '+' || v[0] == '-') {
		v = v[1:]
	}
	return len(v) > 1 && v[0] == '0' && strings.Trim(v, "0123456789") == ""
}
