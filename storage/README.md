## Layout

```
┌─────────────────────────────────────────────────────┐
│                      HEADER                         │
│  magic (8B) | version (2B) | padding (6B)           │
│  total_docs (4B) | padding (4B)                     │
│  field_count (8B)                                   │
│  total_posting_lists (8B)                           │
│  total_posting_lists_data_size (8B)                 │
│  total_token_frequencies (8B)                       │
│  total_positions (8B, version 3 only)               │
├─────────────────────────────────────────────────────┤
│                  DOC ID TABLE                       │
│  [size (8B) | data (128B)] × total_docs             │
│  (fixed 136B stride; insertion order, not sorted;   │
│   position = internal ID; mapped zero-copy)         │
├─────────────────────────────────────────────────────┤
│           TOKEN FREQUENCIES REGION                  │
│  [doc_index (4B) | frequency (4B)]                  │
│  × total_token_frequencies                          │
│  (fixed 8B stride; indexed by frequencies_index)   │
├─────────────────────────────────────────────────────┤
│           POSITIONS REGION (version 3)              │
│  blocks: [start (8B) | mask (8B)]                   │
│  × total_token_frequencies / 64, rounded up         │
│  positions: [token index (4B)] × total_positions    │
│  offsets: [byte offset (4B)] × total_positions      │
│  (only in indexes with positions)                   │
├─────────────────────────────────────────────────────┤
│                 FIELD BLOCKS                        │
│  ┌───────────────────────────────────────────────┐  │
│  │  hash (8B) | avgdl (4B f32) | Padding (4B)    │  │
│  │  total_docs_length (8B)                       │  │
│  │  token_count (8B) | total_token_freqs (8B)    │  │
│  │  doc_length_count (8B)                        │  │
│  ├───────────────────────────────────────────────┤  │
│  │           DOC LENGTH ENTRIES                  │  │
│  │  [doc_index (4B) | length (4B)]               │  │
│  │  × doc_length_count (fixed 8B stride)         │  │
│  │  (sorted by doc_index ascending)              │  │
│  ├───────────────────────────────────────────────┤  │
│  │             TOKEN ENTRIES                     │  │
│  │  [frequency_count (8B) |                      │  │
│  │   posting_list_index (8B) |                   │  │
│  │   frequencies_index (8B) |                    │  │
│  │   value_size (8B) | value_data (128B)]        │  │
│  │  × token_count                                │  │
│  │  (fixed 160B stride; sorted alphabetically)   │  │
│  └───────────────────────────────────────────────┘  │
│  ...repeated for each field...                      │
├─────────────────────────────────────────────────────┤
│              POSTING LISTS REGION                   │
│  [offset (8B) | length (8B)] × total_posting_lists  │
│  followed by total_posting_lists_data_size bytes    │
│  of roaring bitmaps (offsets relative to the        │
│  start of the bitmap bytes)                         │
│  (indexed by posting_list_index)                    │
├─────────────────────────────────────────────────────┤
│                  FOOTER (since version 2)           │
│  checksum (8B, xxh3 of every byte before it)        │
│  footer magic (8B)                                  │
└─────────────────────────────────────────────────────┘
```

## Invariants

- Doc IDs and token values are stored as `RawValue`: an 8-byte length plus a fixed `MaxRawValueSize`-byte (currently **128**) inline buffer. The doc ID stride is therefore **136 B**; the token entry stride (3 × 8 B index fields + `RawValue`) is **160 B**; the doc-length entry stride is **8 B** (two `uint32` fields, no padding). The fixed stride is what allows the doc ID table and each field's token table to be mapped directly over the file as native Go slices (`unsafe.Slice`) with zero allocation and zero deserialization.
- Doc IDs are stored in the order the documents were passed to `BuildFrom`; `Merge` appends B's IDs after A's. They are not sorted. A document's position in the table is its internal sequential ID used in posting lists and TF entries.
- Token frequencies are written immediately after the doc ID table, before the field blocks. Each `TokenFrequencyEntry` is a fixed 8 B record: `doc_index (uint32, 4B) | frequency (uint32, 4B)` — both fields are naturally aligned, so the struct carries no padding. The `FrequenciesIndex` in a token entry is an absolute offset into this region; the relevant slice is `TokenFrequencies[FrequenciesIndex : FrequenciesIndex+FrequencyCount]`.
- The positions region exists only in version 3 files, which `SaveTo` and `Merge` write when at least one document has positions; without any, the file is a version 2 one. It is three tables of fixed stride: a 16 B `PositionBlock` per 64 token frequencies, the positions and the offsets (both `uint32`). The positions of a TF entry are the `frequency` ones that follow the ones of the TF entry before it. `PositionBlock.Start` is where the block begins, so finding a TF entry's positions takes at most 63 additions over neighbouring entries, and locating them costs 0.25 B per TF entry instead of 8 B. `PositionBlock.Mask` has a bit per TF entry: a document without positions leaves its bits unset and stores nothing. Offsets are a table of their own because scoring never reads them, so they never leave the disk for a query.
- Doc length entries within each field block are sorted by doc_index ascending. This enables a merge scan during BM25 scoring instead of binary search.
- Token entries within each field block are sorted alphabetically by token bytes, so they are binary-searched in place at query time — no btree is built at load. (A btree is used only as a transient accumulator during `BuildFrom`.)
- Posting lists and TF entries within a field are written in the same alphabetical token order, enabling sequential page access during sorted query processing.

## Field widths and ceilings

Several count/size fields are stored as 32-bit integers to keep the on-disk records compact. These widths are deliberate and impose the following hard ceilings on a single storage file:

| Field | Type | Ceiling | Notes |
|---|---|---|---|
| `Header.TotalDocuments` / internal doc index | `uint32` | 4,294,967,295 docs | Internal doc IDs, TF `DocumentIndex`, and `DocumentLengthEntry.Index` are all `uint32`. |
| `TokenFrequencyEntry.Frequency` | `uint32` | 4.29B occurrences | Count of one token in one field of one document — never approached in practice. |
| `DocumentLengthEntry.Length` | `uint32` | 4.29B tokens | Per-document field length in tokens, used as `docLen` in BM25. |
| `Storage.Positions`, `Storage.Offsets` | `uint32` | 4.29B tokens, 4 GiB of text | Per field of one document. How many there are in the file is 64-bit. |

No token frequency can exceed `uint32`, so these widths are safe for any corpus that fits the 4.29B-document ceiling. Fields that index the *whole file* (`FieldCount`, `TotalPostingLists`, `TotalTokenFrequencies`, `FrequenciesIndex`, `PostingListIndex`, per-token `FrequencyCount`, posting list offsets and lengths, and all byte offsets during load) remain 64-bit.

> **When shrinking these widths, keep buffer-length math 64-bit.** During load the remaining-buffer bounds check must compare `uint64(len(buffer))` against the (now 32-bit) record size — never `uint32(len(buffer))`. On a multi-GB index the buffer length exceeds `uint32` range, and truncating it there makes the posting-list bounds check compare against the low 32 bits of the length, which fails spuriously on exactly the large files this engine targets.

## Storage.Size contract

`Storage.Size` is set by both `BuildFrom` and `Load`:

- After `BuildFrom`: exact byte count that `SaveTo` will write, footer included. `SaveTo` itself does not read it.
- After `Load`: number of bytes consumed from the mapped file. Since version 2 this is the whole file, footer included; version 1 files may carry trailing bytes that are not counted.

## Canonical write path

```go
var s Storage
err := s.BuildFrom(docs...)   // computes s.Size; ErrValueTooLong for >128 B ids

err = s.SaveTo("index.bin")   // temp file + buffered writes + checksum footer
                              // + fsync + rename + directory fsync
```

`SaveTo` owns the whole write. It writes to a temporary file next to the
destination (`.index.bin.<random>.tmp`): the header, doc ID table, token frequencies,
positions and field blocks through a 4 MiB buffered writer, then the posting-list headers and
bitmap bytes, then the footer with the xxh3 checksum of everything before it.
It then syncs the file, renames it over the destination and syncs the directory.

Until the rename, the destination is untouched: a failure or crash leaves any
existing index intact, and processes that have the old file loaded keep reading
it (the rename gives the new file a new inode instead of truncating the mapped
one). New files get the usual `0666` minus the umask, like `os.Create`; a
replaced file keeps its permissions, and a destination that is a symlink has
its target replaced, not the link. `SaveToNew` does the same but refuses to replace an existing file
(`errors.Is(err, os.ErrExist)`). There is no separate "write into a
caller-provided buffer" entry point.

`BuildFrom` returns `ErrValueTooLong` for a document ID over `MaxRawValueSize`
bytes and `ErrTooManyDocuments` past the `uint32` document limit, leaving the
storage unchanged. A longer token is cut to that size. A storage loaded from a file is closed
only once the new one is built, so documents may point into the old mapping
(for example to rebuild an index from its own tokens). A token listed twice in one document's field
has its frequencies summed, and a field listed twice in one document has its
lengths summed.

A field gets positions by setting `FieldDefinition.Positions`, which
`fields.TextFieldWithPositions` does. They are grouped by token, so its tokens
must be sorted and unique and their frequencies must add up to the number of
positions; `BuildFrom` returns `ErrInvalidPositions` otherwise. A field with
positions listed twice in one document keeps none there.

## Canonical read path

```go
var s Storage
err := s.Load("index.bin")   // open + mmap(PROT_READ, MAP_SHARED) + madvise
defer s.Close()              // munmap + close fd

// s is now queryable; token/doc/TF tables are mapped in place as fixed-stride
// slices (no btree rebuilt — tokens are binary-searched directly), and all
// reads are O(log n) search + O(1) slice access
```

`Load` maps the file read-only and points every table (`DocumentsIds`,
`TokenFrequencies`, the positions tables, each field's `DocumentLengths` and
`Tokens`, and the posting lists) directly into the mapped pages via `unsafe.Slice`. Nothing is copied out
of the mapping, so the `Storage` is valid only until `Close`. `Close` clears the
storage so that stale use fails cleanly; slices taken from it before `Close`
must not be used afterwards. `Load` on a storage that is already loaded closes
it first.

Before mapping any table, `Load` checks the magic number, the version, and (since
version 2) the footer, then checks that every table fits in the remaining bytes.
Size checks divide instead of multiplying, so a damaged count cannot overflow
past them, and the field count is bounded by the file size before anything is
allocated. Errors caused by the file's contents wrap `ErrCorrupt` (or
`ErrUnsupportedVersion`), and a failed `Load` leaves the storage empty.

`Load` does not read every byte, so it stays fast on large files. `Verify` does:

```go
if err := s.Verify(); err != nil { // errors.Is(err, ErrCorrupt); ErrChecksum for a bad checksum
    log.Fatal(err)
}
```

It compares the file's xxh3 with the footer (since version 2), then checks every
internal reference: doc IDs and tokens fit their 128-byte slots, tokens are
strictly sorted, each token's frequencies and posting list are in range, name
the same documents, and reference only existing documents, and the position
blocks account for every position. Version 1 files get
the reference checks only.

## Posting list decoding

A `PostingList` is a thin `{ Data []byte }` view into the mmap'd file. Decode
posting list `i` into a roaring bitmap with `PostingLists.Bitmap`, which clears
the destination and uses `FromUnsafeBytes` — the bitmap aliases the mmap buffer
with no copy:

```go
var bm roaring.Bitmap
err := s.PostingLists.Bitmap(int64(token.PostingListIndex), &bm) // zero-copy, no allocation
```

`Bitmap` returns an error wrapping `ErrCorrupt` and leaves `bm` empty if the
index or its header points outside the file, the bytes do not decode, or the
bitmap references a document past the document count. Queries ignore the error
and so drop a damaged posting list instead of crashing. Use the token's
frequencies through `Storage.FrequenciesOf(token)`, which returns `nil` for an
out-of-range token instead of panicking. `PostingLists.Get(i).UnsafeBitmap(&bm)`
still works, but skips the document range check.

Because the decoded bitmap points into read-only mmap pages, it must not be
mutated in place. Clone first if you need to modify it:

```go
owned := bm.Clone()
owned.Add(newDocID)
```

## Reading positions

`Storage.PositionsOf(token, i)` returns where a token occurs in the document of
its `i`-th frequency, as two slices of the mapped file:

```go
freqs := s.FrequenciesOf(token)
i, found := freqs.BinarySearch(docIndex)
positions, offsets := s.PositionsOf(token, i) // len == freqs[i].Frequency
```

Both are `nil` for a document without positions and for a damaged range.

## Merge

`Merger.Merge` combines two storages into a single output file using a
streaming, temp-file-backed pipeline. No output size pre-computation is
required. The only precondition is that doc ID ranges are disjoint:
every doc ID in `b` must sort after every doc ID in `a`. This is guaranteed
when the corpus is partitioned by range before building each batch.

```go
m := storage.Merger{TempDir: "/tmp"} // scratch files written here during merge

err := m.Merge("merged.bin", &a, &b)

var merged Storage
err = merged.Load("merged.bin")
defer merged.Close()
```

The output is written like `SaveTo`: to a temporary file next to
`merged.bin`, with a checksum footer, synced and renamed into place, so a
failed or interrupted merge never leaves a partial `merged.bin` and never
touches its inputs. Every write error is checked. Set `NoReplace: true` to make
`Merge` refuse to replace an existing file. A damaged input (an out-of-range
reference or a posting list that does not decode) makes `Merge` return an
error wrapping `ErrCorrupt` instead of panicking or copying the damage into a
new file with a fresh checksum.

### Merge semantics

Fields are classified into three groups per merge:

- **A-only fields**: written verbatim, indices resequenced via global cursors.
- **B-only fields**: written with all internal doc indices shifted by
  `len(a.DocumentsIds)`. Posting list bitmaps are re-encoded with the offset
  applied. Token frequency `DocumentIndex` values are shifted accordingly.
- **Collision fields** (same field hash in both): tokens are further
  classified as A-only, B-only, or shared. Shared tokens have their posting
  lists unioned (B's doc IDs shifted before OR), their frequency slices
  concatenated (B's entries shifted), and `FrequencyCount` summed.
  `AvgDocumentLength` is recomputed from the merged `DocumentLengths` slice.

Field count in the output is `len(a.Fields) + len(b.Fields) - collisions`.

Positions do not depend on the document's index, so they are copied verbatim, one
slice per token and side, while the token frequencies are written. The sizes of
the three tables are known beforehand, so each has its own writer at its place in
the output and no scratch file is needed. Only the blocks are computed again. If
just one side has positions, the documents of the other one get unset bits.

### Large-corpus ingestion pattern

For corpora too large to fit in one `BuildFrom` call, partition docs into
unsorted batches, build each batch into a segment file in parallel, then merge
pairwise:

```go
// Build segments in parallel (each worker owns a disjoint doc ID range)
segments := buildSegmentsParallel(batches) // []string of file paths

// Pairwise merge until one file remains
for len(segments) > 1 {
    next := mergePass(segments, m)
    segments = next
}
// segments[0] is the final index
```

With ~2 GB of heap per 1M-doc segment build and a merge that holds only the
working set (not the whole corpus), ingestion scales to arbitrarily large
corpora within a bounded memory envelope. This is not a projection: textiplex
indexed the **full 120 GB English Wikipedia export (25.65M documents)** into a
**70 GB index** on a single i9-10900K in **~33.6 min of segment creation** followed
by **~30.9 min of merge**, **~1 h 4.5 min total**. Bluge and Bleve cannot complete
this corpus; they OOM during segment combination.

## BM25 scoring formula

```
score(doc, term) = idf(term) × (tf × (k1+1)) / (tf + k1 × (1 - b + b × docLen/avgdl))

idf(term) = log(1 + (totalDocs - docFreq + 0.5) / (docFreq + 0.5))
```

Where:
- `totalDocs` — from the header
- `docFreq` — `Token.FrequencyCount`
- `tf` — `TokenFrequencies[FrequenciesIndex + offset].Frequency` for the candidate doc
- `docLen` — `DocumentLengths[i].Length` for the candidate doc (binary search or merge scan)
- `avgdl` — `Field.AvgDocumentLength`

## Benchmarks

1M documents with 3 fields each and 1 unique token per field.
Medians of 5 runs of v2.0.0 on an Intel Core i7-1280P, Linux, amd64, Go 1.27.4.
The [README](../README.md#current-code) has the rest of them, and the comparison
with other engines.

| Operation | Time | Throughput | Heap | Allocs |
|---|---|---|---|---|
| BuildFrom | 1.75 s | — | 1.70 GB | 21.2M |
| Merge 2×500K→1M | 876 ms | 875 MB/s | 0.96 GB | 15.0M |
| Load | 3.54 ms | — | 2.1 KB | 8 |

`Load` maps the file and slices it. All it goes through is the header of each
posting list, 16 bytes per token, so no throughput figure is given. Heap is the
total allocated per operation (`B/op`), not peak resident memory.

### Full English Wikipedia

The decisive result: textiplex indexed the **complete 120 GB English Wikipedia
export — 25,653,263 documents** (id + `title` + `content`, parsed with
`encoding/json/v2`) into a **70 GB index** on an i9-10900K.

| Phase | Time | Peak RAM |
|---|---|---|
| Segment creation (indexing) | 33.6 min | 14 GB |
| Merge (parallel) | 30.9 min | see note below |
| **Total** | **1 h 4.5 min** | — |

> **Merge peak RAM is unmeasured in this run.** The 30.9 min figure comes from
> the parallel bottom-up merge (up to 8 workers). Because multiple pairwise
> merges run concurrently, peak resident memory is expected to exceed the
> 12 GB of the older serial merge and must be re-measured (e.g. `/usr/bin/time
> -v` maxrss) before quoting a number here. The `B/op` reported by `go test
> -benchmem` is cumulative allocation traffic, not resident set size, and is
> not a substitute.

~214 GB/hour during segment creation, ~112 GB/hour end-to-end. **Bluge
(upstream and [fork](https://github.com/pluto-org-co/bluge)) and Bleve all OOM during the merge and never finish** —
textiplex is the only Go FTS engine able to fully index Wikipedia.
