package testsuite

import (
	"slices"

	"github.com/RogueTeam/textiplex/v2/levenshtein"
	"github.com/RogueTeam/textiplex/v2/storage"
)

// MakeTokens builds the tokens of a field from their values, as Storage does.
// Repeated ones collapse into one.
func MakeTokens(values ...string) (tokens storage.Tokens) {
	for _, value := range slices.Compact(slices.Sorted(slices.Values(values))) {
		tokens.Entries = append(tokens.Entries, storage.Token{
			ValueOffset: uint64(len(tokens.Strings)),
			ValueSize:   uint32(len(value)),
		})
		tokens.Strings = append(tokens.Strings, value...)
	}
	return tokens
}

// CollectLevenshteinMatches builds tokens from terms, runs the automaton for
// keyword/k/m and returns the matched values, in the order the automaton yielded
// them.
// It returns nil when levenshtein.New rejects the parameters.
func CollectLevenshteinMatches(k, m int, keyword string, terms ...string) []string {
	tokens := MakeTokens(terms...)
	automata := levenshtein.New(k, m, []byte(keyword), tokens)
	if automata == nil {
		return nil
	}

	out := make([]string, 0)
	for token := range automata.Matches() {
		out = append(out, string(token.Value(tokens.Strings)))
	}
	return out
}

// LevenshteinDistance is a reference byte-level edit distance (insert, delete,
// substitute; all cost 1) used to verify the automaton against brute force.
func LevenshteinDistance(a, b []byte) int {
	prev := make([]int, len(b)+1)
	curr := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}

	for i := 1; i <= len(a); i++ {
		curr[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			curr[j] = min(prev[j-1]+cost, prev[j]+1, curr[j-1]+1)
		}
		prev, curr = curr, prev
	}
	return prev[len(b)]
}

// BruteForceLevenshteinMatches is the oracle counterpart of
// CollectLevenshteinMatches: it scans every term, keeps those within edit
// distance k of keyword, sorts them byte-ascending (the automaton's yield
// order) and caps the result at m (m <= 0 means unlimited).
func BruteForceLevenshteinMatches(k, m int, keyword string, terms ...string) []string {
	kw := []byte(keyword)

	unique := make(map[string]struct{}, len(terms))
	out := make([]string, 0)
	for _, term := range terms {
		if _, seen := unique[term]; seen {
			continue
		}
		unique[term] = struct{}{}
		if LevenshteinDistance(kw, []byte(term)) <= k {
			out = append(out, term)
		}
	}

	slices.Sort(out)
	if m > 0 && len(out) > m {
		out = out[:m]
	}
	return out
}
