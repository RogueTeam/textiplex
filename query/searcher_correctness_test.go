package query_test

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/RogueTeam/textiplex/v2/levenshtein"
	"github.com/RogueTeam/textiplex/v2/query"
	"github.com/RogueTeam/textiplex/v2/storage"
	"github.com/RogueTeam/textiplex/v2/testsuite"
	"github.com/stretchr/testify/assert"
)

// Regression tests for search results that were wrong: documents dropped,
// matched by mistake, misordered, or a query that panicked.

// Field hashes local to these tests. They must not collide with the ones the
// other query tests declare (1, 2, 3, 10, 11, 12, 20, 21).
const (
	fieldTitleC  = uint64(30)
	fieldBodyC   = uint64(31)
	fieldNumberC = uint64(32)
)

// numberStorage indexes one doc per value into fieldNumberC, ids "n<value>".
func numberStorage(values ...int64) *storage.Storage {
	docs := make([]*storage.Document, 0, len(values))
	for _, v := range values {
		docs = append(docs, testsuite.MakeDoc(fmt.Sprintf("n%d", v),
			testsuite.MakeField(fieldNumberC, 1, testsuite.MakeToken(testsuite.SortableInt64(v), 1))))
	}
	return buildStorage(docs...)
}

// bound encodes a range bound; nil stays nil (open).
func bound(v *int64) []byte {
	if v == nil {
		return nil
	}
	return testsuite.SortableInt64(*v)
}

func i64(v int64) *int64 { return &v }

// rangeMatches runs one range clause as a Must (FilterDocuments, IterCond) and
// as a Should (FilterDocuments and BM25Score, Iter) and checks both agree.
func rangeMatches(t *testing.T, s *storage.Storage, lo, hi *int64, mode query.RangeCaptureMode) []string {
	t.Helper()
	var results [2][]string
	for i, clause := range []func(q *query.SimpleQuery) *query.Clause{
		func(q *query.SimpleQuery) *query.Clause { return &q.Musts },
		func(q *query.SimpleQuery) *query.Clause { return &q.Shoulds },
	} {
		q := &query.SimpleQuery{}
		clause(q).FieldRange(fieldNumberC, bound(lo), bound(hi), mode, 1.0)
		scores, _ := testsuite.RunQuery([]*query.SimpleQuery{q}, s)
		got := testsuite.ResolveDocumentIndexes(s, scores)
		slices.Sort(got)
		results[i] = got
	}
	assert.New(t).Equal(results[0], results[1], "Must and Should range must match the same documents")
	return results[0]
}

// ══════════════════════════════════════════════════════════════════════════════
// Ranges
// ══════════════════════════════════════════════════════════════════════════════

// An upper bound above every indexed value made Tokens.IterBytes return
// nothing, so "price:<1000" over prices that are all below 1000 matched no
// document.
func TestRangeBoundsAgainstIndexedValues(t *testing.T) {
	s := numberStorage(10, 20, 30)

	type Test struct {
		name   string
		lo, hi *int64
		mode   query.RangeCaptureMode
		want   []string
	}
	tests := []Test{
		{name: "<100, above every value", hi: i64(100), mode: query.RangeCaptureModeLeft, want: []string{"n10", "n20", "n30"}},
		{name: "<=100, above every value", hi: i64(100), mode: query.RangeCaptureModeBoth, want: []string{"n10", "n20", "n30"}},
		{name: "<31, just above the largest", hi: i64(31), mode: query.RangeCaptureModeLeft, want: []string{"n10", "n20", "n30"}},
		{name: "<=30, on the largest", hi: i64(30), mode: query.RangeCaptureModeBoth, want: []string{"n10", "n20", "n30"}},
		{name: "<30 excludes the largest", hi: i64(30), mode: query.RangeCaptureModeLeft, want: []string{"n10", "n20"}},
		{name: "<25, between values", hi: i64(25), mode: query.RangeCaptureModeLeft, want: []string{"n10", "n20"}},
		{name: "<=5, below every value", hi: i64(5), mode: query.RangeCaptureModeBoth, want: []string{}},
		{name: "<10, on the smallest exclusive", hi: i64(10), mode: query.RangeCaptureModeLeft, want: []string{}},
		{name: ">=5, below every value", lo: i64(5), mode: query.RangeCaptureModeBoth, want: []string{"n10", "n20", "n30"}},
		{name: ">10 excludes the smallest", lo: i64(10), mode: query.RangeCaptureModeRight, want: []string{"n20", "n30"}},
		{name: ">30, on the largest exclusive", lo: i64(30), mode: query.RangeCaptureModeRight, want: []string{}},
		{name: ">=40, above every value", lo: i64(40), mode: query.RangeCaptureModeBoth, want: []string{}},
		{name: "[5, 100] wider than the values", lo: i64(5), hi: i64(100), mode: query.RangeCaptureModeBoth, want: []string{"n10", "n20", "n30"}},
		{name: "[15, 25] between values", lo: i64(15), hi: i64(25), mode: query.RangeCaptureModeBoth, want: []string{"n20"}},
		{name: "[21, 29] holds no value", lo: i64(21), hi: i64(29), mode: query.RangeCaptureModeBoth, want: []string{}},
		{name: "(10, 30) exclusive both", lo: i64(10), hi: i64(30), mode: query.RangeCaptureModeNone, want: []string{"n20"}},
		{name: "[10, 30) left inclusive", lo: i64(10), hi: i64(30), mode: query.RangeCaptureModeLeft, want: []string{"n10", "n20"}},
		{name: "(10, 30] right inclusive", lo: i64(10), hi: i64(30), mode: query.RangeCaptureModeRight, want: []string{"n20", "n30"}},
		{name: "(20, 20) empty", lo: i64(20), hi: i64(20), mode: query.RangeCaptureModeNone, want: []string{}},
		{name: "[20, 20] single value", lo: i64(20), hi: i64(20), mode: query.RangeCaptureModeBoth, want: []string{"n20"}},
		{name: "[30, 10] inverted", lo: i64(30), hi: i64(10), mode: query.RangeCaptureModeBoth, want: []string{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.New(t).Equal(tc.want, rangeMatches(t, s, tc.lo, tc.hi, tc.mode))
		})
	}
}

// An open (empty) bound stood in for the first or last token and then took the
// capture mode's exclusivity, so FieldRange(field, nil, 20, None), "below 20",
// dropped the smallest value as if it were the excluded lower bound.
func TestRangeOpenBoundIsNeverExclusive(t *testing.T) {
	s := numberStorage(10, 20, 30)

	type Test struct {
		name   string
		lo, hi *int64
		mode   query.RangeCaptureMode
		want   []string
	}
	tests := []Test{
		{name: "both open, exclusive mode", mode: query.RangeCaptureModeNone, want: []string{"n10", "n20", "n30"}},
		{name: "both open, left mode", mode: query.RangeCaptureModeLeft, want: []string{"n10", "n20", "n30"}},
		{name: "both open, right mode", mode: query.RangeCaptureModeRight, want: []string{"n10", "n20", "n30"}},
		{name: "open lo, exclusive hi", hi: i64(20), mode: query.RangeCaptureModeNone, want: []string{"n10"}},
		{name: "open lo, inclusive hi", hi: i64(20), mode: query.RangeCaptureModeRight, want: []string{"n10", "n20"}},
		{name: "exclusive lo, open hi", lo: i64(20), mode: query.RangeCaptureModeNone, want: []string{"n30"}},
		{name: "inclusive lo, open hi", lo: i64(20), mode: query.RangeCaptureModeLeft, want: []string{"n20", "n30"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.New(t).Equal(tc.want, rangeMatches(t, s, tc.lo, tc.hi, tc.mode))
		})
	}
}

// A range over a field whose only value is the empty token, with an empty
// bound: the bound is open, so the token is matched, not excluded.
func TestRangeEmptyBoundOverEmptyToken(t *testing.T) {
	assertions := assert.New(t)

	s := buildStorage(testsuite.MakeDoc("empty", testsuite.MakeField(fieldNumberC, 1, testsuite.MakeToken("", 1))))
	for _, mode := range []query.RangeCaptureMode{query.RangeCaptureModeNone, query.RangeCaptureModeLeft, query.RangeCaptureModeRight, query.RangeCaptureModeBoth} {
		q := &query.SimpleQuery{}
		q.Musts.FieldRange(fieldNumberC, []byte{}, []byte{}, mode, 1.0)
		scores, _ := testsuite.RunQuery([]*query.SimpleQuery{q}, s)
		assertions.Equal([]string{"empty"}, testsuite.ResolveDocumentIndexes(s, scores), "mode %d", mode)
	}
}

// ══════════════════════════════════════════════════════════════════════════════
// Unfielded keywords
// ══════════════════════════════════════════════════════════════════════════════

// An unfielded Must keyword found in two fields became two Must conditions,
// one per field, so it only matched documents holding it in both fields: with
// "north" in doc-title's title and in doc-body's body, +north matched nothing.
func TestMustUnfieldedKeywordMatchesAnyField(t *testing.T) {
	assertions := assert.New(t)

	s := buildStorage(
		testsuite.MakeDoc("doc-title",
			testsuite.MakeField(fieldTitleC, 1, testsuite.MakeToken("north", 1)),
			testsuite.MakeField(fieldBodyC, 2, testsuite.MakeToken("jon", 1), testsuite.MakeToken("snow", 1))),
		testsuite.MakeDoc("doc-body",
			testsuite.MakeField(fieldTitleC, 1, testsuite.MakeToken("winterfell", 1)),
			testsuite.MakeField(fieldBodyC, 2, testsuite.MakeToken("north", 1), testsuite.MakeToken("wind", 1))),
		testsuite.MakeDoc("doc-both",
			testsuite.MakeField(fieldTitleC, 1, testsuite.MakeToken("north", 1)),
			testsuite.MakeField(fieldBodyC, 2, testsuite.MakeToken("north", 1), testsuite.MakeToken("wind", 1))),
		testsuite.MakeDoc("doc-none",
			testsuite.MakeField(fieldTitleC, 1, testsuite.MakeToken("south", 1)),
			testsuite.MakeField(fieldBodyC, 2, testsuite.MakeToken("snow", 1), testsuite.MakeToken("wind", 1))),
	)

	matched := func(build func(q *query.SimpleQuery)) []string {
		q := &query.SimpleQuery{}
		build(q)
		scores, _ := testsuite.RunQuery([]*query.SimpleQuery{q}, s)
		got := testsuite.ResolveDocumentIndexes(s, scores)
		slices.Sort(got)
		return got
	}

	assertions.Equal([]string{"doc-body", "doc-both", "doc-title"},
		matched(func(q *query.SimpleQuery) { q.Musts.Keyword([]byte("north"), 1.0, 0) }),
		"+north must match the term in any field")

	assertions.Equal([]string{"doc-body", "doc-both"},
		matched(func(q *query.SimpleQuery) {
			q.Musts.Keyword([]byte("north"), 1.0, 0)
			q.Musts.Keyword([]byte("wind"), 1.0, 0)
		}),
		"+north +wind: each term in any field, both terms required")

	assertions.Equal([]string{"doc-none"},
		matched(func(q *query.SimpleQuery) {
			q.Musts.Keyword([]byte("wind"), 1.0, 0)
			q.MustNots.Keyword([]byte("north"), 1.0, 0)
		}),
		"-north excludes the term found in any field")

	assertions.Equal([]string{"doc-title"},
		matched(func(q *query.SimpleQuery) {
			q.Musts.Keyword([]byte("north"), 1.0, 0)
			q.Musts.FieldKeyword(fieldBodyC, []byte("snow"), 1.0, 0)
		}),
		"unfielded and fielded Musts intersect")

	// The doc holding the term in both fields still scores both contributions.
	_, ctx := testsuite.RunQuery(func() []*query.SimpleQuery {
		q := &query.SimpleQuery{}
		q.Musts.Keyword([]byte("north"), 1.0, 0)
		return []*query.SimpleQuery{q}
	}(), s)
	assertions.Greater(scoreByID(s, ctx, "doc-both"), scoreByID(s, ctx, "doc-title"))
	assertions.Greater(scoreByID(s, ctx, "doc-both"), scoreByID(s, ctx, "doc-body"))
}

// ══════════════════════════════════════════════════════════════════════════════
// BM25 scores
// ══════════════════════════════════════════════════════════════════════════════

// The scorer has several copies of its loop: one for each combination of tables
// that have an entry for every document, each by groups of eight documents and
// then one by one, and the AVX2 one by groups of 64. All of them have to give what
// the formula says.
func TestBM25MatchesFormula(t *testing.T) {
	const field = uint64(0x77)
	tolerance := 1e-5
	if query.ForceSimd {
		tolerance = 1e-3 // AVX2 divides by multiplying by an approximate reciprocal
	}
	r := rand.New(rand.NewPCG(3, 5))
	for _, docCount := range []int{1, 7, 8, 9, 63, 64, 65, 200} {
		// How often a document lacks the field, and the token when it has the field
		for _, lacks := range [][2]int{{0, 0}, {0, 3}, {4, 0}, {4, 3}} {
			t.Run(fmt.Sprintf("docs=%d lacks=%v", docCount, lacks), func(t *testing.T) {
				assertions := assert.New(t)

				type Document struct{ Frequency, Length float64 }
				var expect []Document
				var docs []*storage.Document
				var withField, withToken, totalLength float64
				for i := range docCount {
					id := fmt.Sprintf("%03d", i)
					if i > 0 && lacks[0] > 0 && i%lacks[0] == 0 {
						docs = append(docs, testsuite.MakeDoc(id))
						expect = append(expect, Document{})
						continue
					}
					doc := Document{Length: float64(1 + r.IntN(40))}
					tokens := []*storage.TokenDefinition{testsuite.MakeToken("other", 1)}
					if i == 0 || lacks[1] == 0 || i%lacks[1] != 0 {
						doc.Frequency = float64(1 + r.IntN(9))
						tokens = append(tokens, testsuite.MakeToken("token", uint32(doc.Frequency)))
						withToken++
					}
					withField++
					totalLength += doc.Length
					docs = append(docs, testsuite.MakeDoc(id, testsuite.MakeField(field, uint32(doc.Length), tokens...)))
					expect = append(expect, doc)
				}
				var s storage.Storage
				if !assertions.NoError(s.BuildFrom(docs...)) {
					return
				}

				const boost = 2.5
				q := &query.SimpleQuery{}
				q.Musts.FieldKeyword(field, []byte("token"), boost, 0)
				var ctx query.QueryContext
				searcher := query.New(&s)
				searcher.FilterDocuments(&ctx, []*query.SimpleQuery{q})
				searcher.BM25Score(&ctx, []*query.SimpleQuery{q})

				assertions.Equal(int(withToken), ctx.Scoring.Len())
				idf := float64(query.InverseDocumentFrequency(uint64(withField), uint64(withToken)))
				for _, score := range ctx.Scoring.Scores {
					doc := expect[score.Index]
					want := idf * boost * (query.DefaultSaturation + 1) * doc.Frequency /
						(doc.Frequency + query.DefaultSaturation*(1-query.DefaultLengthPenalty+query.DefaultLengthPenalty*doc.Length*withField/totalLength))
					if !assertions.InEpsilon(want, score.Value, tolerance, "document %d", score.Index) {
						return
					}
				}
			})
		}
	}
}

// Fields were visited in map order, which Go changes from one loop to the next,
// and float32 addition depends on order: the same query gave scores that
// differed in their last bits from run to run, enough to swap near ties between
// two calls (pages fetched with skip could then overlap or miss documents).
func TestBM25IdenticalQueriesScoreIdentically(t *testing.T) {
	assertions := assert.New(t)

	r := rand.New(rand.NewPCG(7, 9))
	var docs []*storage.Document
	for i := range 300 {
		var fields []*storage.FieldDefinition
		for f := range 6 {
			if r.IntN(3) == 0 {
				continue
			}
			fields = append(fields, testsuite.MakeField(uint64(100+f), uint32(1+r.IntN(40)),
				testsuite.MakeToken("t", uint32(1+r.IntN(5))), testsuite.MakeToken("u", uint32(1+r.IntN(3)))))
		}
		docs = append(docs, testsuite.MakeDoc(fmt.Sprintf("d%03d", i), fields...))
	}
	s := buildStorage(docs...)

	run := func() (bits []uint32, order []string) {
		q := &query.SimpleQuery{}
		q.Shoulds.Keyword([]byte("t"), 1.0, 0)
		q.Musts.Keyword([]byte("u"), 1.0, 0)
		scores, ctx := testsuite.RunQuery([]*query.SimpleQuery{q}, s)
		for _, score := range ctx.Scoring.Scores {
			bits = append(bits, math.Float32bits(score.Value))
		}
		return bits, testsuite.ResolveDocumentIndexes(s, scores)
	}

	wantBits, wantOrder := run()
	for i := range 50 {
		bits, order := run()
		if !assertions.Equal(wantBits, bits, "run %d: scores must be bit-identical", i) ||
			!assertions.Equal(wantOrder, order, "run %d: ranking must be identical", i) {
			return
		}
	}
}

// Unfielded keywords visit the fields in Storage.Fields.SortedFields order,
// which belongs to the index, not to how its fields were inserted: BuildFrom
// sets them in map order and Load in file order, and both must score the same
// query bit for bit the same.
func TestUnfieldedKeywordScoresSameBuiltAndLoaded(t *testing.T) {
	assertions := assert.New(t)

	var docs []*storage.Document
	for i := range 40 {
		var fields []*storage.FieldDefinition
		for f := range 5 {
			if (i+f)%3 == 0 {
				continue
			}
			fields = append(fields, testsuite.MakeField(uint64(200+f*7919), uint32(2+(i*f)%9),
				testsuite.MakeToken("t", uint32(1+(i+f)%4)), testsuite.MakeToken("u", 1)))
		}
		docs = append(docs, testsuite.MakeDoc(fmt.Sprintf("d%02d", i), fields...))
	}
	built := buildStorage(docs...)
	loaded := testsuite.RoundTrip(t, built)
	if !assertions.NotNil(loaded) || !assertions.Len(built.Fields.SortedFields(), 5) {
		return
	}

	run := func(s *storage.Storage) (bits []uint32, order []string) {
		q := &query.SimpleQuery{}
		q.Shoulds.Keyword([]byte("t"), 1.0, 0)
		q.Musts.Keyword([]byte("u"), 1.0, 0)
		scores, ctx := testsuite.RunQuery([]*query.SimpleQuery{q}, s)
		for _, score := range ctx.Scoring.Scores {
			bits = append(bits, math.Float32bits(score.Value))
		}
		return bits, testsuite.ResolveDocumentIndexes(s, scores)
	}
	wantBits, wantOrder := run(built)
	assertions.Len(wantOrder, 40)
	bits, order := run(loaded)
	assertions.Equal(wantBits, bits, "built and loaded must score bit for bit the same")
	assertions.Equal(wantOrder, order)
}

// A document listing tokens in a field with a length of 0 got no length entry:
// a token held by every doc got IDF 0 (more postings than lengths) and scored
// nothing, and a sparse token made the scorer index past the length table.
func TestBM25DocWithTokensButZeroLength(t *testing.T) {
	assertions := assert.New(t)

	var docs []*storage.Document
	for i := range 20 {
		length := uint32(3)
		if i == 19 {
			length = 0
		}
		docs = append(docs, testsuite.MakeDoc(fmt.Sprintf("d%02d", i), testsuite.MakeField(fieldBodyC, length,
			testsuite.MakeToken("all", 1), testsuite.MakeToken(fmt.Sprintf("half%d", i%2), 1))))
	}
	s := buildStorage(docs...)

	for term, want := range map[string]int{"all": 20, "half1": 10} {
		assertions.NotPanics(func() {
			q := &query.SimpleQuery{}
			q.Shoulds.Keyword([]byte(term), 1.0, 0)
			scores, _ := testsuite.RunQuery([]*query.SimpleQuery{q}, s)
			assertions.Len(scores, want, term)
			for _, score := range scores {
				assertions.Positive(score.Value, "%s: every match must be scored", term)
			}
		}, term)
	}
}

// ══════════════════════════════════════════════════════════════════════════════
// Field sort and ResolveScores
// ══════════════════════════════════════════════════════════════════════════════

// FieldScore leaves the scores in rank order, marked Ranked, and ResolveScores
// must keep such a slice as it is, ties included: past 2^24 candidates
// FieldScore's consecutive ranks round to the same float32 and only their
// position orders them.
func TestResolveScoresKeepsRankedOrderOfTies(t *testing.T) {
	assertions := assert.New(t)

	ranked := []query.Score{
		{Index: 7, Value: float32(1<<24 + 4)},
		{Index: 3, Value: float32(1<<24 + 3)}, // rounds to the value above
		{Index: 5, Value: float32(1<<24 + 2)},
		{Index: 9, Value: 0},
		{Index: 1, Value: 0},
	}
	assertions.Equal(ranked[0].Value, ranked[1].Value, "the test needs a float32 tie")

	ctx := &query.QueryContext{Scoring: query.Scoring{Scores: slices.Clone(ranked), Ranked: true}}
	searcher := query.New(buildStorage())
	assertions.Equal(ranked, searcher.ResolveScores(ctx, true), "copy")
	assertions.Equal(ranked, searcher.ResolveScores(ctx, false), "in place")

	// Unordered scores are still sorted best first.
	ctx.Scoring = query.Scoring{Scores: []query.Score{{Index: 0, Value: 1}, {Index: 1, Value: 3}, {Index: 2, Value: 2}}}
	got := searcher.ResolveScores(ctx, false)
	assertions.Equal([]float32{3, 2, 1}, []float32{got[0].Value, got[1].Value, got[2].Value})
}

// Scores that are not Ranked come back in a total order: best first, equal
// scores by document index, however they were laid out. Pagination with skip
// relies on it: an unstable sort could otherwise order ties differently from
// one call to the next.
func TestResolveScoresOrdersTiesByIndex(t *testing.T) {
	assertions := assert.New(t)

	searcher := query.New(buildStorage())
	want := []query.Score{
		{Index: 2, Value: 3}, {Index: 5, Value: 3}, {Index: 8, Value: 3},
		{Index: 0, Value: 1}, {Index: 4, Value: 1},
		{Index: 1, Value: 0}, {Index: 9, Value: 0},
	}
	r := rand.New(rand.NewPCG(3, 5))
	for range 20 {
		shuffled := slices.Clone(want)
		r.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
		ctx := &query.QueryContext{Scoring: query.Scoring{Scores: shuffled}}
		if !assertions.Equal(want, searcher.ResolveScores(ctx, false)) {
			return
		}
	}
}

// Scoring.Reset (BM25Score) clears Ranked, so a context reused after a field
// sort is sorted again.
func TestScoringResetClearsRanked(t *testing.T) {
	assertions := assert.New(t)

	s := buildStorage(
		testsuite.MakeDoc("a", testsuite.MakeField(fieldBodyC, 1, testsuite.MakeToken("x", 1))),
		testsuite.MakeDoc("b", testsuite.MakeField(fieldBodyC, 9, testsuite.MakeToken("x", 9))),
	)
	searcher := query.New(s)
	ctx := &query.QueryContext{}
	q := &query.SimpleQuery{}
	q.Shoulds.Keyword([]byte("x"), 1.0, 0)

	searcher.FilterDocuments(ctx, []*query.SimpleQuery{q})
	searcher.FieldScore(ctx, fieldBodyC)
	assertions.True(ctx.Scoring.Ranked)

	searcher.FilterDocuments(ctx, []*query.SimpleQuery{q})
	searcher.BM25Score(ctx, []*query.SimpleQuery{q})
	assertions.False(ctx.Scoring.Ranked)
	scores := searcher.ResolveScores(ctx, true)
	if assertions.Len(scores, 2) {
		assertions.Equal("b", testsuite.ResolveDocumentIndexes(s, scores)[0], "the higher BM25 score first")
	}
}

// FieldScore with more than 2^24 candidates: the ranks of the first documents
// cannot all be told apart as float32, yet they must come back in value order.
func TestFieldScoreExactPastFloat32Precision(t *testing.T) {
	if testing.Short() {
		t.Skip("ranks 2^24 candidates")
	}
	assertions := assert.New(t)

	// Values descend with the document index, so index order is the wrong order.
	s := buildStorage(
		testsuite.MakeDoc("v30", testsuite.MakeField(fieldNumberC, 1, testsuite.MakeToken(testsuite.SortableInt64(30), 1))),
		testsuite.MakeDoc("v20", testsuite.MakeField(fieldNumberC, 1, testsuite.MakeToken(testsuite.SortableInt64(20), 1))),
		testsuite.MakeDoc("v10", testsuite.MakeField(fieldNumberC, 1, testsuite.MakeToken(testsuite.SortableInt64(10), 1))),
	)

	// 2^24+4 candidates: the 3 documents plus indexes the storage does not hold
	// (FieldScore only reads the bitmap). The first two ranks, 2^24+4 and
	// 2^24+3, are the same float32.
	ctx := &query.QueryContext{}
	ctx.Bitmap.AddRange(0, 1<<24+4)

	searcher := query.New(s)
	searcher.FieldScore(ctx, fieldNumberC)
	scores := searcher.ResolveScores(ctx, false)

	assertions.Len(scores, 1<<24+4)
	assertions.Equal([]uint32{2, 1, 0}, []uint32{scores[0].Index, scores[1].Index, scores[2].Index}, "ascending by value: v10, v20, v30")
	assertions.Equal(uint32(3), scores[3].Index, "candidates without a value follow, in index order")
	assertions.Zero(scores[3].Value)
}

// ══════════════════════════════════════════════════════════════════════════════
// QueryContext reuse
// ══════════════════════════════════════════════════════════════════════════════

// FilterDocuments left the previous query's documents in a reused context
// when the new query had no Must, or a Must without matches.
func TestFilterDocumentsReusedContext(t *testing.T) {
	assertions := assert.New(t)

	s := buildStorage(
		testsuite.MakeDoc("a", testsuite.MakeField(fieldBodyC, 1, testsuite.MakeToken("alpha", 1))),
		testsuite.MakeDoc("b", testsuite.MakeField(fieldBodyC, 1, testsuite.MakeToken("beta", 1))),
	)
	searcher := query.New(s)
	ctx := &query.QueryContext{}

	matched := func(q *query.SimpleQuery) []string {
		searcher.FilterDocuments(ctx, []*query.SimpleQuery{q})
		searcher.BM25Score(ctx, []*query.SimpleQuery{q})
		return testsuite.ResolveDocumentIndexes(s, searcher.ResolveScores(ctx, true))
	}

	first := &query.SimpleQuery{}
	first.Shoulds.Keyword([]byte("alpha"), 1.0, 0)
	assertions.Equal([]string{"a"}, matched(first))

	should := &query.SimpleQuery{}
	should.Shoulds.Keyword([]byte("beta"), 1.0, 0)
	assertions.Equal([]string{"b"}, matched(should), "a Should query must not keep the previous matches")

	missingMust := &query.SimpleQuery{}
	missingMust.Musts.Keyword([]byte("gamma"), 1.0, 0)
	assertions.Empty(matched(missingMust), "a Must without matches must match nothing")
}

// ══════════════════════════════════════════════════════════════════════════════
// Fuzzy keywords
// ══════════════════════════════════════════════════════════════════════════════

// Fuzzy matching is opt-in: a zero-value Searcher matches "jon~1" exactly
// (so not "john"), a positive LevenshteinMaxK enables it (capped to
// levenshtein.MaxK, so a large value still works), and a negative one or a
// negative LevenshteinM disables it.
func TestFuzzyIsOptIn(t *testing.T) {
	assertions := assert.New(t)

	s := buildStorage(testsuite.MakeDoc("john", testsuite.MakeField(fieldBodyC, 1, testsuite.MakeToken("john", 1))))

	matched := func(searcher *query.Searcher, build func(q *query.SimpleQuery)) []string {
		q := &query.SimpleQuery{}
		build(q)
		ctx := &query.QueryContext{}
		searcher.FilterDocuments(ctx, []*query.SimpleQuery{q})
		searcher.BM25Score(ctx, []*query.SimpleQuery{q})
		return testsuite.ResolveDocumentIndexes(s, searcher.ResolveScores(ctx, true))
	}
	clauses := map[string]func(q *query.SimpleQuery){
		"should keyword":       func(q *query.SimpleQuery) { q.Shoulds.Keyword([]byte("jon"), 1.0, 1) },
		"must keyword":         func(q *query.SimpleQuery) { q.Musts.Keyword([]byte("jon"), 1.0, 1) },
		"should field keyword": func(q *query.SimpleQuery) { q.Shoulds.FieldKeyword(fieldBodyC, []byte("jon"), 1.0, 1) },
		"must field keyword":   func(q *query.SimpleQuery) { q.Musts.FieldKeyword(fieldBodyC, []byte("jon"), 1.0, 1) },
	}
	with := func(maxK, m int) *query.Searcher {
		searcher := query.New(s)
		searcher.LevenshteinMaxK = maxK
		searcher.LevenshteinM = m
		return searcher
	}

	for name, build := range clauses {
		assertions.Empty(matched(query.New(s), build), "%s: fuzzy matching is off by default", name)
		assertions.Equal([]string{"john"}, matched(with(levenshtein.DefaultK, 0), build), "%s: positive LevenshteinMaxK enables it", name)
		assertions.Equal([]string{"john"}, matched(with(levenshtein.MaxK+5, 0), build), "%s: LevenshteinMaxK above levenshtein.MaxK is capped, not rejected", name)
		assertions.Empty(matched(with(-1, 0), build), "%s: negative LevenshteinMaxK disables fuzzy matching", name)
		assertions.Empty(matched(with(levenshtein.DefaultK, -1), build), "%s: negative LevenshteinM disables fuzzy matching", name)
	}
}

// levenshtein.New returns nil for a keyword of MaxLevenshteinLength bytes or
// more, and ranging over the nil automaton's Matches panicked: any long fuzzy
// term crashed the query.
func TestFuzzyLongKeywordDoesNotPanic(t *testing.T) {
	assertions := assert.New(t)

	s := buildStorage(testsuite.MakeDoc("doc", testsuite.MakeField(fieldBodyC, 1, testsuite.MakeToken("short", 1))))
	long := []byte(strings.Repeat("a", levenshtein.MaxLevenshteinLength+5))

	for name, build := range map[string]func(q *query.SimpleQuery){
		"should keyword":       func(q *query.SimpleQuery) { q.Shoulds.Keyword(long, 1.0, 1) },
		"must keyword":         func(q *query.SimpleQuery) { q.Musts.Keyword(long, 1.0, 1) },
		"mustnot keyword":      func(q *query.SimpleQuery) { q.Musts.Keyword([]byte("short"), 1.0, 0); q.MustNots.Keyword(long, 1.0, 1) },
		"should field keyword": func(q *query.SimpleQuery) { q.Shoulds.FieldKeyword(fieldBodyC, long, 1.0, 1) },
		"must field keyword":   func(q *query.SimpleQuery) { q.Musts.FieldKeyword(fieldBodyC, long, 1.0, 1) },
	} {
		assertions.NotPanics(func() {
			q := &query.SimpleQuery{}
			build(q)
			scores, _ := testsuite.RunQuery([]*query.SimpleQuery{q}, s)
			if name == "mustnot keyword" {
				assertions.Len(scores, 1, name)
			} else {
				assertions.Empty(scores, name)
			}
		}, name)
	}
}

// The hot loop reads past the end of a table if the posting list has documents that
// the frequencies or the lengths do not, or if it is out of order. In a damaged
// file it panicked. Now every document is found, and the first ones ranked.
func TestBM25WithDamagedTables(t *testing.T) {
	const field = uint64(0x77)
	const docCount = 203 // groups of 64, one of 8, and 3 more
	var docs []*storage.Document
	for i := range docCount {
		docs = append(docs, testsuite.MakeDoc(fmt.Sprintf("%03d", i), testsuite.MakeField(field, 1, testsuite.MakeToken("token", 1))))
	}
	bm25Score := func(s *storage.Storage) (ctx query.QueryContext) {
		q := &query.SimpleQuery{}
		q.Musts.FieldKeyword(field, []byte("token"), 1, 0)
		searcher := query.New(s)
		searcher.FilterDocuments(&ctx, []*query.SimpleQuery{q})
		searcher.BM25Score(&ctx, []*query.SimpleQuery{q})
		return ctx
	}

	for _, missing := range []int{2, 11, 75, docCount} {
		withoutLengths := func(f *storage.Field) {
			// One more than documents: with less than frequencies the token weighs nothing
			f.DocumentLengths = append(slices.Clone(f.DocumentLengths[:docCount-missing]), make([]storage.DocumentLengthEntry, missing+1)...)
		}
		for name, damage := range map[string]func(f *storage.Field){
			"frequencies": func(f *storage.Field) { f.Tokens.Entries[0].FrequencyCount -= uint32(missing) },
			"lengths":     withoutLengths,
			"frequencies, sparse lengths": func(f *storage.Field) {
				f.Tokens.Entries[0].FrequencyCount -= uint32(missing)
				f.DocumentLengths = append(slices.Clone(f.DocumentLengths), storage.DocumentLengthEntry{Index: docCount})
			},
			"lengths, sparse frequencies": func(f *storage.Field) {
				f.Tokens.Entries[0].FrequencyCount--
				withoutLengths(f)
			},
		} {
			t.Run(fmt.Sprintf("%d %s", missing, name), func(t *testing.T) {
				assertions := assert.New(t)

				var s storage.Storage
				if !assertions.NoError(s.BuildFrom(docs...)) {
					return
				}
				loaded := testsuite.RoundTrip(t, &s)
				f := loaded.Fields.Map[field]
				f.Tokens.Entries = slices.Clone(f.Tokens.Entries) // the file is read only
				damage(f)

				assertions.NotPanics(func() {
					ctx := bm25Score(loaded)
					assertions.Len(ctx.Scoring.Scores, docCount)
					if missing < docCount {
						for _, score := range ctx.Scoring.Scores[:8] {
							assertions.Positive(score.Value, "document %d", score.Index)
						}
					}
				})

				// The same in a storage that was never in a file is a bug, and shows
				damage(s.Fields.Map[field])
				assertions.Panics(func() { bm25Score(&s) })
			})
		}
	}

	t.Run("posting list out of order", func(t *testing.T) {
		assertions := assert.New(t)

		var s storage.Storage
		if !assertions.NoError(s.BuildFrom(docs...)) {
			return
		}
		loaded := testsuite.RoundTrip(t, &s)
		// An array with the documents 250 and 5: the last one is taken for the largest
		loaded.PostingLists.Reference = []byte{0x3a, 0x30, 0, 0, 1, 0, 0, 0, 0, 0, 1, 0, 16, 0, 0, 0, 250, 0, 5, 0}
		loaded.PostingLists.Headers = []storage.PostingListHeader{{Length: 20}}

		assertions.NotPanics(func() { bm25Score(loaded) })
	})
}
