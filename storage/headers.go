package storage

import (
	"bytes"
	"unsafe"

	"github.com/zeebo/xxh3"
)

const MaxPostingListHeaders = 5_000_000

func MaxPostingListHeadersBatch(l int) (n int) {
	return min(MaxPostingListHeaders, l)
}

const MagicNumber uint64 = 0x7E7127E9

const (
	// Original format: no footer, no checksum.
	VersionV1 uint16 = iota
	// Adds a Footer with an xxh3 checksum of every byte before it.
	VersionV2
	// Adds where every token occurs: the number of positions (8B) after the
	// Header, and the position blocks, positions and offsets tables after the
	// token frequencies.
	VersionV3
)

// Newest version SaveTo and Merge write. They only write it for a storage with
// positions: without any, the file is still a VersionV2 one, which older
// releases read. Load accepts every version up to this one.
const CurrentVersion = VersionV3

// Marks the end of a complete file since VersionV2. A file without it was
// truncated or never finished writing.
const FooterMagic uint64 = 0x7E7127E9F007E2

const FooterSize = unsafe.Sizeof(Footer{})

// Footer is the last FooterSize bytes of a file since VersionV2.
type Footer struct {
	// xxh3 of every byte of the file before the footer
	Checksum uint64
	Magic    uint64
}

const HeaderSize = unsafe.Sizeof(Header{})

type Header struct {
	Magic   uint64
	Version uint16
	_/*Padding*/ [6]byte
	TotalDocuments uint32
	_/*Padding*/ [4]byte
	FieldCount                uint64
	TotalPostingLists         uint64
	TotalPostingListsDataSize uint64
	TotalTokenFrequencies     uint64
}

const FieldHeaderSize = unsafe.Sizeof(FieldHeader{})

type FieldHeader struct {
	// xxh3 hashed representation of the field string
	Hash uint64
	// Avgdl used in the BM25 formula
	// Precomputed so the reader can go directly to queries
	AvgDocumentLength float32
	_/*Padding */ [4]byte
	// Storage total document lengths
	TotalDocumentsLength uint64
	// Number of total tokens the field has
	// This number is also the number of posting lists
	TokenCount uint64
	// Sum of all token frequencies count
	TotalTokenFrequencies uint64
	// Number of document lengths included
	DocumentLengthCount uint64
}

const PostingListHeaderSize = unsafe.Sizeof(PostingListHeader{})

type PostingListHeader struct {
	Offset uint64
	Length uint64
}

const TokenFrequencyEntrySize = unsafe.Sizeof(TokenFrequencyEntry{})

type TokenFrequencyEntry struct {
	// The index of the document
	// Mapping this to a human readable key consist in
	// indexing the document id on the document id table
	DocumentIndex uint32
	// Token frequency on this document
	// this value is used by BM25
	Frequency uint32
}

type TokenFrequencies []TokenFrequencyEntry

// Token frequencies located by one PositionBlock
const FrequenciesPerBlock = 64

const PositionBlockSize = unsafe.Sizeof(PositionBlock{})

// PositionBlock locates the positions of FrequenciesPerBlock consecutive token
// frequencies. A token frequency has exactly Frequency positions, stored right
// after the ones of the token frequency before it, so where they start is Start
// plus the frequencies before it in the block: at most 63 additions over
// neighbouring entries, instead of 8 bytes on disk for every one of them.
type PositionBlock struct {
	// Positions stored before the block
	Start uint64
	// Bit i is set if the i-th token frequency of the block has positions
	Mask uint64
}

func (s TokenFrequencies) BinarySearch(docIdx uint32) (i int, found bool) {
	n := len(s)
	// Define cmp(x[-1], target) < 0 and cmp(x[n], target) >= 0 .
	// Invariant: cmp(x[i - 1], target) < 0, cmp(x[j], target) >= 0.
	i, j := 0, n
	for i < j {
		h := int(uint(i+j) >> 1) // avoid overflow when computing h
		// i ≤ h < j
		if s[h].DocumentIndex < docIdx {
			i = h + 1 // preserves cmp(x[i - 1], target) < 0
		} else {
			j = h // preserves cmp(x[j], target) >= 0
		}
	}
	// i == j, cmp(x[i-1], target) < 0, and cmp(x[j], target) (= cmp(x[i], target)) >= 0  =>  answer is i.
	return i, i < n && s[i].DocumentIndex == docIdx
}

const TokenSize = unsafe.Sizeof(Token{})

const MaxRawValueSize = 128

type RawValue struct {
	Size uint64
	Data [MaxRawValueSize]byte
}

func CompareTokens(a, b Token) (cmp int) {
	return bytes.Compare(a.Value.Bytes(), b.Value.Bytes())
}

// RawValueFrom copies b into a RawValue. Only the first MaxRawValueSize bytes
// fit; Size keeps the original length so a longer value can be detected with
// Truncated (BuildFrom rejects such document ids, and cuts such tokens).
func RawValueFrom[T ~string | ~[]byte](b T) (v RawValue) {
	copy(v.Data[:], b)
	v.Size = uint64(len(b))
	return v
}

// Truncated reports whether the value was longer than MaxRawValueSize and so
// lost bytes when it was stored.
func (v *RawValue) Truncated() bool {
	return v.Size > MaxRawValueSize
}

func (v *RawValue) Bytes() (b []byte) {
	return v.Data[:min(MaxRawValueSize, v.Size)]
}

func (v *RawValue) Hash() (hash uint64) {
	return xxh3.Hash(v.Data[:min(MaxRawValueSize, v.Size)])
}

func (v *RawValue) UnsafeString() (s string) {
	return unsafe.String(&v.Data[0], min(MaxRawValueSize, v.Size))
}

type Token struct {
	// Document frequency of the token in all documents
	FrequencyCount uint64
	// Posting list of the documents for this token
	PostingListIndex uint64
	// Token frequencies per document
	FrequenciesIndex uint64
	// Actual content of the token
	Value RawValue
}

const DocumentLengthEntrySize = unsafe.Sizeof(DocumentLengthEntry{})

// This is per field
// Meaning the length only references what the field is actually storing for that particular document
// Writer must ensure they are sorted based on index
type DocumentLengthEntry struct {
	// Index of the document referenced
	Index uint32
	// Actual length of the document in number of tokens
	Length uint32
}

type DocumentId struct {
	Value RawValue
}

const DocumentIdSize = unsafe.Sizeof(DocumentId{})

type DocumentsLengths []DocumentLengthEntry

func (s DocumentsLengths) BinarySearch(docIdx uint32) (i int, found bool) {
	n := len(s)
	// Define cmp(x[-1], target) < 0 and cmp(x[n], target) >= 0 .
	// Invariant: cmp(x[i - 1], target) < 0, cmp(x[j], target) >= 0.
	i, j := 0, n
	for i < j {
		h := int(uint(i+j) >> 1) // avoid overflow when computing h
		// i ≤ h < j
		if s[h].Index < docIdx {
			i = h + 1 // preserves cmp(x[i - 1], target) < 0
		} else {
			j = h // preserves cmp(x[j], target) >= 0
		}
	}
	// i == j, cmp(x[i-1], target) < 0, and cmp(x[j], target) (= cmp(x[i], target)) >= 0  =>  answer is i.
	return i, i < n && s[i].Index == docIdx
}
