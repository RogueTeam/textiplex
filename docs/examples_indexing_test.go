package docs_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"iter"
	"os"
	"path/filepath"
	"sync"
	"time"
	"uuid"

	"github.com/RogueTeam/textiplex/v2"
	"github.com/RogueTeam/textiplex/v2/fields"
	"github.com/RogueTeam/textiplex/v2/pool"
	"github.com/RogueTeam/textiplex/v2/storage"
	"github.com/RogueTeam/textiplex/v2/tokenizer"
	"github.com/RogueTeam/textiplex/v2/tokenizer/date"
	"github.com/RogueTeam/textiplex/v2/tokenizer/en"
	"github.com/RogueTeam/textiplex/v2/tokenizer/integer"
	"github.com/RogueTeam/textiplex/v2/tokenizer/keyword"
	"github.com/zeebo/xxh3"
)

// indexBatch writes batch as the only segment of a new directory and opens it.
// The examples about fields use it to get to the point.
func indexBatch(batch *fields.Batch, tokenizers map[uint64]tokenizer.Tokenizer) (reader *textiplex.Reader) {
	directory, err := os.MkdirTemp("", "example")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(directory) // the reader keeps the file mapped
	writer := textiplex.Writer{Directory: directory, TemporaryDirectory: directory}
	if err = writer.Batch(batch); err != nil {
		panic(err)
	}
	reader = &textiplex.Reader{DefaultTokenizer: en.Tokenizer, FieldTokenizers: tokenizers}
	if err = reader.Reset(directory); err != nil {
		panic(err)
	}
	return reader
}

// NumberID makes the id of a document from its number, and IDNumber gets it back.
func NumberID(number uint64) (id uuid.UUID) {
	binary.BigEndian.PutUint64(id[8:], number)
	return id
}

func IDNumber(id uuid.UUID) (number uint64) {
	return binary.BigEndian.Uint64(id[8:])
}

// TextID makes an id from a text of up to 16 bytes, and IDText gets it back.
func TextID(text string) (id uuid.UUID) {
	if len(text) > len(id) {
		// Cutting it could give the id of another document
		panic(text + " does not fit in an id")
	}
	copy(id[:], text)
	return id
}

func IDText(id uuid.UUID) (text string) {
	return string(bytes.TrimRight(id[:], "\x00"))
}

// KeyID makes an id from a text of any length. The same text always gives the same
// id, and there is no way back from it.
func KeyID(key string) (id uuid.UUID) {
	hash := sha256.Sum256([]byte(key))
	return uuid.UUID(hash[:16])
}

func Example_ids() {
	number := NumberID(1250)
	fmt.Println(number, IDNumber(number))

	code := TextID("NV-101")
	fmt.Println(code, IDText(code))

	fmt.Println(KeyID("contracts/CO1.PCCNTR.123456"))
	// Output:
	// 00000000-0000-0000-0000-0000000004e2 1250
	// 4e562d31-3031-0000-0000-000000000000 NV-101
	// 64f5d8e8-d1eb-16bf-4f38-efa92ed841a6
}

// show prints the documents that a query returns: the ones of the library by their
// name, and the rest by the text that their id is made of.
func show(reader *textiplex.Reader, query string) {
	ids, err := reader.QueryString(0, textiplex.SortFieldBM25, false, query)
	if err != nil {
		fmt.Println(query+":", err)
		return
	}
	fmt.Print(query, ":")
	for id := range ids {
		name := IDText(id)
		if book, found := books[id]; found {
			name = book.Name
		}
		fmt.Printf(" %s", name)
	}
	fmt.Println()
}

func Example_document() {
	tokens := pool.New[storage.TokenDefinition](1024)
	defs := pool.New[storage.FieldDefinition](1024)
	batch := fields.NewBatch(1)
	// START
	title, genre, year := defs.Get(), defs.Get(), defs.Get()

	size := fields.TextField(title, tokens, "title", []byte("The Old Kitchen"), en.Tokenizer)
	size += fields.KeywordField(genre, tokens, "genre", []byte("cookbook"))
	size += fields.IntegerField(year, tokens, "year", 1987)

	id := uuid.New() // or the one it has in your database
	batch.Insert(id, size, title, genre, year)
	// END
	fmt.Println(len(batch.Documents))
	// Output:
	// 1
}

func Example_textField() {
	tokens := pool.New[storage.TokenDefinition](64)
	var field storage.FieldDefinition
	fields.TextField(&field, tokens, "body", []byte("The foxes met another Fox at the old harbor."), en.Tokenizer)

	fmt.Println(field.Length, "tokens,", len(field.Tokens), "different ones")
	for _, token := range field.Tokens {
		fmt.Printf("%-8s %d\n", token.Value, token.Frequency)
	}
	// Output:
	// 9 tokens, 7 different ones
	// another  1
	// at       1
	// fox      2
	// harbor   1
	// met      1
	// old      1
	// the      2
}

func Example_tags() {
	tokens := pool.New[storage.TokenDefinition](64)
	defs := pool.New[storage.FieldDefinition](64)
	batch := fields.NewBatch(2)
	for id, tags := range map[string][]string{
		"post-1": {"go", "search"},
		"post-2": {"go", "Linux"},
	} {
		var size uint64
		var document []*storage.FieldDefinition
		for _, tag := range tags {
			field := defs.Get()
			size += fields.KeywordField(field, tokens, "tag", []byte(tag))
			document = append(document, field)
		}
		batch.Insert(TextID(id), size, document...)
	}

	reader := indexBatch(batch, map[uint64]tokenizer.Tokenizer{xxh3.HashString("tag"): keyword.Tokenizer})
	defer reader.Close()
	show(reader, "+tag:go +tag:search")
	show(reader, "tag:Linux")
	show(reader, "tag:linux")
	// Output:
	// +tag:go +tag:search: post-1
	// tag:Linux: post-2
	// tag:linux:
}

func Example_numbers() {
	tokens := pool.New[storage.TokenDefinition](64)
	defs := pool.New[storage.FieldDefinition](64)
	batch := fields.NewBatch(3)
	for city, degrees := range map[string]int{"Oslo": -7, "Bogota": 14, "Dubai": 38} {
		field := defs.Get()
		size := fields.IntegerField(field, tokens, "degrees", degrees)
		batch.Insert(TextID(city), size, field)
	}

	reader := indexBatch(batch, map[uint64]tokenizer.Tokenizer{xxh3.HashString("degrees"): integer.Tokenizer})
	defer reader.Close()
	show(reader, "degrees:14")
	show(reader, `degrees:<"-5"`)
	show(reader, "+degrees:>=0 +degrees:<30")
	// Output:
	// degrees:14: Bogota
	// degrees:<"-5": Oslo
	// +degrees:>=0 +degrees:<30: Bogota
}

func Example_dates() {
	tokens := pool.New[storage.TokenDefinition](64)
	defs := pool.New[storage.FieldDefinition](64)
	batch := fields.NewBatch(3)
	for id, at := range map[string]time.Time{
		"midnight":  time.Date(2024, 5, 1, 0, 0, 0, 0, time.UTC),
		"afternoon": time.Date(2024, 5, 1, 16, 45, 0, 0, time.UTC),
		"next-day":  time.Date(2024, 5, 2, 0, 0, 0, 0, time.UTC),
	} {
		field := defs.Get()
		size := fields.TimeField(field, tokens, "at", at)
		batch.Insert(TextID(id), size, field)
	}

	reader := indexBatch(batch, map[uint64]tokenizer.Tokenizer{xxh3.HashString("at"): date.Tokenizer})
	defer reader.Close()
	// A date is an instant: its first one, in UTC
	show(reader, "at:2024-05-01")
	// The whole day is a range
	byTime := textiplex.SortField(xxh3.HashString("at"))
	ids, _ := reader.QueryString(0, byTime, false, "+at:>=2024-05-01 +at:<2024-05-02")
	for id := range ids {
		fmt.Print(IDText(id), " ")
	}
	// Output:
	// at:2024-05-01: midnight
	// midnight afternoon
}

func Example_positions() {
	text := "York is old. New York is not."

	tokens := pool.New[storage.TokenDefinition](64)
	defs := pool.New[storage.FieldDefinition](64)
	batch := fields.NewBatch(1)
	body := defs.Get()
	size := fields.TextFieldWithPositions(body, tokens, "body", []byte(text), en.Tokenizer)
	batch.Insert(TextID("cities"), size, body)
	reader := indexBatch(batch, nil)
	defer reader.Close()

	// START
	index := &reader.Storage
	field := index.Fields.Map[xxh3.HashString("body")]
	token, found := field.Tokens.GetString("york") // as the tokenizer returns it
	if !found {
		return
	}
	for i, frequency := range index.FrequenciesOf(token) {
		id := index.DocumentsIds[frequency.DocumentIndex]
		positions, offsets := index.PositionsOf(token, i)
		fmt.Printf("%s: %d times, tokens %v, bytes %v\n", IDText(id), frequency.Frequency, positions, offsets)
	}
	// END
	// Output:
	// cities: 2 times, tokens [0 4], bytes [0 17]
}

func Example_batches() {
	directory, _ := os.MkdirTemp("", "index")
	defer os.RemoveAll(directory)
	documents := func(yield func(id uuid.UUID, text string) bool) {
		for range 1000 {
			if !yield(uuid.New(), "a document that comes from somewhere else") {
				return
			}
		}
	}
	const maxBatchSize = 100_000 // 1 << 30 for a real one
	// START
	writer := textiplex.Writer{Directory: directory, TemporaryDirectory: directory}
	tokens := pool.New[storage.TokenDefinition](4096)
	defs := pool.New[storage.FieldDefinition](1024)
	batch := fields.NewBatch(1024)

	flush := func() (err error) {
		if len(batch.Documents) == 0 {
			return nil
		}
		err = writer.Batch(batch)
		batch.Reset()
		return err
	}
	for id, text := range documents {
		body := defs.Get()
		size := fields.TextField(body, tokens, "body", []byte(text), en.Tokenizer)
		batch.Insert(id, size, body)

		if batch.Size >= maxBatchSize {
			if err := flush(); err != nil {
				fmt.Println(err)
				return
			}
		}
	}
	if err := flush(); err != nil {
		fmt.Println(err)
		return
	}
	// END
	segments, _ := os.ReadDir(directory)
	fmt.Println(len(segments), "segments")
	// Output:
	// 5 segments
}

func Example_writer() {
	directory, _ := os.MkdirTemp("", "index")
	defer os.RemoveAll(directory)
	scratch, _ := os.MkdirTemp("", "scratch")
	defer os.RemoveAll(scratch)
	const workers = 4
	texts := make(chan string)
	go func() {
		defer close(texts)
		for i := range 100 {
			texts <- fmt.Sprintf("text number %d", i)
		}
	}()
	// START
	writer := textiplex.Writer{Directory: directory, TemporaryDirectory: scratch}

	var wg sync.WaitGroup
	errs := make([]error, workers)
	for worker := range workers {
		wg.Go(func() {
			// Pools and batches are not shared: every goroutine has its own
			tokens := pool.New[storage.TokenDefinition](4096)
			defs := pool.New[storage.FieldDefinition](1024)
			batch := fields.NewBatch(1024)
			for text := range texts {
				body := defs.Get()
				size := fields.TextField(body, tokens, "body", []byte(text), en.Tokenizer)
				batch.Insert(uuid.New(), size, body)
			}
			if len(batch.Documents) > 0 {
				errs[worker] = writer.Batch(batch)
			}
		})
	}
	wg.Wait() // Merge must not run while a Batch does
	if err := errors.Join(errs...); err != nil {
		fmt.Println(err)
		return
	}
	if err := writer.Merge(); err != nil {
		fmt.Println(err)
		return
	}
	// END
	var index storage.Storage
	segments, _ := os.ReadDir(directory)
	if err := index.Load(directory + "/" + segments[0].Name()); err != nil {
		fmt.Println(err)
		return
	}
	defer index.Close()
	fmt.Println(len(segments), "segment with", len(index.DocumentsIds), "documents")
	// Output:
	// 1 segment with 100 documents
}

// LowercaseKeyword is keyword.Tokenizer for a field indexed in lower case.
func LowercaseKeyword(value []byte) iter.Seq[*tokenizer.Token] {
	return keyword.Tokenizer(bytes.ToLower(value))
}

func Example_lowercaseKeyword() {
	tokens := pool.New[storage.TokenDefinition](64)
	defs := pool.New[storage.FieldDefinition](64)
	batch := fields.NewBatch(2)
	for _, genre := range []string{"Novel", "NOVEL"} {
		field := defs.Get()
		size := fields.KeywordField(field, tokens, "genre", bytes.ToLower([]byte(genre)))
		batch.Insert(TextID("a "+genre), size, field)
	}

	reader := indexBatch(batch, map[uint64]tokenizer.Tokenizer{xxh3.HashString("genre"): LowercaseKeyword})
	defer reader.Close()
	show(reader, "+genre:novel")
	// Output:
	// +genre:novel: a Novel a NOVEL
}

// writeIndex makes a complete index of texts in a new directory.
func writeIndex(directory string, texts ...string) (err error) {
	if err = os.MkdirAll(directory, 0o755); err != nil {
		return err
	}
	tokens := pool.New[storage.TokenDefinition](1024)
	defs := pool.New[storage.FieldDefinition](1024)
	batch := fields.NewBatch(len(texts))
	for _, text := range texts {
		body := defs.Get()
		size := fields.TextField(body, tokens, "body", []byte(text), en.Tokenizer)
		batch.Insert(TextID(text), size, body)
	}
	writer := textiplex.Writer{Directory: directory, TemporaryDirectory: os.TempDir()}
	if err = writer.Batch(batch); err != nil {
		return err
	}
	return writer.Merge()
}

func Example_swap() {
	root, _ := os.MkdirTemp("", "catalog")
	defer os.RemoveAll(root)
	current, next := filepath.Join(root, "index-1"), filepath.Join(root, "index-2")
	if err := writeIndex(current, "old price list"); err != nil {
		fmt.Println(err)
		return
	}
	reader := textiplex.Reader{DefaultTokenizer: en.Tokenizer}
	if err := reader.Reset(current); err != nil {
		fmt.Println(err)
		return
	}
	defer reader.Close()
	show(&reader, "list")
	// START
	// Searches keep using the current index while the next one is written
	if err := writeIndex(next, "new price list", "new stock list"); err != nil {
		fmt.Println(err)
		return
	}

	// A Reset that fails leaves the reader closed: try the new index first
	var trial textiplex.Reader
	if err := trial.Reset(next); err != nil {
		fmt.Println(err)
		return
	}
	trial.Close()

	if err := reader.Reset(next); err != nil {
		fmt.Println(err)
		return
	}
	os.RemoveAll(current)
	// END
	show(&reader, "list")
	// Output:
	// list: old price list
	// list: new price list new stock list
}
