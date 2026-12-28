package levenshtein_test

import (
	"strings"
	"testing"

	"github.com/RogueTeam/textiplex/v2/levenshtein"
	"github.com/RogueTeam/textiplex/v2/testsuite"
	"github.com/stretchr/testify/assert"
)

// New returns nil for parameters it does not support. Ranging over the nil
// automaton's Matches panicked, so a long fuzzy query term crashed the query.
func TestMatchesOnRejectedParametersYieldsNothing(t *testing.T) {
	assertions := assert.New(t)

	tokens := testsuite.MakeTokenTree("aaaa", "aaab", strings.Repeat("a", levenshtein.MaxLevenshteinLength))
	for name, automata := range map[string]*levenshtein.Levenshtein{
		"keyword at max length": levenshtein.New(1, levenshtein.DefaultM, []byte(strings.Repeat("a", levenshtein.MaxLevenshteinLength)), tokens),
		"k above 3":             levenshtein.New(4, levenshtein.DefaultM, []byte("aaaa"), tokens),
		"negative k":            levenshtein.New(-1, levenshtein.DefaultM, []byte("aaaa"), tokens),
	} {
		assertions.Nil(automata, name)
		assertions.NotPanics(func() {
			for range automata.Matches() {
				assertions.Fail("the nil automaton must match nothing", name)
			}
		}, name)
	}
}
