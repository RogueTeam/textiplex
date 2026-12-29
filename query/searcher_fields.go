package query

import (
	"github.com/RoaringBitmap/roaring/v2"
)

// FieldScore ranks the documents of ctx.Bitmap by their values in a field,
// ascending in byte order, which is numeric order for the sortable numeric
// encodings. A document is ranked by its smallest value in the field; equal
// values rank by document index.
//
// It leaves ctx.Scoring.Scores holding every document of ctx.Bitmap in rank
// order: first the documents with a value, scored cardinality, cardinality-1,
// ... down, then the documents without a value in the field (all of them when
// the field does not exist), in document order with score 0. Sorting does not
// filter: those documents still match the query, they just have no value to
// rank by. The scores are written in rank order and marked Ranked, so
// ResolveScores keeps that order without looking at them, which keeps the
// ranking exact past 2^24 candidates, where float32 can no longer tell
// consecutive ranks apart.
//
// Unlike after BM25Score, ctx.Scoring.Scores is not in document order
// afterwards, so Scoring.Add and Scoring.Get do not apply to it.
func (s *Searcher) FieldScore(ctx *QueryContext, fieldHash uint64) {
	cardinality := ctx.Bitmap.GetCardinality()
	scores := make([]Score, 0, cardinality)

	// Documents not yet ranked. Read only unless the field exists.
	pending := &ctx.Bitmap
	if field, found := s.Storage.Fields.Map[fieldHash]; found {
		pending = ctx.Bitmap.Clone()

		var retrievalBitmap roaring.Bitmap
		for tokenIdx := range field.Tokens.Entries {
			if pending.IsEmpty() {
				break
			}

			token := &field.Tokens.Entries[tokenIdx]

			s.Storage.PostingLists.Bitmap(int64(token.PostingListIndex), &retrievalBitmap)

			resolved := roaring.FastAnd(pending, &retrievalBitmap)
			if resolved.IsEmpty() {
				continue
			}

			for _, docIdx := range resolved.ToArray() {
				scores = append(scores, Score{Index: docIdx, Value: float32(cardinality - uint64(len(scores)))})
			}

			pending.AndNot(&retrievalBitmap)
		}
	}

	// Documents without a value in the field rank after every other one.
	if !pending.IsEmpty() {
		for _, docIdx := range pending.ToArray() {
			scores = append(scores, Score{Index: docIdx})
		}
	}

	ctx.Scoring = Scoring{Scores: scores, Ranked: true}
}
