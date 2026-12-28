package docs_test

import (
	"fmt"
	"iter"
	"time"
	"unicode/utf8"

	"github.com/RogueTeam/textiplex/v2/fields"
	"github.com/RogueTeam/textiplex/v2/numeric"
	"github.com/RogueTeam/textiplex/v2/pool"
	"github.com/RogueTeam/textiplex/v2/storage"
	"github.com/RogueTeam/textiplex/v2/tokenizer"
	"github.com/RogueTeam/textiplex/v2/tokenizer/en"
	"github.com/zeebo/xxh3"
)

// Plain cuts a text in words in lower case and keeps their endings. It works for
// any language that separates words with spaces.
func Plain(in []byte) iter.Seq[*tokenizer.Token] {
	return tokenizer.TokenizeWithStemmer(in, func(word []byte) (term []byte, owned bool) {
		return tokenizer.FinishStemmer(word, len(word), en.Fold)
	})
}

func Example_plain() {
	for token := range Plain([]byte("Über die Brücken von Königsberg")) {
		fmt.Printf("%s ", token.Value)
	}
	// Output:
	// über die brücken von königsberg
}

// Timestamps reads a time as RFC 3339 writes it, or a date like date.Tokenizer.
// It is for the fields of fields.TimeField.
func Timestamps(in []byte) iter.Seq[*tokenizer.Token] {
	return func(yield func(*tokenizer.Token) bool) {
		at, err := time.Parse(time.RFC3339, string(in))
		if err != nil {
			at, err = time.Parse(time.DateOnly, string(in))
		}
		if err != nil {
			return // no term: the condition is not there
		}
		value := make([]byte, 8)
		numeric.PutSortableInteger(value, at.UnixNano())
		yield(&tokenizer.Token{Value: value})
	}
}

func Example_timestamps() {
	tokens := pool.New[storage.TokenDefinition](64)
	defs := pool.New[storage.FieldDefinition](64)
	batch := fields.NewBatch(2)
	for id, hour := range map[string]int{"morning": 9, "afternoon": 16} {
		field := defs.Get()
		size := fields.TimeField(field, tokens, "at", time.Date(2024, 5, 1, hour, 30, 0, 0, time.UTC))
		batch.Insert(storage.DocumentId{Value: storage.RawValueFrom(id)}, size, field)
	}
	reader := indexBatch(batch, map[uint64]tokenizer.Tokenizer{xxh3.HashString("at"): Timestamps})
	defer reader.Close()

	show(reader, `at:>="2024-05-01T12:00:00Z"`)
	show(reader, `at:<"2024-05-01T12:00:00+02:00"`)
	// Output:
	// at:>="2024-05-01T12:00:00Z": afternoon
	// at:<"2024-05-01T12:00:00+02:00": morning
}

// Synonyms changes some terms of another tokenizer for the one chosen to
// represent them. The words are terms, as the other tokenizer returns them.
func Synonyms(words map[string][]byte, next tokenizer.Tokenizer) tokenizer.Tokenizer {
	return func(in []byte) iter.Seq[*tokenizer.Token] {
		return func(yield func(*tokenizer.Token) bool) {
			for token := range next(in) {
				if chosen, found := words[string(token.Value)]; found {
					token.Value = chosen
				}
				if !yield(token) {
					return
				}
			}
		}
	}
}

func Example_synonyms() {
	analyze := Synonyms(map[string][]byte{
		"tv":         []byte("television"),
		"telly":      []byte("television"),
		"automobile": []byte("car"),
	}, en.Tokenizer)
	for token := range analyze([]byte("A TV for the car")) {
		fmt.Printf("%s ", token.Value)
	}
	// Output:
	// a television for the car
}

// Prefixes returns the words of a text and every beginning of them, from two
// letters on, so that "ha" and "harb" are terms of "Harbor".
func Prefixes(in []byte) iter.Seq[*tokenizer.Token] {
	return func(yield func(*tokenizer.Token) bool) {
		prefix := new(tokenizer.Token)
		for token := range Plain(in) {
			word := token.Value
			prefix.Offset = token.Offset
			letters := 0
			for end := range len(word) + 1 {
				if end < len(word) && !utf8.RuneStart(word[end]) {
					continue // in the middle of a letter
				}
				if letters >= 2 || end == len(word) {
					prefix.Value = word[:end]
					if !yield(prefix) {
						return
					}
				}
				letters++
			}
		}
	}
}

func Example_prefixes() {
	for token := range Prefixes([]byte("A Café")) {
		fmt.Printf("%s ", token.Value)
	}
	// Output:
	// a ca caf café
}

// The words that a support forum repeats everywhere, as terms
var forumStopwords = tokenizer.BuildStopWords("hello", "thank", "please", "help")

// Forum is English text without the usual courtesies.
func Forum(in []byte) iter.Seq[*tokenizer.Token] {
	return tokenizer.FilterStopword(forumStopwords, en.TokenizerWithoutStopwords(in))
}

func Example_forum() {
	for token := range Forum([]byte("Hello, please help me with the printer. Thanks!")) {
		fmt.Printf("%s ", token.Value)
	}
	// Output:
	// printer
}
