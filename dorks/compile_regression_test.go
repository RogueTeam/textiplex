package dorks_test

import (
	"strings"
	"testing"

	"github.com/RogueTeam/textiplex/v2/dorks"
	"github.com/RogueTeam/textiplex/v2/tokenizer"
	"github.com/RogueTeam/textiplex/v2/tokenizer/en"
	"github.com/RogueTeam/textiplex/v2/tokenizer/keyword"
	"github.com/stretchr/testify/assert"
	"github.com/zeebo/xxh3"
)

// Unquoted words with letters outside ASCII and the Spanish accents failed to
// lex, although the tokenizers index them.
func TestParseUnicodeKeywords(t *testing.T) {
	for _, q := range []string{"pingüino", "Zürich", "東京", "crème brûlée", "Москва", "naïve", "हिन्दी", "+ciudad:Zürich", "-Ørsted"} {
		t.Run(q, func(t *testing.T) {
			assertions := assert.New(t)
			parsed, err := dorks.Parse(strings.NewReader(q))
			if !assertions.NoError(err) {
				return
			}
			var words []string
			for _, dork := range parsed.Dorks {
				word := string(dork.Keyword)
				if dork.Match != nil {
					word += ":" + string(dork.Match.Value)
				}
				words = append(words, word)
			}
			assertions.Equal(strings.Fields(strings.NewReplacer("+", "", "-", "").Replace(q)), words)
		})
	}
}

// Widening the keyword rule must not change how ASCII queries lex.
func TestParseAsciiQueriesUnchanged(t *testing.T) {
	assertions := assert.New(t)

	parsed, err := dorks.Parse(strings.NewReader(`+age:>=30 -country:UK name:jon~1 title:x;2 "New York" C++ a-b`))
	if !assertions.NoError(err) || !assertions.Len(parsed.Dorks, 7) {
		return
	}
	d := parsed.Dorks
	assertions.Equal(dorks.OperatorMust, d[0].Operator)
	assertions.Equal(dorks.UnquotedString("age"), d[0].Keyword)
	assertions.Equal(dorks.MatchOperatorGreaterEqual, d[0].Match.Operator)
	assertions.Equal(dorks.UnquotedString("30"), d[0].Match.Value)
	assertions.Equal(dorks.OperatorMustNot, d[1].Operator)
	assertions.Equal(dorks.UnquotedString("UK"), d[1].Match.Value)
	if assertions.NotNil(d[2].Fuzzy) {
		assertions.Equal(1, *d[2].Fuzzy)
	}
	if assertions.NotNil(d[3].Boost) {
		assertions.Equal(float32(2), *d[3].Boost)
	}
	assertions.Equal(dorks.UnquotedString("New York"), d[4].Keyword)
	assertions.Equal(dorks.UnquotedString("C++"), d[5].Keyword)
	assertions.Equal(dorks.UnquotedString("a-b"), d[6].Keyword)
}

// Bare keywords pinned to allField were analyzed with the default tokenizer,
// not with allField's own, so they could not match the field's tokens.
func TestCompileAllFieldUsesItsTokenizer(t *testing.T) {
	assertions := assert.New(t)

	idField := xxh3.HashString("id")
	nameField := xxh3.HashString("name")
	fieldTokenizers := map[uint64]tokenizer.Tokenizer{idField: keyword.Tokenizer}

	parsed, err := dorks.Parse(strings.NewReader("ID-001 +Running"))
	if !assertions.NoError(err) {
		return
	}

	values := func(allField uint64) (shoulds, musts []string) {
		qs := parsed.Compile(allField, en.Tokenizer, fieldTokenizers)
		for _, sq := range qs {
			for _, entry := range sq.Shoulds.FieldKeywords {
				assertions.Equal(allField, entry.FieldHash)
				shoulds = append(shoulds, string(entry.Value.Value))
			}
			for _, entry := range sq.Musts.FieldKeywords {
				assertions.Equal(allField, entry.FieldHash)
				musts = append(musts, string(entry.Value.Value))
			}
		}
		return shoulds, musts
	}

	shoulds, musts := values(idField)
	assertions.Equal([]string{"ID-001"}, shoulds, "keyword-tokenized allField keeps the id whole")
	assertions.Equal([]string{"Running"}, musts)

	shoulds, musts = values(nameField)
	assertions.Equal([]string{"id", "001"}, shoulds, "allField without its own tokenizer uses the default one")
	assertions.Equal([]string{"run"}, musts)
}
