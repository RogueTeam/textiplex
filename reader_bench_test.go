package textiplex_test

import (
	"fmt"
	"testing"

	"github.com/RogueTeam/textiplex/v2"
	"github.com/RogueTeam/textiplex/v2/fields"
	"github.com/RogueTeam/textiplex/v2/pool"
	"github.com/RogueTeam/textiplex/v2/storage"
	"github.com/RogueTeam/textiplex/v2/testsuite"
	"github.com/RogueTeam/textiplex/v2/tokenizer"
	"github.com/RogueTeam/textiplex/v2/tokenizer/en"
	"github.com/RogueTeam/textiplex/v2/tokenizer/integer"
	"github.com/RogueTeam/textiplex/v2/tokenizer/keyword"
	"github.com/zeebo/xxh3"
)

// BenchmarkReaderQueryString measures Reader.QueryString end to end: parsing
// and compiling the query string, filtering, scoring or field sorting, and
// copying out the first page of ids (10). The index has 5,000 documents with
// a title and a body (en), a kind (keyword) and an age (integer). Only APIs
// that predate this file are used, so it runs on older trees too.
func BenchmarkReaderQueryString(b *testing.B) {
	const docCount = 5_000
	words := []string{"fox", "dog", "quick", "lazy", "brown", "jumps", "over", "river", "stone", "light"}

	w := textiplex.Writer{TemporaryDirectory: b.TempDir(), Directory: b.TempDir()}
	tokenPool := pool.New[storage.TokenDefinition](1024)
	fieldPool := pool.New[storage.FieldDefinition](1024)
	batch := fields.NewBatch(docCount)
	for i := range docCount {
		title := fmt.Sprintf("%s %s uniq%d", words[i%len(words)], words[(i/3)%len(words)], i)
		body := ""
		for j := range 30 {
			body += words[(i*7+j*3)%len(words)] + " "
		}
		kind := []string{"book", "film", "song"}[i%3]

		var size uint64
		defs := make([]*storage.FieldDefinition, 0, 4)
		for _, text := range []struct{ name, value string }{{"title", title}, {"body", body}} {
			field := fieldPool.Get()
			size += fields.TextField(field, tokenPool, text.name, []byte(text.value), en.Tokenizer)
			defs = append(defs, field)
		}
		field := fieldPool.Get()
		size += fields.KeywordField(field, tokenPool, "kind", []byte(kind))
		defs = append(defs, field)
		field = fieldPool.Get()
		size += fields.IntegerField(field, tokenPool, "age", (i*37)%90)
		defs = append(defs, field)

		batch.Insert(testsuite.MakeId(fmt.Sprintf("doc-%06d", i)), size, defs...)
	}
	if err := w.Batch(batch); err != nil {
		b.Fatal(err)
	}
	if err := w.Merge(); err != nil {
		b.Fatal(err)
	}

	reader := &textiplex.Reader{
		DefaultTokenizer: en.Tokenizer,
		FieldTokenizers: map[uint64]tokenizer.Tokenizer{
			xxh3.HashString("kind"): keyword.Tokenizer,
			xxh3.HashString("age"):  integer.Tokenizer,
		},
	}
	if err := reader.Reset(w.Directory); err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { reader.Close() })

	byAge := textiplex.SortField(xxh3.HashString("age"))
	cases := []struct {
		name    string
		sort    textiplex.SortField
		reverse bool
		query   string
	}{
		{"selective", textiplex.SortFieldBM25, false, "+uniq2500"},
		{"should", textiplex.SortFieldBM25, false, "fox river"},
		{"must-should", textiplex.SortFieldBM25, false, "+fox river -stone"},
		{"fielded", textiplex.SortFieldBM25, false, "+kind:book title:fox"},
		{"range", textiplex.SortFieldBM25, false, "+age:>=20 +age:<60"},
		{"sort-age", byAge, false, "+kind:book"},
		{"sort-age-reverse", byAge, true, "+kind:book"},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				seq, err := reader.QueryString(0, tc.sort, tc.reverse, tc.query)
				if err != nil {
					b.Fatal(err)
				}
				n := 0
				for range seq {
					if n++; n == 10 {
						break
					}
				}
			}
		})
	}
}
