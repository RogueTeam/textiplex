package docs_test

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/RoaringBitmap/roaring/v2"
	"github.com/RogueTeam/textiplex/v2"
	"github.com/RogueTeam/textiplex/v2/dorks"
	"github.com/RogueTeam/textiplex/v2/numeric"
	"github.com/RogueTeam/textiplex/v2/query"
	"github.com/RogueTeam/textiplex/v2/tokenizer/en"
	"github.com/zeebo/xxh3"
)

func Example_reader() {
	directory, _ := os.MkdirTemp("", "library")
	defer os.RemoveAll(directory)
	if err := indexLibrary(directory); err != nil {
		fmt.Println(err)
		return
	}
	// START
	reader := textiplex.Reader{
		DefaultTokenizer: en.Tokenizer,
		FieldTokenizers:  libraryTokenizers,
	}
	if err := reader.Reset(directory); err != nil {
		fmt.Println(err)
		return
	}
	defer reader.Close()

	ids, err := reader.QueryString(0, textiplex.SortFieldBM25, false, "+genre:novel new york")
	if err != nil {
		fmt.Println(err) // the query does not parse
		return
	}
	for id := range ids {
		fmt.Println(books[id].Name)
	}
	// END
	// Output:
	// harbor
	// letters
	// runner
}

func Example_paging() {
	reader := openLibrary()
	defer reader.Close()
	// START
	const pageSize = 3
	for page := range uint(3) {
		ids, err := reader.QueryString(page*pageSize, textiplex.SortFieldBM25, false, "the")
		if err != nil {
			fmt.Println(err)
			return
		}
		fmt.Printf("page %d:", page+1)
		shown := 0
		for id := range ids {
			fmt.Print(" ", books[id].Name)
			if shown++; shown == pageSize {
				break
			}
		}
		fmt.Println()
	}
	// END
	// Output:
	// page 1: foxes atlas kitchen
	// page 2: harbor runner york
	// page 3: letters
}

func Example_allField() {
	reader := openLibrary()
	defer reader.Close()

	show(reader, "clara")
	reader.AllField = xxh3.HashString("title")
	show(reader, "clara")
	show(reader, "author:clara")
	// Output:
	// clara: harbor kitchen
	// clara:
	// author:clara: harbor kitchen
}

// scores prints every match of a query with its score.
func scores(reader *textiplex.Reader, text string) {
	parsed, err := dorks.Parse(strings.NewReader(text))
	if err != nil {
		fmt.Println(err)
		return
	}
	queries := parsed.Compile(reader.AllField, reader.DefaultTokenizer, reader.FieldTokenizers)

	var ctx query.QueryContext
	reader.Searcher.FilterDocuments(&ctx, queries)
	reader.Searcher.BM25Score(&ctx, queries)
	for _, score := range reader.Searcher.ResolveScores(&ctx, false) {
		id := reader.Storage.DocumentsIds[score.Index]
		fmt.Printf("%-8s %.3f\n", books[id].Name, score.Value)
	}
}

func Example_scores() {
	reader := openLibrary()
	defer reader.Close()

	scores(reader, "title:old title:york")
	// Output:
	// york     1.713
	// kitchen  1.495
	// harbor   0.842
	// letters  0.842
}

func Example_boosts() {
	reader := openLibrary()
	defer reader.Close()

	scores(reader, "title:old;3 title:york")
	// Output:
	// kitchen  4.486
	// york     3.686
	// harbor   0.842
	// letters  0.842
}

func Example_tuning() {
	reader := openLibrary()
	defer reader.Close()
	// START
	// After Reset, which makes a new Searcher
	reader.Searcher.BM25Saturation = 0.4
	reader.Searcher.BM25LengthPenalty = 0.2
	// END
	scores(reader, "title:old title:york")
	// Output:
	// york     2.136
	// kitchen  1.307
	// harbor   0.929
	// letters  0.929
}

// SearchBox makes a query of whatever a person types. Between quotes nothing is
// an operator, so the only characters to take care of are the ones that mean
// something inside of them.
func SearchBox(typed string, requireAll bool) (query string) {
	quoted := `"` + strings.NewReplacer(`\`, ` `, `"`, ` `).Replace(typed) + `"`
	if requireAll {
		return "+" + quoted
	}
	return quoted
}

func Example_searchBox() {
	reader := openLibrary()
	defer reader.Close()

	for _, typed := range []string{`new york`, `(new york`, `C:\york "new"`, `-old: 50% off!`} {
		show(reader, SearchBox(typed, true))
	}
	// Output:
	// +"new york": harbor york letters
	// +"(new york": harbor york letters
	// +"C: york  new ":
	// +"-old: 50% off!":
}

func Example_compiled() {
	reader := openLibrary()
	defer reader.Close()
	// START
	parsed, err := dorks.Parse(strings.NewReader("+genre:novel +year:>=1970"))
	if err != nil {
		fmt.Println(err)
		return
	}
	novels := parsed.Compile(reader.AllField, reader.DefaultTokenizer, reader.FieldTokenizers)

	// As many times as needed, and by several goroutines
	ids, err := reader.Query(0, textiplex.SortField(xxh3.HashString("year")), false, novels)
	if err != nil {
		fmt.Println(err)
		return
	}
	for id := range ids {
		fmt.Println(books[id].Name)
	}
	// END
	// Output:
	// letters
	// runner
}

func Example_clauses() {
	reader := openLibrary()
	defer reader.Close()
	// START
	// +title:harbor +floor:>=-1 +floor:<=1 summary:maps, without parsing anything
	lowest, highest := make([]byte, 8), make([]byte, 8)
	numeric.PutSortableInteger(lowest, -1)
	numeric.PutSortableInteger(highest, 1)

	var q query.SimpleQuery
	q.Musts.FieldKeyword(xxh3.HashString("title"), []byte("harbor"), 1, 0)
	q.Musts.FieldRange(xxh3.HashString("floor"), lowest, highest, query.RangeCaptureModeBoth, 0)
	q.Shoulds.FieldKeyword(xxh3.HashString("summary"), []byte("map"), 1, 0)

	ids, err := reader.Query(0, textiplex.SortFieldBM25, false, []*query.SimpleQuery{&q})
	// END
	if err != nil {
		fmt.Println(err)
		return
	}
	for id := range ids {
		fmt.Println(books[id].Name)
	}
	// Output:
	// atlas
}

func Example_count() {
	reader := openLibrary()
	defer reader.Close()
	parsed, _ := dorks.Parse(strings.NewReader("york"))
	queries := parsed.Compile(reader.AllField, reader.DefaultTokenizer, reader.FieldTokenizers)
	// START
	var ctx query.QueryContext
	reader.Searcher.FilterDocuments(&ctx, queries)
	fmt.Println(ctx.Bitmap.GetCardinality(), "documents match")
	// END
	// Output:
	// 3 documents match
}

func Example_vocabulary() {
	reader := openLibrary()
	defer reader.Close()
	// START
	genres := reader.Storage.Fields.Map[xxh3.HashString("genre")]
	for i := range genres.Tokens.Entries {
		genre := &genres.Tokens.Entries[i]
		fmt.Printf("%s %d\n", genre.Value(genres.Tokens.Strings), genre.FrequencyCount)
	}
	// END
	// Output:
	// cookbook 1
	// essay 1
	// guide 3
	// novel 3
}

func Example_tokenize() {
	for token := range en.Tokenizer([]byte("Running with 1,250 foxes")) {
		fmt.Printf("%s at byte %d\n", token.Value, token.Offset)
	}
	// Output:
	// run at byte 0
	// with at byte 8
	// 1,250 at byte 13
	// fox at byte 19
}

func Example_collect() {
	reader := openLibrary()
	defer reader.Close()
	// START
	ids, err := reader.QueryString(0, textiplex.SortFieldBM25, false, "genre:novel")
	if err != nil {
		fmt.Println(err)
		return
	}
	all := slices.Collect(ids) // a []uuid.UUID
	fmt.Println(len(all), "novels")
	// END
	// Output:
	// 3 novels
}

func Example_phraseScores() {
	reader := openLibrary()
	defer reader.Close()

	scores(reader, `title:"new york"`)
	fmt.Println()
	scores(reader, "title:new title:york")
	// Output:
	// harbor   3.368
	// letters  2.453
	// york     1.948
	//
	// harbor   1.684
	// letters  1.684
	// york     1.455
}

func Example_filterScores() {
	reader := openLibrary()
	defer reader.Close()

	scores(reader, "+genre:novel city")
	fmt.Println()
	scores(reader, "+genre:novel;0 city")
	// Output:
	// runner   2.642
	// harbor   0.944
	// letters  0.944
	//
	// runner   1.698
	// harbor   0.000
	// letters  0.000
}

func Example_fuzzy() {
	directory, _ := os.MkdirTemp("", "library")
	defer os.RemoveAll(directory)
	if err := indexLibrary(directory); err != nil {
		fmt.Println(err)
		return
	}
	// START
	reader := textiplex.Reader{
		DefaultTokenizer: en.Tokenizer,
		FieldTokenizers:  libraryTokenizers,
		LevenshteinMaxK:  1, // before Reset
	}
	if err := reader.Reset(directory); err != nil {
		fmt.Println(err)
		return
	}
	defer reader.Close()
	// END
	show(&reader, "kichen~1")
	// Output:
	// kichen~1: kitchen
}

func Example_facets() {
	reader := openLibrary()
	defer reader.Close()
	parsed, _ := dorks.Parse(strings.NewReader("york city"))
	queries := parsed.Compile(reader.AllField, reader.DefaultTokenizer, reader.FieldTokenizers)
	// START
	var ctx query.QueryContext
	reader.Searcher.FilterDocuments(&ctx, queries)

	var bitmap roaring.Bitmap
	genres := reader.Storage.Fields.Map[xxh3.HashString("genre")]
	for i := range genres.Tokens.Entries {
		genre := &genres.Tokens.Entries[i]
		reader.Storage.PostingLists.Bitmap(int64(genre.PostingListIndex), &bitmap)
		if count := ctx.Bitmap.AndCardinality(&bitmap); count > 0 {
			fmt.Printf("%s (%d)\n", genre.Value(genres.Tokens.Strings), count)
		}
	}
	// END
	// Output:
	// essay (1)
	// guide (1)
	// novel (3)
}
