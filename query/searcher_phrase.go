package query

import (
	"math"

	"github.com/RoaringBitmap/roaring/v2"
	"github.com/RogueTeam/textiplex/v2/storage"
)

// MaxPhraseTerms is how many terms of a phrase PhraseScore looks at, the first
// ones. It bounds the work a long query can ask for in every document.
const MaxPhraseTerms = 32

// PhraseScore adds the score of p to every document of ctx.Bitmap that holds
// all its terms in the same field. It needs a field indexed with positions; the
// documents without them get nothing.
//
// The phrase is scored as one more BM25 term, whose IDF is the sum of the ones
// of its terms and whose frequency in a document is
//
//   - how many times the exact phrase occurs, if it does
//   - 1/(1+gap) otherwise, where gap is how many tokens out of place its terms
//     are where they are closest: 1 for "new york" in "new old york"
//
// so an exact phrase counts more than terms that are only close, and close
// terms more than distant ones.
func (s *Searcher) PhraseScore(ctx *QueryContext, p *Phrase, saturation, lengthPenalty float32) {
	if len(s.Storage.Positions) == 0 || len(p.Terms) < 2 || p.Boost == 0 {
		return
	}

	terms := p.Terms[:min(len(p.Terms), MaxPhraseTerms)]
	fields := []uint64{p.FieldHash}
	if p.FieldHash == 0 {
		fields = s.Storage.Fields.SortedFields()
	}

	var tokens [MaxPhraseTerms]*storage.Token
	// Frequencies of each token not visited yet
	var freqs [MaxPhraseTerms]storage.TokenFrequencies
	// Positions of each token in the document being scored not visited yet, and
	// the current one minus the place of the token in the phrase
	var positions [MaxPhraseTerms][]uint32
	var aligned [MaxPhraseTerms]int
	var tokenPl roaring.Bitmap

nextField:
	for _, hash := range fields {
		field, found := s.Storage.Fields.Map[hash]
		if !found {
			continue
		}

		var idf float32
		for i, term := range terms {
			tokens[i], found = field.Tokens.GetBytes(term)
			if !found {
				continue nextField
			}
			freqs[i] = s.Storage.FrequenciesOf(tokens[i])
			idf += InverseDocumentFrequency(uint64(len(field.DocumentLengths)), uint64(tokens[i].FrequencyCount))
		}

		candidates := &ctx.Bitmap
		for i := range terms {
			s.Storage.PostingLists.Bitmap(int64(tokens[i].PostingListIndex), &tokenPl)
			candidates = roaring.And(candidates, &tokenPl)
		}

		var guess int
		docLengths := field.DocumentLengths
	nextDocument:
		for _, docIdx := range candidates.ToArray() {
			for i := range terms {
				// Both the candidates and the frequencies ascend, so docIdx is at
				// most as many entries ahead as documents there are in between.
				if len(freqs[i]) == 0 || freqs[i][0].DocumentIndex > docIdx {
					continue nextDocument
				}
				reach := min(len(freqs[i]), int(docIdx-freqs[i][0].DocumentIndex)+1)
				skipped, found := freqs[i][:reach].BinarySearch(docIdx)
				freqs[i] = freqs[i][skipped:]
				if !found {
					continue nextDocument
				}
				positions[i], _ = s.Storage.PositionsOf(tokens[i], int(tokens[i].FrequencyCount)-len(freqs[i]))
				if len(positions[i]) == 0 {
					continue nextDocument
				}
			}

			if len(docLengths) == 0 {
				continue nextField
			}
			reach := min(len(docLengths), int(docIdx-docLengths[0].Index)+1)
			skipped, found := docLengths[:reach].BinarySearch(docIdx)
			docLengths = docLengths[skipped:]
			if !found {
				continue
			}

			// Without its place in the phrase, the position of every term is the same
			// number where the exact phrase occurs, and anywhere else their spread
			// is the gap. Moving the lowest one forward until a list ends visits
			// every occurrence that can be the closest.
			high := math.MinInt
			for i := range terms {
				aligned[i] = int(positions[i][0]) - i
				high = max(high, aligned[i])
			}
			var exact int
			gap := math.MaxInt
			for {
				var lowest int
				for i := range terms {
					if aligned[i] < aligned[lowest] {
						lowest = i
					}
				}
				if aligned[lowest] == high {
					exact++
				}
				gap = min(gap, high-aligned[lowest])

				// high never goes down, so the positions this far behind it can
				// neither complete the exact phrase nor improve the gap.
				behind := high - max(gap-1, 0) + lowest
				list, next := positions[lowest], 1
				for next < len(list) && int(list[next]) < behind {
					next++
				}
				if next == len(list) {
					break
				}
				positions[lowest] = list[next:]
				aligned[lowest] = int(list[next]) - lowest
				high = max(high, aligned[lowest])
			}
			frequency := float32(exact)
			if exact == 0 {
				frequency = 1 / float32(1+gap)
			}

			docLength := float32(docLengths[0].Length)
			denominator := frequency + saturation*(1-lengthPenalty+lengthPenalty*docLength/field.AvgDocumentLength)
			guess = ctx.Scoring.Add(guess, docIdx, idf*p.Boost*(saturation+1)*frequency/denominator)
		}
	}
}
