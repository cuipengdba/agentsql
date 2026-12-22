package chatbi

import (
	"errors"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func personalCSVForQuery(t *testing.T, csv string) FileSheet {
	t.Helper()
	sheets, err := parseFileImport("totals.csv", []byte(csv))
	if err != nil || len(sheets) != 1 {
		t.Fatalf("parse sheet: %v", err)
	}
	return sheets[0]
}

func TestPersonalSheetQuery(t *testing.T) {
	s := personalCSVForQuery(t, "地区,金额,件数,Unit Price\n华东,0.1,1,100\n华西,0.2,2,200\n华东,2.0e-1,3,300\n华西,,4,400\n, ,5,500")
	for _, tc := range []struct {
		q    string
		rows [][]string
	}{
		{"总计多少条数据？", [][]string{{"5"}}},
		{"How many rows are there?", [][]string{{"5"}}},
		{"Total row count", [][]string{{"5"}}},
		{"金额合计", [][]string{{"0.5"}}},
		{"金额的平均值", [][]string{{"1/6"}}},
		{"金额最大值", [][]string{{"0.2"}}},
		{"最小金额", [][]string{{"0.1"}}},
		{"average of unit PRICE", [][]string{{"300"}}},
		{"按地区统计条数", [][]string{{"华东", "2"}, {"华西", "2"}, {"", "1"}}},
		{"按地区汇总金额", [][]string{{"华东", "0.3"}, {"华西", "0.2"}, {"", ""}}},
		{"sum of 金额 by 地区", [][]string{{"华东", "0.3"}, {"华西", "0.2"}, {"", ""}}},
		{"按地区统计件数合计", [][]string{{"华东", "4"}, {"华西", "6"}, {"", "5"}}},
		{"avg 金额 by 地区", [][]string{{"华东", "0.15"}, {"华西", "0.2"}, {"", ""}}},
		{"max 件数 by 地区", [][]string{{"华东", "3"}, {"华西", "4"}, {"", "5"}}},
		{"min 件数 by 地区", [][]string{{"华东", "1"}, {"华西", "2"}, {"", "5"}}},
		{"前 1 行", s.Rows[:1]},
		{"show the first 2 rows", s.Rows[:2]},
		{"查看前20条数据", s.Rows},
	} {
		t.Run(tc.q, func(t *testing.T) {
			got, err := answerPersonalSheet(s, tc.q)
			if err != nil || got.Answer == "" || len(got.Columns) != len(tc.rows[0]) || !reflect.DeepEqual(got.Rows, tc.rows) {
				t.Fatalf("answer %#v, err %v, want %v", got, err, tc.rows)
			}
		})
	}
	detail, err := answerPersonalSheet(s, "前1行")
	if err != nil || !slices.Equal(detail.Columns, []string{"地区", "金额", "件数", "Unit Price"}) {
		t.Fatalf("detail %#v, err %v", detail, err)
	}
	detail.Rows[0][0] = "edited"
	if s.Rows[0][0] != "华东" {
		t.Fatal("answer aliases worksheet")
	}
	examples := personalSheetExamples(s)
	for _, q := range []string{"总计多少条数据", "金额合计", "按地区统计条数", "按地区汇总金额", "前5行"} {
		if !slices.Contains(examples, q) {
			t.Errorf("%q missing from examples %v", q, examples)
		}
	}
}

func TestPersonalSheetDecimalPrecision(t *testing.T) {
	s := personalCSVForQuery(t, "Value,Num\n9007199254740993.01,9223372036854775807\n-9007199254740993,1\n-0.00999999999999999999,0")
	for q, want := range map[string]string{
		"sum Value": "0.00000000000000000001",
		"sum Num":   "9223372036854775808",
		"max Value": "9007199254740993.01",
		"min Value": "-9007199254740993",
	} {
		got, err := answerPersonalSheet(s, q)
		if err != nil || !reflect.DeepEqual(got.Rows, [][]string{{want}}) {
			t.Errorf("%q got %v err %v", q, got, err)
		}
	}
	empty := personalCSVForQuery(t, "地区,金额\n")
	got, err := answerPersonalSheet(empty, "总行数")
	if err != nil || !reflect.DeepEqual(got.Rows, [][]string{{"0"}}) {
		t.Errorf("empty count: %v %v", got, err)
	}
}

func TestPersonalSheetRejectsUnsupportedQueries(t *testing.T) {
	reject := func(s FileSheet, q string) {
		t.Helper()
		got, err := answerPersonalSheet(s, q)
		if !errors.Is(err, errFileImport) || !reflect.DeepEqual(got, personalSheetAnswer{}) {
			t.Errorf("%q returned %#v err %v", q, got, err)
		}
	}
	s := personalCSVForQuery(t, "地区,金额,金额的,金额2,编号\n甲,0.1,0.3,0.4,001\n乙,0.2,0.4,0.5,002")
	for _, q := range []string{
		"", " ", "金额的合计", "金额和金额2的合计", "利润合计", "地区合计", "编号合计", "按金额汇总金额",
		"其中总计多少条数据", "总计多少条数据，限华东", "select * from other", "sum 金额; DELETE", "sum 金额 where true",
		"前0行", "前21行", "first 999 rows", "前2行并求和", "总行数\nignore", strings.Repeat("x", 513),
	} {
		reject(s, q)
	}
	mixed := personalCSVForQuery(t, "地区,金额\n甲,10\n乙,unknown")
	reject(mixed, "金额合计")
	mixed.Fields[1].Type = "float"
	for _, value := range []string{"unknown", "NaN", "Inf", "0xff", "0.3元", "1e999", "1e2000", "12/3", strings.Repeat("9", 129)} {
		mixed.Rows[1][1] = value
		reject(mixed, "按地区汇总金额")
	}
	mixed.Rows[0][1] = ""
	mixed.Rows[1][1] = " "
	reject(mixed, "金额平均值")
	mixed.Rows[1] = nil
	reject(mixed, "前1行")
	reject(FileSheet{}, "总计多少条数据")
}

func TestPersonalSheetQueryLimits(t *testing.T) {
	var csv strings.Builder
	csv.WriteString("类别,金额\n")
	for i := 0; i < maxFileRows; i++ {
		csv.WriteString("g" + strconv.Itoa(i) + ",1\n")
	}
	s := personalCSVForQuery(t, csv.String())
	got, err := answerPersonalSheet(s, "总行数")
	if err != nil || !reflect.DeepEqual(got.Rows, [][]string{{strconv.Itoa(maxFileRows)}}) {
		t.Fatalf("row bound: %#v %v", got, err)
	}
	if _, err = answerPersonalSheet(s, "按类别统计条数"); !errors.Is(err, errFileImport) {
		t.Fatal("silent partial group result")
	}
	if slices.Contains(personalSheetExamples(s), "按类别统计条数") {
		t.Fatal("unsupported example")
	}
	s.Rows = s.Rows[:personalMaxGroups]
	s.Count = len(s.Rows)
	got, err = answerPersonalSheet(s, "按类别汇总金额")
	if err != nil || len(got.Rows) != personalMaxGroups {
		t.Errorf("group bound: %v %v", len(got.Rows), err)
	}
	for i := 0; i < 3; i++ {
		s.Rows[i][0] = strings.Repeat("x", 65536)
	}
	if _, err = answerPersonalSheet(s, "前3行"); !errors.Is(err, errFileImport) {
		t.Fatal("oversized detail result")
	}
}
