// The program of the first page of the documentation, docs/start/first-index.html.
package main

import (
	"fmt"
	"log"
	"os"

	"github.com/RogueTeam/textiplex/v2"
	"github.com/RogueTeam/textiplex/v2/fields"
	"github.com/RogueTeam/textiplex/v2/pool"
	"github.com/RogueTeam/textiplex/v2/storage"
	"github.com/RogueTeam/textiplex/v2/tokenizer"
	"github.com/RogueTeam/textiplex/v2/tokenizer/en"
	"github.com/RogueTeam/textiplex/v2/tokenizer/integer"
	"github.com/RogueTeam/textiplex/v2/tokenizer/keyword"
	"github.com/zeebo/xxh3"
)

type Person struct {
	ID, Name, Country string
	Age               int
}

func main() {
	people := []Person{
		{"p1", "Grace Hopper", "USA", 85},
		{"p2", "Alan Turing", "UK", 41},
		{"p3", "Grace Murray", "USA", 30},
		{"p4", "Ada Lovelace", "UK", 36},
	}

	// 1. Two directories: the index, and one for the scratch files of merges
	index, err := os.MkdirTemp("", "index")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(index)
	scratch, err := os.MkdirTemp("", "scratch")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(scratch)

	// 2. Describe every document as a set of fields
	tokens := pool.New[storage.TokenDefinition](1024)
	defs := pool.New[storage.FieldDefinition](1024)
	batch := fields.NewBatch(len(people))
	for _, person := range people {
		name, country, age := defs.Get(), defs.Get(), defs.Get()
		size := fields.TextField(name, tokens, "name", []byte(person.Name), en.Tokenizer)
		size += fields.KeywordField(country, tokens, "country", []byte(person.Country))
		size += fields.IntegerField(age, tokens, "age", person.Age)

		batch.Insert(storage.DocumentId{Value: storage.RawValueFrom(person.ID)}, size, name, country, age)
	}

	// 3. Write the batch as a segment, and merge the segments into one
	writer := textiplex.Writer{Directory: index, TemporaryDirectory: scratch}
	if err := writer.Batch(batch); err != nil {
		log.Fatal(err)
	}
	if err := writer.Merge(); err != nil {
		log.Fatal(err)
	}

	// 4. Open the index, analyzing every field as it was indexed
	reader := textiplex.Reader{
		DefaultTokenizer: en.Tokenizer,
		FieldTokenizers: map[uint64]tokenizer.Tokenizer{
			xxh3.HashString("country"): keyword.Tokenizer,
			xxh3.HashString("age"):     integer.Tokenizer,
		},
	}
	if err := reader.Reset(index); err != nil {
		log.Fatal(err)
	}
	defer reader.Close()

	// 5. Search. The results are the ids, best first
	for _, query := range []string{"grace", "+grace +age:>=40", "+country:UK -turing"} {
		ids, err := reader.QueryString(0, textiplex.SortFieldBM25, false, query)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("%s:", query)
		for id := range ids {
			fmt.Printf(" %s", id)
		}
		fmt.Println()
	}
}
