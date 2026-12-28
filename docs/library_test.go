package docs_test

import (
	"os"
	"time"
	"uuid"

	"github.com/RogueTeam/textiplex/v2"
	"github.com/RogueTeam/textiplex/v2/fields"
	"github.com/RogueTeam/textiplex/v2/pool"
	"github.com/RogueTeam/textiplex/v2/storage"
	"github.com/RogueTeam/textiplex/v2/tokenizer"
	"github.com/RogueTeam/textiplex/v2/tokenizer/date"
	"github.com/RogueTeam/textiplex/v2/tokenizer/duration"
	"github.com/RogueTeam/textiplex/v2/tokenizer/en"
	"github.com/RogueTeam/textiplex/v2/tokenizer/floating"
	"github.com/RogueTeam/textiplex/v2/tokenizer/integer"
	"github.com/RogueTeam/textiplex/v2/tokenizer/keyword"
	"github.com/RogueTeam/textiplex/v2/tokenizer/unsigned"
	"github.com/zeebo/xxh3"
)

// The sample library that the examples and the query tables of the documentation
// search. docs/searching/sample-library.html shows it: change both together.

type Book struct {
	ID                     uuid.UUID
	Name                   string // short, for the results in these pages
	Title, Summary, Author string
	Genre, Code            string
	Year, Floor            int
	Pages                  uint
	Rating                 float64
	Added                  time.Time
	Loan                   time.Duration
}

const day = 24 * time.Hour

var library = []Book{
	{uuid.MustParse("b7d1c0c4-5c0e-4f0a-9a53-2e6f1d8b7c10"), "harbor",
		"The Lights of New York Harbor", "A retired ferry pilot returns to New York and finds the harbor lights have gone dark.",
		"Clara Reyes", "novel", "NV-101", 1952, 2, 320, 4.5, time.Date(2024, 1, 10, 9, 30, 0, 0, time.UTC), 14 * day},
	{uuid.MustParse("3f9a2e77-81b4-4c2d-8e15-6b0c94d2a5f3"), "york",
		"York: A New Guide to an Old City", "Walks through the medieval walls of York, with new maps.",
		"Peter Hale", "guide", "GD-007", 2015, 1, 180, 3.8, time.Date(2024, 1, 10, 18, 0, 0, 0, time.UTC), 7 * day},
	{uuid.MustParse("d02b6f8e-7a39-4e61-b4c8-19f5e3a07d42"), "foxes",
		"Running with Foxes", "Twelve essays about the foxes that live at the edge of the city.",
		"Ana Torres", "essay", "ES-220", 1998, 0, 96, 4.9, time.Date(2023, 12, 31, 0, 0, 0, 0, time.UTC), 14 * day},
	{uuid.MustParse("8c5e41a9-0d72-4b96-a3f1-c27d60b9e854"), "runner",
		"The Quick Runner", "A messenger runs from city to city with a letter nobody wants to read.",
		"Samuel Osei", "novel", "NV-102", 2020, 2, 250, 2.7, time.Date(2024, 2, 14, 0, 0, 0, 0, time.UTC), 3 * day},
	{uuid.MustParse("1a64f0d3-9e2b-47c5-bd80-f3817ac5629e"), "kitchen",
		"The Old Kitchen", "Bread, soups and slow cooking from a farm that never had electric lights.",
		"Clara Reyes", "cookbook", "CK-314", 1987, -1, 410, 4.5, time.Date(2022, 6, 1, 0, 0, 0, 0, time.UTC), 2 * day},
	{uuid.MustParse("e49b3c15-62fd-4a08-97be-508a1fd7c3b6"), "atlas",
		"Atlas of Forgotten Harbors", "Maps of the harbors that disappeared when the sea moved.",
		"Ingrid Nilsen", "guide", "GD-052", 1931, -1, 512, 4.1, time.Date(2021, 3, 20, 0, 0, 0, 0, time.UTC), 0},
	{uuid.MustParse("5270d9ab-c4e8-4136-8f2c-ab93e74d10f7"), "letters",
		"Letters from New Orleans to York", "Two brothers write to each other across the ocean for thirty years.",
		"Julien Moreau", "novel", "NV-009", 1974, 2, 288, 3.3, time.Date(2024, 1, 11, 0, 0, 0, 0, time.UTC), 14 * day},
	{uuid.MustParse("96e3785f-1b0a-4dc9-a7d6-04cb52f8e93a"), "clock",
		"How a Clock Works", "Gears, springs and patience: repair an old clock with simple tools.",
		"Ingrid Nilsen", "guide", "GD-120", 2008, 1, 144, 4.0, time.Date(2024, 3, 5, 0, 0, 0, 0, time.UTC), 7 * day},
}

// books finds a book by its id. In a program of yours this is the database.
var books = make(map[uuid.UUID]Book)

func init() {
	for _, book := range library {
		books[book.ID] = book
	}
}

// indexLibrary writes the library as one segment in directory.
func indexLibrary(directory string) (err error) {
	tokens := pool.New[storage.TokenDefinition](1024)
	defs := pool.New[storage.FieldDefinition](1024)
	batch := fields.NewBatch(len(library))
	for _, book := range library {
		title, summary, author := defs.Get(), defs.Get(), defs.Get()
		size := fields.TextFieldWithPositions(title, tokens, "title", []byte(book.Title), en.Tokenizer)
		size += fields.TextFieldWithPositions(summary, tokens, "summary", []byte(book.Summary), en.Tokenizer)
		size += fields.TextField(author, tokens, "author", []byte(book.Author), en.Tokenizer)

		genre, code := defs.Get(), defs.Get()
		size += fields.KeywordField(genre, tokens, "genre", []byte(book.Genre))
		size += fields.KeywordField(code, tokens, "code", []byte(book.Code))

		year, floor, pages, rating := defs.Get(), defs.Get(), defs.Get(), defs.Get()
		size += fields.IntegerField(year, tokens, "year", book.Year)
		size += fields.IntegerField(floor, tokens, "floor", book.Floor)
		size += fields.UnsignedIntegerField(pages, tokens, "pages", book.Pages)
		size += fields.FloatField(rating, tokens, "rating", book.Rating)

		added, loan := defs.Get(), defs.Get()
		size += fields.TimeField(added, tokens, "added", book.Added)
		size += fields.DurationField(loan, tokens, "loan", book.Loan)

		batch.Insert(book.ID, size,
			title, summary, author, genre, code, year, floor, pages, rating, added, loan)
	}

	writer := textiplex.Writer{Directory: directory, TemporaryDirectory: directory}
	return writer.Batch(batch)
}

// libraryTokenizers analyzes the values of a query like indexLibrary analyzed
// the books. The fields that are not here are English text, the default.
var libraryTokenizers = map[uint64]tokenizer.Tokenizer{
	xxh3.HashString("genre"):  keyword.Tokenizer,
	xxh3.HashString("code"):   keyword.Tokenizer,
	xxh3.HashString("year"):   integer.Tokenizer,
	xxh3.HashString("floor"):  integer.Tokenizer,
	xxh3.HashString("pages"):  unsigned.Tokenizer,
	xxh3.HashString("rating"): floating.Tokenizer,
	xxh3.HashString("added"):  date.Tokenizer,
	xxh3.HashString("loan"):   duration.Tokenizer,
}

// openLibrary indexes the library in a temporary directory and opens it. The
// directory is gone right away: the index stays mapped until the reader closes.
func openLibrary() (reader *textiplex.Reader) {
	directory, err := os.MkdirTemp("", "library")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(directory)
	if err = indexLibrary(directory); err != nil {
		panic(err)
	}
	reader = &textiplex.Reader{DefaultTokenizer: en.Tokenizer, FieldTokenizers: libraryTokenizers}
	if err = reader.Reset(directory); err != nil {
		panic(err)
	}
	return reader
}
