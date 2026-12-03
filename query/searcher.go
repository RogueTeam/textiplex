package query

import (
	"cmp"
	"slices"

	"github.com/RogueTeam/textiplex/storage"
)

type Searcher struct {
	Storage           *storage.Storage
	BM25Saturation    float32
	BM25LengthPenalty float32
	// Maximum amount of entries challenged against levenshtein fuzz algorithm
	// Zero selects levenshtein.DefaultM; a negative value disables fuzzy matching.
	LevenshteinM int
	// Largest edit distance a fuzzy keyword ("term~k") may use; larger k values
	// are capped to it. Zero selects levenshtein.DefaultK, like the zero BM25
	// knobs select their defaults; a negative value disables fuzzy matching.
	LevenshteinMaxK int
	// Performance optimization path
	ForceSimd bool
}

func New(s *storage.Storage) (searcher *Searcher) {
	searcher = &Searcher{
		Storage: s,
	}
	return searcher
}

const ManyIteratorBatchSize = 8

// Once a filtering and scoring are done, next step of a searching algorithm
// Resolves the ctx to an actual idx slice, best score first.
//
// Scores already in that order (FieldScore writes them so) are kept as they
// are: sorting is not stable, and FieldScore's ranks past 2^24 can round to the
// same float32, so sorting would shuffle them. The check costs at most one pass
// and stops at the first out of order pair, which BM25 scores (left in
// document order) usually reach within a few elements.
func (s *Searcher) ResolveScores(ctx *QueryContext, doCopy bool) (scores []Score) {
	if ctx.Scoring.Len() == 0 {
		return nil
	}
	// ToArray is a per-container bulk fill, far cheaper than draining a
	// ManyIterator in fixed-size batches, and the ascending order is the same.
	if doCopy {
		scores = slices.Clone(ctx.Scoring.Scores)
	} else {
		scores = ctx.Scoring.Scores
	}
	byScoreDescending := func(a, b Score) int {
		return cmp.Compare(b.Value, a.Value)
	}
	if !slices.IsSortedFunc(scores, byScoreDescending) {
		slices.SortFunc(scores, byScoreDescending)
	}
	return scores
}
