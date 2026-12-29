package query

import (
	"bytes"

	"github.com/RoaringBitmap/roaring/v2"
	"github.com/RogueTeam/textiplex/v2/levenshtein"
	"github.com/RogueTeam/textiplex/v2/storage"
)

type RangeCaptureMode int

const (
	RangeCaptureModeNone RangeCaptureMode = iota
	RangeCaptureModeLeft
	RangeCaptureModeRight
	RangeCaptureModeBoth
)

type Range struct {
	CaptureMode RangeCaptureMode
	Boost       float32
	Low, High   []byte
}

type Keyword struct {
	Boost float32
	Fuzzy int
	Value []byte
}

// Phrase is a query value of several terms, like "new york". Its terms are also
// keywords of the clause and those decide what matches; the phrase only adds to
// the score of the documents where its terms are together. See PhraseScore.
type Phrase struct {
	// Field to look for the phrase in. Zero looks in every field
	FieldHash uint64
	Boost     float32
	// Terms in the order of the phrase
	Terms [][]byte
}

type ClauseEntry[T Keyword | Range] struct {
	FieldHash uint64
	Value     T
}

type Clause struct {
	Keywords      []*Keyword
	FieldKeywords []*ClauseEntry[Keyword]
	FieldRanges   []*ClauseEntry[Range]
	Phrases       []*Phrase
}

// Count returns how many conditions the clause has. Phrases are not one: they
// score, they do not match.
func (c *Clause) Count() (count int) {
	return len(c.Keywords) + len(c.FieldKeywords) + len(c.FieldRanges)
}

func (c *Clause) Keyword(kw []byte, boost float32, fuzzy int) {
	c.Keywords = append(c.Keywords, &Keyword{
		Value: kw,
		Boost: boost,
		Fuzzy: fuzzy,
	})
}

func (c *Clause) FieldKeyword(field uint64, kw []byte, boost float32, fuzzy int) {
	c.FieldKeywords = append(c.FieldKeywords, &ClauseEntry[Keyword]{
		FieldHash: field,
		Value: Keyword{
			Value: kw,
			Boost: boost,
			Fuzzy: fuzzy,
		},
	})
}

func (c *Clause) FieldRange(field uint64, lo, hi []byte, mode RangeCaptureMode, boost float32) {
	c.FieldRanges = append(c.FieldRanges, &ClauseEntry[Range]{
		FieldHash: field,
		Value: Range{
			CaptureMode: mode,
			Low:         lo,
			High:        hi,
			Boost:       boost,
		},
	})
}

func (c *Clause) Phrase(field uint64, terms [][]byte, boost float32) {
	c.Phrases = append(c.Phrases, &Phrase{
		FieldHash: field,
		Boost:     boost,
		Terms:     terms,
	})
}

type ClauseState struct {
	Boost float32
	// Field the tokens belong to. IterCond leaves it nil for an unfielded
	// keyword, whose tokens can come from several fields.
	Field *storage.Field
	// Token references
	Tokens []*storage.Token
}

type HandleClauseFunc func(state *ClauseState)

// keywordTokens appends to tokens the tokens of field that kw matches: its
// exact term or, when the field lacks it and kw asks for fuzzy matching
// (maxK > 0, see fuzzyLimits), at most m terms within its edit distance.
func keywordTokens(field *storage.Field, kw *Keyword, maxK, m int, tokens []*storage.Token) []*storage.Token {
	if token, found := field.Tokens.GetBytes(kw.Value); found {
		return append(tokens, token)
	}
	if k := min(maxK, kw.Fuzzy); k > 0 {
		for token := range levenshtein.New(k, m, kw.Value, field.Tokens).Matches() {
			tokens = append(tokens, token)
		}
	}
	return tokens
}

// rangeTokens appends to tokens the tokens of field inside r.
func rangeTokens(field *storage.Field, r *Range, tokens []*storage.Token) []*storage.Token {
	// An empty bound is open: it neither limits the range nor excludes the
	// first or last token, whatever the capture mode says.
	lo, hi := r.Low, r.High
	excludeLo := len(lo) > 0 && (r.CaptureMode == RangeCaptureModeRight || r.CaptureMode == RangeCaptureModeNone)
	excludeHi := len(hi) > 0 && (r.CaptureMode == RangeCaptureModeLeft || r.CaptureMode == RangeCaptureModeNone)
	if len(lo) == 0 {
		lo = nil
	}
	if len(hi) == 0 {
		hi = nil
	}

	// IterBytes yields lo <= token <= hi, so only the first token can equal lo
	// and only the last one can equal hi.
	for token := range field.Tokens.IterBytes(lo, hi) {
		if excludeLo {
			excludeLo = false
			if bytes.Equal(token.Value(field.Tokens.Strings), lo) {
				continue
			}
		}
		if excludeHi && bytes.Equal(token.Value(field.Tokens.Strings), hi) {
			break
		}
		tokens = append(tokens, token)
	}
	return tokens
}

// Iterates about the matching fields + Tokens ignoring those entries that doesn't contain any token.
// An unfielded keyword is reported once per field that holds it, so the handler
// knows the field the tokens belong to (BM25 needs its lengths).
//
// An unfielded keyword visits the fields in Storage.Fields.SortedFields order,
// which is fixed: BM25 adds each field's contribution to a document's float32
// score in visiting order, so identical queries score identically, bit for bit.
func (s *Searcher) Iter(c *Clause, handle HandleClauseFunc) {
	var state ClauseState
	maxK, m := s.fuzzyLimits()

	if len(c.Keywords) > 0 {
		fields := s.Storage.Fields.SortedFields()
		for _, kw := range c.Keywords {
			state.Boost = kw.Boost
			for _, hash := range fields {
				state.Field = s.Storage.Fields.Map[hash]
				state.Tokens = keywordTokens(state.Field, kw, maxK, m, state.Tokens[:0])
				if len(state.Tokens) != 0 {
					handle(&state)
				}
			}
		}
	}

	for _, entry := range c.FieldKeywords {
		state.Tokens = state.Tokens[:0]
		state.Boost = entry.Value.Boost

		var fieldFound bool
		state.Field, fieldFound = s.Storage.Fields.Map[entry.FieldHash]
		if fieldFound {
			state.Tokens = keywordTokens(state.Field, &entry.Value, maxK, m, state.Tokens)
		}
		if len(state.Tokens) != 0 {
			handle(&state)
		}
	}

	for _, entry := range c.FieldRanges {
		state.Tokens = state.Tokens[:0]
		state.Boost = entry.Value.Boost

		var fieldFound bool
		state.Field, fieldFound = s.Storage.Fields.Map[entry.FieldHash]
		if fieldFound {
			state.Tokens = rangeTokens(state.Field, &entry.Value, state.Tokens)
		}
		if len(state.Tokens) != 0 {
			handle(&state)
		}
	}
}

type HandleClauseCondFunc func(state *ClauseState) (next bool)

// Same as Iter but also call handle when there is no tokens available for the clause.
// The return value of handle is used to early stop the query.
//
// handle is called exactly once per clause entry. For an unfielded keyword the
// tokens of every field that holds it are reported together (state.Field is
// nil): the keyword is one condition met by a document holding it in any field,
// not one condition per field.
func (s *Searcher) IterCond(c *Clause, handle HandleClauseCondFunc) {
	var state ClauseState
	maxK, m := s.fuzzyLimits()

	if len(c.Keywords) > 0 {
		fields := s.Storage.Fields.SortedFields()
		for _, kw := range c.Keywords {
			state.Boost = kw.Boost
			state.Field = nil
			state.Tokens = state.Tokens[:0]
			for _, hash := range fields {
				field := s.Storage.Fields.Map[hash]
				state.Tokens = keywordTokens(field, kw, maxK, m, state.Tokens)
			}
			if !handle(&state) {
				return
			}
		}
	}

	for _, entry := range c.FieldKeywords {
		state.Tokens = state.Tokens[:0]
		state.Boost = entry.Value.Boost

		var fieldFound bool
		state.Field, fieldFound = s.Storage.Fields.Map[entry.FieldHash]
		if fieldFound {
			state.Tokens = keywordTokens(state.Field, &entry.Value, maxK, m, state.Tokens)
		}
		if !handle(&state) {
			return
		}
	}

	for _, entry := range c.FieldRanges {
		state.Tokens = state.Tokens[:0]
		state.Boost = entry.Value.Boost

		var fieldFound bool
		state.Field, fieldFound = s.Storage.Fields.Map[entry.FieldHash]
		if fieldFound {
			state.Tokens = rangeTokens(state.Field, &entry.Value, state.Tokens)
		}
		if !handle(&state) {
			return
		}
	}
}

type Scoring struct {
	Scores []Score
	// Scores are already in their final order, best first (FieldScore writes
	// them so): ResolveScores keeps them as they are. Reset clears it.
	Ranked bool
}

func (s *Scoring) BinarySearch(guess int, docIdx uint32) (i int, found bool) {
	sub := s.Scores[guess:]
	n := len(sub)
	// Define cmp(x[-1], target) < 0 and cmp(x[n], target) >= 0 .
	// Invariant: cmp(x[i - 1], target) < 0, cmp(x[j], target) >= 0.
	i, j := 0, n
	for i < j {
		h := int(uint(i+j) >> 1) // avoid overflow when computing h
		// i ≤ h < j
		if sub[h].Index < docIdx {
			i = h + 1 // preserves cmp(x[i - 1], target) < 0
		} else {
			j = h // preserves cmp(x[j], target) >= 0
		}
	}
	// i == j, cmp(x[i-1], target) < 0, and cmp(x[j], target) (= cmp(x[i], target)) >= 0  =>  answer is i.
	return i, i < n && sub[i].Index == docIdx
}

type Score struct {
	Index uint32
	Value float32
}

func (s *Scoring) Reset(src *roaring.Bitmap) {
	asArray := src.ToArray()
	s.Ranked = false
	s.Scores = make([]Score, len(asArray))
	for i := range asArray {
		s.Scores[i].Index = asArray[i]
	}
}

func (s *Scoring) Add(guess int, idx uint32, score float32) (i int) {
	sub := s.Scores[guess:]
	n := len(sub)
	// Define cmp(x[-1], target) < 0 and cmp(x[n], target) >= 0 .
	// Invariant: cmp(x[i - 1], target) < 0, cmp(x[j], target) >= 0.
	i, j := 0, n
	for i < j {
		h := int(uint(i+j) >> 1) // avoid overflow when computing h
		// i ≤ h < j
		if sub[h].Index < idx {
			i = h + 1 // preserves cmp(x[i - 1], target) < 0
		} else {
			j = h // preserves cmp(x[j], target) >= 0
		}
	}
	s.Scores[guess:][i].Value += score
	return guess + i
}

func (s *Scoring) Get(guess int, idx uint32) (score float32) {
	sub := s.Scores[guess:]
	n := len(sub)
	// Define cmp(x[-1], target) < 0 and cmp(x[n], target) >= 0 .
	// Invariant: cmp(x[i - 1], target) < 0, cmp(x[j], target) >= 0.
	i, j := 0, n
	for i < j {
		h := int(uint(i+j) >> 1) // avoid overflow when computing h
		// i ≤ h < j
		if sub[h].Index < idx {
			i = h + 1 // preserves cmp(x[i - 1], target) < 0
		} else {
			j = h // preserves cmp(x[j], target) >= 0
		}
	}
	if i < n && sub[i].Index == idx {
		return s.Scores[guess:][i].Value
	}
	return 0
}

func (s *Scoring) Len() (n int) { return len(s.Scores) }

// Query context intended to be cached and reused by caller on each search
type QueryContext struct {
	Bitmap  roaring.Bitmap
	Scoring Scoring
}
