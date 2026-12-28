package query

import (
	"cmp"
	"slices"

	"github.com/RogueTeam/textiplex/v2/levenshtein"
	"github.com/RogueTeam/textiplex/v2/storage"
)

type Searcher struct {
	Storage           *storage.Storage
	BM25Saturation    float32
	BM25LengthPenalty float32
	// Most terms one fuzzy keyword ("term~k") expands to in each field.
	// Zero selects levenshtein.DefaultM; a negative value disables fuzzy matching.
	LevenshteinM int
	// Largest edit distance a fuzzy keyword ("term~k") may use; larger k values
	// are capped to it, and to levenshtein.MaxK. Zero, the default, disables
	// fuzzy matching, as does a negative value: a fuzzy keyword then matches its
	// exact term only. Fuzzy matching runs a Levenshtein automaton over the
	// field's whole term dictionary for every field the term is missing from,
	// so it is opt-in.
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

// fuzzyLimits returns the largest edit distance a fuzzy keyword may use and
// the most terms it may expand to per field, or 0, 0 when fuzzy matching is
// off. Iter and IterCond call it once per clause walk, not per field.
func (s *Searcher) fuzzyLimits() (maxK, m int) {
	maxK = min(s.LevenshteinMaxK, levenshtein.MaxK)
	m = cmp.Or(s.LevenshteinM, levenshtein.DefaultM)
	if maxK <= 0 || m <= 0 {
		return 0, 0
	}
	return maxK, m
}

// Once a filtering and scoring are done, next step of a searching algorithm
// Resolves the ctx to an actual idx slice, best score first.
//
// Scores marked Ranked (FieldScore writes them in their final order) are kept
// as they are: FieldScore's ranks past 2^24 can round to the same float32, so
// sorting would reorder them. Other scores are sorted best first, equal scores
// by document index: a total order, so the result does not depend on the sort
// algorithm or on the other scores, and pages fetched with skip neither overlap
// nor miss documents. Scores that are already in that order (all equal, say)
// cost one linear pass: the sort detects them.
func (s *Searcher) ResolveScores(ctx *QueryContext, doCopy bool) (scores []Score) {
	if ctx.Scoring.Len() == 0 {
		return nil
	}
	if doCopy {
		scores = slices.Clone(ctx.Scoring.Scores)
	} else {
		scores = ctx.Scoring.Scores
	}
	if !ctx.Scoring.Ranked {
		slices.SortFunc(scores, func(a, b Score) int {
			if c := cmp.Compare(b.Value, a.Value); c != 0 {
				return c
			}
			return cmp.Compare(a.Index, b.Index)
		})
	}
	return scores
}
