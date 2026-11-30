package chatbi

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

type boundedMetadataEmbedding struct{ catalogFixtureEmbedding }

func (boundedMetadataEmbedding) metadataInputFits(text string) bool {
	return len(text) <= 64
}

func TestMetadataChunksRetainLateFieldsAndValidUTF8(t *testing.T) {
	ctx := context.Background()
	model := boundedMetadataEmbedding{}
	text := "orders\n" + strings.Repeat("地区业务", 26) + "\nlate field: weather forecast"
	chunks, err := metadataEmbeddingChunks(ctx, model, text)
	if err != nil || len(chunks) < 3 || strings.Join(chunks, "") != text {
		t.Fatalf("incomplete metadata: %v chunks=%d err=%v", chunks, len(chunks), err)
	}
	for _, chunk := range chunks {
		if !utf8.ValidString(chunk) || !model.metadataInputFits(chunk) {
			t.Fatalf("chunk can't be tokenized: %q", chunk)
		}
	}
	entries := []assistantCatalogEntry{
		{CatalogID: "81", Datasource: "10", Name: "Inventory", selectionText: "public.stock (amount:int)"},
		{CatalogID: "82", Datasource: "11", Name: "Business", selectionText: text},
	}
	got, err := selectAssistantCatalogSources(ctx, model, "weather forecast", entries, 1)
	if err != nil || len(got) != 1 || got[0].CatalogID != "82" {
		t.Fatalf("late field did not affect datasource ranking: %v %v", got, err)
	}
}

type interruptingBackfillEmbedding struct {
	indexedTableFixture
	batches int
	failAt  int
}

func (model *interruptingBackfillEmbedding) Encode(ctx context.Context, texts []string) ([][]float32, error) {
	model.batches++
	if model.batches == model.failAt {
		return nil, ErrUnavailable
	}
	return model.indexedTableFixture.Encode(ctx, texts)
}

func TestAuthorizedBackfillResumesAfterPartialFailureAndRestart(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "chat.db")
	key := []byte(strings.Repeat("m", 32))
	store, err := OpenStore(ctx, path, key)
	if err != nil {
		t.Fatal(err)
	}
	p := Principal{Workspace: "1", User: User{ID: "1"}}
	candidates := make([]modelTableCandidate, 128)
	for index := range candidates {
		name := fmt.Sprintf("orders_%03d", index)
		candidates[index] = modelTableCandidate{key: "public\x00" + name, text: name}
	}
	model := &interruptingBackfillEmbedding{
		indexedTableFixture: indexedTableFixture{identity: "pinned-backfill"}, failAt: 2,
	}
	check := func(context.Context) error { return nil }
	vectors, err := store.indexedTableVectors(ctx, p, "10", model, candidates, check, true)
	if !errors.Is(err, ErrUnavailable) || vectors != nil {
		t.Fatalf("partial index returned rankings: %d %v", len(vectors), err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenStore(ctx, path, key)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	recovered := &interruptingBackfillEmbedding{indexedTableFixture: indexedTableFixture{identity: "pinned-backfill"}}
	vectors, err = store.indexedTableVectors(ctx, p, "10", recovered, candidates, check, true)
	if err != nil || len(vectors) != len(candidates) || recovered.batches != 3 {
		t.Fatalf("backfill did not reuse the first durable batch: %d %d %v", len(vectors), recovered.batches, err)
	}
	denied := func(context.Context) error { return ErrGateway }
	vectors, err = store.indexedTableVectors(ctx, p, "10", recovered, candidates, denied, false)
	var authorization tableIndexAuthorizationError
	if !errors.As(err, &authorization) || !errors.Is(authorization.error, ErrGateway) || vectors != nil {
		t.Fatalf("warm backfill bypassed authorization: %d %v", len(vectors), err)
	}
}
