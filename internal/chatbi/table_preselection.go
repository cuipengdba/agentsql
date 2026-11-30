package chatbi

import (
	"context"
	"errors"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

const foregroundTableIndexBudget = 10 * time.Second

type modelTableCandidate struct {
	key        string
	name       string
	comment    string
	text       string
	fields     []Column
	index      int
	vector     float64
	keyword    float64
	fieldHints int
	explicit   bool
}

// selectModelTables only narrows schema already authorized by the live gateway.
// An incomplete model or failed inference preserves every authorized table;
// the controlled query boundary still checks the generated SQL independently.
func selectModelTables(ctx context.Context, model EmbeddingModel, question string, columns []Column,
	remarks []RemarkHint, limit int, alpha float64, keywordEnabled bool) ([]Column, []RemarkHint, error) {
	return selectModelTablesWithVectors(ctx, model, question, columns, remarks, limit, alpha, keywordEnabled, nil)
}

// The index receives only the schema returned by the current gateway permission
// check. Its caller rechecks the binding and permission snapshot after inference.
func selectModelTablesIndexed(ctx context.Context, store *Store, p Principal, datasource ID, model EmbeddingModel,
	question string, columns []Column, remarks []RemarkHint, limit int, alpha float64,
	keywordEnabled bool) ([]Column, []RemarkHint, error) {
	return selectModelTablesIndexedWithKeywords(ctx, store, p, datasource, model, question, question, columns, remarks, limit, alpha, keywordEnabled)
}

func selectModelTablesIndexedWithKeywords(ctx context.Context, store *Store, p Principal, datasource ID, model EmbeddingModel,
	question, keywords string, columns []Column, remarks []RemarkHint, limit int, alpha float64,
	keywordEnabled bool, validator ...func(context.Context) error) ([]Column, []RemarkHint, error) {
	var validate func(context.Context) error
	if len(validator) != 0 {
		validate = validator[0]
	}
	return selectModelTablesWithKeywords(ctx, model, question, keywords, columns, remarks, limit, alpha, keywordEnabled,
		func(ctx context.Context, tables []modelTableCandidate) ([][]float32, error) {
			return store.indexedTableVectors(ctx, p, datasource, model, tables, validate, false)
		})
}

func needsTableKeywords(question string, columns []Column, remarks []RemarkHint, limit int, followup bool) bool {
	if limit < 1 || len(question) > 4096 {
		return false
	}
	tables, _, ok := authorizedTableCandidates(columns, remarks, limit)
	if !ok {
		return false
	}
	if followup {
		return true
	}
	named := len(explicitTableMentions(question, tables))
	return named < 2 && (named != 0 || uniqueTableTitleMention(question, tables) == "")
}

// A first question must not wait for a cold, large local index. On the local
// budget expiry, use the currently authorized schema with an optional
// literal table or business-name match from the question.
// The caller still validates its permission and model snapshot before the
// prompt, query and response. The background prewarm may continue separately.
func selectModelTablesForAsk(ctx context.Context, store *Store, p Principal, datasource ID, model EmbeddingModel,
	question, keywords string, columns []Column, remarks []RemarkHint, limit int, alpha float64,
	keywordEnabled bool, budget time.Duration, validate func(context.Context) error) ([]Column, []RemarkHint, error) {
	selectionCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	selectedColumns, selectedRemarks, err := selectModelTablesIndexedWithKeywords(selectionCtx, store, p, datasource, model,
		question, keywords, columns, remarks, limit, alpha, keywordEnabled, validate)
	// A gateway call inside the index validator can translate the local
	// deadline into ErrGateway. The expired selection context, rather than
	// that wrapped error, determines whether the foreground budget elapsed.
	// Revalidate against the live parent context before using the authorized
	// schema captured before inference; a real revocation still closes here.
	if err != nil && ctx.Err() == nil && errors.Is(selectionCtx.Err(), context.DeadlineExceeded) {
		if validate != nil {
			if err := validate(ctx); err != nil {
				return nil, nil, err
			}
		}
		return selectExplicitTableFallback(question, keywords, columns, remarks, limit, keywordEnabled)
	}
	return selectedColumns, selectedRemarks, err
}

// A cold vector index can exceed the foreground budget. If the user's own
// question identifies an authorized table by name, business title, or a
// distinctive authorized field remark, keep that table in the candidate list.
// Ambiguous questions and disabled keyword selection retain the full schema.
func selectExplicitTableFallback(question, keywords string, columns []Column,
	remarks []RemarkHint, limit int, keywordEnabled bool) ([]Column, []RemarkHint, error) {
	if !keywordEnabled || limit < 1 || len(question) > 4096 {
		return columns, remarks, nil
	}
	tables, fieldComments, ok := authorizedTableCandidates(columns, remarks, limit)
	if !ok {
		return columns, remarks, nil
	}
	explicit := explicitTableMentions(question, tables)
	if len(explicit) == 0 {
		if title := uniqueTableTitleMention(question, tables); title != "" {
			explicit[title] = true
		}
	}
	fieldHints := distinctiveFieldRemarks(question, tables, fieldComments)
	if len(explicit) == 0 && len(fieldHints) != 1 {
		return columns, remarks, nil
	}
	for index := range tables {
		table := &tables[index]
		table.explicit = explicit[table.key]
		table.fieldHints = fieldHints[table.key]
		table.keyword = scoreTableKeywords(keywords, *table, fieldComments[table.key])
	}
	rankModelTables(tables, 0, true)
	columns, remarks = projectRankedTableSchema(tables, columns, remarks, limit, len(explicit) > 1)
	return columns, remarks, nil
}

func selectModelTablesWithVectors(ctx context.Context, model EmbeddingModel, question string, columns []Column,
	remarks []RemarkHint, limit int, alpha float64, keywordEnabled bool,
	indexed func(context.Context, []modelTableCandidate) ([][]float32, error)) ([]Column, []RemarkHint, error) {
	return selectModelTablesWithKeywords(ctx, model, question, question, columns, remarks, limit, alpha, keywordEnabled, indexed)
}

func selectModelTablesWithKeywords(ctx context.Context, model EmbeddingModel, question, keywords string, columns []Column,
	remarks []RemarkHint, limit int, alpha float64, keywordEnabled bool,
	indexed func(context.Context, []modelTableCandidate) ([][]float32, error)) ([]Column, []RemarkHint, error) {
	if model == nil || limit < 1 || len(question) > 4096 {
		return columns, remarks, nil
	}
	if !validSimilarity(alpha) {
		return nil, nil, ErrUnavailable
	}
	tables, fieldComments, ok := authorizedTableCandidates(columns, remarks, limit)
	if !ok {
		return columns, remarks, nil
	}
	vectorQuery := question
	if keywordEnabled && keywords != "" {
		vectorQuery = keywords
	}
	query, err := model.Encode(ctx, []string{vectorQuery})
	if err != nil || len(query) != 1 || len(query[0]) != 768 {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		return columns, remarks, nil
	}
	chunks, owners, err := tableMetadataChunks(ctx, model, tables)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		return columns, remarks, nil
	}
	if indexed == nil {
		indexed = func(ctx context.Context, candidates []modelTableCandidate) ([][]float32, error) {
			return encodeTableVectors(ctx, model, candidates)
		}
	}
	vectors, err := indexed(ctx, chunks)
	if err != nil || len(vectors) != len(chunks) {
		var authorization tableIndexAuthorizationError
		if errors.As(err, &authorization) {
			return nil, nil, authorization.error
		}
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		return columns, remarks, nil
	}
	for index := range tables {
		tables[index].vector = math.Inf(-1)
	}
	for index, vector := range vectors {
		var chunk modelTableCandidate
		if !scoreTableVector(&chunk, vector, query[0]) {
			return columns, remarks, nil
		}
		owner := owners[index]
		tables[owner].vector = max(tables[owner].vector, chunk.vector)
	}
	explicit := explicitTableMentions(question, tables)
	var fieldHints map[string]int
	if keywordEnabled {
		fieldHints = distinctiveFieldRemarks(question, tables, fieldComments)
		if len(explicit) == 0 {
			if title := uniqueTableTitleMention(question, tables); title != "" {
				explicit[title] = true
			}
		}
	}
	for index := range tables {
		table := &tables[index]
		table.explicit = explicit[table.key]
		if keywordEnabled {
			table.fieldHints = fieldHints[table.key]
			table.keyword = scoreTableKeywords(vectorQuery, *table, fieldComments[table.key])
		}
	}
	rankModelTables(tables, alpha, keywordEnabled)
	columns, remarks = projectRankedTableSchema(tables, columns, remarks, limit, len(explicit) > 1)
	return columns, remarks, nil
}

// Present the most relevant table first. When the question explicitly names
// multiple tables, keep their existing authorized schema order.
func projectRankedTableSchema(tables []modelTableCandidate, columns []Column, remarks []RemarkHint,
	limit int, preserveSchemaOrder bool) ([]Column, []RemarkHint) {
	selected := make(map[string]bool)
	var filteredColumns []Column
	for _, table := range tables {
		if len(selected) < limit || table.explicit {
			selected[table.key] = true
			filteredColumns = append(filteredColumns, table.fields...)
		}
	}
	if preserveSchemaOrder {
		filteredColumns = filteredColumns[:0]
		for _, column := range columns {
			if selected[column.Schema+"\x00"+column.Table] {
				filteredColumns = append(filteredColumns, column)
			}
		}
	}
	filteredRemarks := make([]RemarkHint, 0, len(remarks))
	for _, remark := range remarks {
		if selected[remark.Schema+"\x00"+remark.Table] {
			filteredRemarks = append(filteredRemarks, remark)
		}
	}
	return filteredColumns, filteredRemarks
}

// authorizedTableCandidates is shared by live preselection and background
// prewarming. Both paths must derive exactly the same texts from the currently
// authorized columns and remarks, so an old or broader index cannot match.
func authorizedTableCandidates(columns []Column, remarks []RemarkHint, minTables int) ([]modelTableCandidate, map[string]map[string]string, bool) {
	tables := make([]modelTableCandidate, 0)
	positions := make(map[string]int)
	for _, column := range columns {
		key := column.Schema + "\x00" + column.Table
		index, found := positions[key]
		if !found {
			index = len(tables)
			positions[key] = index
			tables = append(tables, modelTableCandidate{key: key, name: column.Table, index: index})
		}
		tables[index].fields = append(tables[index].fields, column)
	}
	if len(tables) <= minTables || len(tables) > 500 {
		return nil, nil, false
	}
	fieldComments := make(map[string]map[string]string)
	for _, remark := range remarks {
		if index, found := positions[remark.Schema+"\x00"+remark.Table]; found {
			if remark.Column == "" {
				tables[index].comment = remark.Remark
			} else {
				key := tables[index].key
				if fieldComments[key] == nil {
					fieldComments[key] = make(map[string]string)
				}
				fieldComments[key][remark.Column] = remark.Remark
			}
		}
	}
	for index := range tables {
		table := &tables[index]
		var text strings.Builder
		text.WriteString("# Table: ")
		text.WriteString(table.name)
		if table.comment != "" {
			text.WriteString(", ")
			text.WriteString(table.comment)
		}
		text.WriteString("\n[\n")
		for offset, field := range table.fields {
			if offset > 0 {
				text.WriteString(",\n")
			}
			text.WriteString("(")
			text.WriteString(field.Name)
			text.WriteString(":")
			text.WriteString(field.DataType)
			if comment := fieldComments[table.key][field.Name]; comment != "" {
				text.WriteString(", ")
				text.WriteString(comment)
			}
			text.WriteString(")")
		}
		text.WriteString("\n]\n")
		table.text = text.String()
		if len(table.text) == 0 || len(table.text) > metadataRecordBytes {
			return nil, nil, false
		}
	}
	return tables, fieldComments, true
}

// Chunk records use the same model and authorization scope as their table.
// Selection only examines a complete result from the current schema snapshot.
func tableMetadataChunks(ctx context.Context, model EmbeddingModel, tables []modelTableCandidate) ([]modelTableCandidate, []int, error) {
	var chunks []modelTableCandidate
	var owners []int
	totalBytes := 0
	for index, table := range tables {
		totalBytes += len(table.text)
		if totalBytes > metadataBatchBytes {
			return nil, nil, ErrUnavailable
		}
		texts, err := metadataEmbeddingChunks(ctx, model, table.text)
		if err != nil {
			return nil, nil, err
		}
		if len(chunks)+len(texts) > metadataBatchChunks {
			return nil, nil, ErrUnavailable
		}
		for part, text := range texts {
			key := table.key
			if part != 0 {
				key += "\x00" + strconv.Itoa(part)
			}
			chunks = append(chunks, modelTableCandidate{key: key, text: text})
			owners = append(owners, index)
		}
	}
	return chunks, owners, nil
}

func rankModelTables(tables []modelTableCandidate, alpha float64, keywordEnabled bool) {
	sort.SliceStable(tables, func(i, j int) bool {
		if tables[i].explicit != tables[j].explicit {
			return tables[i].explicit
		}
		if keywordEnabled && tables[i].fieldHints != tables[j].fieldHints {
			return tables[i].fieldHints > tables[j].fieldHints
		}
		if keywordEnabled && (tables[i].keyword == 1) != (tables[j].keyword == 1) {
			return tables[i].keyword == 1
		}
		left, right := tables[i].vector, tables[j].vector
		if keywordEnabled {
			left = alpha*left + (1-alpha)*tables[i].keyword
			right = alpha*right + (1-alpha)*tables[j].keyword
		}
		if left == right {
			return tables[i].index < tables[j].index
		}
		return left > right
	})
}

func scoreTableVector(table *modelTableCandidate, vector, query []float32) bool {
	if len(vector) != 768 || len(query) != 768 {
		return false
	}
	for dimension, value := range vector {
		table.vector += float64(value) * float64(query[dimension])
	}
	return !math.IsNaN(table.vector) && !math.IsInf(table.vector, 0)
}

func mentionedIdentifier(question, name string) bool {
	if name == "" {
		return false
	}
	question, name = strings.ToLower(question), strings.ToLower(name)
	for start := 0; start < len(question); {
		offset := strings.Index(question[start:], name)
		if offset < 0 {
			return false
		}
		position := start + offset
		end := position + len(name)
		before := position == 0 || !asciiIdentifier(question[position-1])
		after := end == len(question) || !asciiIdentifier(question[end])
		if before && after {
			return true
		}
		start = position + 1
	}
	return false
}

func asciiIdentifier(value byte) bool {
	return value >= 'a' && value <= 'z' || value >= '0' && value <= '9' || value == '_' || value == '$'
}
