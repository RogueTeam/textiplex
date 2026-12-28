package query

import (
	"github.com/RoaringBitmap/roaring/v2"
	"github.com/RogueTeam/textiplex/v2/pool"
)

func (s *Searcher) filterDocumentsSingleQ(dst *roaring.Bitmap, q *SimpleQuery) {
	if mustsCount := q.Musts.Count(); mustsCount > 0 {
		// Musts define the candidate set: intersection of all Must posting lists.
		var retrievalBitmap roaring.Bitmap
		bitmapPool := pool.New[roaring.Bitmap](mustsCount)
		var bitmaps []*roaring.Bitmap
		s.IterCond(&q.Musts, func(state *ClauseState) (next bool) {
			if len(state.Tokens) == 0 {
				bitmaps = nil
				bitmapPool = nil
				return false
			}

			bitmap := bitmapPool.Get()
			bitmaps = append(bitmaps, bitmap)
			for _, token := range state.Tokens {
				s.Storage.PostingLists.Bitmap(int64(token.PostingListIndex), &retrievalBitmap)
				bitmap.Or(&retrievalBitmap)
			}
			return true
		})

		if len(bitmaps) != 0 {
			*dst = *roaring.FastAnd(bitmaps...)
		}
	} else if q.Shoulds.Count() > 0 {
		var retrievalBitmap roaring.Bitmap
		// No Musts: Shoulds define the set (union of Should posting lists).
		s.Iter(&q.Shoulds, func(state *ClauseState) {
			for _, token := range state.Tokens {
				s.Storage.PostingLists.Bitmap(int64(token.PostingListIndex), &retrievalBitmap)
				dst.Or(&retrievalBitmap)
			}
		})
	}

	if q.MustNots.Count() > 0 && dst.GetCardinality() > 0 {
		var retrievalBitmap roaring.Bitmap
		// MustNots subtract from whatever the set is.
		s.IterCond(&q.MustNots, func(state *ClauseState) (next bool) {
			for _, token := range state.Tokens {
				s.Storage.PostingLists.Bitmap(int64(token.PostingListIndex), &retrievalBitmap)
				dst.AndNot(&retrievalBitmap)
			}

			return !dst.IsEmpty()
		})
	}
}

// Filter the documents id index into the destination bitmap
// the idea is to filter first the score results based on conditions.
// ctx.Bitmap is replaced, so a reused QueryContext never carries the previous
// query's documents into this one (the Must path used to overwrite it but the
// Should path, and a Must without matches, left them in).
func (s *Searcher) FilterDocuments(ctx *QueryContext, qs []*SimpleQuery) {
	ctx.Bitmap.Clear()

	switch len(qs) {
	case 0:
		return
	case 1:
		s.filterDocumentsSingleQ(&ctx.Bitmap, qs[0])
		return
	default:
		s.filterDocumentsSingleQ(&ctx.Bitmap, qs[0])

		restQs := qs[1:]
		var ctxs = make([]roaring.Bitmap, len(restQs))
		for index, q := range restQs {
			s.filterDocumentsSingleQ(&ctxs[index], q)

			switch q.Operator {
			case JoinOperatorAnd:
				ctx.Bitmap.And(&ctxs[index])
			case JoinOperatorAndNot:
				ctx.Bitmap.AndNot(&ctxs[index])
			case JoinOperatorOr:
				ctx.Bitmap.Or(&ctxs[index])
			}
		}
	}
}
