package storage_test

import (
	"os"
	"slices"
	"testing"
	"unsafe"
	"uuid"

	"github.com/RoaringBitmap/roaring/v2"
	"github.com/RogueTeam/textiplex/v2/storage"
	"github.com/RogueTeam/textiplex/v2/testsuite"
	"github.com/stretchr/testify/assert"
)

// ── BuildFrom / BuildFrom ───────────────────────────────────────────────

func TestBuildFrom(t *testing.T) {
	type Test struct {
		name       string
		docs       []*storage.Document
		wantDocIDs []string
		wantErr    bool
	}

	tests := []Test{
		{
			name:       "empty input produces initialized empty storage",
			docs:       nil,
			wantDocIDs: []string{},
		},
		{
			name: "single document stored correctly",
			docs: []*storage.Document{
				testsuite.MakeDoc("doc-a", testsuite.MakeField(1, 3, testsuite.MakeToken("foo", 2), testsuite.MakeToken("bar", 1))),
			},
			wantDocIDs: []string{"doc-a"},
		},
		{
			name: "documents ignored sorted alphabetically by id",
			docs: []*storage.Document{
				testsuite.MakeDoc("zzz"),
				testsuite.MakeDoc("aaa"),
				testsuite.MakeDoc("mmm"),
			},
			wantDocIDs: []string{"zzz", "aaa", "mmm"},
		},
		{
			name: "multiple documents multiple fields",
			docs: []*storage.Document{
				testsuite.MakeDoc("doc-1",
					testsuite.MakeField(100, 5, testsuite.MakeToken("contrato", 3), testsuite.MakeToken("bogota", 2)),
					testsuite.MakeField(200, 2, testsuite.MakeToken("interventoria", 2)),
				),
				testsuite.MakeDoc("doc-2",
					testsuite.MakeField(100, 3, testsuite.MakeToken("contrato", 1), testsuite.MakeToken("medellin", 2)),
				),
			},
			wantDocIDs: []string{"doc-1", "doc-2"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assertions := assert.New(t)

			var s storage.Storage
			s.BuildFrom(tc.docs...)

			if !assertions.True(s.Initialized) {
				return
			}
			if !assertions.Len(s.DocumentsIds, len(tc.wantDocIDs), "expecting different amount of docs") {
				return
			}

			for i, wantID := range tc.wantDocIDs {
				t.Run(wantID, func(t *testing.T) {
					assertions := assert.New(t)
					assertions.Equal(wantID, testsuite.IdName(s.DocumentsIds[i]), "document id doesn't match")
				})
			}
		})
	}
}

// ── Field and token structure ─────────────────────────────────────────────────

func TestFieldStructure(t *testing.T) {
	type Test struct {
		name            string
		docs            []*storage.Document
		fieldHash       uint64
		wantTokenValues []string
		wantDocLengths  storage.DocumentsLengths
		wantAvgdl       float64
	}

	tests := []Test{
		{
			name: "single field single doc token count and avgdl",
			docs: []*storage.Document{
				testsuite.MakeDoc("doc-a", testsuite.MakeField(42, 4,
					testsuite.MakeToken("alpha", 2),
					testsuite.MakeToken("beta", 2),
				)),
			},
			fieldHash:       42,
			wantTokenValues: []string{"alpha", "beta"},
			wantDocLengths:  storage.DocumentsLengths{{Index: 0, Length: 4}},
			wantAvgdl:       4.0,
		},
		{
			name: "avgdl computed across multiple docs",
			docs: []*storage.Document{
				testsuite.MakeDoc("doc-a", testsuite.MakeField(1, 2, testsuite.MakeToken("foo", 2))),
				testsuite.MakeDoc("doc-b", testsuite.MakeField(1, 8, testsuite.MakeToken("foo", 8))),
			},
			fieldHash:       1,
			wantTokenValues: []string{"foo"},
			wantDocLengths: storage.DocumentsLengths{
				{Index: 0, Length: 2},
				{Index: 1, Length: 8},
			},
			wantAvgdl: 5.0,
		},
		{
			// A doc with tokens must have a length: BM25 looks every matched doc
			// up in the lengths, and IDF counts the docs that have one. Without
			// it "foo" scored 0 in both docs (2 matches > 1 length) and a sparse
			// lookup could run past the table.
			name: "doc with length zero but tokens gets the count of its tokens",
			docs: []*storage.Document{
				testsuite.MakeDoc("doc-a", testsuite.MakeField(1, 0, testsuite.MakeToken("foo", 1))),
				testsuite.MakeDoc("doc-b", testsuite.MakeField(1, 3, testsuite.MakeToken("foo", 3))),
			},
			fieldHash: 1,
			wantDocLengths: storage.DocumentsLengths{
				{Index: 0, Length: 1},
				{Index: 1, Length: 3},
			},
			wantAvgdl: 2.0,
		},
		{
			name: "doc with length zero and no tokens not stored in doc lengths",
			docs: []*storage.Document{
				testsuite.MakeDoc("doc-a", testsuite.MakeField(1, 0)),
				testsuite.MakeDoc("doc-b", testsuite.MakeField(1, 3, testsuite.MakeToken("foo", 3))),
			},
			fieldHash: 1,
			wantDocLengths: storage.DocumentsLengths{
				{Index: 1, Length: 3},
			},
			wantAvgdl: 3.0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assertions := assert.New(t)

			var s storage.Storage
			s.BuildFrom(tc.docs...)

			field, ok := s.Fields.Map[tc.fieldHash]
			if !assertions.True(ok, "field %d must exist", tc.fieldHash) {
				return
			}

			assertions.InDelta(tc.wantAvgdl, field.AvgDocumentLength, 0.0001)
			assertions.Equal(tc.wantDocLengths, field.DocumentLengths)

			if tc.wantTokenValues != nil {
				for _, wantVal := range tc.wantTokenValues {
					t.Run(wantVal, func(t *testing.T) {
						assertions := assert.New(t)
						tok, ok := field.Tokens.GetString(wantVal)
						if !assertions.True(ok, "token %q must exist in field", wantVal) {
							return
						}
						assertions.Equal([]byte(wantVal), tok.Value(s.Strings))
					})
				}
			}
		})
	}
}

// ── Posting lists ─────────────────────────────────────────────────────────────

func TestPostingLists(t *testing.T) {
	type Test struct {
		name           string
		docs           []*storage.Document
		fieldHash      uint64
		tokenValue     string
		wantDocIndices []uint32
		wantDocFreq    uint64
	}

	tests := []Test{
		{
			name: "token in single doc has cardinality 1",
			docs: []*storage.Document{
				testsuite.MakeDoc("doc-a", testsuite.MakeField(1, 3, testsuite.MakeToken("unique", 3))),
			},
			fieldHash:      1,
			tokenValue:     "unique",
			wantDocIndices: []uint32{0},
			wantDocFreq:    1,
		},
		{
			name: "token shared across docs has correct posting list",
			docs: []*storage.Document{
				testsuite.MakeDoc("doc-a", testsuite.MakeField(1, 2, testsuite.MakeToken("shared", 1))),
				testsuite.MakeDoc("doc-b", testsuite.MakeField(1, 2, testsuite.MakeToken("shared", 2))),
				testsuite.MakeDoc("doc-c", testsuite.MakeField(1, 2, testsuite.MakeToken("other", 1))),
			},
			fieldHash:      1,
			tokenValue:     "shared",
			wantDocIndices: []uint32{0, 1},
			wantDocFreq:    2,
		},
		{
			name: "token in all docs",
			docs: []*storage.Document{
				testsuite.MakeDoc("doc-1", testsuite.MakeField(1, 1, testsuite.MakeToken("common", 1))),
				testsuite.MakeDoc("doc-2", testsuite.MakeField(1, 1, testsuite.MakeToken("common", 1))),
				testsuite.MakeDoc("doc-3", testsuite.MakeField(1, 1, testsuite.MakeToken("common", 1))),
			},
			fieldHash:      1,
			tokenValue:     "common",
			wantDocIndices: []uint32{0, 1, 2},
			wantDocFreq:    3,
		},
	}

	var bitmapForPostingListRetrieval roaring.Bitmap

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assertions := assert.New(t)

			var s storage.Storage
			s.BuildFrom(tc.docs...)

			field, ok := s.Fields.Map[tc.fieldHash]
			if !assertions.True(ok) {
				return
			}

			tok, ok := field.Tokens.GetString(tc.tokenValue)
			if !assertions.True(ok, "token %q must exist", tc.tokenValue) {
				return
			}

			assertions.Equal(tc.wantDocFreq, uint64(tok.FrequencyCount))

			s.PostingLists.Get(int64(tok.PostingListIndex)).UnsafeBitmap(&bitmapForPostingListRetrieval)
			assertions.Equal(tc.wantDocIndices, bitmapForPostingListRetrieval.ToArray())
		})
	}
}

// ── Token frequencies ─────────────────────────────────────────────────────────

func TestTokenFrequencies(t *testing.T) {
	type Test struct {
		name       string
		docs       []*storage.Document
		fieldHash  uint64
		tokenValue string
		wantFreqs  []storage.TokenFrequencyEntry
	}

	tests := []Test{
		{
			name: "single doc single occurrence",
			docs: []*storage.Document{
				testsuite.MakeDoc("doc-a", testsuite.MakeField(1, 1, testsuite.MakeToken("word", 1))),
			},
			fieldHash:  1,
			tokenValue: "word",
			wantFreqs:  []storage.TokenFrequencyEntry{{DocumentIndex: 0, Frequency: 1}},
		},
		{
			name: "single doc high frequency",
			docs: []*storage.Document{
				testsuite.MakeDoc("doc-a", testsuite.MakeField(1, 7, testsuite.MakeToken("repeated", 7))),
			},
			fieldHash:  1,
			tokenValue: "repeated",
			wantFreqs:  []storage.TokenFrequencyEntry{{DocumentIndex: 0, Frequency: 7}},
		},
		{
			name: "token across multiple docs correct frequencies",
			docs: []*storage.Document{
				testsuite.MakeDoc("doc-a", testsuite.MakeField(1, 3, testsuite.MakeToken("term", 3))),
				testsuite.MakeDoc("doc-b", testsuite.MakeField(1, 1, testsuite.MakeToken("term", 1))),
			},
			fieldHash:  1,
			tokenValue: "term",
			wantFreqs: []storage.TokenFrequencyEntry{
				{DocumentIndex: 0, Frequency: 3},
				{DocumentIndex: 1, Frequency: 1},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assertions := assert.New(t)

			var s storage.Storage
			s.BuildFrom(tc.docs...)

			field, ok := s.Fields.Map[tc.fieldHash]
			if !assertions.True(ok) {
				return
			}

			tok, ok := field.Tokens.GetString(tc.tokenValue)
			if !assertions.True(ok) {
				return
			}

			freqs := s.TokenFrequencies[tok.FrequenciesIndex : tok.FrequenciesIndex+uint64(tok.FrequencyCount)]
			assertions.Equal(tc.wantFreqs, []storage.TokenFrequencyEntry(freqs))
		})
	}
}

// ── Round-trip Save / LoadBytes ───────────────────────────────────────────────

func TestRoundTrip(t *testing.T) {
	type Test struct {
		name string
		docs []*storage.Document
	}

	tests := []Test{
		{
			name: "empty storage round-trips cleanly",
			docs: nil,
		},
		{
			name: "single document single field single token",
			docs: []*storage.Document{
				testsuite.MakeDoc("CO1.PCCNTR.001",
					testsuite.MakeField(999, 5, testsuite.MakeToken("interventoria", 5)),
				),
			},
		},
		{
			name: "multiple documents multiple fields multiple tokens",
			docs: []*storage.Document{
				testsuite.MakeDoc("CO1.PCCNTR.001",
					testsuite.MakeField(100, 6,
						testsuite.MakeToken("contrato", 3),
						testsuite.MakeToken("bogota", 2),
						testsuite.MakeToken("interventoria", 1),
					),
					testsuite.MakeField(200, 2,
						testsuite.MakeToken("invias", 2),
					),
				),
				testsuite.MakeDoc("CO1.PCCNTR.002",
					testsuite.MakeField(100, 4,
						testsuite.MakeToken("contrato", 2),
						testsuite.MakeToken("medellin", 2),
					),
				),
				testsuite.MakeDoc("CO1.PCCNTR.003",
					testsuite.MakeField(100, 3,
						testsuite.MakeToken("interventoria", 3),
					),
					testsuite.MakeField(200, 1,
						testsuite.MakeToken("invias", 1),
					),
				),
			},
		},
		{
			name: "token with long value near 8-byte boundary",
			docs: []*storage.Document{
				testsuite.MakeDoc("doc-a", testsuite.MakeField(1, 1, testsuite.MakeToken("abcdefgh", 1))),
				testsuite.MakeDoc("doc-b", testsuite.MakeField(1, 1, testsuite.MakeToken("abcdefghi", 1))),
			},
		},
		{
			name: "doc id at alignment boundary",
			docs: []*storage.Document{
				testsuite.MakeDoc("12345678"),
				testsuite.MakeDoc("123456789"),
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assertions := assert.New(t)

			var original storage.Storage
			original.BuildFrom(tc.docs...)

			loaded := testsuite.RoundTrip(t, &original)

			if !assertions.Len(loaded.DocumentsIds, len(original.DocumentsIds)) {
				return
			}
			for i, id := range original.DocumentsIds {
				assertions.Equal(id, loaded.DocumentsIds[i], "doc id at index %d", i)
			}

			assertions.Len(loaded.Fields.Map, len(original.Fields.Map))

			var origBitmapForPostingListRetrieval, loadedBitmapForPostingListRetrieval roaring.Bitmap

			for hash, origField := range original.Fields.Map {
				t.Run("field", func(t *testing.T) {
					assertions := assert.New(t)

					loadedField, ok := loaded.Fields.Map[hash]
					if !assertions.True(ok, "field %x must survive round-trip", hash) {
						return
					}

					assertions.InDelta(origField.AvgDocumentLength, loadedField.AvgDocumentLength, 0.0001)
					assertions.Equal(origField.DocumentLengths, loadedField.DocumentLengths)
					assertions.Equal(len(origField.Tokens.Entries), len(loadedField.Tokens.Entries))

					for origTokIdx := range origField.Tokens.Entries {
						origTok := &origField.Tokens.Entries[origTokIdx]

						t.Run(string(origTok.Value(original.Strings)), func(t *testing.T) {
							assertions := assert.New(t)

							loadedTok, ok := loadedField.Tokens.GetString(string(origTok.Value(original.Strings)))
							if !assertions.True(ok, "token %q must survive round-trip", origTok.Value(original.Strings)) {
								return
							}

							assertions.Equal(origTok.FrequencyCount, loadedTok.FrequencyCount)
							assertions.Equal(origTok.Value(original.Strings), loadedTok.Value(loaded.Strings))

							original.PostingLists.Get(int64(origTok.PostingListIndex)).UnsafeBitmap(&origBitmapForPostingListRetrieval)
							loaded.PostingLists.Get(int64(loadedTok.PostingListIndex)).UnsafeBitmap(&loadedBitmapForPostingListRetrieval)

							assertions.Equal(origBitmapForPostingListRetrieval.GetCardinality(), loadedBitmapForPostingListRetrieval.GetCardinality())

							origFreqs := original.TokenFrequencies[origTok.FrequenciesIndex : origTok.FrequenciesIndex+uint64(origTok.FrequencyCount)]
							loadedFreqs := loaded.TokenFrequencies[loadedTok.FrequenciesIndex : loadedTok.FrequenciesIndex+uint64(loadedTok.FrequencyCount)]
							assertions.Equal([]storage.TokenFrequencyEntry(origFreqs), []storage.TokenFrequencyEntry(loadedFreqs))
						})
					}
				})
			}

			assertions.Equal(loaded.PostingLists.Len(), original.PostingLists.Len())
			assertions.Len(loaded.TokenFrequencies, len(original.TokenFrequencies))
		})
	}
}

// ── Reset and re-initialize ───────────────────────────────────────────────────

func TestReset(t *testing.T) {
	type Test struct {
		name string
		docs []*storage.Document
	}

	tests := []Test{
		{
			name: "reset clears all state and allows rebuild",
			docs: []*storage.Document{
				testsuite.MakeDoc("doc-a", testsuite.MakeField(1, 2, testsuite.MakeToken("foo", 2))),
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assertions := assert.New(t)

			var s storage.Storage
			s.BuildFrom(tc.docs...)
			if !assertions.True(s.Initialized) {
				return
			}
			if !assertions.NotEmpty(s.DocumentsIds) {
				return
			}

			s.Reset()
			assertions.False(s.Initialized)
			assertions.Nil(s.DocumentsIds)
			assertions.Nil(s.Fields.Map)
			assertions.Zero(s.PostingLists)
			assertions.Nil(s.TokenFrequencies)

			s.BuildFrom(tc.docs...)
			assertions.True(s.Initialized)
			assertions.Len(s.DocumentsIds, len(tc.docs))
		})
	}
}

// ── LoadBytes error handling ──────────────────────────────────────────────────

func TestLoadRejectsNewerVersion(t *testing.T) {
	assertions := assert.New(t)
	h := storage.Header{Magic: storage.MagicNumber, Version: storage.CurrentVersion + 1}
	filename := testsuite.TempFilename(t, "future_*.bin")
	buf := append(append([]byte(nil), unsafe.Slice((*byte)(unsafe.Pointer(&h)), storage.HeaderSize)...), make([]byte, 64)...)
	assertions.NoError(os.WriteFile(filename, buf, 0o600))

	var s storage.Storage
	assertions.ErrorIs(s.Load(filename), storage.ErrUnsupportedVersion)
}

func TestLoadBytesErrors(t *testing.T) {
	type Test struct {
		name    string
		buf     []byte
		wantErr string
	}

	// A file with a header, some zeros and a footer
	file := func(h storage.Header, zeros int) []byte {
		h.Magic, h.Version = storage.MagicNumber, storage.CurrentVersion
		footer := storage.Footer{Magic: storage.FooterMagic}
		return slices.Concat(
			unsafe.Slice((*byte)(unsafe.Pointer(&h)), storage.HeaderSize),
			make([]byte, zeros),
			unsafe.Slice((*byte)(unsafe.Pointer(&footer)), storage.FooterSize),
		)
	}

	tests := []Test{
		{
			name:    "empty buffer",
			buf:     []byte{},
			wantErr: "smaller than the",
		},
		{
			name:    "buffer smaller than header",
			buf:     make([]byte, 4),
			wantErr: "smaller than the",
		},
		{
			name:    "zero filled file",
			buf:     make([]byte, 4096),
			wantErr: "bad magic number",
		},
		{
			name:    "without footer",
			buf:     append(file(storage.Header{}, 0), 0),
			wantErr: "footer missing",
		},
		{
			name:    "header alone",
			buf:     file(storage.Header{}, 0)[:storage.HeaderSize],
			wantErr: "too small",
		},
		{
			name:    "field count larger than the file",
			buf:     file(storage.Header{FieldCount: 1 << 34}, 1),
			wantErr: "fields but only",
		},
		{
			name:    "token frequency count overflowing the size check",
			buf:     file(storage.Header{TotalTokenFrequencies: 1<<61 + 1}, 64),
			wantErr: "token frequencies",
		},
		{
			name:    "document count larger than the file",
			buf:     file(storage.Header{TotalDocuments: 5}, 4*int(storage.DocumentIdSize)),
			wantErr: "document ids",
		},
		{
			name:    "position count larger than the file",
			buf:     file(storage.Header{TotalPositions: 1 << 62}, 64),
			wantErr: "positions",
		},
		{
			name:    "bytes that belong to no table",
			buf:     file(storage.Header{TotalDocuments: 1}, int(storage.DocumentIdSize)+8),
			wantErr: "unexpected bytes",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assertions := assert.New(t)

			filename := testsuite.TempFilename(t, "invalid_*.bin")
			err := os.WriteFile(filename, tc.buf, 0o700)
			if !assertions.NoError(err, "failed to write invalid buffer") {
				return
			}

			var s storage.Storage
			err = s.Load(filename)
			if !assertions.Error(err) {
				return
			}
			assertions.ErrorIs(err, storage.ErrCorrupt)
			assertions.Contains(err.Error(), tc.wantErr)
			assertions.Nil(s.DocumentsIds, "failed load must leave the storage empty")
			assertions.Nil(s.Buffer, "failed load must not keep the mapping")
		})
	}
}

// roaring decodes a container of runs without runs, and panics later, when
// something looks for its documents. Only a damaged posting list has one: Bitmap
// panicked if it was the last one, and Verify wherever it was.
func TestPostingListWithoutRuns(t *testing.T) {
	const documents = 1<<16 + 8
	header := []byte{0x3b, 0x30, 1, 0, 0b11} // 2 containers, both of runs
	keys := []byte{0, 0, 0, 0, 1, 0, 0, 0}   // with one document each
	empty, run := []byte{0, 0}, []byte{1, 0, 3, 0, 0, 0}

	for name, list := range map[string][]byte{
		"last":  slices.Concat(header, keys, run, empty),
		"first": slices.Concat(header, keys, empty, run),
	} {
		t.Run(name, func(t *testing.T) {
			assertions := assert.New(t)

			document := uint32(3)
			if name == "first" {
				document += 1 << 16
			}
			s := storage.Storage{
				DocumentsIds:     make([]uuid.UUID, documents),
				TokenFrequencies: storage.TokenFrequencies{{DocumentIndex: document, Frequency: 1}},
				PostingLists: storage.PostingLists{
					Reference:     list,
					Headers:       []storage.PostingListHeader{{Length: uint64(len(list))}},
					DocumentCount: documents,
				},
			}
			tokens := testsuite.MakeTokens("token")
			tokens.Entries[0].FrequencyCount = 1
			s.Strings = tokens.Strings
			s.Fields.Set(1, &storage.Field{Tokens: tokens})

			var bitmap roaring.Bitmap
			assertions.NotPanics(func() {
				err := s.PostingLists.Bitmap(0, &bitmap)
				if name == "last" {
					assertions.ErrorIs(err, storage.ErrCorrupt)
					assertions.True(bitmap.IsEmpty())
				} else {
					assertions.NoError(err)
					assertions.Equal([]uint32{document}, bitmap.ToArray())
				}
			})
			assertions.NotPanics(func() { assertions.ErrorIs(s.Verify(), storage.ErrCorrupt) })
		})
	}
}
