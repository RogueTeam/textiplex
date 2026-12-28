package bleve_test

import (
	"fmt"
	"runtime"
	"testing"

	"comparison"

	"github.com/blevesearch/bleve/v2"
	"github.com/blevesearch/bleve/v2/analysis/lang/en"
	"github.com/blevesearch/bleve/v2/mapping"
	"github.com/blevesearch/bleve/v2/search/query"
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

// newMapping is for the fields of comparison.Article. By default Bleve also
// stores the text, sorts by it and repeats it in a field with all the others.
func newMapping(positions bool) (index *mapping.IndexMappingImpl) {
	text := bleve.NewTextFieldMapping()
	text.Analyzer = en.AnalyzerName
	text.Store = false
	text.DocValues = false
	text.IncludeInAll = false
	text.IncludeTermVectors = positions

	index = bleve.NewIndexMapping()
	index.ScoringModel = "bm25"
	index.DefaultMapping = bleve.NewDocumentStaticMapping()
	index.DefaultMapping.AddFieldMappingsAt("Title", text)
	index.DefaultMapping.AddFieldMappingsAt("Content", text)
	return index
}

// buildOffline uses the builder made for this. It has a single thread, and
// leaves one segment.
func buildOffline(dir string, articles []comparison.Article, positions bool) (err error) {
	builder, err := bleve.NewBuilder(dir, newMapping(positions), map[string]any{"batchSize": comparison.BatchSize})
	if err != nil {
		return fmt.Errorf("failed to open builder: %w", err)
	}
	for _, article := range articles {
		err = builder.Index(article.Id, article)
		if err != nil {
			return fmt.Errorf("failed to index article: %w", err)
		}
	}
	err = builder.Close()
	if err != nil {
		return fmt.Errorf("failed to close builder: %w", err)
	}
	return nil
}

// buildOnline uses the index that allows to search meanwhile. It has several
// threads, and leaves several segments.
func buildOnline(dir string, articles []comparison.Article, positions bool) (err error) {
	bleve.Config.SetAnalysisQueueSize(runtime.GOMAXPROCS(0))
	index, err := bleve.New(dir, newMapping(positions))
	if err != nil {
		return fmt.Errorf("failed to create index: %w", err)
	}
	err = comparison.Parallel(articles, func(articles []comparison.Article) (err error) {
		batch := index.NewBatch()
		for _, article := range articles {
			err = batch.Index(article.Id, article)
			if err != nil {
				return err
			}
		}
		return index.Batch(batch)
	})
	if err != nil {
		return fmt.Errorf("failed to index articles: %w", err)
	}
	err = index.Close()
	if err != nil {
		return fmt.Errorf("failed to close index: %w", err)
	}
	return nil
}

func open(dir string) (search comparison.Search, closeIndex func() error, err error) {
	index, err := bleve.Open(dir)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to open index: %w", err)
	}

	search = func(kind comparison.Kind, text string, limit int) (ids []string, err error) {
		var q query.FieldableQuery
		switch kind {
		case comparison.Phrase:
			q = bleve.NewMatchPhraseQuery(text)
		default:
			match := bleve.NewMatchQuery(text)
			if kind == comparison.All {
				match.SetOperator(query.MatchQueryOperatorAnd)
			}
			q = match
		}
		q.SetField("Content")

		found, err := index.Search(bleve.NewSearchRequestOptions(q, limit, 0, false))
		if err != nil {
			return nil, fmt.Errorf("failed to query: %w", err)
		}
		for _, hit := range found.Hits {
			ids = append(ids, hit.ID)
		}
		return ids, nil
	}
	return search, index.Close, nil
}
