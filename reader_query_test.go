package textiplex_test

import (
	"slices"
	"sync"
	"testing"

	"github.com/RogueTeam/textiplex/v2"
	"github.com/RogueTeam/textiplex/v2/fields"
	"github.com/RogueTeam/textiplex/v2/levenshtein"
	"github.com/RogueTeam/textiplex/v2/pool"
	"github.com/RogueTeam/textiplex/v2/storage"
	"github.com/RogueTeam/textiplex/v2/testsuite"
	"github.com/RogueTeam/textiplex/v2/tokenizer"
	"github.com/RogueTeam/textiplex/v2/tokenizer/en"
	"github.com/RogueTeam/textiplex/v2/tokenizer/es"
	"github.com/RogueTeam/textiplex/v2/tokenizer/integer"
	"github.com/RogueTeam/textiplex/v2/tokenizer/keyword"
	"github.com/stretchr/testify/assert"
	"github.com/zeebo/xxh3"
)

// End to end regression tests for queries that returned wrong results through
// Reader.QueryString.

type readerDoc struct {
	id        string
	text      map[string]string // analyzed with the reader's default tokenizer
	positions map[string]string // same, with positions
	keywords  map[string]string // fields.KeywordField
	ints      map[string]int    // fields.IntegerField
}

// openReader indexes docs (in this order, one batch, merged) and opens a
// Reader over them. Keyword and integer fields get their tokenizers; allField,
// when set, pins bare terms to that field.
func openReader(t *testing.T, def tokenizer.Tokenizer, allField string, docs ...readerDoc) *textiplex.Reader {
	t.Helper()
	return openReaderWith(t, nil, def, allField, docs...)
}

// openReaderWith is openReader with configure applied to the Reader before
// Reset, for the settings Reset copies into the Searcher.
func openReaderWith(t *testing.T, configure func(*textiplex.Reader), def tokenizer.Tokenizer, allField string, docs ...readerDoc) *textiplex.Reader {
	t.Helper()
	assertions := assert.New(t)

	w := textiplex.Writer{TemporaryDirectory: t.TempDir(), Directory: t.TempDir()}
	tokenPool := pool.New[storage.TokenDefinition](64)
	fieldPool := pool.New[storage.FieldDefinition](64)
	fieldTokenizers := map[uint64]tokenizer.Tokenizer{}

	batch := fields.NewBatch(len(docs))
	for _, doc := range docs {
		var defs []*storage.FieldDefinition
		var size uint64
		for name, value := range doc.text {
			field := fieldPool.Get()
			size += fields.TextField(field, tokenPool, name, []byte(value), def)
			defs = append(defs, field)
		}
		for name, value := range doc.positions {
			field := fieldPool.Get()
			size += fields.TextFieldWithPositions(field, tokenPool, name, []byte(value), def)
			defs = append(defs, field)
		}
		for name, value := range doc.keywords {
			field := fieldPool.Get()
			size += fields.KeywordField(field, tokenPool, name, []byte(value))
			defs = append(defs, field)
			fieldTokenizers[xxh3.HashString(name)] = keyword.Tokenizer
		}
		for name, value := range doc.ints {
			field := fieldPool.Get()
			size += fields.IntegerField(field, tokenPool, name, value)
			defs = append(defs, field)
			fieldTokenizers[xxh3.HashString(name)] = integer.Tokenizer
		}
		batch.Insert(testsuite.MakeId(doc.id), size, defs...)
	}
	if !assertions.NoError(w.Batch(batch)) || !assertions.NoError(w.Merge()) {
		t.FailNow()
	}

	reader := &textiplex.Reader{DefaultTokenizer: def, FieldTokenizers: fieldTokenizers}
	if allField != "" {
		reader.AllField = xxh3.HashString(allField)
	}
	if configure != nil {
		configure(reader)
	}
	if !assertions.NoError(reader.Reset(w.Directory)) {
		t.FailNow()
	}
	t.Cleanup(func() { reader.Close() })
	return reader
}

func queryIDs(t *testing.T, reader *textiplex.Reader, skip uint, sort textiplex.SortField, reverse bool, q string) []string {
	t.Helper()
	seq, err := reader.QueryString(skip, sort, reverse, q)
	if !assert.New(t).NoError(err, "query %q", q) {
		return nil
	}
	ids := []string{}
	for id := range seq {
		ids = append(ids, testsuite.IdName(id))
	}
	return ids
}

func sorted(ids []string) []string {
	slices.Sort(ids)
	return ids
}

var sortByAge = textiplex.SortField(xxh3.HashString("age"))

// Range comparisons whose bound lies above every indexed value matched nothing,
// whatever the sort.
func TestReaderRangeAboveLargestValue(t *testing.T) {
	reader := openReader(t, en.Tokenizer, "",
		readerDoc{id: "a10", ints: map[string]int{"age": 10}},
		readerDoc{id: "a30", ints: map[string]int{"age": 30}},
		readerDoc{id: "a20", ints: map[string]int{"age": 20}},
	)

	type Test struct {
		query string
		want  []string // ascending by age
	}
	tests := []Test{
		{query: "+age:<=100", want: []string{"a10", "a20", "a30"}},
		{query: "+age:<100", want: []string{"a10", "a20", "a30"}},
		{query: "+age:<31", want: []string{"a10", "a20", "a30"}},
		{query: "+age:<=30", want: []string{"a10", "a20", "a30"}},
		{query: "+age:<30", want: []string{"a10", "a20"}},
		{query: "+age:>=5", want: []string{"a10", "a20", "a30"}},
		{query: "+age:>15 +age:<1000", want: []string{"a20", "a30"}},
		{query: "+age:>=0 +age:<=1000000", want: []string{"a10", "a20", "a30"}},
		{query: "+age:>30", want: []string{}},
		{query: "+age:<10", want: []string{}},
		{query: "age:<=100", want: []string{"a10", "a20", "a30"}},
	}
	for _, tc := range tests {
		t.Run(tc.query, func(t *testing.T) {
			assertions := assert.New(t)
			assertions.Equal(tc.want, sorted(queryIDs(t, reader, 0, textiplex.SortFieldBM25, false, tc.query)), "BM25")
			assertions.Equal(tc.want, queryIDs(t, reader, 0, sortByAge, false, tc.query), "ascending")
			descending := slices.Clone(tc.want)
			slices.Reverse(descending)
			assertions.Equal(descending, queryIDs(t, reader, 0, sortByAge, true, tc.query), "descending")
		})
	}
}

// Sorting by a field dropped the matches without a value in it, and a reverse
// sort returned nothing once a single match lacked it. Sorting must not
// filter: those matches come after the ranked ones, in index order, in both
// directions.
func TestReaderSortByFieldKeepsMatchesWithoutTheField(t *testing.T) {
	reader := openReader(t, en.Tokenizer, "",
		readerDoc{id: "a", text: map[string]string{"kind": "book"}, ints: map[string]int{"age": 30}},
		readerDoc{id: "b", text: map[string]string{"kind": "book"}, ints: map[string]int{"age": 10}},
		readerDoc{id: "c", text: map[string]string{"kind": "book"}},
		readerDoc{id: "d", text: map[string]string{"kind": "book"}, ints: map[string]int{"age": 20}},
		readerDoc{id: "e", text: map[string]string{"kind": "book"}},
		readerDoc{id: "f", text: map[string]string{"kind": "film"}, ints: map[string]int{"age": 5}},
	)

	type Test struct {
		name    string
		skip    uint
		reverse bool
		want    []string
	}
	tests := []Test{
		{name: "ascending", want: []string{"b", "d", "a", "c", "e"}},
		{name: "descending", reverse: true, want: []string{"a", "d", "b", "c", "e"}},
		{name: "ascending skip 2", skip: 2, want: []string{"a", "c", "e"}},
		{name: "descending skip 2", skip: 2, reverse: true, want: []string{"b", "c", "e"}},
		{name: "descending skip 3, into the unranked", skip: 3, reverse: true, want: []string{"c", "e"}},
		{name: "descending skip 4", skip: 4, reverse: true, want: []string{"e"}},
		{name: "skip everything", skip: 5, want: []string{}},
		{name: "skip past the end", skip: 50, reverse: true, want: []string{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.New(t).Equal(tc.want, queryIDs(t, reader, tc.skip, sortByAge, tc.reverse, "+kind:book"))
		})
	}

	t.Run("unknown sort field keeps every match", func(t *testing.T) {
		assertions := assert.New(t)
		unknown := textiplex.SortField(xxh3.HashString("missing"))
		assertions.Equal([]string{"a", "b", "c", "d", "e"}, queryIDs(t, reader, 0, unknown, false, "+kind:book"))
		assertions.Equal([]string{"a", "b", "c", "d", "e"}, queryIDs(t, reader, 0, unknown, true, "+kind:book"))
	})

	t.Run("range filter sorted by the same field", func(t *testing.T) {
		assertions := assert.New(t)
		assertions.Equal([]string{"b", "d", "a"}, queryIDs(t, reader, 0, sortByAge, false, "+kind:book +age:<100"))
		assertions.Equal([]string{"a", "d", "b"}, queryIDs(t, reader, 0, sortByAge, true, "+kind:book +age:<100"))
	})
}

// A BM25 score of 0 ended the results, so documents matching only a Must boosted
// ";0" (a filter that does not score) were dropped.
func TestReaderZeroScoreMatchesAreKept(t *testing.T) {
	assertions := assert.New(t)

	reader := openReader(t, en.Tokenizer, "",
		readerDoc{id: "p2", text: map[string]string{"kind": "book", "title": "other"}},
		readerDoc{id: "p1", text: map[string]string{"kind": "book", "title": "harry"}},
		readerDoc{id: "p3", text: map[string]string{"kind": "film", "title": "harry"}},
		readerDoc{id: "p4", text: map[string]string{"kind": "book", "title": "another"}},
	)

	for _, reverse := range []bool{false, true} {
		got := queryIDs(t, reader, 0, textiplex.SortFieldBM25, reverse, "+kind:book;0 title:harry")
		if assertions.Len(got, 3, "reverse=%v", reverse) {
			assertions.Equal("p1", got[0], "reverse=%v: the ranked match comes first in both directions", reverse)
			assertions.Equal([]string{"p2", "p4"}, sorted(got[1:]), "reverse=%v: then the unscored matches", reverse)
		}
	}
	assertions.Equal([]string{"p1", "p2", "p4"}, sorted(queryIDs(t, reader, 0, textiplex.SortFieldBM25, false, "+kind:book;0")),
		"a filter-only query returns its matches")
}

// With every match ranked, reverse is the exact inverse.
func TestReaderReverseBM25(t *testing.T) {
	assertions := assert.New(t)

	reader := openReader(t, en.Tokenizer, "",
		readerDoc{id: "one", text: map[string]string{"title": "fox"}},
		readerDoc{id: "three", text: map[string]string{"title": "fox fox fox"}},
		readerDoc{id: "two", text: map[string]string{"title": "fox fox"}},
	)

	assertions.Equal([]string{"three", "two", "one"}, queryIDs(t, reader, 0, textiplex.SortFieldBM25, false, "fox"))
	assertions.Equal([]string{"one", "two", "three"}, queryIDs(t, reader, 0, textiplex.SortFieldBM25, true, "fox"))
	assertions.Equal([]string{"two", "three"}, queryIDs(t, reader, 1, textiplex.SortFieldBM25, true, "fox"))
}

// A bare Must term found in two fields only matched documents holding it in
// both: "+north" missed both documents below.
func TestReaderBareMustMatchesAnyField(t *testing.T) {
	reader := openReader(t, en.Tokenizer, "",
		readerDoc{id: "n1", text: map[string]string{"title": "North Star", "body": "Jon Snow"}},
		readerDoc{id: "n2", text: map[string]string{"title": "Winterfell", "body": "north wind"}},
		readerDoc{id: "n3", text: map[string]string{"title": "South", "body": "sun"}},
	)

	type Test struct {
		query string
		want  []string
	}
	tests := []Test{
		{query: "+north", want: []string{"n1", "n2"}},
		{query: "north", want: []string{"n1", "n2"}},
		{query: "+north +wind", want: []string{"n2"}},
		{query: "+north +snow", want: []string{"n1"}},
		{query: "+star +wind", want: []string{}},
		{query: "+north -wind", want: []string{"n1"}},
		{query: "+north -title:winterfell", want: []string{"n1"}},
	}
	for _, tc := range tests {
		t.Run(tc.query, func(t *testing.T) {
			assert.New(t).Equal(tc.want, sorted(queryIDs(t, reader, 0, textiplex.SortFieldBM25, false, tc.query)))
		})
	}
}

func TestReaderJoinOperators(t *testing.T) {
	reader := openReader(t, en.Tokenizer, "",
		readerDoc{id: "n1", text: map[string]string{"title": "North Star", "body": "Jon Snow"}},
		readerDoc{id: "n2", text: map[string]string{"title": "Winterfell", "body": "north wind"}},
		readerDoc{id: "n3", text: map[string]string{"title": "South", "body": "sun"}},
	)

	type Test struct {
		query string
		want  []string
	}
	tests := []Test{
		{query: "+winterfell || +star", want: []string{"n1", "n2"}},
		{query: "+north &! +star", want: []string{"n2"}},
		{query: "+winterfell && +star", want: []string{}},
	}
	for _, tc := range tests {
		t.Run(tc.query, func(t *testing.T) {
			assert.New(t).Equal(tc.want, sorted(queryIDs(t, reader, 0, textiplex.SortFieldBM25, false, tc.query)))
		})
	}
}

// Fuzzy matching is opt-in on the Reader: by default "term~k" matches its exact
// term only, and Reader.LevenshteinMaxK enables it (Reset copies it into the
// Searcher). Long fuzzy terms must not panic.
func TestReaderFuzzyIsOptIn(t *testing.T) {
	docs := []readerDoc{
		{id: "john", text: map[string]string{"name": "John"}},
		{id: "mary", text: map[string]string{"name": "Mary"}},
	}

	t.Run("off by default", func(t *testing.T) {
		assertions := assert.New(t)
		reader := openReader(t, en.Tokenizer, "", docs...)
		assertions.Equal(0, reader.Searcher.LevenshteinMaxK)
		assertions.Equal([]string{}, queryIDs(t, reader, 0, textiplex.SortFieldBM25, false, "jon~1"))
		assertions.Equal([]string{}, queryIDs(t, reader, 0, textiplex.SortFieldBM25, false, "+name:jon~1"))
		assertions.Equal([]string{"john"}, queryIDs(t, reader, 0, textiplex.SortFieldBM25, false, "john~1"), "the exact term still matches")
	})

	t.Run("enabled", func(t *testing.T) {
		assertions := assert.New(t)
		reader := openReaderWith(t, func(r *textiplex.Reader) { r.LevenshteinMaxK = levenshtein.DefaultK }, en.Tokenizer, "", docs...)
		assertions.Equal(levenshtein.DefaultK, reader.Searcher.LevenshteinMaxK, "Reset copies the setting")
		assertions.Equal([]string{"john"}, queryIDs(t, reader, 0, textiplex.SortFieldBM25, false, "jon~1"))
		assertions.Equal([]string{"john"}, queryIDs(t, reader, 0, textiplex.SortFieldBM25, false, "+name:jon~1"))
		assertions.Equal([]string{}, queryIDs(t, reader, 0, textiplex.SortFieldBM25, false, "+jon"), "no fuzzy without ~")
		assertions.NotPanics(func() {
			long := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
			assertions.Equal([]string{}, queryIDs(t, reader, 0, textiplex.SortFieldBM25, false, long+"~1"))
			assertions.Equal([]string{"john"}, queryIDs(t, reader, 0, textiplex.SortFieldBM25, false, "+john -"+long+"~1"))
		})
	})
}

// Unquoted words with letters outside ASCII and the Spanish accents failed to
// parse.
func TestReaderUnicodeQueries(t *testing.T) {
	t.Run("spanish", func(t *testing.T) {
		assertions := assert.New(t)
		reader := openReader(t, es.Tokenizer, "",
			readerDoc{id: "pinguino", text: map[string]string{"body": "el pingüino come"}},
			readerDoc{id: "otro", text: map[string]string{"body": "el perro come"}},
		)
		assertions.Equal([]string{"pinguino"}, queryIDs(t, reader, 0, textiplex.SortFieldBM25, false, "pingüino"))
		assertions.Equal([]string{"pinguino"}, queryIDs(t, reader, 0, textiplex.SortFieldBM25, false, "+body:pingüino"))
		assertions.Equal([]string{"otro"}, queryIDs(t, reader, 0, textiplex.SortFieldBM25, false, "+come -pingüino"))
	})
	t.Run("english", func(t *testing.T) {
		reader := openReader(t, en.Tokenizer, "",
			readerDoc{id: "zurich", text: map[string]string{"body": "Zürich"}},
			readerDoc{id: "tokyo", text: map[string]string{"body": "東京"}},
			readerDoc{id: "moscow", text: map[string]string{"body": "Москва"}},
			readerDoc{id: "creme", text: map[string]string{"body": "crème brûlée"}},
		)
		for query, want := range map[string]string{"Zürich": "zurich", "東京": "tokyo", "москва": "moscow", "+crème +brûlée": "creme"} {
			assert.New(t).Equal([]string{want}, queryIDs(t, reader, 0, textiplex.SortFieldBM25, false, query), query)
		}
	})
}

// Bare terms pinned to AllField were analyzed with the default tokenizer
// instead of that field's, so they missed its tokens.
func TestReaderAllFieldUsesItsTokenizer(t *testing.T) {
	t.Run("keyword field", func(t *testing.T) {
		reader := openReader(t, en.Tokenizer, "personal-id",
			readerDoc{id: "alice", keywords: map[string]string{"personal-id": "ID-001"}, text: map[string]string{"name": "Alice"}},
			readerDoc{id: "bob", keywords: map[string]string{"personal-id": "ID-002"}, text: map[string]string{"name": "Bob"}},
		)
		assert.New(t).Equal([]string{"alice"}, queryIDs(t, reader, 0, textiplex.SortFieldBM25, false, "ID-001"))
		assert.New(t).Equal([]string{"bob"}, queryIDs(t, reader, 0, textiplex.SortFieldBM25, false, "+ID-002"))
	})
	t.Run("integer field", func(t *testing.T) {
		reader := openReader(t, en.Tokenizer, "age",
			readerDoc{id: "a30", ints: map[string]int{"age": 30}},
			readerDoc{id: "a40", ints: map[string]int{"age": 40}},
		)
		assert.New(t).Equal([]string{"a30"}, queryIDs(t, reader, 0, textiplex.SortFieldBM25, false, "30"))
	})
	t.Run("field without its own tokenizer keeps the default", func(t *testing.T) {
		reader := openReader(t, en.Tokenizer, "name",
			readerDoc{id: "alice", text: map[string]string{"name": "Alice Smith"}},
		)
		assert.New(t).Equal([]string{"alice"}, queryIDs(t, reader, 0, textiplex.SortFieldBM25, false, "+ALICE +smith"))
	})
}

// A quoted value ranks the documents with the exact phrase first and the ones
// with its terms close together next. It returns the same documents as before:
// only their order depends on the positions.
func TestReaderPhrases(t *testing.T) {
	texts := []readerDoc{
		{id: "far", positions: map[string]string{"body": "new roads were opened last year outside of york"}},
		{id: "one", positions: map[string]string{"body": "a new house was sold in the north last year"}},
		{id: "exact", positions: map[string]string{"body": "she moved to a small flat in New York, alone"}},
		{id: "close", positions: map[string]string{"body": "the new mayor of york opened a small road alone"}},
		{id: "none", positions: map[string]string{"body": "nothing else happened that year"}},
	}
	plain := slices.Clone(texts)
	for i := range plain {
		plain[i].text, plain[i].positions = plain[i].positions, nil
	}
	reader, plainReader := openReader(t, en.Tokenizer, "", texts...), openReader(t, en.Tokenizer, "", plain...)
	pinned := openReader(t, en.Tokenizer, "body", texts...)

	for query, want := range map[string][]string{
		`"new york"`:            {"exact", "close", "far", "one"},
		`"New York"`:            {"exact", "close", "far", "one"},
		`body:"new york"`:       {"exact", "close", "far", "one"},
		`+"new york"`:           {"exact", "close", "far"},
		`+body:"new york"`:      {"exact", "close", "far"},
		`+"new york" -alone`:    {"far"},
		`new-york`:              {"exact", "close", "far", "one"},
		`"new york";0`:          {"close", "exact", "far", "one"},
		`+year -"new york"`:     {"none"},
		`+none:x || "new york"`: {"exact", "close", "far", "one"},
	} {
		t.Run(query, func(t *testing.T) {
			assertions := assert.New(t)
			got := queryIDs(t, reader, 0, textiplex.SortFieldBM25, false, query)
			if query == `"new york";0` {
				slices.Sort(got) // nothing scores
			}
			assertions.Equal(want, got)
			assertions.ElementsMatch(want, queryIDs(t, plainReader, 0, textiplex.SortFieldBM25, false, query), "same documents without positions")
		})
	}
	assert.New(t).Equal([]string{"exact", "close", "far", "one"}, queryIDs(t, pinned, 0, textiplex.SortFieldBM25, false, `"new york"`), "bare phrase pinned to AllField")
	assert.New(t).Equal([]string{"far", "one"}, queryIDs(t, reader, 2, textiplex.SortFieldBM25, false, `"new york"`), "skip")
}

// Segments indexed before positions were enabled merge with the ones after it:
// everything is found, and the phrase ranks the documents that have positions.
func TestReaderMergesSegmentsWithAndWithoutPositions(t *testing.T) {
	assertions := assert.New(t)

	w := textiplex.Writer{TemporaryDirectory: t.TempDir(), Directory: t.TempDir(), VerifySegments: true}
	tokenPool, fieldPool := pool.New[storage.TokenDefinition](64), pool.New[storage.FieldDefinition](64)
	for segment := range 5 {
		batch := fields.NewBatch(2)
		for _, doc := range []struct{ id, text string }{{"exact", "in new york today"}, {"words", "york in today new"}} {
			field := fieldPool.Get()
			if segment%2 == 0 {
				fields.TextField(field, tokenPool, "body", []byte(doc.text), en.Tokenizer)
			} else {
				fields.TextFieldWithPositions(field, tokenPool, "body", []byte(doc.text), en.Tokenizer)
			}
			batch.Insert(testsuite.MakeId(doc.id+"-"+string(rune('0'+segment))), 0, field)
		}
		assertions.NoError(w.Batch(batch))
	}
	if !assertions.NoError(w.Merge()) {
		return
	}
	reader := textiplex.Reader{DefaultTokenizer: en.Tokenizer}
	if !assertions.NoError(reader.Reset(w.Directory)) {
		return
	}
	defer reader.Close()
	assertions.NoError(reader.Storage.Verify())

	got := queryIDs(t, &reader, 0, textiplex.SortFieldBM25, false, `+"new york"`)
	if assertions.Len(got, 10) {
		assertions.ElementsMatch([]string{"exact-1", "exact-3"}, got[:2])
		assertions.ElementsMatch([]string{"words-1", "words-3"}, got[2:4])
	}
}

// The first searches without a field sorted the fields of the index, all of them at
// the same time and in the same place. It shows with -race.
func TestReaderConcurrentFirstSearches(t *testing.T) {
	assertions := assert.New(t)

	reader := openReader(t, en.Tokenizer, "",
		readerDoc{id: "fox", text: map[string]string{"title": "The fox", "body": "by the river"}},
	)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			ids, err := reader.QueryString(0, textiplex.SortFieldBM25, false, "fox")
			if assertions.NoError(err) {
				for id := range ids {
					assertions.Equal("fox", testsuite.IdName(id))
				}
			}
		})
	}
	wg.Wait()
}
