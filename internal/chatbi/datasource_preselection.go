package chatbi

import (
	"context"
	"math"
	"sort"
)

// selectAssistantCatalogSources ranks only currently registered, authorized
// catalog entries. Missing or invalid vectors preserve the full candidate set
// so the downstream model still makes an explicit, audited choice.
func selectAssistantCatalogSources(ctx context.Context, model EmbeddingModel, question string,
	entries []assistantCatalogEntry, limit int) ([]assistantCatalogEntry, error) {
	if model == nil {
		return entries, nil
	}
	return selectAssistantCatalogSourcesWithVectors(ctx, model, question, entries, limit,
		func(ctx context.Context, _ []assistantCatalogEntry, texts []string) ([][]float32, error) {
			return model.Encode(ctx, texts)
		})
}

// Only the current authorized candidate set can reach the persistent vector
// index. The caller still rechecks bindings and permissions after selection.
func selectAssistantCatalogSourcesIndexed(ctx context.Context, store *Store, p Principal, model EmbeddingModel,
	question string, entries []assistantCatalogEntry, limit int) ([]assistantCatalogEntry, error) {
	if model == nil {
		return entries, nil
	}
	return selectAssistantCatalogSourcesWithVectors(ctx, model, question, entries, limit,
		func(ctx context.Context, entries []assistantCatalogEntry, texts []string) ([][]float32, error) {
			return store.indexedSourceVectors(ctx, p, model, entries, texts)
		})
}

func selectAssistantCatalogSourcesWithVectors(ctx context.Context, model EmbeddingModel, question string,
	entries []assistantCatalogEntry, limit int,
	encodeCandidates func(context.Context, []assistantCatalogEntry, []string) ([][]float32, error)) ([]assistantCatalogEntry, error) {
	if model == nil || limit < 1 || len(entries) <= limit || len(entries) > 32 || len(question) > 4096 {
		return entries, nil
	}
	query, err := model.Encode(ctx, []string{question})
	if err != nil || len(query) != 1 || len(query[0]) != 768 {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return entries, nil
	}
	queryNorm, valid := embeddingVectorNorm(query[0])
	if !valid {
		return entries, nil
	}
	type rankedSource struct {
		entry assistantCatalogEntry
		score float64
	}
	ranked := make([]rankedSource, len(entries))
	var (
		chunkEntries []assistantCatalogEntry
		chunkOwners  []int
		chunkTexts   []string
		totalBytes   int
	)
	for index, entry := range entries {
		ranked[index] = rankedSource{entry: entry, score: math.Inf(-1)}
		if entry.selectionIncomplete {
			return entries, nil
		}
		content := entry.selectionText
		if content == "" {
			content = entry.Name
		}
		totalBytes += len(content)
		if totalBytes > metadataBatchBytes {
			return entries, nil
		}
		chunks, err := metadataEmbeddingChunks(ctx, model, content)
		if err != nil || len(chunkTexts)+len(chunks) > metadataBatchChunks {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return entries, nil
		}
		for part, chunk := range chunks {
			entry.selectionChunk = part
			chunkEntries = append(chunkEntries, entry)
			chunkOwners = append(chunkOwners, index)
			chunkTexts = append(chunkTexts, chunk)
		}
	}
	for start := 0; start < len(chunkTexts); start += 32 {
		end := min(start+32, len(chunkTexts))
		vectors, err := encodeCandidates(ctx, chunkEntries[start:end], chunkTexts[start:end])
		if err != nil || len(vectors) != end-start {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return entries, nil
		}
		for offset, vector := range vectors {
			norm, valid := embeddingVectorNorm(vector)
			if !valid {
				return entries, nil
			}
			var dot float64
			for dimension, value := range vector {
				dot += float64(value) * float64(query[0][dimension])
			}
			owner := chunkOwners[start+offset]
			ranked[owner].score = max(ranked[owner].score, dot/(norm*queryNorm))
		}
	}
	sort.SliceStable(ranked, func(i, j int) bool { return ranked[i].score > ranked[j].score })
	selected := make([]assistantCatalogEntry, limit)
	for index := range selected {
		selected[index] = ranked[index].entry
	}
	return selected, nil
}

func embeddingVectorNorm(vector []float32) (float64, bool) {
	if len(vector) != 768 {
		return 0, false
	}
	var sum float64
	for _, value := range vector {
		if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
			return 0, false
		}
		sum += float64(value) * float64(value)
	}
	return math.Sqrt(sum), sum > 0 && !math.IsInf(sum, 0)
}
