package docs_test

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/RogueTeam/textiplex/v2"
	"github.com/RogueTeam/textiplex/v2/fields"
	"github.com/RogueTeam/textiplex/v2/pool"
	"github.com/RogueTeam/textiplex/v2/query"
	"github.com/RogueTeam/textiplex/v2/storage"
	"github.com/RogueTeam/textiplex/v2/tokenizer"
	"github.com/RogueTeam/textiplex/v2/tokenizer/en"
	"github.com/RogueTeam/textiplex/v2/tokenizer/es"
	"github.com/RogueTeam/textiplex/v2/tokenizer/integer"
	"github.com/RogueTeam/textiplex/v2/tokenizer/keyword"
	"github.com/zeebo/xxh3"
)

// ---- product catalog ----

type Product struct {
	ID, Name, Description string
	Brand                 string
	Categories            []string
	Price                 int // in cents
	InStock               bool
}

// indexProducts writes the catalog as a new index in directory.
func indexProducts(directory string, products []Product) (err error) {
	tokens := pool.New[storage.TokenDefinition](4096)
	defs := pool.New[storage.FieldDefinition](1024)
	batch := fields.NewBatch(len(products))
	for _, product := range products {
		name, description := defs.Get(), defs.Get()
		size := fields.TextFieldWithPositions(name, tokens, "name", []byte(product.Name), en.Tokenizer)
		size += fields.TextField(description, tokens, "description", []byte(product.Description), en.Tokenizer)

		brand, price, stock := defs.Get(), defs.Get(), defs.Get()
		size += fields.KeywordField(brand, tokens, "brand", []byte(product.Brand))
		size += fields.IntegerField(price, tokens, "price", product.Price)
		size += fields.KeywordField(stock, tokens, "stock", strconv.AppendBool(nil, product.InStock))

		document := []*storage.FieldDefinition{name, description, brand, price, stock}
		for _, category := range product.Categories {
			field := defs.Get()
			size += fields.KeywordField(field, tokens, "category", []byte(category))
			document = append(document, field)
		}
		batch.Insert(storage.DocumentId{Value: storage.RawValueFrom(product.ID)}, size, document...)
	}
	writer := textiplex.Writer{Directory: directory, TemporaryDirectory: os.TempDir()}
	if err = writer.Batch(batch); err != nil {
		return err
	}
	return writer.Merge()
}

var productTokenizers = map[uint64]tokenizer.Tokenizer{
	xxh3.HashString("brand"):    keyword.Tokenizer,
	xxh3.HashString("category"): keyword.Tokenizer,
	xxh3.HashString("stock"):    keyword.Tokenizer,
	xxh3.HashString("price"):    integer.Tokenizer,
}

// ProductSearch is what the page of the shop sends.
type ProductSearch struct {
	Text      string
	Brand     string
	Category  string
	MaxPrice  int // in cents, zero for any
	ByPrice   bool
	Skip, Max int
}

func (s ProductSearch) Run(reader *textiplex.Reader) (ids []string, err error) {
	// Conditions do not count for the order: their weight is zero
	conditions := []string{"+stock:true;0"}
	if s.Brand != "" {
		conditions = append(conditions, "+brand:"+strconv.Quote(s.Brand)+";0")
	}
	if s.Category != "" {
		conditions = append(conditions, "+category:"+strconv.Quote(s.Category)+";0")
	}
	if s.MaxPrice > 0 {
		conditions = append(conditions, fmt.Sprintf("+price:<=%d;0", s.MaxPrice))
	}
	text := strings.Join(conditions, " ")
	if strings.TrimSpace(s.Text) != "" {
		// The words can be in the name, where they count more, or in the description
		typed := SearchBox(s.Text, false)
		text += " && name:" + typed + ";3 description:" + typed
	}

	sort := textiplex.SortFieldBM25
	if s.ByPrice {
		sort = textiplex.SortField(xxh3.HashString("price"))
	}
	found, err := reader.QueryString(uint(s.Skip), sort, false, text)
	if err != nil {
		return nil, err
	}
	for id := range found {
		if ids = append(ids, string(id)); len(ids) == s.Max {
			break
		}
	}
	return ids, nil
}

func Example_products() {
	directory, _ := os.MkdirTemp("", "products")
	defer os.RemoveAll(directory)
	err := indexProducts(directory, []Product{
		{"chair-1", "Oak dining chair", "A solid chair for the table.", "Norda", []string{"chairs", "dining"}, 12900, true},
		{"chair-2", "Folding chair", "Light, for the garden.", "Kaza", []string{"chairs", "garden"}, 2500, true},
		{"chair-3", "Oak rocking chair", "Slow evenings by the window.", "Norda", []string{"chairs"}, 24900, false},
		{"table-1", "Oak dining table", "Seats six. The chairs are sold apart.", "Norda", []string{"tables", "dining"}, 48000, true},
		{"lamp-1", "Desk lamp", "Warm light for reading.", "Kaza", []string{"lamps"}, 3900, true},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	reader := textiplex.Reader{DefaultTokenizer: en.Tokenizer, FieldTokenizers: productTokenizers}
	if err := reader.Reset(directory); err != nil {
		fmt.Println(err)
		return
	}
	defer reader.Close()
	// START
	for _, search := range []ProductSearch{
		{Text: "dining chair", Max: 10},
		{Text: "chair", MaxPrice: 10000, Max: 10},
		{Category: "dining", ByPrice: true, Max: 10},
		{Text: "light", Brand: "Kaza", Max: 1},
	} {
		ids, err := search.Run(&reader)
		fmt.Println(ids, err)
	}
	// END
	// Output:
	// [chair-1 table-1 chair-2] <nil>
	// [chair-2] <nil>
	// [chair-1 table-1] <nil>
	// [chair-2] <nil>
}

// ---- logs ----

type Event struct {
	ID, Level, Service, Message string
	At                          time.Time
}

// writeDay writes the events of one day as an index of its own, like
// logs/2024-05-01.
func writeDay(root string, day time.Time, events []Event) (err error) {
	directory := filepath.Join(root, day.Format(time.DateOnly))
	if err = os.MkdirAll(directory, 0o755); err != nil {
		return err
	}
	tokens := pool.New[storage.TokenDefinition](4096)
	defs := pool.New[storage.FieldDefinition](1024)
	batch := fields.NewBatch(len(events))
	for _, event := range events {
		level, service, message, at := defs.Get(), defs.Get(), defs.Get(), defs.Get()
		size := fields.KeywordField(level, tokens, "level", []byte(event.Level))
		size += fields.KeywordField(service, tokens, "service", []byte(event.Service))
		size += fields.TextField(message, tokens, "message", []byte(event.Message), en.Tokenizer)
		size += fields.TimeField(at, tokens, "at", event.At.Truncate(time.Second))
		batch.Insert(storage.DocumentId{Value: storage.RawValueFrom(event.ID)}, size, level, service, message, at)
	}
	writer := textiplex.Writer{Directory: directory, TemporaryDirectory: os.TempDir()}
	if err = writer.Batch(batch); err != nil {
		return err
	}
	return writer.Merge()
}

// latest returns the last events that a query finds, the most recent first. It
// opens the days from the last one back, and stops when it has enough.
func latest(root, text string, most int) (ids []string, err error) {
	days, err := os.ReadDir(root) // sorted by name, which is by date
	if err != nil {
		return nil, err
	}
	for _, day := range slices.Backward(days) {
		reader := textiplex.Reader{
			DefaultTokenizer: en.Tokenizer,
			FieldTokenizers: map[uint64]tokenizer.Tokenizer{
				xxh3.HashString("level"):   keyword.Tokenizer,
				xxh3.HashString("service"): keyword.Tokenizer,
				xxh3.HashString("at"):      Timestamps,
			},
		}
		if err = reader.Reset(filepath.Join(root, day.Name())); err != nil {
			return nil, err
		}
		found, err := reader.QueryString(0, textiplex.SortField(xxh3.HashString("at")), true, text)
		if err == nil {
			for id := range found {
				if len(ids) == most {
					break
				}
				ids = append(ids, string(id))
			}
		}
		reader.Close()
		if err != nil || len(ids) == most {
			return ids, err
		}
	}
	return ids, nil
}

func Example_logs() {
	root, _ := os.MkdirTemp("", "logs")
	defer os.RemoveAll(root)
	at := func(day, hour int) time.Time { return time.Date(2024, 5, day, hour, 0, 0, 0, time.UTC) }
	for day, events := range map[int][]Event{
		1: {
			{"a1", "error", "billing", "timeout talking to the bank", at(1, 9)},
			{"a2", "info", "billing", "payment received", at(1, 10)},
		},
		2: {
			{"b1", "error", "search", "index not found", at(2, 8)},
			{"b2", "error", "billing", "timeout talking to the bank", at(2, 12)},
			{"b3", "warning", "billing", "slow answer from the bank", at(2, 15)},
		},
	} {
		if err := writeDay(root, at(day, 0), events); err != nil {
			fmt.Println(err)
			return
		}
	}
	// START
	fmt.Println(latest(root, "+level:error", 2))
	fmt.Println(latest(root, "+service:billing +bank", 10))
	fmt.Println(latest(root, `+at:>="2024-05-02T10:00:00Z"`, 10))
	// END
	// Output:
	// [b2 b1] <nil>
	// [b3 b2 a1] <nil>
	// [b3 b2] <nil>
}

// ---- autocomplete ----

// prefixLimits returns the range of the values that start with prefix. The high
// limit is out of it: "har" goes up to "has".
func prefixLimits(prefix string) (low, high []byte) {
	low, high = []byte(prefix), []byte(prefix)
	for i := len(high) - 1; i >= 0; i-- {
		if high[i] < 0xff {
			high[i]++
			return low, high[:i+1]
		}
	}
	return low, nil // no limit
}

// Suggest returns the terms of a field that start with prefix, the ones in more
// documents first.
func Suggest(index *storage.Storage, field, prefix string, most int) (words []string) {
	terms, found := index.Fields.Map[xxh3.HashString(field)]
	if !found || prefix == "" {
		return nil
	}
	low, high := prefixLimits(prefix)
	var matches []*storage.Token
	for term := range terms.Tokens.IterBytes(low, high) {
		if bytes.HasPrefix(term.Value.Bytes(), low) {
			matches = append(matches, term)
		}
	}
	slices.SortFunc(matches, func(a, b *storage.Token) int {
		return cmp.Or(cmp.Compare(b.FrequencyCount, a.FrequencyCount), storage.CompareTokens(*a, *b))
	})
	for _, term := range matches[:min(most, len(matches))] {
		words = append(words, string(term.Value.Bytes()))
	}
	return words
}

func Example_suggest() {
	reader := openLibrary()
	defer reader.Close()

	fmt.Println(Suggest(&reader.Storage, "summary", "ma", 5))
	fmt.Println(Suggest(&reader.Storage, "genre", "e", 5))
	// Output:
	// [map]
	// [essay]
}

func Example_prefixQuery() {
	reader := openLibrary()
	defer reader.Close()
	// START
	// Titles with "old" and a word that starts with "ki", which is being typed
	low, high := prefixLimits("ki")
	title := xxh3.HashString("title")
	var q query.SimpleQuery
	q.Musts.FieldKeyword(title, []byte("old"), 1, 0)
	q.Musts.FieldRange(title, low, high, query.RangeCaptureModeLeft, 1)

	ids, err := reader.Query(0, textiplex.SortFieldBM25, false, []*query.SimpleQuery{&q})
	// END
	if err != nil {
		fmt.Println(err)
		return
	}
	for id := range ids {
		fmt.Printf("%s\n", id)
	}
	// Output:
	// kitchen
}

// ---- highlighting ----

// Highlight returns text as HTML, with a <mark> around the words whose terms are
// in the query. analyze is the tokenizer of the field.
func Highlight(text string, terms map[string]bool, analyze tokenizer.Tokenizer) (marked string) {
	var out strings.Builder
	last := 0
	for token := range analyze([]byte(text)) {
		start := int(token.Offset)
		if !terms[string(token.Value)] || start < last {
			continue
		}
		// The token says where its word starts. It ends with its last letter
		end := start
		for end < len(text) {
			letter, size := utf8.DecodeRuneInString(text[end:])
			if !unicode.IsLetter(letter) && !unicode.IsDigit(letter) {
				break
			}
			end += size
		}
		out.WriteString(html.EscapeString(text[last:start]))
		out.WriteString("<mark>" + html.EscapeString(text[start:end]) + "</mark>")
		last = end
	}
	out.WriteString(html.EscapeString(text[last:]))
	return out.String()
}

func Example_highlight() {
	// The terms of what was typed, cut like the text
	terms := make(map[string]bool)
	for token := range en.Tokenizer([]byte("harbor light")) {
		terms[string(token.Value)] = true
	}
	fmt.Println(Highlight("Ferry <pilots> miss the Harbor lights.", terms, en.Tokenizer))
	// Output:
	// Ferry &lt;pilots&gt; miss the <mark>Harbor</mark> <mark>lights</mark>.
}

// hasPhrase tells whether a document has terms one right after the other. The
// field needs positions, and document is its place in the index.
func hasPhrase(index *storage.Storage, field uint64, terms []string, document uint32) (found bool) {
	vocabulary, found := index.Fields.Map[field]
	if !found || len(terms) == 0 {
		return false
	}
	var starts []uint32 // where the phrase can still start
	for place, term := range terms {
		token, found := vocabulary.Tokens.GetString(term)
		if !found {
			return false
		}
		i, found := index.FrequenciesOf(token).BinarySearch(document)
		if !found {
			return false
		}
		positions, _ := index.PositionsOf(token, i)
		if place == 0 {
			starts = slices.Clone(positions)
			continue
		}
		starts = slices.DeleteFunc(starts, func(start uint32) bool {
			_, found := slices.BinarySearch(positions, start+uint32(place))
			return !found
		})
	}
	return len(starts) > 0
}

func Example_exactPhrase() {
	reader := openLibrary()
	defer reader.Close()
	summary := xxh3.HashString("summary")
	// START
	terms := []string{"harbor", "light"}

	var q query.SimpleQuery
	for _, term := range terms {
		q.Musts.FieldKeyword(summary, []byte(term), 1, 0)
	}
	var ctx query.QueryContext
	queries := []*query.SimpleQuery{&q}
	reader.Searcher.FilterDocuments(&ctx, queries)
	reader.Searcher.BM25Score(&ctx, queries)
	for _, score := range reader.Searcher.ResolveScores(&ctx, false) {
		if hasPhrase(&reader.Storage, summary, terms, score.Index) {
			fmt.Printf("%s\n", reader.Storage.DocumentsIds[score.Index].Value.Bytes())
		}
	}
	// END
	// Output:
	// harbor
}

// ---- several languages ----

func Example_languages() {
	tokens := pool.New[storage.TokenDefinition](64)
	defs := pool.New[storage.FieldDefinition](64)
	batch := fields.NewBatch(2)
	// START
	// The fields of each language, and how to read them
	languages := map[string]tokenizer.Tokenizer{
		"en": en.Tokenizer,
		"es": es.Tokenizer,
	}
	for _, page := range []struct{ id, language, title string }{
		{"lights", "en", "The lights of the harbor"},
		{"luces", "es", "Las luces del puerto"},
	} {
		title := defs.Get()
		size := fields.TextField(title, tokens, "title_"+page.language, []byte(page.title), languages[page.language])
		batch.Insert(storage.DocumentId{Value: storage.RawValueFrom(page.id)}, size, title)
	}
	fieldTokenizers := make(map[uint64]tokenizer.Tokenizer)
	for language, analyze := range languages {
		fieldTokenizers[xxh3.HashString("title_"+language)] = analyze
	}

	// Search what was typed in all of them
	search := func(typed string) (query string) {
		for language := range languages {
			query += " title_" + language + ":" + SearchBox(typed, false)
		}
		return query
	}
	// END
	reader := indexBatch(batch, fieldTokenizers)
	defer reader.Close()
	for _, typed := range []string{"harbors", "puertos"} {
		ids, err := reader.QueryString(0, textiplex.SortFieldBM25, false, search(typed))
		if err != nil {
			fmt.Println(err)
			return
		}
		for id := range ids {
			fmt.Printf("%s: %s\n", typed, id)
		}
	}
	// Output:
	// harbors: lights
	// puertos: luces
}

// ---- search service ----

// Server answers /search?q=words&page=2 with the ids of the results in JSON.
type Server struct {
	Reader textiplex.Reader
}

const pageSize = 20

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	typed := r.FormValue("q")
	if len(typed) > 200 {
		http.Error(w, "the search is too long", http.StatusBadRequest)
		return
	}
	page, _ := strconv.Atoi(r.FormValue("page"))
	page = min(max(page, 1), 50)

	found, err := s.Reader.QueryString(uint((page-1)*pageSize), textiplex.SortFieldBM25, false, SearchBox(typed, true))
	if err != nil {
		http.Error(w, "the search is not available", http.StatusServiceUnavailable)
		return
	}
	ids := make([]string, 0, pageSize)
	for id := range found {
		if ids = append(ids, string(id)); len(ids) == pageSize {
			break
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(ids)
}

// Open changes the index for the one in directory. If that one is not good, the
// current one stays.
func (s *Server) Open(directory string) (err error) {
	var trial textiplex.Reader
	if err = trial.Reset(directory); err != nil {
		return err
	}
	if err = trial.Close(); err != nil {
		return err
	}
	return s.Reader.Reset(directory)
}

func Example_service() {
	directory, _ := os.MkdirTemp("", "library")
	defer os.RemoveAll(directory)
	if err := indexLibrary(directory); err != nil {
		fmt.Println(err)
		return
	}
	server := &Server{Reader: textiplex.Reader{DefaultTokenizer: en.Tokenizer, FieldTokenizers: libraryTokenizers}}
	if err := server.Open(directory); err != nil {
		fmt.Println(err)
		return
	}
	defer server.Reader.Close()

	for _, address := range []string{"/search?q=new+york", "/search?q=old+%22kitchen", "/search?q=nothing+here"} {
		answer := httptest.NewRecorder()
		server.ServeHTTP(answer, httptest.NewRequest("GET", address, nil))
		fmt.Print(answer.Code, " ", answer.Body)
	}
	fmt.Println(server.Open("/nowhere") != nil)
	// Output:
	// 200 ["harbor","york","letters"]
	// 200 ["kitchen"]
	// 200 []
	// true
}
