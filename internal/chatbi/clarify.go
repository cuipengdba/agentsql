package chatbi

import (
	"net/http"
	"regexp"
	"sort"
	"strings"
)

type topicChoices struct {
	Tables [][]string `json:"tables,omitempty"`
	Dates  []string   `json:"dates,omitempty"`
}

var questionTimeWords = regexp.MustCompile(`(?i)时间|日期|年|季度|月份|本月|上月|每月|按月|近[[:space:]]*[0-9一二三四五六七八九十]+[[:space:]]*[天日周月]|周|每天|按天|昨天|今天|趋势|[0-9]{4}-[0-9]{2}|\b(date|time|since|before|after|trend|daily|monthly|years?|months?|quarters?|weeks?|days?)\b`)

// Work only with fields that the caller can use for questions. Explicit
// qualified names take precedence. Never propose a cross-table join.
func questionTopics(question string, cols []Column) topicChoices {
	var out topicChoices
	q := strings.ToLower(question)
	dateRequested := questionTimeWords.MatchString(q)
	named, qualified := map[string]map[string]bool{}, map[string]bool{}
	for _, c := range cols {
		name := strings.ToLower(c.Table)
		if name == "" || !strings.Contains(q, name) {
			continue
		}
		full := c.Schema + "." + c.Table
		if named[name] == nil {
			named[name] = map[string]bool{}
		}
		named[name][full] = true
		if strings.Contains(q, strings.ToLower(full)) {
			qualified[full] = true
		}
	}
	keys := make([]string, 0, len(named))
	for name := range named {
		keys = append(keys, name)
	}
	sort.Strings(keys)
	for _, name := range keys {
		group := []string{}
		explicit := false
		for table := range named[name] {
			if qualified[table] {
				explicit = true
			}
			group = append(group, table)
		}
		if !explicit && len(group) > 1 {
			sort.Strings(group)
			out.Tables = append(out.Tables, group)
		}
	}
	if !dateRequested {
		return out
	}
	dateCols := map[string]bool{}
	matched := map[string]bool{}
	for _, c := range cols {
		full := c.Schema + "." + c.Table
		if len(qualified) > 0 && !qualified[full] || len(named) > 0 && named[strings.ToLower(c.Table)] == nil {
			continue
		}
		if !calendarType(c.DataType) {
			continue
		}
		key := full + "." + c.Name
		if strings.Contains(q, strings.ToLower(key)) {
			return out
		}
		dateCols[key] = true
		if strings.Contains(q, strings.ToLower(c.Name)) {
			matched[key] = true
		}
	}
	if len(matched) == 1 {
		return out
	}
	if len(matched) > 1 {
		dateCols = matched
	}
	if len(dateCols) > 1 {
		for name := range dateCols {
			out.Dates = append(out.Dates, name)
		}
		sort.Strings(out.Dates)
	}
	return out
}

func (h *Handler) clarifyQuestion(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	var input struct {
		Question string `json:"question"`
	}
	if !readBody(w, r, &input) {
		return
	}
	source := ID(r.PathValue("datasource"))
	if !source.Valid() || p.EmbeddedApp != "" || strings.TrimSpace(input.Question) == "" || len([]rune(input.Question)) > 16000 {
		failure(w, ErrNotFound)
		return
	}
	ctx := r.Context()
	binding, rev, digest, err := h.service.bindingSnapshot(ctx, p, source)
	if err != nil {
		failure(w, err)
		return
	}
	var topics topicChoices
	if databaseBinding(binding) {
		columns, access, err := h.service.semanticSchemaWithPermissionSnapshot(ctx, p, binding)
		if err != nil {
			failure(w, err)
			return
		}
		topics = questionTopics(input.Question, columns)
		if err = h.service.dataPermissionUnchanged(ctx, p.Workspace, access); err != nil {
			failure(w, err)
			return
		}
		if err = h.service.rolePrincipalUnchanged(ctx, p, access); err != nil {
			failure(w, err)
			return
		}
	}
	if err = h.service.bindingUnchanged(ctx, p, binding, rev, digest); err != nil {
		failure(w, err)
		return
	}
	if err = h.currentIdentity(ctx, p, token); err != nil {
		failure(w, err)
		return
	}
	okay(w, topics)
}
