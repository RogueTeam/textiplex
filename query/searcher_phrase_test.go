package query_test

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/RogueTeam/textiplex/v2/fields"
	"github.com/RogueTeam/textiplex/v2/pool"
	"github.com/RogueTeam/textiplex/v2/query"
	"github.com/RogueTeam/textiplex/v2/storage"
	"github.com/RogueTeam/textiplex/v2/testsuite"
	"github.com/RogueTeam/textiplex/v2/tokenizer/en"
	"github.com/stretchr/testify/assert"
	"github.com/zeebo/xxh3"
)

// phraseDoc is a document whose fields have positions, except the ones whose
// name starts with "plain-".
func phraseDoc(id string, texts map[string]string) *storage.Document {
	tokenPool := pool.New[storage.TokenDefinition](16)
	var defs []*storage.FieldDefinition
	for name, text := range texts {
		def := &storage.FieldDefinition{}
		if field, plain := strings.CutPrefix(name, "plain-"); plain {
			fields.TextField(def, tokenPool, field, []byte(text), en.Tokenizer)
		} else {
			fields.TextFieldWithPositions(def, tokenPool, name, []byte(text), en.Tokenizer)
		}
		defs = append(defs, def)
	}
	return testsuite.MakeDoc(id, defs...)
}

// phraseQuery is what a quoted value compiles to: one keyword per term and,
// with phrase set, the phrase.
func phraseQuery(field string, phrase bool, words ...string) *query.SimpleQuery {
	q := &query.SimpleQuery{}
	var hash uint64
	if field != "" {
		hash = xxh3.HashString(field)
	}
	var terms [][]byte
	for _, word := range words {
		if field != "" {
			q.Shoulds.FieldKeyword(hash, []byte(word), 1.0, 0)
		} else {
			q.Shoulds.Keyword([]byte(word), 1.0, 0)
		}
		terms = append(terms, []byte(word))
	}
	if phrase {
		q.Shoulds.Phrase(hash, terms, 1.0)
	}
	return q
}

// The phrase adds exactly what its definition says to every document, computed
// here by trying every combination of positions.
func TestPhraseScoreMatchesDefinition(t *testing.T) {
	assertions := assert.New(t)
	r := rand.New(rand.NewPCG(3, 1))

	const field = "body"
	texts := make([][]string, 300)
	docs := make([]*storage.Document, len(texts))
	for i := range texts {
		for range r.IntN(14) {
			texts[i] = append(texts[i], fmt.Sprintf("w%d", r.IntN(5)))
		}
		docs[i] = phraseDoc(fmt.Sprintf("d%03d", i), map[string]string{field: strings.Join(texts[i], " ")})
	}
	s := testsuite.RoundTrip(t, buildStorage(docs...))
	stats := s.Fields.Map[xxh3.HashString(field)]

	var exacts, closes int
	for range 120 {
		phrase := make([]string, 2+r.IntN(3))
		var idf float64
		for i := range phrase {
			phrase[i] = fmt.Sprintf("w%d", r.IntN(5))
			token, _ := stats.Tokens.GetString(phrase[i])
			idf += float64(query.InverseDocumentFrequency(uint64(len(stats.DocumentLengths)), uint64(token.FrequencyCount)))
		}
		_, with := testsuite.RunQuery([]*query.SimpleQuery{phraseQuery(field, true, phrase...)}, s)
		_, without := testsuite.RunQuery([]*query.SimpleQuery{phraseQuery(field, false, phrase...)}, s)

		for _, score := range with.Scoring.Scores {
			text := texts[score.Index]

			var exact int
			for at := range text {
				if at+len(phrase) <= len(text) && slices.Equal(text[at:at+len(phrase)], phrase) {
					exact++
				}
			}
			// spread of every way of picking one occurrence of each term
			gap := math.MaxInt
			var pick func(term, low, high int)
			pick = func(term, low, high int) {
				if term == len(phrase) {
					gap = min(gap, high-low)
					return
				}
				for at, word := range text {
					if word == phrase[term] {
						pick(term+1, min(low, at-term), max(high, at-term))
					}
				}
			}
			pick(0, math.MaxInt, math.MinInt)

			var want float64
			if gap != math.MaxInt {
				frequency := float64(exact)
				if exact == 0 {
					frequency = 1 / float64(1+gap)
					closes++
				} else {
					exacts++
				}
				length := float64(len(text)) / float64(stats.AvgDocumentLength)
				want = idf * 2.2 * frequency / (frequency + 1.2*(0.25+0.75*length))
			}
			got := float64(score.Value - without.Scoring.Get(0, score.Index))
			if !assertions.InDelta(want, got, 1e-4, "phrase %v in %v: exact=%d gap=%d", phrase, text, exact, gap) {
				return
			}
		}
	}
	assertions.Greater(exacts, 1000, "the corpus must exercise exact phrases")
	assertions.Greater(closes, 1000, "and terms that are only close")
}

// Best first: the exact phrase, then the closest terms. The order of the terms
// matters, and documents without all of them or without positions come last.
func TestPhraseRanking(t *testing.T) {
	assertions := assert.New(t)

	// Every document has the same length and holds each term once at most, so
	// only the phrase tells the first ones apart.
	s := buildStorage(
		phraseDoc("far", map[string]string{"body": "new a b c d e york"}),
		phraseDoc("one-term", map[string]string{"body": "new a b c d e f"}),
		phraseDoc("reversed", map[string]string{"body": "a b york new c d e"}),
		phraseDoc("no-positions", map[string]string{"plain-body": "a new york b c d e"}),
		phraseDoc("between", map[string]string{"body": "a new b york c d e"}),
		phraseDoc("exact", map[string]string{"body": "a b c d e new york"}),
	)
	ranking := func(q *query.SimpleQuery) []string {
		scores, _ := testsuite.RunQuery([]*query.SimpleQuery{q}, s)
		return testsuite.ResolveDocumentIndexes(s, scores)
	}
	want := []string{"exact", "between", "reversed", "far", "no-positions", "one-term"}
	assertions.Equal(want, ranking(phraseQuery("", true, "new", "york")))
	assertions.Equal(want, ranking(phraseQuery("body", true, "new", "york")))
	assertions.Equal([]string{"far", "reversed", "no-positions", "between", "exact", "one-term"},
		ranking(phraseQuery("body", false, "new", "york")), "a bag of words cannot tell them apart")
}

// The terms must be together in one field. Without a field every one of them is
// looked at, and a phrase found in two adds up.
func TestPhraseFields(t *testing.T) {
	assertions := assert.New(t)

	s := buildStorage(
		phraseDoc("title", map[string]string{"title": "new york", "body": "x y"}),
		phraseDoc("body", map[string]string{"title": "x y", "body": "new york"}),
		phraseDoc("both", map[string]string{"title": "new york", "body": "new york"}),
		phraseDoc("split", map[string]string{"title": "new x", "body": "york y"}),
	)
	added := func(field string) map[string]float32 {
		_, with := testsuite.RunQuery([]*query.SimpleQuery{phraseQuery(field, true, "new", "york")}, s)
		_, without := testsuite.RunQuery([]*query.SimpleQuery{phraseQuery(field, false, "new", "york")}, s)
		out := map[string]float32{}
		for _, id := range []string{"title", "body", "both", "split"} {
			out[id] = scoreByID(s, with, id) - scoreByID(s, without, id)
		}
		return out
	}

	any := added("")
	assertions.Positive(any["title"])
	assertions.InDelta(any["title"], any["body"], 1e-5)
	assertions.InDelta(any["title"]+any["body"], any["both"], 1e-5)
	assertions.Zero(any["split"], "terms in different fields are not a phrase")

	title := added("title")
	assertions.InDelta(any["title"], title["title"], 1e-5)
	assertions.Zero(title["body"])
	assertions.InDelta(title["title"], title["both"], 1e-5)

	assertions.Zero(added("missing")["both"])
}

// A phrase is not a condition: whatever it is, the matches are the ones of its
// keywords, and the odd ones only do nothing.
func TestPhraseOnlyScores(t *testing.T) {
	assertions := assert.New(t)

	many := strings.Repeat("w ", 40) + "end"
	s := buildStorage(
		phraseDoc("long", map[string]string{"body": many}),
		phraseDoc("ab", map[string]string{"body": "a b"}),
		phraseDoc("a", map[string]string{"body": "a"}),
	)
	run := func(build func(q *query.SimpleQuery)) (ids []string, ctx *query.QueryContext) {
		q := &query.SimpleQuery{}
		build(q)
		scores, ctx := testsuite.RunQuery([]*query.SimpleQuery{q}, s)
		return testsuite.ResolveDocumentIndexes(s, scores), ctx
	}
	body := xxh3.HashString("body")
	a, b := []byte("a"), []byte("b")

	ids, _ := run(func(q *query.SimpleQuery) { q.Shoulds.Phrase(body, [][]byte{a, b}, 1) })
	assertions.Empty(ids, "alone it matches nothing")

	_, base := run(func(q *query.SimpleQuery) { q.Musts.Keyword(a, 1, 0) })
	for name, build := range map[string]func(q *query.SimpleQuery){
		"no terms":     func(q *query.SimpleQuery) { q.Musts.Phrase(body, nil, 1) },
		"one term":     func(q *query.SimpleQuery) { q.Musts.Phrase(body, [][]byte{a}, 1) },
		"zero boost":   func(q *query.SimpleQuery) { q.Musts.Phrase(body, [][]byte{a, b}, 0) },
		"missing term": func(q *query.SimpleQuery) { q.Musts.Phrase(body, [][]byte{a, []byte("zzz")}, 1) },
		"must not":     func(q *query.SimpleQuery) { q.MustNots.Phrase(body, [][]byte{a, b}, 1) },
	} {
		ids, ctx := run(func(q *query.SimpleQuery) { q.Musts.Keyword(a, 1, 0); build(q) })
		assertions.ElementsMatch([]string{"ab", "a"}, ids, name)
		assertions.Equal(base.Scoring.Scores, ctx.Scoring.Scores, name)
	}

	// Past MaxPhraseTerms the rest of the phrase is ignored
	terms := slices.Repeat([][]byte{[]byte("w")}, query.MaxPhraseTerms+20)
	_, longer := run(func(q *query.SimpleQuery) { q.Shoulds.Keyword([]byte("w"), 1, 0); q.Shoulds.Phrase(body, terms, 1) })
	_, limit := run(func(q *query.SimpleQuery) {
		q.Shoulds.Keyword([]byte("w"), 1, 0)
		q.Shoulds.Phrase(body, terms[:query.MaxPhraseTerms], 1)
	})
	_, plain := run(func(q *query.SimpleQuery) { q.Shoulds.Keyword([]byte("w"), 1, 0) })
	assertions.Equal(limit.Scoring.Scores, longer.Scoring.Scores)
	assertions.Greater(scoreByID(s, limit, "long"), scoreByID(s, plain, "long"))
}
