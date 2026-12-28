package storage_test

import (
	"encoding/binary"
	"fmt"
	"math/bits"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/RogueTeam/textiplex/v2/fields"
	"github.com/RogueTeam/textiplex/v2/pool"
	"github.com/RogueTeam/textiplex/v2/storage"
	"github.com/RogueTeam/textiplex/v2/testsuite"
	"github.com/RogueTeam/textiplex/v2/tokenizer/en"
	"github.com/RogueTeam/textiplex/v2/tokenizer/keyword"
	"github.com/stretchr/testify/assert"
	"github.com/zeebo/xxh3"
)

// positionTexts is the ground truth of an index: the text of every field of
// every document. A field in plain was indexed without positions.
type positionTexts []struct {
	id    string
	texts map[string]string
	plain map[string]bool
}

// randomPositionTexts makes documents over three fields and a small vocabulary,
// so tokens repeat inside a document and across them. withPositions is how many
// of every ten fields keep their positions.
func randomPositionTexts(r *rand.Rand, prefix string, count, withPositions int) (docs positionTexts) {
	docs = make(positionTexts, count)
	for i := range docs {
		docs[i].id = fmt.Sprintf("%s-%04d", prefix, i)
		docs[i].texts = map[string]string{}
		docs[i].plain = map[string]bool{}
		for _, name := range []string{"title", "body", "only-" + prefix} {
			if r.IntN(4) == 0 {
				continue
			}
			var words []string
			for range r.IntN(40) {
				words = append(words, fmt.Sprintf("w%d", r.IntN(1+r.IntN(30))))
			}
			docs[i].texts[name] = strings.Join(words, "  ")
			docs[i].plain[name] = r.IntN(10) >= withPositions
		}
	}
	return docs
}

func buildPositions(t *testing.T, docs positionTexts) *storage.Storage {
	t.Helper()
	tokenPool, fieldPool := pool.New[storage.TokenDefinition](64), pool.New[storage.FieldDefinition](64)
	batch := fields.NewBatch(len(docs))
	for _, doc := range docs {
		var defs []*storage.FieldDefinition
		for name, text := range doc.texts {
			def := fieldPool.Get()
			if doc.plain[name] {
				fields.TextField(def, tokenPool, name, []byte(text), en.Tokenizer)
			} else {
				fields.TextFieldWithPositions(def, tokenPool, name, []byte(text), en.Tokenizer)
			}
			defs = append(defs, def)
		}
		batch.Insert(storage.DocumentId{Value: storage.RawValueFrom(doc.id)}, 0, defs...)
	}
	s := &storage.Storage{}
	if !assert.New(t).NoError(s.BuildFrom(batch.Documents...)) {
		t.FailNow()
	}
	return s
}

// assertPositions checks every occurrence of every token of s against docs:
// none missing, none extra, at the right index and offset.
func assertPositions(t *testing.T, s *storage.Storage, docs positionTexts) {
	t.Helper()
	assertions := assert.New(t)
	if !assertions.NoError(s.Verify()) || !assertions.Len(s.DocumentsIds, len(docs)) {
		t.FailNow()
	}

	var stored uint64
	for docIndex, doc := range docs {
		for name, text := range doc.texts {
			wantPositions, wantOffsets := map[string][]uint32{}, map[string][]uint32{}
			var index uint32
			for token := range en.Tokenizer([]byte(text)) {
				wantPositions[string(token.Value)] = append(wantPositions[string(token.Value)], index)
				wantOffsets[string(token.Value)] = append(wantOffsets[string(token.Value)], token.Offset)
				index++
			}
			for value := range wantPositions {
				field := s.Fields.Map[xxh3.HashString(name)]
				token, found := field.Tokens.GetString(value)
				if !assertions.True(found, "%s: %s %q", doc.id, name, value) {
					t.FailNow()
				}
				i, found := s.FrequenciesOf(token).BinarySearch(uint32(docIndex))
				if !assertions.True(found, "%s: %s %q", doc.id, name, value) {
					t.FailNow()
				}
				positions, offsets := s.PositionsOf(token, i)
				if doc.plain[name] {
					if !assertions.Nil(positions) || !assertions.Nil(offsets) {
						t.FailNow()
					}
					continue
				}
				stored += uint64(len(positions))
				if !assertions.Equal(wantPositions[value], positions, "%s: %s %q", doc.id, name, value) ||
					!assertions.Equal(wantOffsets[value], offsets, "%s: %s %q", doc.id, name, value) {
					t.FailNow()
				}
			}
		}
	}
	assertions.Equal(stored, uint64(len(s.Positions)), "no position belongs to nobody")
}

// Built, saved, loaded, saved again and merged in a chain, an index returns
// exactly the positions of its texts, whatever part of its fields has them.
func TestPositionsSurviveEveryPath(t *testing.T) {
	for _, withPositions := range []int{10, 7, 1, 0} {
		t.Run(fmt.Sprintf("%d of 10 fields", withPositions), func(t *testing.T) {
			assertions := assert.New(t)
			r := rand.New(rand.NewPCG(21, uint64(withPositions)))
			dir := t.TempDir()

			var all positionTexts
			var merged *storage.Storage
			for round := range 5 {
				docs := randomPositionTexts(r, fmt.Sprintf("r%d", round), 1+r.IntN(90), withPositions)
				built := buildPositions(t, docs)
				assertPositions(t, built, docs)

				path := filepath.Join(dir, fmt.Sprintf("%d.seg", round))
				assertions.NoError(built.SaveTo(path))
				info, err := os.Stat(path)
				assertions.NoError(err)
				assertions.Equal(built.Size, uint64(info.Size()), "Size is the size of the file")

				loaded := &storage.Storage{}
				assertions.NoError(loaded.Load(path))
				t.Cleanup(func() { loaded.Close() })
				assertions.Equal(built.Size, loaded.Size)
				assertions.Equal(built.Version, loaded.Version)
				assertPositions(t, loaded, docs)

				resaved := testsuite.RoundTrip(t, loaded)
				assertPositions(t, resaved, docs)

				all = append(all, docs...)
				if merged == nil {
					merged = resaved
					continue
				}
				merged = mergeAndLoad(t, merged, resaved)
				assertPositions(t, merged, all)
			}
		})
	}
}

// Indexes without positions are the version 2 files they always were, byte for
// byte: turning the feature on is what changes the format.
func TestPositionsVersion(t *testing.T) {
	assertions := assert.New(t)

	text := []byte("the quick brown fox jumps over the lazy dog")
	save := func(positions bool) (file string, version uint16) {
		var def storage.FieldDefinition
		tokenPool := pool.New[storage.TokenDefinition](16)
		if positions {
			fields.TextFieldWithPositions(&def, tokenPool, "body", text, en.Tokenizer)
		} else {
			fields.TextField(&def, tokenPool, "body", text, en.Tokenizer)
		}
		var s storage.Storage
		assertions.NoError(s.BuildFrom(testsuite.MakeDoc("doc", &def)))
		file = testsuite.TempFilename(t, "version_*.bin")
		assertions.NoError(s.SaveTo(file))
		data, err := os.ReadFile(file)
		assertions.NoError(err)
		return file, binary.NativeEndian.Uint16(data[8:])
	}

	plain, version := save(false)
	assertions.Equal(storage.VersionV2, version)
	positional, version := save(true)
	assertions.Equal(storage.VersionV3, version)

	var a, b storage.Storage
	assertions.NoError(a.Load(plain))
	defer a.Close()
	assertions.NoError(b.Load(positional))
	defer b.Close()
	assertions.Equal(storage.VersionV2, mergeAndLoad(t, &a, &a).Version, "nothing to locate")
	assertions.Equal(storage.VersionV3, mergeAndLoad(t, &a, &b).Version)
	assertions.Equal(storage.VersionV3, mergeAndLoad(t, &b, &a).Version)
}

// The same field twice in one document is two texts. Its lengths are summed as
// ever and the document is found, but it keeps no positions; the documents
// around it do.
func TestPositionsOfRepeatedField(t *testing.T) {
	assertions := assert.New(t)

	tokenPool := pool.New[storage.TokenDefinition](16)
	define := func(text string) *storage.FieldDefinition {
		def := &storage.FieldDefinition{}
		fields.TextFieldWithPositions(def, tokenPool, "body", []byte(text), en.Tokenizer)
		return def
	}
	var s storage.Storage
	assertions.NoError(s.BuildFrom(
		testsuite.MakeDoc("before", define("red fox")),
		testsuite.MakeDoc("twice", define("red fox"), define("fox red fox")),
		testsuite.MakeDoc("after", define("fox red")),
	))
	loaded := testsuite.RoundTrip(t, &s)
	assertions.NoError(loaded.Verify())

	field := loaded.Fields.Map[xxh3.HashString("body")]
	assertions.Equal(uint32(5), field.DocumentLengths[1].Length)
	fox, _ := field.Tokens.GetString("fox")
	assertions.Equal(uint32(3), loaded.FrequenciesOf(fox)[1].Frequency)
	for i, want := range [][]uint32{{1}, nil, {0}} {
		positions, _ := loaded.PositionsOf(fox, i)
		assertions.Equal(want, positions, "document %d", i)
	}
}

// Tokens over MaxRawValueSize are stored cut. Two that end up the same token
// share its positions, in the order of the text.
func TestPositionsOfTruncatedTokens(t *testing.T) {
	assertions := assert.New(t)

	long := strings.Repeat("a", storage.MaxRawValueSize)
	var def storage.FieldDefinition
	fields.TextFieldWithPositions(&def, pool.New[storage.TokenDefinition](16), "body", []byte(long+"yy b "+long+"xx "+long), en.Tokenizer)
	var s storage.Storage
	assertions.NoError(s.BuildFrom(testsuite.MakeDoc("doc", &def)))
	assertions.NoError(s.Verify())

	token, found := s.Fields.Map[xxh3.HashString("body")].Tokens.GetString(long)
	if assertions.True(found) {
		positions, offsets := s.PositionsOf(token, 0)
		assertions.Equal([]uint32{0, 2, 3}, positions)
		assertions.Equal([]uint32{0, 133, 264}, offsets)
	}
}

// Positions that do not match the tokens would be given to the wrong ones, so
// BuildFrom refuses them and leaves the storage as it was.
func TestBuildFromRejectsInvalidPositions(t *testing.T) {
	positions := func(n int) *storage.FieldPositions {
		return &storage.FieldPositions{Positions: make([]uint32, n), Offsets: make([]uint32, n)}
	}
	a, b := testsuite.MakeToken("a", 2), testsuite.MakeToken("b", 1)
	for name, def := range map[string]*storage.FieldDefinition{
		"fewer positions": {Hash: 1, Length: 3, Tokens: []*storage.TokenDefinition{a, b}, Positions: positions(2)},
		"more positions":  {Hash: 1, Length: 3, Tokens: []*storage.TokenDefinition{a, b}, Positions: positions(4)},
		"fewer offsets":   {Hash: 1, Length: 3, Tokens: []*storage.TokenDefinition{a, b}, Positions: &storage.FieldPositions{Positions: make([]uint32, 3)}},
		"unsorted tokens": {Hash: 1, Length: 3, Tokens: []*storage.TokenDefinition{b, a}, Positions: positions(3)},
		"repeated token":  {Hash: 1, Length: 4, Tokens: []*storage.TokenDefinition{a, a}, Positions: positions(4)},
		"nil token":       {Hash: 1, Length: 2, Tokens: []*storage.TokenDefinition{nil, a}, Positions: positions(2)},
	} {
		t.Run(name, func(t *testing.T) {
			assertions := assert.New(t)
			var s storage.Storage
			assertions.NoError(s.BuildFrom(testsuite.MakeDoc("kept")))
			assertions.ErrorIs(s.BuildFrom(testsuite.MakeDoc("doc", def)), storage.ErrInvalidPositions)
			assertions.Len(s.DocumentsIds, 1)
		})
	}
}

// Every way of damaging the positions tables is reported by Verify, refused by
// Merge, and never makes PositionsOf panic.
func TestDamagedPositions(t *testing.T) {
	docs := randomPositionTexts(rand.New(rand.NewPCG(5, 5)), "d", 60, 8)
	good := buildPositions(t, docs)

	for name, damage := range map[string]func(s *storage.Storage){
		"block start past the end": func(s *storage.Storage) { s.PositionBlocks[0].Start = 1 << 60 },
		"block start wraps":        func(s *storage.Storage) { s.PositionBlocks[1].Start = ^uint64(0) - 3 },
		"block start off by one":   func(s *storage.Storage) { s.PositionBlocks[1].Start++ },
		"mask bit set":             func(s *storage.Storage) { s.PositionBlocks[2].Mask = ^uint64(0) },
		"mask cleared":             func(s *storage.Storage) { s.PositionBlocks[2].Mask = 0 },
		"huge frequency": func(s *storage.Storage) {
			// Of one with positions: which field goes first changes in each run
			s.TokenFrequencies[bits.TrailingZeros64(s.PositionBlocks[0].Mask)].Frequency = 1<<32 - 1
		},
	} {
		t.Run(name, func(t *testing.T) {
			assertions := assert.New(t)
			damaged := *good
			damaged.PositionBlocks = slices.Clone(good.PositionBlocks)
			damaged.TokenFrequencies = slices.Clone(good.TokenFrequencies)
			damage(&damaged)

			assertions.ErrorIs(damaged.Verify(), storage.ErrCorrupt)
			assertions.NotPanics(func() {
				for _, field := range damaged.Fields.Map {
					for i := range field.Tokens {
						token := &field.Tokens[i]
						for j := range damaged.FrequenciesOf(token) {
							damaged.PositionsOf(token, j)
						}
					}
				}
			})
			m := storage.Merger{TempDir: t.TempDir()}
			out := filepath.Join(t.TempDir(), "merged.seg")
			assertions.NotPanics(func() {
				assertions.ErrorIs(m.Merge(out, &damaged, good), storage.ErrCorrupt)
				assertions.ErrorIs(m.Merge(out, good, &damaged), storage.ErrCorrupt)
			})
			_, err := os.Stat(out)
			assertions.ErrorIs(err, os.ErrNotExist)
		})
	}

	// A bit past the last token frequency is no one's: Verify reports it, but
	// nothing reads it, so merging gives the right index and drops it.
	t.Run("mask past the end", func(t *testing.T) {
		damaged := *good
		damaged.PositionBlocks = slices.Clone(good.PositionBlocks)
		damaged.PositionBlocks[len(damaged.PositionBlocks)-1].Mask |= 1 << 63
		assert.New(t).ErrorIs(damaged.Verify(), storage.ErrCorrupt)
		assertPositions(t, mergeAndLoad(t, &damaged, good), append(slices.Clone(docs), docs...))
	})
}

// PositionsOf out of range is nil, not a panic, on every kind of storage.
func TestPositionsOfOutOfRange(t *testing.T) {
	assertions := assert.New(t)

	var def storage.FieldDefinition
	fields.TextFieldWithPositions(&def, pool.New[storage.TokenDefinition](4), "id", []byte("ID-001"), keyword.Tokenizer)
	var s, empty storage.Storage
	assertions.NoError(s.BuildFrom(testsuite.MakeDoc("doc", &def)))
	token := &s.Fields.Map[xxh3.HashString("id")].Tokens[0]

	positions, offsets := s.PositionsOf(token, 0)
	assertions.Equal([]uint32{0}, positions)
	assertions.Equal([]uint32{0}, offsets)
	for _, i := range []int{1, 64, 1 << 40, -1} {
		positions, _ = s.PositionsOf(token, i)
		assertions.Nil(positions, "%d", i)
	}
	positions, _ = empty.PositionsOf(token, 0)
	assertions.Nil(positions)
}
