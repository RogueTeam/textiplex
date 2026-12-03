package query

import (
	"bytes"
	"cmp"
	"slices"

	"github.com/RoaringBitmap/roaring/v2"
	"github.com/RogueTeam/textiplex/levenshtein"
	"github.com/RogueTeam/textiplex/storage"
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

type ClauseEntry[T Keyword | Range] struct {
	FieldHash uint64
	Value     T
}

type Clause struct {
	Keywords      []*Keyword
	FieldKeywords []*ClauseEntry[Keyword]
	FieldRanges   []*ClauseEntry[Range]
}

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

type ClauseState struct {
	Boost float32
	// Field the tokens belong to. IterCond leaves it nil for an unfielded
	// keyword, whose tokens can come from several fields.
	Field *storage.Field
	// Token references
	Tokens []*storage.Token
}

type HandleClauseFunc func(state *ClauseState)

// Iterates about the matching fields + Tokens ignoring those entries that doesn't contain any token.
// An unfielded keyword is reported once per field that holds it, so the handler
// knows the field the tokens belong to (BM25 needs its lengths).
func (s *Searcher) Iter(c *Clause, handle HandleClauseFunc) {
	var state ClauseState

	if len(c.Keywords) > 0 {
		// Visit the fields in a fixed order. BM25 adds each field's contribution
		// to a document's float32 score in visiting order, and float addition is
		// not associative: in map order the same query scored differently from
		// one run to the next, which can swap near ties between two calls and
		// make pages fetched with skip overlap or miss documents. The array keeps
		// the usual handful of field hashes off the heap.
		var fieldHashesArray [16]uint64
		fieldHashes := fieldHashesArray[:0]
		for fieldHash := range s.Storage.Fields {
			fieldHashes = append(fieldHashes, fieldHash)
		}
		slices.Sort(fieldHashes)
		for _, kw := range c.Keywords {
			state.Boost = kw.Boost

			for _, fieldHash := range fieldHashes {
				state.Field = s.Storage.Fields[fieldHash]
				state.Tokens = state.Tokens[:0]
				token, tokenFound := state.Field.Tokens.GetBytes(kw.Value)

				if tokenFound {
					state.Tokens = append(state.Tokens, token)
				} else if k, m := min(cmp.Or(s.LevenshteinMaxK, levenshtein.DefaultK), kw.Fuzzy), cmp.Or(s.LevenshteinM, levenshtein.DefaultM); k > 0 && m > 0 {
					// Levenshtein use the fuzzyK of defined in the keyword
					for token = range levenshtein.New(k, m, kw.Value, state.Field.Tokens).Matches() {
						state.Tokens = append(state.Tokens, token)
					}
				}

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
		state.Field, fieldFound = s.Storage.Fields[entry.FieldHash]
		if fieldFound {
			token, found := state.Field.Tokens.GetBytes(entry.Value.Value)
			if found {
				state.Tokens = append(state.Tokens, token)
			} else if k, m := min(cmp.Or(s.LevenshteinMaxK, levenshtein.DefaultK), entry.Value.Fuzzy), cmp.Or(s.LevenshteinM, levenshtein.DefaultM); k > 0 && m > 0 {
				// Levenshtein use the fuzzyK of defined in the keyword
				for token = range levenshtein.New(k, m, entry.Value.Value, state.Field.Tokens).Matches() {
					state.Tokens = append(state.Tokens, token)
				}
			}
		}

		if len(state.Tokens) != 0 {
			handle(&state)
		}
	}

	for _, entry := range c.FieldRanges {
		state.Tokens = state.Tokens[:0]
		state.Boost = entry.Value.Boost

		var fieldFound bool
		state.Field, fieldFound = s.Storage.Fields[entry.FieldHash]
		if fieldFound {
			// An empty bound is open: it neither limits the range nor excludes
			// the first or last token, whatever the capture mode says.
			lo, hi := entry.Value.Low, entry.Value.High
			mode := entry.Value.CaptureMode
			excludeLo := len(lo) > 0 && (mode == RangeCaptureModeRight || mode == RangeCaptureModeNone)
			excludeHi := len(hi) > 0 && (mode == RangeCaptureModeLeft || mode == RangeCaptureModeNone)
			if len(lo) == 0 {
				lo = nil
			}
			if len(hi) == 0 {
				hi = nil
			}

			// IterBytes yields lo <= token <= hi, so only the first token can
			// equal lo and only the last one can equal hi.
			for token := range state.Field.Tokens.IterBytes(lo, hi) {
				if excludeLo {
					excludeLo = false
					if bytes.Equal(token.Value.Bytes(), lo) {
						continue
					}
				}
				if excludeHi && bytes.Equal(token.Value.Bytes(), hi) {
					break
				}
				state.Tokens = append(state.Tokens, token)
			}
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

	for _, kw := range c.Keywords {
		state.Boost = kw.Boost
		state.Field = nil
		state.Tokens = state.Tokens[:0]

		for _, field := range s.Storage.Fields {
			token, tokenFound := field.Tokens.GetBytes(kw.Value)

			if tokenFound {
				state.Tokens = append(state.Tokens, token)
			} else if k, m := min(cmp.Or(s.LevenshteinMaxK, levenshtein.DefaultK), kw.Fuzzy), cmp.Or(s.LevenshteinM, levenshtein.DefaultM); k > 0 && m > 0 {
				// Levenshtein use the fuzzyK of defined in the keyword
				for token = range levenshtein.New(k, m, kw.Value, field.Tokens).Matches() {
					state.Tokens = append(state.Tokens, token)
				}
			}
		}

		if !handle(&state) {
			return
		}
	}

	for _, entry := range c.FieldKeywords {
		state.Tokens = state.Tokens[:0]
		state.Boost = entry.Value.Boost

		var fieldFound bool
		state.Field, fieldFound = s.Storage.Fields[entry.FieldHash]
		if fieldFound {
			token, found := state.Field.Tokens.GetBytes(entry.Value.Value)
			if found {
				state.Tokens = append(state.Tokens, token)
			} else if k, m := min(cmp.Or(s.LevenshteinMaxK, levenshtein.DefaultK), entry.Value.Fuzzy), cmp.Or(s.LevenshteinM, levenshtein.DefaultM); k > 0 && m > 0 {
				// Levenshtein use the fuzzyK of defined in the keyword
				for token = range levenshtein.New(k, m, entry.Value.Value, state.Field.Tokens).Matches() {
					state.Tokens = append(state.Tokens, token)
				}
			}
		}

		if !handle(&state) {
			return
		}
	}

	for _, entry := range c.FieldRanges {
		state.Tokens = state.Tokens[:0]
		state.Boost = entry.Value.Boost

		var fieldFound bool
		state.Field, fieldFound = s.Storage.Fields[entry.FieldHash]
		if fieldFound {
			// An empty bound is open: it neither limits the range nor excludes
			// the first or last token, whatever the capture mode says.
			lo, hi := entry.Value.Low, entry.Value.High
			mode := entry.Value.CaptureMode
			excludeLo := len(lo) > 0 && (mode == RangeCaptureModeRight || mode == RangeCaptureModeNone)
			excludeHi := len(hi) > 0 && (mode == RangeCaptureModeLeft || mode == RangeCaptureModeNone)
			if len(lo) == 0 {
				lo = nil
			}
			if len(hi) == 0 {
				hi = nil
			}

			// IterBytes yields lo <= token <= hi, so only the first token can
			// equal lo and only the last one can equal hi.
			for token := range state.Field.Tokens.IterBytes(lo, hi) {
				if excludeLo {
					excludeLo = false
					if bytes.Equal(token.Value.Bytes(), lo) {
						continue
					}
				}
				if excludeHi && bytes.Equal(token.Value.Bytes(), hi) {
					break
				}
				state.Tokens = append(state.Tokens, token)
			}
		}
		if !handle(&state) {
			return
		}
	}
}

type Scoring struct {
	Scores []Score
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
