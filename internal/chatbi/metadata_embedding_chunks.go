package chatbi

import (
	"context"
	"strings"
	"unicode/utf8"
)

const (
	embeddingInputBytes = 4096
	metadataRecordBytes = 128 << 10
	metadataBatchBytes  = 512 << 10
	metadataBatchChunks = 1024
)

func (model *LocalEmbeddingModel) metadataInputFits(text string) bool {
	model.mu.Lock()
	defer model.mu.Unlock()
	return model.inputFitsLocked(text)
}

func (model *LocalEmbeddingModel) inputFitsLocked(text string) bool {
	if len(text) == 0 || len(text) > embeddingInputBytes || model.pipeline == nil {
		return false
	}
	tokenizer := model.pipeline.GetModel().Tokenizer
	// This is the same tokenizer and special-token setting as the Go pipeline.
	// Check the count before the Hugot backend applies its silent truncation.
	encoded, err := tokenizer.GoTokenizer.Tokenizer.EncodeSingle(text, true)
	return err == nil && len(encoded.Ids) <= tokenizer.MaxAllowedTokens
}

func metadataEmbeddingChunks(ctx context.Context, model EmbeddingModel, text string) ([]string, error) {
	if len(text) == 0 || len(text) > metadataRecordBytes || !utf8.ValidString(text) {
		return nil, ErrUnavailable
	}
	fits := func(value string) bool { return len(value) <= embeddingInputBytes }
	if tokenizer, ok := model.(interface{ metadataInputFits(string) bool }); ok {
		fits = tokenizer.metadataInputFits
	}
	if fits(text) {
		return []string{text}, ctx.Err()
	}

	// Keep complete field lines when possible. Split a long line only at a UTF-8
	// boundary. Each emitted chunk is validated using the deployed tokenizer.
	var chunks []string
	pending := ""
	for text != "" {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		line, rest, found := strings.Cut(text, "\n")
		if found {
			line += "\n"
		}
		text = rest
		if fits(pending + line) {
			pending += line
			continue
		}
		if pending != "" {
			chunks = append(chunks, pending)
			pending = ""
		}
		for !fits(line) {
			if len(chunks) >= metadataBatchChunks {
				return nil, ErrUnavailable
			}
			ends := make([]int, 0, min(len(line), embeddingInputBytes))
			for offset, value := range line {
				end := offset + utf8.RuneLen(value)
				if end > embeddingInputBytes {
					break
				}
				ends = append(ends, end)
			}
			low, high := 0, len(ends)
			for low < high {
				middle := low + (high-low)/2
				if fits(line[:ends[middle]]) {
					low = middle + 1
				} else {
					high = middle
				}
			}
			if low == 0 {
				return nil, ErrUnavailable
			}
			split := ends[low-1]
			chunks = append(chunks, line[:split])
			line = line[split:]
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		pending = line
	}
	if pending != "" {
		chunks = append(chunks, pending)
	}
	if len(chunks) == 0 || len(chunks) > metadataBatchChunks {
		return nil, ErrUnavailable
	}
	return chunks, nil
}
