package storage

import (
	"unsafe"
	"uuid"
)

const MagicNumber uint64 = 0x7E7127E9

// First version that keeps the values of the tokens in Storage.Strings. The files of
// textiplex v2.1 and older, which have up to a 4 here, had every value inside of its
// Token, in 128 bytes. Tokens are used as they are in the file, so those cannot be
// read anymore.
const VersionV5 uint16 = 5

// Newest version SaveTo and Merge write. Load accepts every version from VersionV5
// up to this one.
const CurrentVersion = VersionV5

// Marks the end of a complete file. A file without it was truncated or never
// finished writing.
const FooterMagic uint64 = 0x7E7127E9F007E2

const FooterSize = unsafe.Sizeof(Footer{})

// Footer is the last FooterSize bytes of a file.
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
	// Without any, the file does not have their three tables
	TotalPositions uint64
	// Bytes of Storage.Strings
	TotalStringsSize uint64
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

// Largest value of a token: its size is a uint32. BuildFrom cuts the longer ones.
const MaxTokenSize = 1<<32 - 1

// Token is a value that some documents have in a field. The value itself is in
// Storage.Strings, where two fields that have the same one share it.
type Token struct {
	// Where its value starts in Storage.Strings, and how many bytes it has. See Value
	ValueOffset uint64
	ValueSize   uint32
	// Document frequency of the token in all documents
	FrequencyCount uint32
	// Posting list of the documents for this token
	PostingListIndex uint64
	// Token frequencies per document
	FrequenciesIndex uint64
}

// Value returns the value of the token. strings are the ones of its storage. The
// value is a part of them: do not modify it, nor use it after the storage is closed.
// It is empty if it lies outside of the strings (a damaged file).
func (t *Token) Value(strings []byte) (value []byte) {
	end := t.ValueOffset + uint64(t.ValueSize)
	if end < t.ValueOffset || end > uint64(len(strings)) {
		return nil
	}
	return strings[t.ValueOffset:end:end]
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

const DocumentIdSize = unsafe.Sizeof(uuid.UUID{})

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
