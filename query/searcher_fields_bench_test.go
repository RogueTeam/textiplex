package query_test

import (
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/RogueTeam/textiplex/v2/query"
	"github.com/RogueTeam/textiplex/v2/storage"
	"github.com/RogueTeam/textiplex/v2/testsuite"
)

// These benchmarks cover what BenchmarkSearch* (one field, BM25 only) does
// not: unfielded terms over an index with several fields, which visit every
// field on each pass, and sorting by a field. They only use APIs that predate
// Storage.Fields being a FieldsTable, so the same file runs on older trees for
// a before/after comparison.

// prepareFieldsCorpus builds benchDocCount docs with fieldCount fields each.
// Every field holds ten common terms ("term-0".."term-9", every doc); field 0
// also holds one term unique to the doc ("uniq-<i>").
func prepareFieldsCorpus(fieldCount int) *storage.Storage {
	docs := make([]*storage.Document, 0, benchDocCount)
	for i := range benchDocCount {
		fields := make([]*storage.FieldDefinition, 0, fieldCount)
		for f := range fieldCount {
			tokens := make([]*storage.TokenDefinition, 0, 11)
			for v := range 10 {
				tokens = append(tokens, testsuite.MakeToken(fmt.Sprintf("term-%d", v), uint32(1+(i+v+f)%5)))
			}
			if f == 0 {
				tokens = append(tokens, testsuite.MakeToken(fmt.Sprintf("uniq-%d", i), 1))
			}
			fields = append(fields, testsuite.MakeField(uint64(0x9E3779B97F4A7C15)*uint64(f+1), uint32(20+(i+f)%30), tokens...))
		}
		docs = append(docs, testsuite.MakeDoc(fmt.Sprintf("doc-%06d", i), fields...))
	}
	s := &storage.Storage{}
	s.BuildFrom(docs...)
	return s
}

// BenchmarkSearchUnfieldedFields runs unfielded queries (each term is looked
// up in every field) over indexes of 1 to 32 fields.
//   - selective: one Must term held by one doc, in field 0 only. Dominated by
//     per-query overhead: the per-field lookups of FilterDocuments and BM25Score.
//   - should: two common terms held by every doc in every field. Dominated by
//     scoring.
func BenchmarkSearchUnfieldedFields(b *testing.B) {
	for _, fieldCount := range []int{1, 4, 16, 32} {
		s := prepareFieldsCorpus(fieldCount)
		searcher := query.New(s)
		target := fmt.Appendf(nil, "uniq-%d", benchDocCount/2)

		b.Run(fmt.Sprintf("fields=%d/selective", fieldCount), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				q := &query.SimpleQuery{}
				q.Musts.Keyword(target, 1.0, 0)
				ctx := &query.QueryContext{}
				searcher.FilterDocuments(ctx, []*query.SimpleQuery{q})
				searcher.BM25Score(ctx, []*query.SimpleQuery{q})
				_ = searcher.ResolveScores(ctx, false)
			}
		})
		b.Run(fmt.Sprintf("fields=%d/should", fieldCount), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				q := &query.SimpleQuery{}
				q.Shoulds.Keyword([]byte("term-1"), 1.0, 0)
				q.Shoulds.Keyword([]byte("term-2"), 1.0, 0)
				ctx := &query.QueryContext{}
				searcher.FilterDocuments(ctx, []*query.SimpleQuery{q})
				searcher.BM25Score(ctx, []*query.SimpleQuery{q})
				_ = searcher.ResolveScores(ctx, false)
			}
		})
	}
}

// BenchmarkFieldScore sorts every document of a 10,000-document index by a
// numeric field (FieldScore + ResolveScores), with every document holding a
// value and with half of them missing it.
func BenchmarkFieldScore(b *testing.B) {
	const (
		docCount   = 10_000
		fieldValue = uint64(0xA5A5A5A5)
		fieldOther = uint64(0x5A5A5A5A)
	)
	for _, missingEvery := range []int{0, 2} {
		r := rand.New(rand.NewPCG(1, 2))
		docs := make([]*storage.Document, 0, docCount)
		for i := range docCount {
			fields := []*storage.FieldDefinition{testsuite.MakeField(fieldOther, 1, testsuite.MakeToken("x", 1))}
			if missingEvery == 0 || i%missingEvery != 0 {
				fields = append(fields, testsuite.MakeField(fieldValue, 1, testsuite.MakeToken(testsuite.SortableInt64(r.Int64N(1000)), 1)))
			}
			docs = append(docs, testsuite.MakeDoc(fmt.Sprintf("doc-%06d", i), fields...))
		}
		s := &storage.Storage{}
		s.BuildFrom(docs...)
		searcher := query.New(s)

		name := "all-valued"
		if missingEvery != 0 {
			name = "half-missing"
		}
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				ctx := &query.QueryContext{}
				ctx.Bitmap.AddRange(0, docCount)
				searcher.FieldScore(ctx, fieldValue)
				_ = searcher.ResolveScores(ctx, false)
			}
		})
	}
}
