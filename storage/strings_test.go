package storage_test

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unsafe"

	"github.com/RogueTeam/textiplex/v2/storage"
	"github.com/RogueTeam/textiplex/v2/testsuite"
	"github.com/stretchr/testify/assert"
)

// assertStrings checks that the strings of s are the values of all of its tokens,
// sorted, each one once, and that every token finds its own.
func assertStrings(t *testing.T, s *storage.Storage, fields map[uint64][]string) {
	t.Helper()
	assertions := assert.New(t)

	var all []string
	assertions.Len(s.Fields.Map, len(fields))
	for hash, want := range fields {
		want = slices.Compact(slices.Sorted(slices.Values(want)))
		all = append(all, want...)

		var got []string
		field := s.Fields.Map[hash]
		for i := range field.Tokens.Entries {
			got = append(got, string(field.Tokens.Entries[i].Value(s.Strings)))
		}
		assertions.Equal(want, got, "field %d", hash)
		for _, value := range want {
			token, found := field.Tokens.GetString(value)
			if assertions.True(found, "%q", value) {
				assertions.Equal(value, string(token.Value(field.Tokens.Strings)))
			}
		}
		_, found := field.Tokens.GetString("not a value")
		assertions.False(found)
	}
	slices.Sort(all)
	assertions.Equal(strings.Join(slices.Compact(all), ""), string(s.Strings))
	assertions.NoError(s.Verify())
}

func TestStrings(t *testing.T) {
	assertions := assert.New(t)

	assertions.EqualValues(32, unsafe.Sizeof(storage.Token{}), "it is paid once for each token")

	// The values are together, in order, and York is only once
	var s storage.Storage
	assertions.NoError(s.BuildFrom(
		testsuite.MakeDoc("a",
			testsuite.MakeField(1, 2, testsuite.MakeToken("New", 1), testsuite.MakeToken("York", 1)),
			testsuite.MakeField(2, 2, testsuite.MakeToken("SOME-UUID", 1), testsuite.MakeToken("York", 1)),
		),
	))
	loaded := testsuite.RoundTrip(t, &s)
	for _, s := range []*storage.Storage{&s, loaded} {
		assertions.Equal("NewSOME-UUIDYork", string(s.Strings))
		inFirst, _ := s.Fields.Map[1].Tokens.GetString("York")
		inSecond, _ := s.Fields.Map[2].Tokens.GetString("York")
		assertions.EqualValues(12, inFirst.ValueOffset)
		assertions.EqualValues(4, inFirst.ValueSize)
		assertions.Equal(inFirst.ValueOffset, inSecond.ValueOffset)
	}
}

// Random documents, built, loaded and merged in a chain: whatever the order, the
// strings are the ones of the documents.
func TestStringsSurviveEveryPath(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	// Few letters, so that values repeat and are the beginning of others
	value := func() (value string) {
		for range random.IntN(5) {
			value += string("ab\x00\xff"[random.IntN(4)])
		}
		if random.IntN(20) == 0 {
			value += strings.Repeat("long", 200)
		}
		return value // sometimes it is empty
	}

	for round := range 40 {
		t.Run(fmt.Sprint(round), func(t *testing.T) {
			var merged *storage.Storage
			mergedFields := make(map[uint64][]string)
			for segment := range 1 + random.IntN(5) {
				fields := make(map[uint64][]string)
				var docs []*storage.Document
				for doc := range random.IntN(8) {
					var defs []*storage.FieldDefinition
					for hash := range uint64(1 + random.IntN(12)) {
						if random.IntN(3) == 0 {
							continue
						}
						hash++
						def := testsuite.MakeField(hash, 1)
						fields[hash] = append(fields[hash], []string{}...)
						for range random.IntN(4) {
							v := value()
							def.Tokens = append(def.Tokens, testsuite.MakeToken(v, 1))
							fields[hash] = append(fields[hash], v)
						}
						defs = append(defs, def)
					}
					docs = append(docs, testsuite.MakeDoc(fmt.Sprintf("%d-%d-%d", round, segment, doc), defs...))
				}

				var s storage.Storage
				if !assert.New(t).NoError(s.BuildFrom(docs...)) {
					return
				}
				assertStrings(t, &s, fields)
				loaded := testsuite.RoundTrip(t, &s)
				assertStrings(t, loaded, fields)

				for hash, values := range fields {
					mergedFields[hash] = append(mergedFields[hash], values...)
				}
				if merged == nil {
					merged = loaded
					continue
				}
				merged = mergeAndLoad(t, merged, loaded)
				assertStrings(t, merged, mergedFields)
			}
		})
	}
}

// The empty value takes no bytes, so it is at the same place as the one after it.
// They are still two values.
func TestStringsMergeEmptyValue(t *testing.T) {
	build := func(id string, values ...string) *storage.Storage {
		def := testsuite.MakeField(1, uint32(len(values)))
		for _, value := range values {
			def.Tokens = append(def.Tokens, testsuite.MakeToken(value, 1))
		}
		var s storage.Storage
		assert.New(t).NoError(s.BuildFrom(testsuite.MakeDoc(id, def)))
		return testsuite.RoundTrip(t, &s)
	}
	for _, tc := range [][2][]string{{{""}, {"a"}}, {{"a"}, {""}}, {{"", "a"}, {"a"}}, {{"a"}, {"", "a", "b"}}, {{""}, {""}}} {
		t.Run(fmt.Sprintf("%q", tc), func(t *testing.T) {
			merged := mergeAndLoad(t, build("a", tc[0]...), build("b", tc[1]...))
			assertStrings(t, merged, map[uint64][]string{1: slices.Concat(tc[0], tc[1])})
			for _, value := range tc[1] {
				token, _ := merged.Fields.Map[1].Tokens.GetString(value)
				want := uint32(1)
				if slices.Contains(tc[0], value) {
					want++
				}
				assert.New(t).Equal(want, token.FrequencyCount)
			}
		})
	}
}

// A damaged token is an error where the file is checked or merged, and in a search
// it is only not found.
func TestStringsDamaged(t *testing.T) {
	docs := []*storage.Document{testsuite.MakeDoc("a", testsuite.MakeField(1, 3,
		testsuite.MakeToken("alpha", 1), testsuite.MakeToken("beta", 1), testsuite.MakeToken("gamma", 1)))}

	for name, damage := range map[string]func(tokens []storage.Token){
		"past the end":            func(tokens []storage.Token) { tokens[1].ValueOffset = 1 << 40 },
		"ends past the end":       func(tokens []storage.Token) { tokens[2].ValueSize = 1 << 20 },
		"wraps around":            func(tokens []storage.Token) { tokens[1].ValueOffset = 1<<64 - 2 },
		"not sorted":              func(tokens []storage.Token) { tokens[0].ValueOffset, tokens[1].ValueOffset = 5, 0 },
		"the same one":            func(tokens []storage.Token) { tokens[1] = tokens[0] },
		"values over each other":  func(tokens []storage.Token) { tokens[1].ValueOffset, tokens[1].ValueSize = 2, 13 },
		"more than there is":      func(tokens []storage.Token) { tokens[0].ValueSize, tokens[1].ValueSize = 16, 12 },
		"more documents than all": func(tokens []storage.Token) { tokens[0].FrequencyCount = 1<<32 - 1 },
	} {
		t.Run(name, func(t *testing.T) {
			assertions := assert.New(t)

			var s, good storage.Storage
			assertions.NoError(s.BuildFrom(docs...))
			assertions.NoError(good.BuildFrom(testsuite.MakeDoc("b", testsuite.MakeField(1, 1, testsuite.MakeToken("beta", 1)))))
			damage(s.Fields.Map[1].Tokens.Entries)

			assertions.ErrorIs(s.Verify(), storage.ErrCorrupt)
			assertions.NotPanics(func() {
				for _, value := range []string{"", "alpha", "beta", "gamma", "zeta"} {
					s.Fields.Map[1].Tokens.GetString(value)
					for token := range s.Fields.Map[1].Tokens.IterBytes([]byte(value), nil) {
						token.Value(s.Strings)
						s.FrequenciesOf(token)
					}
				}
			})
			if name == "the same one" {
				return // the merge repeats it, and Verify says it
			}
			dir := t.TempDir()
			output, merger := filepath.Join(dir, "merged.bin"), storage.Merger{}
			assertions.ErrorIs(merger.Merge(output, &s, &good), storage.ErrCorrupt)
			assertions.ErrorIs(merger.Merge(output, &good, &s), storage.ErrCorrupt)
			left, err := os.ReadDir(dir)
			assertions.NoError(err)
			assertions.Empty(left, "neither the output nor a temporary file")
		})
	}
}
