package dorks_test

import (
	"strings"
	"testing"

	"github.com/RogueTeam/textiplex/v2/dorks"
	"github.com/RogueTeam/textiplex/v2/tokenizer/en"
)

// Query strings are parsed on every Reader.QueryString call, so their cost
// adds to every query. ascii and unicode measure the Keyword lexer rule on
// plain and non-ASCII words; structured covers fields, ranges, boosts and
// fuzzy terms.
var parseBenchQueries = []struct{ name, query string }{
	{"ascii", "+jon +snow winterfell -lannister north wall"},
	{"unicode", "+pingüino +Zürich 東京 -Москва crème brûlée"},
	{"structured", `+age:>=30 -country:UK name:jon~1 title:x;2 "New York"`},
}

func BenchmarkParse(b *testing.B) {
	for _, tc := range parseBenchQueries {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := dorks.Parse(strings.NewReader(tc.query)); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkParseAndCompile(b *testing.B) {
	for _, tc := range parseBenchQueries {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				parsed, err := dorks.Parse(strings.NewReader(tc.query))
				if err != nil {
					b.Fatal(err)
				}
				_ = parsed.Compile(dorks.AllFieldNone, en.Tokenizer, nil)
			}
		})
	}
}
