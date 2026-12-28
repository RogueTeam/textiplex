package bluge_upstream_test

import (
	"context"
	"fmt"
	"testing"

	"comparison"

	"github.com/blugelabs/bluge"
	"github.com/blugelabs/bluge/analysis/lang/en"
)

func Test(t *testing.T) {
	t.Run("offline", func(t *testing.T) { comparison.Test(t, buildOffline, open) })
	t.Run("online", func(t *testing.T) { comparison.Test(t, buildOnline, open) })
}

func BenchmarkIndex(b *testing.B) {
	b.Run("offline", func(b *testing.B) { comparison.BenchmarkIndex(b, buildOffline) })
	b.Run("online", func(b *testing.B) { comparison.BenchmarkIndex(b, buildOnline) })
}

func BenchmarkSearch(b *testing.B) { comparison.BenchmarkSearch(b, buildOffline, open) }

var analyzer = en.NewAnalyzer()

func newDocument(article comparison.Article, positions bool) *bluge.Document {
	title := bluge.NewTextField("title", article.Title).WithAnalyzer(analyzer)
	content := bluge.NewTextField("content", article.Content).WithAnalyzer(analyzer)
	if positions {
		title.SearchTermPositions()
		content.SearchTermPositions()
	}
	return bluge.NewDocument(article.Id).AddField(title).AddField(content)
}

// buildOffline uses the writer made for this. It has a single thread, and
// leaves one segment.
func buildOffline(dir string, articles []comparison.Article, positions bool) (err error) {
	writer, err := bluge.OpenOfflineWriter(bluge.DefaultConfig(dir), comparison.BatchSize, 10)
	if err != nil {
		return fmt.Errorf("failed to open writer: %w", err)
	}
	for _, article := range articles {
		err = writer.Insert(newDocument(article, positions))
		if err != nil {
			return fmt.Errorf("failed to index article: %w", err)
		}
	}
	err = writer.Close()
	if err != nil {
		return fmt.Errorf("failed to close writer: %w", err)
	}
	return nil
}

// buildOnline uses the writer that allows to search meanwhile. It has several
// threads, and leaves several segments.
func buildOnline(dir string, articles []comparison.Article, positions bool) (err error) {
	writer, err := bluge.OpenWriter(bluge.DefaultConfig(dir))
	if err != nil {
		return fmt.Errorf("failed to open writer: %w", err)
	}
	err = comparison.Parallel(articles, func(articles []comparison.Article) (err error) {
		batch := bluge.NewBatch()
		for _, article := range articles {
			batch.Insert(newDocument(article, positions))
		}
		return writer.Batch(batch)
	})
	if err != nil {
		return fmt.Errorf("failed to index articles: %w", err)
	}
	err = writer.Close()
	if err != nil {
		return fmt.Errorf("failed to close writer: %w", err)
	}
	return nil
}

func open(dir string) (search comparison.Search, closeIndex func() error, err error) {
	config := bluge.DefaultConfig(dir)
	config.DefaultSearchField = "content"
	config.DefaultSearchAnalyzer = analyzer
	reader, err := bluge.OpenReader(config)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to open reader: %w", err)
	}

	search = func(kind comparison.Kind, query string, limit int) (ids []string, err error) {
		var q bluge.Query
		switch kind {
		case comparison.All:
			q = bluge.NewMatchQuery(query).SetOperator(bluge.MatchQueryOperatorAnd)
		case comparison.Phrase:
			q = bluge.NewMatchPhraseQuery(query)
		default:
			q = bluge.NewMatchQuery(query)
		}

		found, err := reader.Search(context.Background(), bluge.NewTopNSearch(limit, q))
		if err != nil {
			return nil, fmt.Errorf("failed to query: %w", err)
		}
		for {
			match, err := found.Next()
			if err != nil {
				return nil, fmt.Errorf("failed to get article: %w", err)
			}
			if match == nil {
				return ids, nil
			}
			err = match.VisitStoredFields(func(field string, value []byte) bool {
				if field == "_id" {
					ids = append(ids, string(value))
				}
				return true
			})
			if err != nil {
				return nil, fmt.Errorf("failed to get id: %w", err)
			}
		}
	}
	return search, reader.Close, nil
}
