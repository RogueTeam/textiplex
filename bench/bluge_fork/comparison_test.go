package bluge_fork_test

import (
	"context"
	"fmt"
	"testing"

	"comparison"

	"github.com/pluto-org-co/bluge"
	"github.com/pluto-org-co/bluge/analysis/lang/en"
	"github.com/pluto-org-co/bluge/documents"
	"github.com/pluto-org-co/bluge/index"
)

func Test(t *testing.T) { comparison.Test(t, build, open) }

func BenchmarkIndex(b *testing.B) { comparison.BenchmarkIndex(b, build) }

func BenchmarkSearch(b *testing.B) { comparison.BenchmarkSearch(b, build, open) }

func build(dir string, articles []comparison.Article, positions bool) (err error) {
	writer, err := bluge.OpenOfflineWriter(bluge.DefaultConfig(dir))
	if err != nil {
		return fmt.Errorf("failed to open writer: %w", err)
	}

	err = comparison.Parallel(articles, func(articles []comparison.Article) (err error) {
		batch := index.NewBatch()
		for _, article := range articles {
			info, fields := documents.FieldsFromDefinitionsWithId(
				article.Id,
				documents.NewTextFieldDefinitionWithAnalyzer("title", article.Title, en.Analyzer),
				documents.NewTextFieldDefinitionWithAnalyzer("content", article.Content, en.Analyzer),
			)
			if positions {
				fields[1].SearchTermPositions()
				fields[2].SearchTermPositions()
			}
			batch.Insert(documents.NewDocumentWithFieldsManagedId(info, fields...))
		}
		return writer.Batch(batch)
	})
	if err != nil {
		return fmt.Errorf("failed to index articles: %w", err)
	}

	// It merges all the segments into one
	err = writer.Close()
	if err != nil {
		return fmt.Errorf("failed to close writer: %w", err)
	}
	return nil
}

func open(dir string) (search comparison.Search, closeIndex func() error, err error) {
	config := bluge.DefaultConfig(dir)
	config.DefaultSearchField = "content"
	config.DefaultSearchAnalyzer = en.Analyzer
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
