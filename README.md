# textiplex

[![Go Reference](https://pkg.go.dev/badge/github.com/RogueTeam/textiplex.svg)](https://pkg.go.dev/github.com/RogueTeam/textiplex)
[![Release](https://img.shields.io/github/v/release/RogueTeam/textiplex)](https://github.com/RogueTeam/textiplex/releases)
[![Go version](https://img.shields.io/github/go-mod/go-version/RogueTeam/textiplex)](go.mod)
[![License](https://img.shields.io/badge/license-AGPL--3.0%20%2B%20Commons%20Clause-blue)](LICENSE)

A high-performance, low-memory full-text search engine written in Go. Built from first principles with zero OOP overhead, immutable mmap'd index files, and a streaming merge pipeline that outperforms every Go FTS engine benchmarked to date.

**textiplex is the only Go full-text search engine able to fully index English Wikipedia.** On a single desktop CPU it indexed the complete 120 GB export — 25.65M documents — into a 70 GB index inside a bounded memory envelope (14 GB peak during indexing) in about 1 h 5 min of wall time. Bluge (both upstream and a heavily optimized fork) and Bleve all ran out of memory and crashed during the merge, well before finishing. See [Benchmarks](#benchmarks).

## Design philosophy

Most search engines in Go are ports or wrappers of JVM-era architectures — Lucene's segment model translated into Go, with all the object allocation patterns that implies. textiplex is built differently.

**Zero OOP.** No interface dispatch on the hot path. No virtual method tables. No heap allocation where a value or a slice will do. Functions operate on concrete types directly. The result is a build pipeline with 3× fewer allocations than the best available Go alternative.

**Immutable files.** An index segment is a single mmap'd file. Once written it is never modified in place. Queries read directly from OS-managed pages with zero deserialization cost. The page cache is your cache.

**Streaming merge.** Two segments are merged by streaming through temp files, rewriting doc ID offsets as bytes flow through. The merge pipeline never holds both input segments plus the output in memory simultaneously, so peak memory tracks the working set, not the corpus size. This is what lets textiplex merge a 70 GB index within a bounded memory envelope that tracks the working set rather than the corpus size.

**Fixed-size records.** Doc IDs and token entries are fixed-stride records (a `RawValue` is an 8-byte length plus a 128-byte inline buffer). Because every record has the same size, the doc ID table and each field's token table are mapped directly over the mmap'd file as native Go slices with zero allocation and zero deserialization — no per-record length prefixes to walk, no btree to rebuild at load time. Sorted token tables are binary-searched in place. This single decision is what moved Wikipedia from "OOM at 5%" to "fully indexed".

**Ownership-aware bitmaps.** A posting list loaded from disk is just a `[]byte` slice pointing into the kernel page cache. Decoding it into a roaring bitmap (`PostingList.UnsafeBitmap`) is zero-copy via `FromUnsafeBytes`; any code path that needs to mutate clones first, while read-only paths skip the clone entirely.

## Benchmarks

The Wikipedia run and the comparison tables against Bluge and Bleve were measured on an **Intel Core i9-10900K @ 3.70 GHz** (10 cores / 20 threads), Linux, amd64, at an earlier version of the code. Numbers for the current code, measured on a different machine, are in [Current numbers](#current-numbers-i7-1280p).

### Full English Wikipedia — the headline result

textiplex indexed the **complete English Wikipedia export end to end**. No other Go FTS engine tested could do this: Bluge upstream, the optimized Bluge fork, and Bleve all exhausted memory and crashed during the merge phase, never reaching completion.

The corpus is prepared as a single newline-delimited JSON file where each record carries a document id, a `title` field, and a `content` field. Parsing is done with `encoding/json/v2` (jsonv2), which is fast enough that decoding is effectively free — the measured time is almost entirely the indexing work itself, not I/O or parsing.

| | Value |
|---|---|
| Documents indexed | **25,653,263** |
| Source JSON | **120 GB** (jsonv2, streamed in ~1 GB batches) |
| Output index | **70 GB** (single immutable file) |
| Segment creation (indexing) | **33.6 min** (peak **14 GB** RAM) |
| Merge (parallel) | **30.9 min** (peak RAM unmeasured, see note) |
| **Total wall time** | **1 h 4.5 min** |
| Indexing throughput | **~214 GB/hour** (segment creation) |
| End-to-end throughput | **~112 GB/hour** (including the full merge) |
| Sustained rate | ~12,700 docs/s indexing · ~6,600 docs/s end-to-end |

Segment creation stayed inside a bounded memory envelope on a consumer desktop CPU, never exceeding 14 GB with no swap. This is the property the fixed-size record layout and zero-copy mmap merge were built for: memory use is a function of the working set, not the corpus size.

> **Note on merge peak RAM.** The 30.9 min merge is the parallel bottom-up pipeline (up to 8 workers). Its peak resident set is expected to be higher than the older serial merge and has not been measured in this run, so no figure is quoted. `go test -benchmem` reports cumulative allocation traffic (`B/op`), not resident set size. Re-measure with `/usr/bin/time -v` (maxrss) before publishing a merge RAM number.

> **Bluge and Bleve cannot index Wikipedia.** Both Bluge variants and Bleve OOM during segment combination far short of completion. Their memory use grows with the corpus, so the 120 GB dataset is simply out of reach on this hardware regardless of how long you are willing to wait.

### 1M-document construction

1M documents, 3 fields per document, 1 unique token per field — the direct equivalent of Bluge's `BenchmarkOfflineWriter`.

| Engine | Time | Throughput | Heap | Allocs |
|---|---|---|---|---|
| **textiplex** `BuildFrom` | **2.84s** | — | **2.12 GB** | **33.5M** |
| **textiplex** `Merge` 2×500K→1M | **1.35s** | **375 MB/s** | **0.71 GB** | **19.5M** |
| **textiplex** `Load` | **0.63s** | **804 MB/s** | **0.78 GB** | **27.0M** |
| Bluge fork (offline) | 5.47s | — | 6.34 GB | 104.9M |
| Bluge upstream (offline) | 12.28s | — | 8.20 GB | 131.0M |
| Bleve (offline) | 24.28s | — | 10.07 GB | 146.5M |

The `Load` row predates the current loader, which maps the file and slices it in place instead of parsing it. See [Current numbers](#current-numbers-i7-1280p) for how it behaves now.

### Improvement ratios — `BuildFrom` (2.84s) vs full offline build

| Comparison | Time | Heap | Allocs |
|---|---|---|---|
| vs Bluge fork | 1.9× faster | 3.0× less | 3.1× fewer |
| vs Bluge upstream | 4.3× faster | 3.9× less | 3.9× fewer |
| vs Bleve | 8.5× faster | 4.7× less | 4.4× fewer |

### Query latency

Boolean query benchmarks over a 1,000-document corpus (one 200-token body field per document, a 50-term vocabulary shared by every document plus one unique term per document), lower is better:

| Query | textiplex | Bluge fork | Bluge upstream |
|---|---|---|---|
| Combined (Must + Should + MustNot) | **3.4 µs / 33 allocs** | 130 µs / 97 | 140 µs / 102 |
| Selective | **1.1 µs / 22 allocs** | 4.7 µs / 41 | 3.7 µs / 42 |
| Should | **308 µs / 34 allocs** | 353 µs / 2063 | 369 µs / 2065 |
| Must | **304 µs / 34 allocs** | 384 µs / 2074 | 419 µs / 2075 |

### Current numbers (i7-1280P)

Current code, measured on an **Intel Core i7-1280P** (12th gen, 20 threads), Linux, amd64, Go 1.27.4. These are not comparable with the i9-10900K tables above: the CPU and the code both differ. Each benchmark ran once (`-count=1`), so treat timing differences under about 10% as noise. Heap and allocation counts don't depend on timing and are exact.

Construction and loading, same 1M-document corpus as above:

| Operation | Time | Throughput | Heap | Allocs |
|---|---|---|---|---|
| `BuildFrom` | 1.75 s | — | 1.70 GB | 21.2M |
| `Writer.Batch` + `Writer.Merge` (1M docs to one segment on disk) | 1.96 s | — | 1.75 GB | 21.2M |
| `Merge` 2×500K→1M | 0.87 s | 880 MB/s | 0.95 GB\* | 15.0M\* |
| `Load` | 3.6 ms | — | 2.1 KB | 7 |

`Load` maps the file and slices it without reading the pages, so its time does not grow with the amount of data read and no throughput figure is given. Heap is the total allocated per operation (`B/op`), not peak resident memory.

\* From an earlier run with `-benchmem`; this run measured the merge's time only. The merge code has not changed since.

Queries, same 1,000-document corpus as above:

| Query | textiplex |
|---|---|
| Combined (Must + Should + MustNot) | 4.3 µs / 60 allocs |
| Selective | 1.2 µs / 38 allocs |
| Should | 46.7 µs / 65 allocs |
| Must | 43.9 µs / 79 allocs |

Unfielded terms over indexes with several fields. An unfielded term is looked up in every field. Each index has 1,000 documents; every field holds ten terms shared by all documents, and the first field also holds one term unique to each document. *Selective* is one Must term held by a single document; *should* is two terms held by every document in every field.

| Fields | Selective | Should |
|---|---|---|
| 1 | 1.0 µs / 37 allocs | 86 µs / 48 allocs |
| 4 | 1.0 µs / 37 allocs | 161 µs / 132 allocs |
| 16 | 1.6 µs / 37 allocs | 431 µs / 468 allocs |
| 32 | 2.1 µs / 37 allocs | 828 µs / 916 allocs |

Sorting by a field (`FieldScore` + `ResolveScores`): all 10,000 documents of an index, by a numeric field with 1,000 distinct values. The cost grows with the number of distinct values in the field, not with the number of matches.

| Documents with a value | Time | Allocs |
|---|---|---|
| All | 9.0 ms | 10,785 |
| Half | 11.0 ms | 11,450 |

End to end through `Reader.QueryString`: parsing and compiling the query, filtering, scoring or sorting, and copying out the first page of 10 ids. The index has 5,000 documents with an English `title` and `body`, a keyword `kind` and an integer `age` (90 distinct values).

| Query | Time / allocs |
|---|---|
| `+uniq2500` (selective) | 7.1 µs / 119 |
| `fox river` (every document matches) | 501 µs / 194 |
| `+fox river -stone` | 37.3 µs / 237 |
| `+kind:book title:fox` | 115 µs / 237 |
| `+age:>=20 +age:<60` (range) | 507 µs / 1,526 |
| `+kind:book`, sorted by `age` | 90.8 µs / 710 |
| `+kind:book`, sorted by `age`, reversed | 90.2 µs / 710 |

Parsing the query string (`dorks.Parse`), alone and followed by `Compile`. `QueryString` pays both on every call; to run the same query many times, compile it once and pass it to `Reader.Query`.

| Query | Parse | Parse + compile |
|---|---|---|
| `+jon +snow winterfell -lannister north wall` | 22.3 µs / 252 allocs | 32.3 µs / 295 allocs |
| `+pingüino +Zürich 東京 -Москва crème brûlée` | 22.3 µs / 252 allocs | 24.1 µs / 301 allocs |
| `+age:>=30 -country:UK name:jon~1 title:x;2 "New York"` | 33.8 µs / 381 allocs | 33.6 µs / 422 allocs |

## File format

```
┌─────────────────────────────────────────────────────┐
│                      HEADER                         │
│  magic (8B) | version (2B) | padding (6B)           │
│  total_docs (4B) | padding (4B)                     │
│  field_count (8B)                                   │
│  total_posting_lists (8B)                           │
│  total_posting_lists_data_size (8B)                 │
│  total_token_frequencies (8B)                       │
├─────────────────────────────────────────────────────┤
│                  DOC ID TABLE                       │
│  [size (8B) | data (128B)] × total_docs             │
│  (fixed 136B stride; insertion order, not sorted;   │
│   position = internal doc ID; loaded zero-copy)     │
├─────────────────────────────────────────────────────┤
│           TOKEN FREQUENCIES REGION                  │
│  [doc_index (4B) | frequency (4B)]                  │
│  × total_token_frequencies                          │
│  (fixed 8B stride)                                  │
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
│  ├───────────────────────────────────────────────┤  │
│  │             TOKEN ENTRIES                     │  │
│  │  [frequency_count (8B) |                      │  │
│  │   posting_list_index (8B) |                   │  │
│  │   frequencies_index (8B) |                    │  │
│  │   value_size (8B) | value_data (128B)]        │  │
│  │  × token_count                                │  │
│  │  (fixed 160B stride; sorted alphabetically;   │  │
│  │   binary-searchable in place, no btree)       │  │
│  └───────────────────────────────────────────────┘  │
├─────────────────────────────────────────────────────┤
│              POSTING LISTS REGION                   │
│  [offset (8B) | length (8B)] × total_posting_lists  │
│  followed by total_posting_lists_data_size bytes    │
│  of roaring bitmaps (offsets relative to the        │
│  start of the bitmap bytes)                         │
├─────────────────────────────────────────────────────┤
│                  FOOTER (version 2)                 │
│  checksum (8B, xxh3 of every byte before it)        │
│  footer magic (8B)                                  │
└─────────────────────────────────────────────────────┘
```

Files are written in format version 2, which adds the footer. Version 1 files (no footer) are still read, so existing indexes keep working; merging them produces version 2 output. `Load` rejects files with the wrong magic number (including files written on a machine of the other byte order), a newer version, or a version 2 file whose footer is missing, i.e. one that was truncated or never finished writing.

### Invariants

- Doc IDs and token values are stored as `RawValue`: an 8-byte length plus a fixed `MaxRawValueSize`-byte (currently **128**) inline buffer. The doc ID stride is therefore **136 B**; the token entry stride (3 × 8 B index fields + `RawValue`) is **160 B**; the doc-length entry stride is **8 B** (two `uint32` fields, no padding). These fixed strides allow the respective tables to be mapped directly over the mmap'd file as native Go slices with zero allocation and zero deserialization.
- Doc IDs are stored in the order the documents were passed to `BuildFrom`; `Merge` appends the second segment's IDs after the first's. They are not sorted. Position in the table is the internal doc ID used in posting lists and TF entries.
- Token frequencies are written immediately after the doc ID table, before the field blocks. Each entry is a packed 8 B record (`doc_index uint32 | frequency uint32`, no padding); the `FrequenciesIndex` field in each token entry is an absolute offset into this region.
- Doc length entries within each field sorted by `doc_index` ascending, enabling merge-scan during BM25 scoring.
- Token entries within each field sorted alphabetically, enabling binary search and range iteration.
- TF entries for a token are contiguous: `TokenFrequencies[FrequenciesIndex : FrequenciesIndex+FrequencyCount]`.

## Usage

### Indexing: Writer

`Writer` manages a multi-segment index. Batches are written concurrently as individual segments; `Merge` reduces them to a single segment required by `Reader`.

```go
writer := textiplex.Writer{
    // Temporary directory for intermediate merge files
    TemporaryDirectory: "/tmp/textiplex-tmp",
    // Directory where segments are written and merged
    Directory: "/var/lib/myapp/index",
}
```

Both directories must exist before use. `Writer` does not create them.

#### Building a batch

A `Batch` accumulates documents before being flushed to disk. Allocate field and token pools outside the batch loop to reuse memory across insertions.

```go
import (
    "github.com/RogueTeam/textiplex/fields"
    "github.com/RogueTeam/textiplex/pool"
    "github.com/RogueTeam/textiplex/storage"
    "github.com/RogueTeam/textiplex/tokenizer/en"
    "github.com/RogueTeam/textiplex/tokenizer/keyword"
)

tokenPool  := pool.New[storage.TokenDefinition](20)
fieldPool  := pool.New[storage.FieldDefinition](20)
batch      := fields.NewBatch(50) // initial capacity hint

for _, doc := range documents {
    nameField := fieldPool.Get()
    totalSize := fields.TextField(nameField, tokenPool, "name", []byte(doc.Name), en.Tokenizer)

    idField := fieldPool.Get()
    totalSize += fields.KeywordField(idField, tokenPool, "id", []byte(doc.ID))

    ageField := fieldPool.Get()
    totalSize += fields.IntegerField(ageField, tokenPool, "age", doc.Age)

    batch.Insert(
        storage.DocumentId{Value: storage.RawValueFrom(doc.ID)},
        totalSize,
        nameField, idField, ageField,
    )
}
```

The document ID passed to `batch.Insert` is what `Reader` returns at query time. Use a value that lets you look up the full document in your external store.

#### Field types

| Constructor | Tokenizer | Use for |
|---|---|---|
| `fields.TextField` | caller-supplied | natural language: names, addresses, descriptions |
| `fields.KeywordField` | exact match, no stemming | IDs, codes, enum values, tags |
| `fields.IntegerField` | numeric | integer ages, rankings, counts (enables field-sort) |
| `fields.UnsignedIntegerField` | numeric | non-negative values up to `math.MaxUint64`: sizes, counters, unsigned IDs (enables field-sort) |
| `fields.FloatField` | numeric | floating-point scores, prices, measurements (enables field-sort) |

#### Flushing a batch

```go
if err := writer.Batch(batch); err != nil {
    log.Fatal(err)
}
```

`Batch` is safe to call from multiple goroutines. Each call writes an independent segment to `Directory`. You can call it as many times as needed before merging.

Each segment is written under a temporary name, synced, and renamed into place, so a crash never leaves a partial segment. Segment numbers continue after the highest segment already in `Directory`, and a segment never replaces an existing file, so a restarted process cannot overwrite earlier batches. Only one process should write to a `Directory` at a time.

`Batch` returns `storage.ErrValueTooLong` if a document ID or a token is longer than 128 bytes (`storage.MaxRawValueSize`), instead of storing it cut short.

#### Merging segments

```go
if err := writer.Merge(); err != nil {
    log.Fatal(err)
}
```

`Merge` performs a parallel bottom-up pairwise merge until at most one segment remains, with up to `MaxWorkers` merges at a time (default `runtime.NumCPU()`). Lower `MaxWorkers` to bound peak memory. `TemporaryDirectory` only holds scratch files used while a merge runs; merged segments are written into `Directory`.

Merging is crash-safe. Each pairwise merge first records its two inputs in a `<output>.seg.parents` file, writes the output under a temporary name, syncs it and renames it into place, and only then deletes the inputs and the record. If the process dies at any point, the next `Merge` finishes or discards the interrupted merge, so no documents are lost or duplicated, and deletes temporary segment files the crash left behind. `Directory` only counts `*.seg` files as segments; temporary and record files are ignored. (The test suite kills `Merge` with `SIGKILL` hundreds of times at random points and checks every document survives exactly once.)

Set `VerifySegments: true` to check every input with `storage.Verify` (checksum and internal references) before merging it. A damaged segment is then reported instead of merged and deleted. It costs one extra full read of each input.

Call `Merge` after all `Batch` calls are done. Do not call it while background batching goroutines are still running: `Merge` treats unfinished segment files in `Directory` as crash leftovers and deletes them.

---

### Reading: querying the index

`Reader` is the query entry point. It wraps the merged segment and exposes Lucene-compatible query string parsing via the Dorks DSL.

#### Setup

```go
import (
    "github.com/RogueTeam/textiplex"
    "github.com/RogueTeam/textiplex/tokenizer/en"
    "github.com/RogueTeam/textiplex/tokenizer/keyword"
    "github.com/zeebo/xxh3"
)

reader := textiplex.Reader{
    // When a query term has no explicit field (e.g. "+Alice"), AllField pins it
    // to a specific field hash instead of searching across all fields.
    // Set to xxh3.HashString("field-name") to restrict bare terms, or leave as
    // zero (AllFieldNone) to keep the default cross-field behaviour.
    AllField:         0, // dorks.AllFieldNone — cross-field search
    // Tokenizer used for any field not listed in FieldTokenizers
    DefaultTokenizer: en.Tokenizer,
    // Per-field tokenizer overrides, keyed by xxh3.HashString("field-name")
    FieldTokenizers: map[uint64]tokenizer.Tokenizer{
        xxh3.HashString("id"): keyword.Tokenizer,
    },
}

if err := reader.Reset("/var/lib/myapp/index"); err != nil {
    log.Fatal(err)
}
defer reader.Close()
```

`Reset` memory-maps the single segment in `Directory` and initialises the searcher. It returns an error if the directory is empty or contains more than one segment -- always merge before opening a reader. `Close` releases the mmap.

#### Querying

```go
// BM25-ranked results
seq, err := reader.QueryString(0, textiplex.SortFieldBM25, false, "+Alice +USA")
if err != nil {
    log.Fatal(err)
}

for docId := range seq {
    fmt.Println(string(docId)) // look up full document in your external store
}
```

`QueryString` returns an `iter.Seq[[]byte]` of raw document IDs in score order. The sequence is lazy: every matching document is scored and ranked when iteration starts, and breaking early saves copying the remaining IDs. Each yielded ID is a copy, so you can keep it after the loop or after `Close`.

`Close` and `Reset` wait for queries that are reading the index. An iteration that is still running when the reader is closed or reset stops early rather than reading the closed index. It is safe to call them from inside the loop.

`skip` is a zero-based offset that skips the first N results — use it for pagination. `reverse` inverts the iteration order over the scored result set. Documents with equal scores come in index order, and identical queries score identically bit for bit, so pages of the same index fetched with `skip` neither overlap nor miss documents.

Every document that matches the query is returned, whatever the sort. Documents the ranking gives no score — no value in the sort field, or a BM25 score of 0 (for example a Must boosted `;0` used as a pure filter) — come after the ranked ones in both directions; `reverse` inverts the ranked documents only, and `skip` counts from the start of the whole sequence.

#### Query syntax (Dorks DSL)

The query language maps 1:1 to Lucene and Bluge query string syntax.

| Syntax | Meaning |
|---|---|
| `+term` | Must contain term (AND) |
| `-term` | Must not contain term (NOT) |
| `term` | Should contain term (contributes to BM25 score) |
| `field:term` | Restrict match to a specific field |
| `+field:term -other:val` | Field-scoped AND/NOT |
| `term~k` | Fuzzy: terms within edit distance `k` (opt-in, see below) |

Examples:

```
+Jon +Snow                    // must match both terms anywhere
+country:USA                  // must match USA in the country field
+Grace +country:USA           // AND across field and default fields
+David -country:UK            // David anywhere, but not if country is UK
```

Fuzzy matching is off by default, because each `term~k` runs a Levenshtein automaton over the term dictionary of every field the term is missing from. With it off, `term~k` matches the exact term only. Enable it on the reader before `Reset`; `LevenshteinMaxK` is the largest edit distance a query may ask for (larger `k` are capped to it, and to 3), and `LevenshteinM` caps how many terms one fuzzy term expands to per field (default 10):

```go
reader := &textiplex.Reader{DefaultTokenizer: en.Tokenizer, LevenshteinMaxK: 1}
```

#### Sort modes

| Value | Behaviour |
|---|---|
| `textiplex.SortFieldBM25` | Rank by BM25 relevance (default) |
| `SortField(xxh3.HashString("age"))` | Rank by the numeric value of a field |

Field sort is useful for dates, numeric rankings, or any case where you want a deterministic order independent of term frequency. Field sort is ascending by value (`reverse` for descending); a document is ranked by its smallest value in the field, equal values keep index order, and documents without the field follow the ranked ones.

```go
byAge := textiplex.SortField(xxh3.HashString("age"))
seq, err := reader.QueryString(0, byAge, false, "+country:Canada")
```

#### Tokenizer consistency

textiplex applies the same tokenizer at both index and query time. Fields not listed in `FieldTokenizers` fall back to `DefaultTokenizer`. The map key is `xxh3.HashString("field-name")`.

> **Important:** if you index a field with `keyword.Tokenizer` and query it with `en.Tokenizer` (or vice versa), terms will not match. Keep the tokenizer assignment in `Reader.FieldTokenizers` identical to what was used in the corresponding `fields.TextField` or `fields.KeywordField` calls at index time.

Numeric fields need their matching tokenizer too, so the query value is encoded the same way as the indexed value:

| Field constructor | Query tokenizer |
|---|---|
| `fields.IntegerField` | `integer.Tokenizer` |
| `fields.UnsignedIntegerField` | `unsigned.Tokenizer` |
| `fields.FloatField` | `floating.Tokenizer` |

Signed and unsigned integers use different byte layouts, so `integer.Tokenizer` never matches an unsigned field. Don't index the same field name with both `IntegerField` and `UnsignedIntegerField`.

---

### End-to-end example

```go
// --- Index time ---

writer := textiplex.Writer{
    TemporaryDirectory: "/tmp/textiplex-tmp",
    Directory:          "/var/lib/myapp/index",
}

tokenPool := pool.New[storage.TokenDefinition](20)
fieldPool := pool.New[storage.FieldDefinition](20)
batch     := fields.NewBatch(50)

for _, p := range people {
    nameField := fieldPool.Get()
    sz := fields.TextField(nameField, tokenPool, "name", []byte(p.Name), en.Tokenizer)
    idField := fieldPool.Get()
    sz += fields.KeywordField(idField, tokenPool, "id", []byte(p.ID))
    countryField := fieldPool.Get()
    sz += fields.TextField(countryField, tokenPool, "country", []byte(p.Country), en.Tokenizer)
    ageField := fieldPool.Get()
    sz += fields.IntegerField(ageField, tokenPool, "age", p.Age)

    batch.Insert(storage.DocumentId{Value: storage.RawValueFrom(p.ID)}, sz,
        nameField, idField, countryField, ageField)
}

if err := writer.Batch(batch); err != nil {
    log.Fatal(err)
}
if err := writer.Merge(); err != nil {
    log.Fatal(err)
}

// --- Query time ---

reader := textiplex.Reader{
    AllField:         0,
    DefaultTokenizer: en.Tokenizer,
    FieldTokenizers: map[uint64]tokenizer.Tokenizer{
        xxh3.HashString("id"): keyword.Tokenizer,
    },
}
if err := reader.Reset("/var/lib/myapp/index"); err != nil {
    log.Fatal(err)
}
defer reader.Close()

seq, err := reader.QueryString(0, textiplex.SortFieldBM25, false, "+Grace +country:USA")
if err != nil {
    log.Fatal(err)
}
for docId := range seq {
    fmt.Println(string(docId))
}
```

## License

textiplex is licensed under the **GNU Affero General Public License v3.0 (AGPL-3.0)** with the **Commons Clause** addendum.

### What this means

**You can freely:**

- Use textiplex for personal projects, research, and non-commercial applications
- Study, modify, and distribute the source code under the same license
- Self-host textiplex for internal non-commercial use
- Contribute improvements — all contributions are welcome

**You cannot:**

- Sell textiplex or a product or hosted service whose value derives primarily from textiplex without a commercial license
- Use textiplex in a commercial product or internal commercial tooling without a commercial license

### Commons Clause

> The Software is provided to you by the Licensor under the License, as defined below, subject to the following condition.
>
> Without limiting other conditions in the License, the grant of rights under the License will not include, and the License does not grant to you, the right to Sell the Software.
>
> For purposes of the foregoing, "Sell" means practicing any or all of the rights granted to you under the License to provide to third parties, for a fee or other consideration, a product or service whose value derives, entirely or substantially, from the functionality of the Software.
>
> **Licensor:** Antonio Donis / ZED
> **License:** GNU Affero General Public License v3.0

### Commercial licensing

If you want to use textiplex in a commercial product, a closed internal tool, or a hosted service without open-sourcing your modifications, a commercial license is available. Contact **antoniodonis.job.contact@gmail.com** for pricing and terms.

### Contributions

By submitting a contribution you grant Antonio Donis / ZED a perpetual, worldwide, non-exclusive, royalty-free license to use, reproduce, modify, and sublicense your contribution under any terms, including commercial licenses. This allows textiplex to offer commercial licensing that includes community contributions without requiring individual contributor approval.

All contributions remain covered by the AGPL-3.0 + Commons Clause license for all other users.

## Limitations

textiplex makes deliberate trade-offs you should know before building on it.

**Linux only.** textiplex is heavily optimized for Linux and is not supported on other operating systems. The mmap strategy, file descriptor handling, and memory accounting all target Linux semantics specifically. FreeBSD, macOS, and Windows are not tested and not goals.

**No stored fields.** textiplex does not store document content. The index returns document IDs only; your application is responsible for retrieving the full document from an external store (a key-value database, Pebble, Postgres, etc.). This is intentional: storing fields would roughly double index size and increase memory pressure during queries. Use the returned document ID as the lookup key.

**No delete or update.** Once a document is indexed it cannot be removed or modified in place. To reflect changes, re-index the affected segment and merge. For most batch-oriented workloads (ETL pipelines, crawlers, periodic sync jobs) the re-index cost is low enough that this is not a practical constraint. If your workload requires per-document mutation at query time, textiplex is not the right fit.

**Single segment required at query time.** `Reader` expects exactly one segment in the directory. Before opening a reader, merge all outstanding segments with `Writer.Merge()`. This is enforced at runtime: `Reset` returns an error if the directory contains more than one `*.seg` file.

**128-byte document IDs and tokens.** Document IDs and tokens are stored in fixed 128-byte slots. Longer values are rejected with `storage.ErrValueTooLong`; hash or shorten long IDs (URLs, paths) before indexing them.

**Integrity checks are opt-in.** `Load` checks a file's structure but does not read every byte, so it stays fast on large indexes. Call `Storage.Verify()` to check the checksum and every internal reference, for example after copying an index from another machine. A damaged index is not supposed to crash a query: damaged parts are dropped from results. This is fuzz-tested (`FuzzCorruptIndex` in `claude/reviews`) over mutated index files of both format versions.

**AGPL-3.0.** textiplex is free to use under the terms of the GNU Affero General Public License v3. If you run textiplex as part of a networked service, the AGPL requires you to make the complete corresponding source of that service available to users. Commercial licensing is available; contact antoniodonis.job.contact@gmail.com.

**No built-in compression.** textiplex does not compress index data. Even so, the raw index is compact: with a stop-word-filtering tokenizer the output is typically 40–50% of the source corpus size; with stop words included, 50–70%. Compression is delegated to the filesystem — deploy textiplex on btrfs (`zstd`) and you get it for free with no overhead inside the hot path. textiplex does one thing and does it well; filesystem compression is a solved problem.

## Status

textiplex is under active development. The storage layer, streaming merge pipeline, BM25 query engine, and tokenizers are complete and benchmarked — together they indexed the full English Wikipedia export end to end (see [Benchmarks](#benchmarks)). Ongoing work focuses on the public API surface and ergonomics.

## Author

Built by [Antonio Donis](https://github.com/Shoriwe) - [email](mailto:antoniodonis.job.contact@gmail.com).
