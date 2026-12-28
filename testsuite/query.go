package testsuite

import (
	"slices"

	"github.com/RogueTeam/textiplex/v2/levenshtein"
	"github.com/RogueTeam/textiplex/v2/query"
	"github.com/RogueTeam/textiplex/v2/storage"
)

// RunQuery filters then scores a query against s, returning the ranked doc
// indices (best first) alongside the populated context so assertions can read
// raw scores and the resolved bitmap.
func RunQuery(qs []*query.SimpleQuery, s *storage.Storage) (scores []query.Score, ctx *query.QueryContext) {
	searcher := query.New(s)
	searcher.LevenshteinM = levenshtein.DefaultM
	searcher.LevenshteinMaxK = levenshtein.DefaultK
	ctx = &query.QueryContext{}
	searcher.FilterDocuments(ctx, qs)
	searcher.BM25Score(ctx, qs)
	scores = searcher.ResolveScores(ctx, true)
	return scores, ctx
}

// IndexOfDocument returns the internal index of the document that MakeDoc created
// with a name.
func IndexOfDocument(s *storage.Storage, name string) (uint32, bool) {
	index := slices.Index(s.DocumentsIds, MakeId(name))
	return uint32(max(index, 0)), index >= 0
}

// ResolveDocumentIndexes maps a ranked slice of internal indices back to the names
// of their documents (see IdName).
func ResolveDocumentIndexes(s *storage.Storage, scores []query.Score) []string {
	out := make([]string, len(scores))
	for i, score := range scores {
		out[i] = IdName(s.DocumentsIds[score.Index])
	}
	return out
}

// RunFieldScore builds a candidate bitmap, runs FieldScore against fieldHash,
// then resolves to a ranked slice (best first). Passing candidates == nil means
// "every document in the corpus"; a non-nil (even empty) slice restricts the
// candidate set to exactly those internal indices.
func RunFieldScore(s *storage.Storage, fieldHash uint64, candidates []uint32) (scores []query.Score, ctx *query.QueryContext) {
	searcher := query.New(s)
	ctx = &query.QueryContext{}

	if candidates == nil {
		for i := range s.DocumentsIds {
			ctx.Bitmap.Add(uint32(i))
		}
	} else {
		for _, c := range candidates {
			ctx.Bitmap.Add(c)
		}
	}

	searcher.FieldScore(ctx, fieldHash)
	scores = searcher.ResolveScores(ctx, true)
	return scores, ctx
}
