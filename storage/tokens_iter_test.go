package storage_test

import (
	"testing"

	"github.com/RogueTeam/textiplex/v2/storage"
	"github.com/stretchr/testify/assert"
)

func tokensOf(values ...string) storage.Tokens {
	tokens := make(storage.Tokens, 0, len(values))
	for _, v := range values {
		tokens = append(tokens, storage.Token{Value: storage.RawValueFrom(v)})
	}
	return tokens
}

func iterValues(tokens storage.Tokens, lo, hi []byte) []string {
	out := []string{}
	for token := range tokens.IterBytes(lo, hi) {
		out = append(out, string(token.Value.Bytes()))
	}
	return out
}

// IterBytes yields every token in [lo, hi], a nil bound being open. A hi above
// every token used to yield nothing at all.
func TestTokensIterBytes(t *testing.T) {
	tokens := tokensOf("b", "d", "f")

	type Test struct {
		name   string
		lo, hi []byte
		want   []string
	}
	tests := []Test{
		{name: "both open", want: []string{"b", "d", "f"}},
		{name: "hi above every token", hi: []byte("z"), want: []string{"b", "d", "f"}},
		{name: "lo below, hi above", lo: []byte("a"), hi: []byte("z"), want: []string{"b", "d", "f"}},
		{name: "hi on the last token", hi: []byte("f"), want: []string{"b", "d", "f"}},
		{name: "hi between tokens", hi: []byte("e"), want: []string{"b", "d"}},
		{name: "hi below every token", hi: []byte("a"), want: []string{}},
		{name: "lo between tokens", lo: []byte("c"), want: []string{"d", "f"}},
		{name: "lo on a token", lo: []byte("d"), want: []string{"d", "f"}},
		{name: "lo above every token", lo: []byte("g"), want: []string{}},
		{name: "lo above every token, hi above", lo: []byte("g"), hi: []byte("z"), want: []string{}},
		{name: "both between the same tokens", lo: []byte("c"), hi: []byte("c"), want: []string{}},
		{name: "both on one token", lo: []byte("d"), hi: []byte("d"), want: []string{"d"}},
		{name: "inverted", lo: []byte("f"), hi: []byte("b"), want: []string{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.New(t).Equal(tc.want, iterValues(tokens, tc.lo, tc.hi))
		})
	}
}

// Ranging over IterBytes of an empty table used to panic (it returned a nil
// sequence).
func TestTokensIterBytesEmpty(t *testing.T) {
	assertions := assert.New(t)

	assertions.NotPanics(func() {
		assertions.Empty(iterValues(nil, nil, nil))
		assertions.Empty(iterValues(storage.Tokens{}, []byte("a"), []byte("z")))
	})
	var nilTokens *storage.Tokens
	assertions.NotPanics(func() {
		for range nilTokens.IterBytes(nil, nil) {
		}
	})
}

// Stopping early stops the sequence.
func TestTokensIterBytesBreak(t *testing.T) {
	assertions := assert.New(t)

	tokens := tokensOf("b", "d", "f")
	var got []string
	for token := range tokens.IterBytes(nil, []byte("z")) {
		got = append(got, string(token.Value.Bytes()))
		if len(got) == 2 {
			break
		}
	}
	assertions.Equal([]string{"b", "d"}, got)
}
