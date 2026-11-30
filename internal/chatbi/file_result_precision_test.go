package chatbi

import (
	"encoding/csv"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestSpreadsheetPreviewPreservesExactAndExceptionalValues(t *testing.T) {
	sheets, err := parseFileImport("sales.CSV", []byte("code,created,large\n0017,2026-11-16T12:34:56,9007199254740993\n0018,,9007199254740995\n"))
	if err != nil || len(sheets) != 1 {
		t.Fatalf("CSV preview: %v", err)
	}
	preview := sheets[0].Preview
	if sheets[0].Fields[0].Type != "string" || preview[0]["code"] != "0017" ||
		preview[0]["large"] != "9007199254740993" || preview[1]["created"] != nil {
		t.Fatalf("unexpected preview: %v fields=%v", preview, sheets[0].Fields)
	}
	field, err := convertFileValue("datetime", "2026-11-16T12:34:56")
	if err != nil || !reflect.DeepEqual(field, time.Date(2026, 11, 16, 12, 34, 56, 0, time.UTC)) {
		t.Fatalf("datetime selection: %v %v", field, err)
	}
	if value, err := convertFileValue("string", " "); err != nil || value != " " {
		t.Fatalf("raw string column: %q %v", value, err)
	}
	long := strings.Repeat("订", 31)
	rows, err := parseFileSheetXML([]byte(`<worksheet><sheetData>
		<row r="1"><c r="A1" t="inlineStr"><is><t>invalid</t></is></c><c r="B1" t="inlineStr"><is><t>enabled</t></is></c></row>
		<row r="2"><c r="A2" t="e"><v>#N/A</v></c><c r="B2" t="b"><v>1</v></c></row>
		</sheetData></worksheet>`), nil)
	if err != nil {
		t.Fatal(err)
	}
	sheet, err := fileSheetFromRows(long, rows)
	if err != nil || sheet.Name != long || sheet.Preview[0]["invalid"] != nil || sheet.Preview[0]["enabled"] != "true" {
		t.Fatalf("long workbook name and cells: %v %v", sheet, err)
	}
	if _, err := fileSheetFromRows(long+"单", rows); err == nil {
		t.Fatal("accepted an out-of-range worksheet name")
	}
}

func TestTypedNegativeDecimalExportAndMixedChartUnits(t *testing.T) {
	const decimal = "-1234567890.123456789012345678"
	data := QueryData{AuditID: 1, Fields: []string{"amount", "label"},
		FieldsInfo: []FieldInfo{{Name: "amount", Numeric: true}, {Name: "label"}},
		Data:       []map[string]any{{"amount": decimal, "label": "-numeric-looking text"}}}
	csvData, err := encodeCSVExport(data)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(strings.NewReader(string(csvData))).ReadAll()
	if err != nil || len(rows) != 2 || rows[1][0] != decimal || rows[1][1] != "'-numeric-looking text" {
		t.Fatalf("CSV must preserve numbers and protect text: %v %v", rows, err)
	}
	chartData := QueryData{Fields: []string{"region", "sales", "margin"},
		FieldsInfo: []FieldInfo{{Name: "region"}, {Name: "sales"}, {Name: "margin"}},
		Data: []map[string]any{{"region": "east", "sales": "25.50", "margin": "12.5%"},
			{"region": "west", "sales": "30", "margin": "0"}}}
	if config := chartConfigForQuestion("按地区绘制折线图", &chartData); !strings.Contains(config, `"value":["sales","margin"]`) {
		t.Fatalf("multi-measure chart discarded the percentage series: %v", config)
	}
	if _, ok := chartNumber("0.123456789012345678"); ok {
		t.Fatal("a decimal changed by floating-point conversion reached the chart")
	}
}
