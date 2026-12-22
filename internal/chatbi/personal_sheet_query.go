package chatbi

import (
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

// The caller resolves ownership and selects exactly one validated worksheet.
// Keep raw cells instead of fileImportSheet's converted floats: financial
// totals must not lose decimal digits on their way through this evaluator.
type personalSheetAnswer struct {
	Answer  string     `json:"answer"`
	Columns []string   `json:"columns"`
	Rows    [][]string `json:"rows"`
}

const (
	personalMaxGroups      = 100
	personalMaxDetails     = 20
	personalMaxDetailBytes = 128 << 10
)

type personalSheetQuery struct {
	op                    string
	group, measure, limit int
	english               bool
}

var personalFirstRows = regexp.MustCompile(`^(?:(?:查看|显示)?前 *([1-9][0-9]?) *(?:行|条)(?:数据|明细)?|(?:show )?(?:the )?first ([1-9][0-9]?) rows?)$`)

// All matches cover the entire question. Column names are compared literally,
// never interpolated into a regular expression or evaluated as instructions.
// Count distinct parses so a longer header cannot silently change the result.
func parsePersonalSheetQuery(fields []FileField, question string) (personalSheetQuery, error) {
	if len(question) > 512 || !validFileText(question) || strings.ContainsAny(question, "\r\n\t") {
		return personalSheetQuery{}, errFileImport
	}
	q := strings.ToLower(strings.TrimSpace(question))
	q = strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(q, "？"), "?"))
	matches := make(map[personalSheetQuery]bool)
	if m := personalFirstRows.FindStringSubmatch(q); m != nil {
		n, _ := strconv.Atoi(m[1] + m[2])
		if n <= personalMaxDetails {
			matches[personalSheetQuery{op: "first", group: -1, measure: -1, limit: n, english: m[2] != ""}] = true
		}
	}
	parseMetric := func(metric string, group int) {
		metric = strings.TrimSpace(metric)
		switch metric {
		case "总计多少条数据", "一共有多少条数据", "共有多少条数据", "总共有多少条数据", "有多少条数据", "多少条数据",
			"有多少行", "一共有多少行", "共有多少行", "总行数", "总条数", "统计条数", "统计行数", "计数":
			matches[personalSheetQuery{op: "count", group: group, measure: -1}] = true
		case "count", "count rows", "row count", "total rows", "total row count", "how many rows", "how many rows are there":
			matches[personalSheetQuery{op: "count", group: group, measure: -1, english: true}] = true
		}
		for i, field := range fields {
			name := strings.ToLower(field.Name)
			op := ""
			switch metric {
			case name + "合计", name + "总和", name + "求和", name + "的总和", name + "总计", name + "合计多少", name + "的合计",
				"汇总" + name, "统计" + name + "合计", "sum " + name, "sum of " + name, "total " + name:
				op = "sum"
			case name + "平均值", name + "均值", name + "的平均值", "平均" + name, "average " + name, "average of " + name, "avg " + name:
				op = "avg"
			case name + "最小值", name + "的最小值", "最小" + name, "minimum " + name, "minimum of " + name, "min " + name:
				op = "min"
			case name + "最大值", name + "的最大值", "最大" + name, "maximum " + name, "maximum of " + name, "max " + name:
				op = "max"
			}
			if op != "" {
				matches[personalSheetQuery{op: op, group: group, measure: i, english: strings.HasSuffix(metric, " "+name)}] = true
			}
		}
	}
	parseMetric(q, -1)
	for i, field := range fields {
		name := strings.ToLower(field.Name)
		if metric, ok := strings.CutPrefix(q, "按"+name); ok {
			parseMetric(metric, i)
		}
		if metric, ok := strings.CutSuffix(q, " by "+name); ok {
			parseMetric(metric, i)
		}
	}
	if len(matches) == 1 {
		for match := range matches {
			if match.measure < 0 || match.measure != match.group {
				return match, nil
			}
		}
	}
	return personalSheetQuery{}, errFileImport
}

type personalAggregate struct {
	count int
	value big.Rat
}

func (a *personalAggregate) add(op, kind, cell string) error {
	text := strings.TrimSpace(cell)
	if text == "" {
		return nil
	}
	if len(text) > 128 || !decimalImportValue.MatchString(text) {
		return errFileImport
	}
	if kind == "float" {
		// Respect the importer's range without using its float for arithmetic.
		if _, err := strconv.ParseFloat(text, 64); err != nil {
			return errFileImport
		}
	}
	number, ok := new(big.Rat).SetString(text)
	if !ok || (kind == "int" && (!number.IsInt() || !number.Num().IsInt64())) {
		return errFileImport
	}
	switch op {
	case "sum", "avg":
		a.value.Add(&a.value, number)
	case "min", "max":
		if a.count == 0 || op == "min" && number.Cmp(&a.value) < 0 || op == "max" && number.Cmp(&a.value) > 0 {
			a.value.Set(number)
		}
	}
	a.count++
	return nil
}

func (a *personalAggregate) format(op string) string {
	if op == "count" {
		return strconv.Itoa(a.count)
	}
	if a.count == 0 {
		return "" // An all-blank group has no numeric value, even for sums.
	}
	value := new(big.Rat).Set(&a.value)
	if op == "avg" {
		value.Quo(value, big.NewRat(int64(a.count), 1))
	}
	if digits, exact := value.FloatPrec(); exact {
		return value.FloatString(digits)
	}
	return value.RatString() // Repeating average, e.g. 1/3.
}

func answerPersonalSheet(sheet FileSheet, question string) (personalSheetAnswer, error) {
	if len(sheet.Fields) == 0 || len(sheet.Fields) > maxFileFields || len(sheet.Rows) > maxFileRows || sheet.Count != len(sheet.Rows) {
		return personalSheetAnswer{}, errFileImport
	}
	seen := make(map[string]bool)
	for _, field := range sheet.Fields {
		name := strings.ToLower(field.Name)
		if name == "" || len(field.Name) > 63 || seen[name] || !validImportFieldType(field.Type) || !validFileText(field.Name) {
			return personalSheetAnswer{}, errFileImport
		}
		seen[name] = true
	}
	for _, row := range sheet.Rows {
		if len(row) != len(sheet.Fields) {
			return personalSheetAnswer{}, errFileImport
		}
	}
	query, err := parsePersonalSheetQuery(sheet.Fields, question)
	if err != nil {
		return personalSheetAnswer{}, err
	}
	answer := personalSheetAnswer{Rows: make([][]string, 0)}
	if query.op == "first" {
		for _, field := range sheet.Fields {
			answer.Columns = append(answer.Columns, field.Name)
		}
		size := 0
		for _, row := range sheet.Rows[:min(query.limit, len(sheet.Rows))] {
			for _, cell := range row {
				size += len(cell)
				if size > personalMaxDetailBytes {
					return personalSheetAnswer{}, errFileImport
				}
			}
			answer.Rows = append(answer.Rows, append([]string(nil), row...))
		}
		answer.Answer = "显示前 " + strconv.Itoa(len(answer.Rows)) + " 行。"
		if query.english {
			answer.Answer = "Showing " + strconv.Itoa(len(answer.Rows)) + " rows."
		}
		return answer, nil
	}
	label := "总行数"
	if query.english {
		label = "Row count"
	}
	kind := ""
	if query.measure >= 0 {
		field := sheet.Fields[query.measure]
		kind = field.Type
		if kind != "int" && kind != "float" {
			return personalSheetAnswer{}, errFileImport
		}
		label = field.Name + map[string]string{"sum": "合计", "avg": "平均值", "max": "最大值", "min": "最小值"}[query.op]
		if query.english {
			label = map[string]string{"sum": "Sum", "avg": "Average", "max": "Maximum", "min": "Minimum"}[query.op] + " of " + field.Name
		}
	}
	answer.Columns = []string{label}
	groups := make(map[string]*personalAggregate)
	order := []string{}
	if query.group < 0 {
		groups[""] = &personalAggregate{}
		order = append(order, "")
	} else {
		answer.Columns = []string{sheet.Fields[query.group].Name, label}
	}
	for _, row := range sheet.Rows {
		key := ""
		if query.group >= 0 {
			key = row[query.group]
		}
		a := groups[key]
		if a == nil {
			if len(key) > 1024 || len(groups) >= personalMaxGroups {
				return personalSheetAnswer{}, errFileImport
			}
			a = &personalAggregate{}
			groups[key] = a
			order = append(order, key)
		}
		if query.op == "count" {
			a.count++
		} else if err := a.add(query.op, kind, row[query.measure]); err != nil {
			return personalSheetAnswer{}, err
		}
	}
	hasValue := false
	for _, key := range order {
		value := groups[key].format(query.op)
		hasValue = hasValue || value != ""
		if query.group < 0 {
			answer.Rows = append(answer.Rows, []string{value})
			answer.Answer = label + "为 " + value + "。"
			if query.english {
				answer.Answer = label + " = " + value + "."
			}
		} else {
			answer.Rows = append(answer.Rows, []string{key, value})
		}
	}
	if !hasValue {
		return personalSheetAnswer{}, errFileImport
	}
	if query.group >= 0 {
		answer.Answer = "按" + answer.Columns[0] + "统计" + label + "，共 " + strconv.Itoa(len(order)) + " 组。"
		if query.english {
			answer.Answer = label + " by " + answer.Columns[0] + " (" + strconv.Itoa(len(order)) + " groups)."
		}
	}
	return answer, nil
}

func personalSheetExamples(sheet FileSheet) []string {
	examples := []string{}
	add := func(question string) bool {
		if _, err := answerPersonalSheet(sheet, question); err != nil {
			return false
		}
		examples = append(examples, question)
		return true
	}
	if !add("总计多少条数据") || len(sheet.Rows) == 0 {
		return examples
	}
	add("前5行")
	group, measure := "", ""
	for _, field := range sheet.Fields {
		if field.Type == "int" || field.Type == "float" {
			if measure == "" && add(field.Name+"合计") {
				measure = field.Name
			}
		} else if group == "" && add("按"+field.Name+"统计条数") {
			group = field.Name
		}
		if group != "" && measure != "" {
			add("按" + group + "汇总" + measure)
			break
		}
	}
	return examples
}
