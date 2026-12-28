package textiplex_test

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"uuid"

	"comparison"

	"github.com/RogueTeam/textiplex/v2"
	"github.com/RogueTeam/textiplex/v2/fields"
	"github.com/RogueTeam/textiplex/v2/pool"
	"github.com/RogueTeam/textiplex/v2/storage"
	"github.com/RogueTeam/textiplex/v2/tokenizer/en"
	"github.com/zeebo/xxh3"
)

func Test(t *testing.T) { comparison.Test(t, build, open) }

func BenchmarkIndex(b *testing.B) { comparison.BenchmarkIndex(b, build) }

func BenchmarkSearch(b *testing.B) { comparison.BenchmarkSearch(b, build, open) }

func build(dir string, articles []comparison.Article, positions bool) (err error) {
	textField := fields.TextField
	if positions {
		textField = fields.TextFieldWithPositions
	}

	writer := textiplex.Writer{TemporaryDirectory: os.TempDir(), Directory: dir}
	err = comparison.Parallel(articles, func(articles []comparison.Article) (err error) {
		tokenPool, fieldPool := pool.New[storage.TokenDefinition](1_000), pool.New[storage.FieldDefinition](1_000)
		batch := fields.NewBatch(len(articles))
		for _, article := range articles {
			title, content := fieldPool.Get(), fieldPool.Get()
			size := textField(title, tokenPool, "title", []byte(article.Title), en.TokenizerWithoutStopwords)
			size += textField(content, tokenPool, "content", []byte(article.Content), en.TokenizerWithoutStopwords)
			// The ids of the articles are a few digits, which fit in the bytes of a UUID
			var id uuid.UUID
			copy(id[:], article.Id)
			batch.Insert(id, size, title, content)
		}
		return writer.Batch(batch)
	})
	if err != nil {
		return fmt.Errorf("failed to index articles: %w", err)
	}

	err = writer.Merge()
	if err != nil {
		return fmt.Errorf("failed to merge segments: %w", err)
	}
	return nil
}

func open(dir string) (search comparison.Search, closeIndex func() error, err error) {
	reader := &textiplex.Reader{
		AllField:         xxh3.HashString("content"),
		DefaultTokenizer: en.TokenizerWithoutStopwords,
	}
	err = reader.Reset(dir)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to open reader: %w", err)
	}

	search = func(kind comparison.Kind, query string, limit int) (ids []string, err error) {
		switch kind {
		case comparison.All:
			query = "+" + strings.ReplaceAll(query, " ", " +")
		case comparison.Phrase:
			query = `+"` + query + `"`
		}

		found, err := reader.QueryString(0, textiplex.SortFieldBM25, false, query)
		if err != nil {
			return nil, fmt.Errorf("failed to query: %w", err)
		}
		for id := range found {
			ids = append(ids, strings.TrimRight(string(id[:]), "\x00"))
			if len(ids) == limit {
				break
			}
		}
		return ids, nil
	}
	return search, reader.Close, nil
}
