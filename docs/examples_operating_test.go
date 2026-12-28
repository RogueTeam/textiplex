package docs_test

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/RogueTeam/textiplex/v2/dorks"
	"github.com/RogueTeam/textiplex/v2/fields"
	"github.com/RogueTeam/textiplex/v2/pool"
	"github.com/RogueTeam/textiplex/v2/storage"
	"github.com/RogueTeam/textiplex/v2/tokenizer/en"
)

// CheckSegment reads a segment completely and tells what is wrong with it.
func CheckSegment(name string) (err error) {
	var index storage.Storage
	if err = index.Load(name); err != nil {
		return err
	}
	defer index.Close()
	return index.Verify()
}

func Example_check() {
	directory, _ := os.MkdirTemp("", "library")
	defer os.RemoveAll(directory)
	if err := indexLibrary(directory); err != nil {
		fmt.Println(err)
		return
	}
	segment := filepath.Join(directory, "0000000000000001.seg")
	fmt.Println(CheckSegment(segment))

	// Change one byte in the middle, like a bad disk would
	contents, _ := os.ReadFile(segment)
	contents[len(contents)/2] ^= 1
	os.WriteFile(segment, contents, 0o644)
	err := CheckSegment(segment)
	fmt.Println(errors.Is(err, storage.ErrChecksum), errors.Is(err, storage.ErrCorrupt))
	// Output:
	// <nil>
	// true true
}

func Example_file() {
	directory, _ := os.MkdirTemp("", "file")
	defer os.RemoveAll(directory)
	name := filepath.Join(directory, "smallest.seg")
	// START
	// One document, "A", with one field and the text "York york"
	var body storage.FieldDefinition
	fields.TextFieldWithPositions(&body, pool.New[storage.TokenDefinition](1), "body", []byte("York york"), en.Tokenizer)
	var index storage.Storage
	err := index.BuildFrom(&storage.Document{
		Id:     storage.DocumentId{Value: storage.RawValueFrom("A")},
		Fields: []*storage.FieldDefinition{&body},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	if err = index.SaveTo(name); err != nil {
		fmt.Println(err)
		return
	}
	// END
	contents, err := os.ReadFile(name)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Print(hex.Dump(contents))
	// Output:
	// 00000000  e9 27 71 7e 00 00 00 00  02 00 00 00 00 00 00 00  |.'q~............|
	// 00000010  01 00 00 00 00 00 00 00  01 00 00 00 00 00 00 00  |................|
	// 00000020  01 00 00 00 00 00 00 00  12 00 00 00 00 00 00 00  |................|
	// 00000030  01 00 00 00 00 00 00 00  02 00 00 00 00 00 00 00  |................|
	// 00000040  01 00 00 00 00 00 00 00  41 00 00 00 00 00 00 00  |........A.......|
	// 00000050  00 00 00 00 00 00 00 00  00 00 00 00 00 00 00 00  |................|
	// 00000060  00 00 00 00 00 00 00 00  00 00 00 00 00 00 00 00  |................|
	// 00000070  00 00 00 00 00 00 00 00  00 00 00 00 00 00 00 00  |................|
	// 00000080  00 00 00 00 00 00 00 00  00 00 00 00 00 00 00 00  |................|
	// 00000090  00 00 00 00 00 00 00 00  00 00 00 00 00 00 00 00  |................|
	// 000000a0  00 00 00 00 00 00 00 00  00 00 00 00 00 00 00 00  |................|
	// 000000b0  00 00 00 00 00 00 00 00  00 00 00 00 00 00 00 00  |................|
	// 000000c0  00 00 00 00 00 00 00 00  00 00 00 00 02 00 00 00  |................|
	// 000000d0  00 00 00 00 00 00 00 00  01 00 00 00 00 00 00 00  |................|
	// 000000e0  00 00 00 00 01 00 00 00  00 00 00 00 05 00 00 00  |................|
	// 000000f0  fa e1 7f 18 ee c8 f2 84  00 00 00 40 00 00 00 00  |...........@....|
	// 00000100  02 00 00 00 00 00 00 00  01 00 00 00 00 00 00 00  |................|
	// 00000110  01 00 00 00 00 00 00 00  01 00 00 00 00 00 00 00  |................|
	// 00000120  00 00 00 00 02 00 00 00  01 00 00 00 00 00 00 00  |................|
	// 00000130  00 00 00 00 00 00 00 00  00 00 00 00 00 00 00 00  |................|
	// 00000140  04 00 00 00 00 00 00 00  79 6f 72 6b 00 00 00 00  |........york....|
	// 00000150  00 00 00 00 00 00 00 00  00 00 00 00 00 00 00 00  |................|
	// 00000160  00 00 00 00 00 00 00 00  00 00 00 00 00 00 00 00  |................|
	// 00000170  00 00 00 00 00 00 00 00  00 00 00 00 00 00 00 00  |................|
	// 00000180  00 00 00 00 00 00 00 00  00 00 00 00 00 00 00 00  |................|
	// 00000190  00 00 00 00 00 00 00 00  00 00 00 00 00 00 00 00  |................|
	// 000001a0  00 00 00 00 00 00 00 00  00 00 00 00 00 00 00 00  |................|
	// 000001b0  00 00 00 00 00 00 00 00  00 00 00 00 00 00 00 00  |................|
	// 000001c0  00 00 00 00 00 00 00 00  00 00 00 00 00 00 00 00  |................|
	// 000001d0  12 00 00 00 00 00 00 00  3a 30 00 00 01 00 00 00  |........:0......|
	// 000001e0  00 00 00 00 10 00 00 00  00 00 63 04 0a 88 c7 10  |..........c.....|
	// 000001f0  7e 60 e2 07 f0 e9 27 71  7e 00                    |~`....'q~.|
}

func Example_grammar() {
	parsed, err := dorks.Parse(strings.NewReader(`+title:"new york";2 year:>=1950 fox~1 || atlas`))
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, dork := range parsed.Dorks {
		fmt.Printf("operator %d, %q", dork.Operator, dork.Keyword)
		if dork.Match != nil {
			fmt.Printf(", comparison %d, %q", dork.Match.Operator, dork.Match.Value)
		}
		if dork.Boost != nil {
			fmt.Printf(", weight %g", *dork.Boost)
		}
		if dork.Fuzzy != nil {
			fmt.Printf(", typos %d", *dork.Fuzzy)
		}
		fmt.Println()
	}
	fmt.Println("joined with ||:", len(parsed.Joined[0].OrQuery))
	// Output:
	// operator 1, "title", comparison 0, "new york", weight 2
	// operator 0, "year", comparison 1, "1950"
	// operator 0, "fox", typos 1
	// joined with ||: 1
}
