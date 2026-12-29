package docs_test

import (
	"fmt"
	"iter"
	"math"
	"net/netip"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/RoaringBitmap/roaring/v2"
	"github.com/RogueTeam/textiplex/v2/dorks"
	"github.com/RogueTeam/textiplex/v2/fields"
	"github.com/RogueTeam/textiplex/v2/numeric"
	"github.com/RogueTeam/textiplex/v2/pool"
	"github.com/RogueTeam/textiplex/v2/query"
	"github.com/RogueTeam/textiplex/v2/storage"
	"github.com/RogueTeam/textiplex/v2/tokenizer"
	"github.com/zeebo/xxh3"
)

// ---- a new kind of field ----

// IPField indexes an IP address, for exact values and ranges. Query it with
// tokenizer/ip. IPv4 and IPv6 addresses can be in the same field: the first ones
// take their place among the second ones, as ::ffff:10.0.0.1.
func IPField(dst *storage.FieldDefinition, tokPool *pool.Pool[storage.TokenDefinition], name string, ip netip.Addr) (size uint64) {
	dst.Hash = xxh3.HashString(name)
	dst.Length = 1
	dst.Positions = nil

	value := ip.As16()
	token := tokPool.Get()
	token.Frequency = 1
	token.Value = value[:]
	dst.Tokens = []*storage.TokenDefinition{token}

	return fields.BaseFieldDefinitionSize(dst) + fields.TokenSize(token)
}

// IPTokenizer reads the address of a query for the fields of IPField.
func IPTokenizer(in []byte) (seq iter.Seq[*tokenizer.Token]) {
	return func(yield func(*tokenizer.Token) bool) {
		ip, err := netip.ParseAddr(string(in))
		if err != nil {
			return
		}
		value := ip.As16()
		yield(&tokenizer.Token{Value: value[:], IsStem: true})
	}
}

func Example_ip() {
	tokens := pool.New[storage.TokenDefinition](64)
	defs := pool.New[storage.FieldDefinition](64)
	batch := fields.NewBatch(4)
	for _, address := range []string{"10.0.0.7", "10.0.0.12", "192.168.1.1", "2001:db8::1"} {
		ip := defs.Get()
		size := IPField(ip, tokens, "ip", netip.MustParseAddr(address))
		batch.Insert(TextID(address), size, ip)
	}
	reader := indexBatch(batch, map[uint64]tokenizer.Tokenizer{xxh3.HashString("ip"): IPTokenizer})
	defer reader.Close()

	show(reader, `ip:"10.0.0.7"`)
	show(reader, `+ip:>="10.0.0.0" +ip:<="10.0.0.255"`)
	show(reader, `ip:>="2001:db8::"`)
	show(reader, `ip:"10.0.0"`)
	// Output:
	// ip:"10.0.0.7": 10.0.0.7
	// +ip:>="10.0.0.0" +ip:<="10.0.0.255": 10.0.0.7 10.0.0.12
	// ip:>="2001:db8::": 2001:db8::1
	// ip:"10.0.0":
}

// ---- a new tokenizer ----

// PortugueseStemmer takes off the endings of plurals and adverbs.
func PortugueseStemmer(raw []byte) ([]byte, bool) {
	n := len(raw)
	keep := n
	switch {
	case n > 6 && tokenizer.HasSuffixFold(raw, "mente"):
		keep = n - len("mente")
	case n > 5 && tokenizer.HasSuffixFold(raw, "ões"):
		keep = n - len("ões") // canções, like canção
	case n > 4 && tokenizer.HasSuffixFold(raw, "ão"):
		keep = n - len("ão")
	case n > 3 && raw[n-1]|0x20 == 's':
		keep = n - 1
	}
	return tokenizer.FinishStemmer(raw, keep, PortugueseFold)
}

// PortugueseFold returns b in lower case and without accents.
func PortugueseFold(b []byte) []byte {
	out := make([]byte, 0, len(b))
	for len(b) > 0 {
		r, size := utf8.DecodeRune(b)
		b = b[size:]
		switch r = unicode.ToLower(r); r {
		case 'á', 'à', 'â', 'ã':
			r = 'a'
		case 'é', 'ê':
			r = 'e'
		case 'í':
			r = 'i'
		case 'ó', 'ô', 'õ':
			r = 'o'
		case 'ú', 'ü':
			r = 'u'
		case 'ç':
			r = 'c'
		}
		out = utf8.AppendRune(out, r)
	}
	return out
}

// Portuguese puts words in lower case, removes accents and takes off common
// endings of plurals and adverbs.
func Portuguese(in []byte) iter.Seq[*tokenizer.Token] {
	return tokenizer.TokenizeWithStemmer(in, PortugueseStemmer)
}

func Example_portuguese() {
	for _, words := range []string{"livro livros LIVROS", "canção canções", "rápido rapidamente", "São Paulo"} {
		var terms []string
		for token := range Portuguese([]byte(words)) {
			terms = append(terms, string(token.Value))
		}
		fmt.Println(strings.Join(terms, " "))
	}
	// Output:
	// livro livro livro
	// canc canc
	// rapido rapida
	// sao paulo
}

// ---- a new score ----

// ValueScore adds points to the documents that match for their value in an
// integer field, like their sales or their votes: weight × log2(1 + value). With
// the logarithm, the first hundred sales count more than the next hundred.
func ValueScore(s *query.Searcher, ctx *query.QueryContext, field uint64, weight float32) {
	values, found := s.Storage.Fields.Map[field]
	if !found || weight == 0 {
		return
	}
	var bitmap roaring.Bitmap
	for i := range values.Tokens.Entries {
		token := &values.Tokens.Entries[i]
		encoded := token.Value(values.Tokens.Strings)
		if len(encoded) != 8 {
			continue // not an integer
		}
		value := numeric.DecodeInteger(encoded)
		if value <= 0 {
			continue
		}
		points := weight * float32(math.Log2(1+float64(value)))

		s.Storage.PostingLists.Bitmap(int64(token.PostingListIndex), &bitmap)
		var guess int
		for _, document := range roaring.And(&ctx.Bitmap, &bitmap).ToArray() {
			guess = ctx.Scoring.Add(guess, document, points)
		}
	}
}

func Example_valueScore() {
	reader := openLibrary()
	defer reader.Close()
	parsed, _ := dorks.Parse(strings.NewReader("title:harbor"))
	queries := parsed.Compile(reader.AllField, reader.DefaultTokenizer, reader.FieldTokenizers)
	// START
	for _, weight := range []float32{0, 1} {
		var ctx query.QueryContext
		reader.Searcher.FilterDocuments(&ctx, queries)
		reader.Searcher.BM25Score(&ctx, queries)
		ValueScore(reader.Searcher, &ctx, xxh3.HashString("floor"), weight)
		for _, score := range reader.Searcher.ResolveScores(&ctx, false) {
			id := reader.Storage.DocumentsIds[score.Index]
			fmt.Printf("%s %.2f  ", books[id].Name, score.Value)
		}
		fmt.Println()
	}
	// END
	// Output:
	// atlas 1.36  harbor 1.14
	// harbor 2.73  atlas 1.36
}
