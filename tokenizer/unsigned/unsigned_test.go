package unsigned_test

import (
	"math"
	"slices"
	"testing"

	"github.com/RogueTeam/textiplex/v2/numeric"
	"github.com/RogueTeam/textiplex/v2/tokenizer"
	"github.com/RogueTeam/textiplex/v2/tokenizer/unsigned"
	"github.com/stretchr/testify/assert"
)

func collect(in string) []*tokenizer.Token {
	return slices.Collect(unsigned.Tokenizer([]byte(in)))
}

func TestTokenizerParsesUnsignedValues(t *testing.T) {
	type Test struct {
		in   string
		want uint64
	}
	tests := []Test{
		{"0", 0},
		{"42", 42},
		{"9223372036854775807", math.MaxInt64},
		// Above MaxInt64: integer.Tokenizer cannot parse these.
		{"9223372036854775808", math.MaxInt64 + 1},
		{"18446744073709551615", math.MaxUint64},
	}
	for _, tc := range tests {
		t.Run(tc.in, func(t *testing.T) {
			assertions := assert.New(t)

			toks := collect(tc.in)
			if !assertions.Len(toks, 1) {
				return
			}
			assertions.True(toks[0].IsStem, "value is an owned allocation")
			assertions.Len(toks[0].Value, 8)
			assertions.Equal(tc.want, numeric.DecodeUnsignedInteger(toks[0].Value))
		})
	}
}

func TestTokenizerRejectsInvalidValues(t *testing.T) {
	for _, in := range []string{"", "-1", "18446744073709551616", "1.5", "abc", " 1"} {
		t.Run(in, func(t *testing.T) {
			assert.Empty(t, collect(in), "no token for %q", in)
		})
	}
}

func TestTokenizerDoesNotAliasInput(t *testing.T) {
	assertions := assert.New(t)

	in := []byte("123")
	for tok := range unsigned.Tokenizer(in) {
		in[0] = '9'
		assertions.Equal(uint64(123), numeric.DecodeUnsignedInteger(tok.Value))
	}
}
