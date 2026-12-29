# textiplex

[![Go Reference](https://pkg.go.dev/badge/github.com/RogueTeam/textiplex/v2.svg)](https://pkg.go.dev/github.com/RogueTeam/textiplex/v2)
[![Tests](https://github.com/RogueTeam/textiplex/actions/workflows/test.yaml/badge.svg?branch=main)](https://github.com/RogueTeam/textiplex/actions/workflows/test.yaml)
[![Release](https://img.shields.io/github/v/release/RogueTeam/textiplex)](https://github.com/RogueTeam/textiplex/releases)
[![Go version](https://img.shields.io/github/go-mod/go-version/RogueTeam/textiplex)](go.mod)
[![License](https://img.shields.io/badge/license-AGPL--3.0-blue)](LICENSE)

A high-performance, low-memory full-text search engine written in Go. Built from first principles with zero OOP overhead, immutable mmap'd index files, and a streaming merge pipeline. It indexes faster than every other Go FTS engine [benchmarked to date](#compared-with-bluge-and-bleve).

**textiplex is the only Go full-text search engine able to fully index English Wikipedia.** On a single desktop CPU it indexed the complete 120 GB export — 25.65M documents — into a 70 GB index inside a bounded memory envelope (14 GB peak during indexing) in about 1 h 5 min of wall time. Bluge (both [upstream](https://github.com/blugelabs/bluge) and [a heavily optimized fork](https://github.com/pluto-org-co/bluge)) and [Bleve](https://github.com/blevesearch/bleve) all ran out of memory and crashed during the merge, well before finishing. See [Benchmarks](#benchmarks).

## Documentation

**[rogueteam.github.io/textiplex](https://rogueteam.github.io/textiplex/)** has everything there is to know about using it: a first program, every kind of field, the query language, ranking, recipes, running it in production, and the reference of every package. It also explains how textiplex works inside, with guides to extend it.

The same pages are in [`docs`](docs): open `docs/index.html` with a browser, no server needed.

## Design philosophy

Most search engines in Go are ports or wrappers of JVM-era architectures — Lucene's segment model translated into Go, with all the object allocation patterns that implies. textiplex is built differently.

**Zero OOP.** No interface dispatch on the hot path. No virtual method tables. No heap allocation where a value or a slice will do. Functions operate on concrete types directly. The result is a build pipeline with fewer allocations than any other Go engine: from 1.6 to 5 times fewer [with 100,000 articles](#compared-with-bluge-and-bleve).

**Immutable files.** An index segment is a single mmap'd file. Once written it is never modified in place. Queries read directly from OS-managed pages with zero deserialization cost. The page cache is your cache.

**Streaming merge.** Two segments are merged by streaming both into the output, rewriting doc ID offsets as bytes flow through. The merge pipeline never holds both input segments plus the output in memory simultaneously, so peak memory tracks the working set, not the corpus size. This is what lets textiplex merge a 70 GB index within a bounded memory envelope that tracks the working set rather than the corpus size.

**Fixed-size records.** Doc IDs are UUIDs, 16 bytes each, and token entries are records of 32 bytes. The values of the tokens, which have any length, are in a single `[]byte`: sorted, each one only once for all the fields, and every entry says where its own starts and how long it is. Because every record has the same size, the doc ID table and each field's token table are mapped directly over the mmap'd file as native Go slices with zero allocation and zero deserialization — no per-record length prefixes to walk, no btree to rebuild at load time. Sorted token tables are binary-searched in place. This single decision is what moved Wikipedia from "OOM at 5%" to "fully indexed".

**Ownership-aware bitmaps.** A posting list loaded from disk is just a `[]byte` slice pointing into the kernel page cache. Decoding it into a roaring bitmap (`PostingList.UnsafeBitmap`) is zero-copy via `FromUnsafeBytes`; any code path that needs to mutate clones first, while read-only paths skip the clone entirely.

## Benchmarks

### Full English Wikipedia — the headline result

textiplex indexed the **complete English Wikipedia export end to end**. No other Go FTS engine tested could do this: Bluge upstream, the [optimized Bluge fork](https://github.com/pluto-org-co/bluge), and Bleve all exhausted memory and crashed during the merge phase, never reaching completion.

This run is from an **Intel Core i9-10900K @ 3.70 GHz** (10 cores / 20 threads), Linux, amd64, with an earlier version of the code.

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

### Current code

Everything below comes from one machine:

| CPU | Memory | Disk | System | Go |
|---|---|---|---|---|
| Intel Core i7-1280P, 14 cores and 20 threads | 32 GB | tmpfs | Linux 7.3.10, amd64 | 1.27.4 |

Everything is written to `/tmp`, which is in memory on this machine, so nothing waits for a disk. It is a laptop processor with two kinds of core. Between two runs of the same code, most results change by up to 10%, the ones below 50 µs by up to 30%, and indexing with all the processors by up to 25%: take differences like those as noise.

To repeat it, run `sh bench/run.sh` for the comparison, or `sh bench/run.sh all` for everything. The results are left in `out.txt`.

#### Compared with Bluge and Bleve

100,000 articles of the [Simple English Wikipedia](https://simple.wikipedia.org), taken from the [copy that Wikipedia publishes of its own search index](https://dumps.wikimedia.org/other/cirrus_search_index/): the title and the plain text of each one, 168 MB in all. Every engine gets the same articles in batches of 5,000, indexes both fields with its own English analyzer, without stop words, and stores nothing but the id.

**textiplex indexes faster than the others, and it is the fastest when a search needs all the words, or a phrase. It is slower with one word or any of the words, up to twice as slow as Bleve, and its index is the largest.**

| Engine | Version |
|---|---|
| **textiplex** | v2.2.0 |
| **Bluge fork** | [pluto-org-co/bluge](https://github.com/pluto-org-co/bluge), commit [`64dc3ec`](https://github.com/pluto-org-co/bluge/commit/64dc3ecde620b994caac09ab40f4bd9a49e6ba36), made to index faster |
| **Bluge** | [blugelabs/bluge](https://github.com/blugelabs/bluge) v0.2.2 |
| **Bleve** | [blevesearch/bleve](https://github.com/blevesearch/bleve) v2.6.4 |

Indexing, from the articles in memory to the index in its files. Medians of 3 rounds in which the engines take turns. CPU time adds up all the processors, and peak memory does not count files.

| Without positions | Time | CPU time | Peak memory | Index size |
|---|---|---|---|---|
| **textiplex** | **3.14 s** | 37.0 s | 1.55 GB | 158 MB |
| Bleve, `Index` | 3.67 s | 63.0 s | 4.78 GB | 105 MB |
| Bluge fork, `OfflineWriter` | 6.26 s | 71.9 s | 4.67 GB | 67 MB |
| Bluge, `Writer` | 6.84 s | 59.4 s | 5.37 GB | 105 MB |
| Bleve, `Builder`, one goroutine | 17.4 s | **23.0 s** | **0.36 GB** | **66 MB** |
| Bluge, `OfflineWriter`, one goroutine | 24.4 s | 32.1 s | 0.41 GB | 67 MB |

| With positions, for phrases | Time | CPU time | Peak memory | Index size |
|---|---|---|---|---|
| **textiplex** | **3.68 s** | 40.8 s | 1.92 GB | 306 MB |
| Bleve, `Index` | 4.83 s | 86.1 s | 8.43 GB | 266 MB |
| Bluge, `Writer` | 8.15 s | 79.3 s | 8.66 GB | 247 MB |
| Bluge fork, `OfflineWriter` | 8.90 s | 89.7 s | 7.15 GB | 212 MB |
| Bleve, `Builder`, one goroutine | 21.3 s | **30.6 s** | 0.73 GB | 229 MB |
| Bluge, `OfflineWriter`, one goroutine | 31.4 s | 43.7 s | **0.58 GB** | **211 MB** |

- Bleve's `Index` is the closest. Without positions it took from 3.62 to 3.68 s, and textiplex from 3.12 to 3.21 s. In an earlier run Bleve was faster in one of the three rounds.
- `Index` in Bleve and `Writer` in Bluge can be searched while they are written, and leave several segments. The rest leave one.
- Of the ones that use all the processors, textiplex needs the least memory, from about a fifth to a third of the others. The writers with one goroutine need even less: textiplex takes from 2.6 to 4.4 times as much.
- The index of textiplex is 2.4 times the smallest one, and 1.4 times with positions. It is not compressed, so that it is read as it is on disk. [A filesystem with compression](https://rogueteam.github.io/textiplex/operating/memory.html#compression) makes it smaller.

Searching: the average time to get the 10 best articles, one search at a time. The searches are 1,000 titles of two to five words; for one word, the last one of each title.

| | One word | Any of the words | All of the words | The phrase |
|---|---|---|---|---|
| **textiplex** | 168 µs | 464 µs | **41.7 µs** | **44.8 µs** |
| Bleve | **85.8 µs** | **252 µs** | 51.9 µs | 221 µs |
| Bluge fork | 165 µs | 434 µs | 58.3 µs | 193 µs |
| Bluge | 157 µs | 391 µs | 55.5 µs | 208 µs |

- textiplex sorts every article that matches before it returns the first one, and the others keep only the best 10 as they go. The more articles match, the more that costs, and one word or any of the words match the most.
- All of them return practically the same number of articles, except for phrases. Bluge and Bleve return only the articles with the phrase. textiplex puts those first and goes on with the ones that have the words apart.

[The documentation](https://rogueteam.github.io/textiplex/maintainers/comparison.html) says what else is not the same, and how to add an engine.

#### 1M-document construction

From here on, textiplex by itself, v2.2.0. Times are medians of 5 runs. Heap and allocations are totals per operation (`B/op`, `allocs/op`), not what is in use at once.

1M documents, 3 fields per document, 1 unique token per field.

| | Time | Throughput | Heap | Allocs |
|---|---|---|---|---|
| `BuildFrom` | 1.71 s | — | 1.25 GB | 21.2M |
| `Writer.Batch` + `Writer.Merge`, to one segment on disk | 1.78 s | — | 1.26 GB | 21.2M |
| `Merge` 2×500K→1M | 745 ms | 392 MB/s | 0.44 GB | 12.0M |
| `Load` | 3.53 ms | — | 2.7 KB | 8 |

`Load` maps the file and slices it. All it goes through is the header of each posting list, 16 bytes per token, so it has no throughput.

#### Query latency

Boolean queries over 1,000 documents with one `body` field: 50 terms shared by every document, one to five times each, plus one term unique to the document. The matches are found and scored, but not sorted.

| Query | Time | Allocs |
|---|---|---|
| Selective: one term, one document | 1.13 µs | 38 |
| Should: three terms, every document | 46.3 µs | 65 |
| Must: three terms, every document | 47.8 µs | 79 |
| Combined: Must, two Shoulds and a MustNot that leaves no document | 4.68 µs | 60 |

#### Unfielded terms

An unfielded term is looked up in every field. Each index has 1,000 documents; every field holds ten terms shared by all documents, and the first field also holds one term unique to each document. *Selective* is one Must term held by a single document; *should* is two terms held by every document in every field.

| Fields | Selective | Should |
|---|---|---|
| 1 | 1.08 µs / 37 allocs | 92.1 µs / 48 allocs |
| 4 | 1.20 µs / 37 allocs | 169 µs / 132 allocs |
| 16 | 1.68 µs / 37 allocs | 452 µs / 468 allocs |
| 32 | 2.40 µs / 37 allocs | 788 µs / 916 allocs |

#### Sorting by a field

`FieldScore` + `ResolveScores` over all 10,000 documents of an index, by a numeric field with 1,000 distinct values. The cost grows with the number of distinct values in the field, not with the number of matches.

| Documents with a value | Time | Allocs |
|---|---|---|
| All | 8.81 ms | 10,773 |
| Half | 12.1 ms | 11,438 |

#### End to end through `Reader.QueryString`

Parsing and compiling the query, filtering, scoring or sorting, and taking the first page of 10 ids. The index has 5,000 documents with an English `title` and `body`, a keyword `kind` and an integer `age` (90 distinct values).

| Query | Time | Allocs |
|---|---|---|
| `+uniq2500` (selective) | 11.2 µs | 125 |
| `fox river` (every document matches) | 506 µs | 191 |
| `+fox river -stone` | 43.0 µs | 244 |
| `+kind:book title:fox` | 115 µs | 234 |
| `+age:>=20 +age:<60` (range) | 515 µs | 1,523 |
| `+kind:book`, sorted by `age` | 96.8 µs | 707 |
| `+kind:book`, sorted by `age`, reversed | 92.2 µs | 707 |

#### Parsing

The query string alone (`dorks.Parse`), and followed by `Compile`. `QueryString` pays both on every call; to run the same query many times, compile it once and pass it to `Reader.Query`.

| Query | Parse | Parse + compile |
|---|---|---|
| `+jon +snow winterfell -lannister north wall` | 30.6 µs / 258 allocs | 32.5 µs / 302 allocs |
| `+pingüino +Zürich 東京 -Москва crème brûlée` | 30.3 µs / 258 allocs | 37.7 µs / 308 allocs |
| `+age:>=30 -country:UK name:jon~1 title:x;2 "New York"` | 46.2 µs / 387 allocs | 46.2 µs / 432 allocs |

The last query shows the noise of this machine: parsing and compiling it cannot take the same as parsing alone.

#### Positions

What [positions](#phrases-and-positions) cost to the fields that have them. The corpus has 20,000 documents with a `body` of 300 words, some of them much more common than others, as in natural language. It is indexed in four batches and merged into one segment.

| | `TextField` | `TextFieldWithPositions` |
|---|---|---|
| Index size | 42.9 MB | 91.9 MB |
| Text to merged index | 2.38 s (24.9 MB/s) | 2.59 s (22.9 MB/s) |
| Peak resident memory | 313 MB | 490 MB |
| Heap | 0.78 GB / 4.38M allocs | 0.98 GB / 4.48M allocs |

With the articles of [the comparison](#compared-with-bluge-and-bleve), positions take 17% more time and 24% more memory, and the index is 1.9 times as large.

Queries through `Reader.QueryString`, first page of 10 ids. The common words are several times in almost every document, which is the worst case for a phrase:

| Query | `TextField` | `TextFieldWithPositions` |
|---|---|---|
| One rare word | 9.02 µs | 10.4 µs |
| `a b` | 2.62 ms | 2.67 ms |
| `+a +b` | 2.12 ms | 2.14 ms |
| `+a b -c` | 946 µs | 973 µs |
| `"a b"` | 742 µs | 893 µs |
| `+"a b"` | 2.14 ms | 4.30 ms |
| `"a b"`, common words | 2.64 ms | 8.11 ms |
| `+"a b c d e"`, common words | 3.35 ms | 13.9 ms |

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
│  total_positions (8B)                               │
│  total_strings_size (8B)                            │
├─────────────────────────────────────────────────────┤
│                  DOC ID TABLE                       │
│  [UUID (16B)] × total_docs                          │
│  (insertion order, not sorted;                      │
│   position = internal doc ID; loaded zero-copy)     │
├─────────────────────────────────────────────────────┤
│           TOKEN FREQUENCIES REGION                  │
│  [doc_index (4B) | frequency (4B)]                  │
│  × total_token_frequencies                          │
│  (fixed 8B stride)                                  │
├─────────────────────────────────────────────────────┤
│                POSITIONS REGION                     │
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
│  ├───────────────────────────────────────────────┤  │
│  │             TOKEN ENTRIES                     │  │
│  │  [value_offset (8B) | value_size (4B) |       │  │
│  │   frequency_count (4B) |                      │  │
│  │   posting_list_index (8B) |                   │  │
│  │   frequencies_index (8B)]                     │  │
│  │  × token_count                                │  │
│  │  (fixed 32B stride; sorted alphabetically;    │  │
│  │   binary-searchable in place, no btree)       │  │
│  └───────────────────────────────────────────────┘  │
├─────────────────────────────────────────────────────┤
│              POSTING LISTS REGION                   │
│  [offset (8B) | length (8B)] × total_posting_lists  │
│  followed by total_posting_lists_data_size bytes    │
│  of roaring bitmaps (offsets relative to the        │
│  start of the bitmap bytes)                         │
├─────────────────────────────────────────────────────┤
│                     STRINGS                         │
│  the values of the tokens of all the fields, one    │
│  after the other: sorted, each one only once        │
│  (total_strings_size bytes)                         │
├─────────────────────────────────────────────────────┤
│                      FOOTER                         │
│  checksum (8B, xxh3 of every byte before it)        │
│  footer magic (8B)                                  │
└─────────────────────────────────────────────────────┘
```

This is version 5 of the format, the first one that keeps the values of the tokens apart. The files of v2.1 and before had each value inside of its token entry, so they cannot be read: `Load` returns `storage.ErrUnsupportedVersion`, and [the documents have to be indexed again](https://rogueteam.github.io/textiplex/start/install.html#from-v2-1). `Load` also rejects files with the wrong magic number (including files written on a machine of the other byte order), a newer version, or a file whose footer is missing, i.e. one that was truncated or never finished writing.

### Invariants

- The value of a token is `Strings[ValueOffset : ValueOffset+ValueSize]`. Two fields with the same value point to the same bytes. The values of a field are in the same order in `Strings` as in its token entries. The strings are the last thing before the footer because they are the only region, with the bitmaps, that is not made of aligned records.
- Doc IDs are the 16 bytes of a `uuid.UUID`. The token entry stride is **32 B**; the doc-length entry stride is **8 B** (two `uint32` fields, no padding). These fixed strides allow the respective tables to be mapped directly over the mmap'd file as native Go slices with zero allocation and zero deserialization.
- Doc IDs are stored in the order the documents were passed to `BuildFrom`; `Merge` appends the second segment's IDs after the first's. They are not sorted. Position in the table is the internal doc ID used in posting lists and TF entries.
- Token frequencies are written immediately after the doc ID table, before the field blocks. Each entry is a packed 8 B record (`doc_index uint32 | frequency uint32`, no padding); the `FrequenciesIndex` field in each token entry is an absolute offset into this region.
- Doc length entries within each field sorted by `doc_index` ascending, enabling merge-scan during BM25 scoring.
- Token entries within each field sorted alphabetically, enabling binary search and range iteration.
- TF entries for a token are contiguous: `TokenFrequencies[FrequenciesIndex : FrequenciesIndex+FrequencyCount]`.
- A TF entry with positions has exactly `frequency` of them, stored right after the ones of the TF entry before it. Only the first of every 64 TF entries has the start of its positions stored, in its block; the rest add up the frequencies in between (at most 63). The block's mask has a bit per TF entry, unset for the documents indexed without positions.

## Usage

```sh
go get github.com/RogueTeam/textiplex/v2
```

It needs Go 1.27.4 or newer: the `uuid` package came with Go 1.27.

**Coming from v2.1**: indexes have to be made again, and [what reads the tokens of an index directly](https://rogueteam.github.io/textiplex/start/install.html#from-v2-1) changes a little. **From v2.0**, also the ID of a document is a `uuid.UUID` and not a text anymore, in `batch.Insert` and in the results. **From v1**, add also `/v2` to the import path. [What to change](https://rogueteam.github.io/textiplex/start/install.html#from-v2-0), in detail.

### Indexing: Writer

`Writer` manages a multi-segment index. Batches are written concurrently as individual segments; `Merge` reduces them to a single segment required by `Reader`.

```go
writer := textiplex.Writer{
    // Directory where segments are written and merged
    Directory: "/var/lib/myapp/index",
}
```

The directory must exist before use. `Writer` does not create it.

#### Building a batch

A `Batch` accumulates documents before being flushed to disk. Allocate field and token pools outside the batch loop to reuse memory across insertions.

```go
import (
    "github.com/RogueTeam/textiplex/v2/fields"
    "github.com/RogueTeam/textiplex/v2/pool"
    "github.com/RogueTeam/textiplex/v2/storage"
    "github.com/RogueTeam/textiplex/v2/tokenizer/en"
    "github.com/RogueTeam/textiplex/v2/tokenizer/keyword"
)

tokenPool  := pool.New[storage.TokenDefinition](20)
fieldPool  := pool.New[storage.FieldDefinition](20)
batch      := fields.NewBatch(50) // initial capacity hint

for _, doc := range documents {
    nameField := fieldPool.Get()
    totalSize := fields.TextField(nameField, tokenPool, "name", []byte(doc.Name), en.Tokenizer)

    emailField := fieldPool.Get()
    totalSize += fields.KeywordField(emailField, tokenPool, "email", []byte(doc.Email))

    ageField := fieldPool.Get()
    totalSize += fields.IntegerField(ageField, tokenPool, "age", doc.Age)

    // doc.ID is a uuid.UUID
    batch.Insert(doc.ID, totalSize, nameField, emailField, ageField)
}
```

The document ID passed to `batch.Insert` is what `Reader` returns at query time. It is a UUID, of the `uuid` package that comes with Go: use the one that the document has in your external store, or make it with `uuid.New()`. Keys that are numbers or text [can be IDs too](https://rogueteam.github.io/textiplex/indexing/ids.html).

#### Field types

| Constructor | Tokenizer | Use for |
|---|---|---|
| `fields.TextField` | caller-supplied | natural language: names, addresses, descriptions |
| `fields.TextFieldWithPositions` | caller-supplied | natural language searched with [phrases](#phrases-and-positions) |
| `fields.KeywordField` | exact match, no stemming | IDs, codes, enum values, tags |
| `fields.IntegerField` | numeric | integer ages, rankings, counts (enables field-sort) |
| `fields.UnsignedIntegerField` | numeric | non-negative values up to `math.MaxUint64`: sizes, counters, unsigned IDs (enables field-sort) |
| `fields.FloatField` | numeric | floating-point scores, prices, measurements (enables field-sort) |
| `fields.TimeField` | numeric | dates and times (enables field-sort) |
| `fields.DurationField` | numeric | durations (enables field-sort) |

#### Flushing a batch

```go
if err := writer.Batch(batch); err != nil {
    log.Fatal(err)
}
```

`Batch` is safe to call from multiple goroutines. Each call writes an independent segment to `Directory`. You can call it as many times as needed before merging.

Each segment is written under a temporary name, synced, and renamed into place, so a crash never leaves a partial segment. Segment numbers continue after the highest segment already in `Directory`, and a segment never replaces an existing file, so a restarted process cannot overwrite earlier batches. Only one process should write to a `Directory` at a time.

#### Merging segments

```go
if err := writer.Merge(); err != nil {
    log.Fatal(err)
}
```

`Merge` performs a parallel bottom-up pairwise merge until at most one segment remains, with up to `MaxWorkers` merges at a time (default `runtime.NumCPU()`). Each merge takes about 10 MB of memory, whatever the size of the segments, and no temporary files: it counts the tokens first, so every table goes straight to its place in the output.

Merging is crash-safe. Each pairwise merge first records its two inputs in a `<output>.seg.parents` file, writes the output under a temporary name, syncs it and renames it into place, and only then deletes the inputs and the record. If the process dies at any point, the next `Merge` finishes or discards the interrupted merge, so no documents are lost or duplicated, and deletes temporary segment files the crash left behind. `Directory` only counts `*.seg` files as segments; temporary and record files are ignored. (The test suite kills `Merge` with `SIGKILL` hundreds of times at random points and checks every document survives exactly once.)

Set `VerifySegments: true` to check every input with `storage.Verify` (checksum and internal references) before merging it. A damaged segment is then reported instead of merged and deleted. It costs one extra full read of each input.

Call `Merge` after all `Batch` calls are done. Do not call it while background batching goroutines are still running: `Merge` treats unfinished segment files in `Directory` as crash leftovers and deletes them.

---

### Reading: querying the index

`Reader` is the query entry point. It wraps the merged segment and exposes Lucene-compatible query string parsing via the Dorks DSL.

#### Setup

```go
import (
    "github.com/RogueTeam/textiplex/v2"
    "github.com/RogueTeam/textiplex/v2/tokenizer/en"
    "github.com/RogueTeam/textiplex/v2/tokenizer/keyword"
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
        xxh3.HashString("email"): keyword.Tokenizer,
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
    fmt.Println(docId) // look up full document in your external store
}
```

`QueryString` returns an `iter.Seq[uuid.UUID]` of document IDs in score order. The sequence is lazy: every matching document is scored and ranked when iteration starts, and breaking early saves reading the remaining IDs. An ID is a plain value of 16 bytes: it takes no allocation, and you can keep it after the loop or after `Close`.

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
| `"new york"` | Both terms, ranked by how close together they are (opt-in, see [below](#phrases-and-positions)) |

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

#### Phrases and positions

By default a quoted value like `"new york"` is a bag of words: the index knows how many times a document has each term, not where. Index the field with `fields.TextFieldWithPositions` instead of `fields.TextField` to store where, and quoted values rank the documents by it. Nothing else changes, neither the writer, the reader nor the query strings:

```go
bodyField := fieldPool.Get()
totalSize += fields.TextFieldWithPositions(bodyField, tokenPool, "body", []byte(doc.Body), en.Tokenizer)
```

The phrase is scored as one more BM25 term, whose IDF is the sum of the ones of its terms. Its frequency in a document is:

- **Exact phrase**: how many times it occurs.
- **Proximity**: `1 / (1 + gap)` if it does not occur, where `gap` is how many tokens out of place the terms are where they are closest. It is 1 for `new old york` and 2 for `york new`.

So for documents alike in the rest, the exact phrase comes first and closer terms come before distant ones. All the terms must be in the same field. A value that the tokenizer splits, like `wi-fi`, is a phrase too, and a phrase is scored by its first 32 terms. Only the tokens the tokenizer returns count: with `TokenizerWithoutStopwords`, `bank of america` and `bank america` are the same phrase.

**Phrases rank, they do not filter.** `"new york"` returns the documents with any of the terms and `+"new york"` the ones with both, exactly as without positions. Only the order changes.

You can enable positions on an existing index: fields and segments with and without them merge and are queried together. Documents without positions are found as ever and just get no phrase score. A field listed twice in the same document keeps none.

Every token stores its index among the tokens of the field and its byte offset in the text, for example to highlight it. Read them from the storage, where `docIndex` is the position of the document in `Storage.DocumentsIds`:

```go
field := reader.Storage.Fields.Map[xxh3.HashString("body")]
if token, found := field.Tokens.GetString("york"); found {
    if i, found := reader.Storage.FrequenciesOf(token).BinarySearch(docIndex); found {
        positions, offsets := reader.Storage.PositionsOf(token, i)
        // body[offsets[0]:] starts with the first "York" of the document,
        // which is its token number positions[0]
    }
}
```

The slices point into the mapped file: do not modify them or use them after `Close`. A tokenizer of your own has to set `tokenizer.Token.Offset` for the offsets to mean anything; phrases do not need it.

**What they cost.** Every token of the field takes 8 more bytes in the index, plus 0.25 for every different token of a document. In English text that makes the index two or three times as large, more when documents repeat their words and less when there are many different ones, and a compressed filesystem recovers only about half of it. Indexing takes more time and memory for the same reason, and quoted values read the positions of their terms. The other queries cost the same as without positions: they never read those pages. See the [benchmarks](#positions).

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

Numbers, dates and durations need their matching tokenizer too, so the query value is encoded the same way as the indexed value:

| Field constructor | Query tokenizer |
|---|---|
| `fields.IntegerField` | `integer.Tokenizer` |
| `fields.UnsignedIntegerField` | `unsigned.Tokenizer` |
| `fields.FloatField` | `floating.Tokenizer` |
| `fields.TimeField` | `date.Tokenizer` |
| `fields.DurationField` | `duration.Tokenizer` |

Signed and unsigned integers use different byte layouts, so `integer.Tokenizer` never matches an unsigned field. Don't index the same field name with both `IntegerField` and `UnsignedIntegerField`.

---

### End-to-end example

```go
// --- Index time ---

writer := textiplex.Writer{
    Directory: "/var/lib/myapp/index",
}

tokenPool := pool.New[storage.TokenDefinition](20)
fieldPool := pool.New[storage.FieldDefinition](20)
batch     := fields.NewBatch(50)

for _, p := range people {
    nameField := fieldPool.Get()
    sz := fields.TextField(nameField, tokenPool, "name", []byte(p.Name), en.Tokenizer)
    emailField := fieldPool.Get()
    sz += fields.KeywordField(emailField, tokenPool, "email", []byte(p.Email))
    countryField := fieldPool.Get()
    sz += fields.TextField(countryField, tokenPool, "country", []byte(p.Country), en.Tokenizer)
    ageField := fieldPool.Get()
    sz += fields.IntegerField(ageField, tokenPool, "age", p.Age)

    batch.Insert(p.ID, sz, nameField, emailField, countryField, ageField)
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
        xxh3.HashString("email"): keyword.Tokenizer,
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
    fmt.Println(docId)
}
```

## License

textiplex is licensed under the **GNU Affero General Public License v3.0 (AGPL-3.0)**. The full text is in [LICENSE](LICENSE), and it is what applies; this is a summary:

- You can use, study, modify and distribute textiplex for any purpose.
- If you distribute textiplex, or a program that includes it, you make the complete corresponding source available under the same license.
- If you run textiplex as part of a networked service, you make the complete corresponding source of that service available to its users.

### Contributions

All contributions are welcome. They are made under the same license, AGPL-3.0.

## Limitations

textiplex makes deliberate trade-offs you should know before building on it.

**Linux only.** textiplex is heavily optimized for Linux and is not supported on other operating systems. The mmap strategy, file descriptor handling, and memory accounting all target Linux semantics specifically. FreeBSD, macOS, and Windows are not tested and not goals.

**No stored fields.** textiplex does not store document content. The index returns document IDs only; your application is responsible for retrieving the full document from an external store (a key-value database, Pebble, Postgres, etc.). This is intentional: storing fields would roughly double index size and increase memory pressure during queries. Use the returned document ID as the lookup key.

**No delete or update.** Once a document is indexed it cannot be removed or modified in place. To reflect changes, re-index the affected segment and merge. For most batch-oriented workloads (ETL pipelines, crawlers, periodic sync jobs) the re-index cost is low enough that this is not a practical constraint. If your workload requires per-document mutation at query time, textiplex is not the right fit.

**Single segment required at query time.** `Reader` expects exactly one segment in the directory. Before opening a reader, merge all outstanding segments with `Writer.Merge()`. This is enforced at runtime: `Reset` returns an error if the directory contains more than one `*.seg` file.

**Document IDs are UUIDs.** No other type is accepted. A key that is a number or a short text fits in the 16 bytes, and a longer one can be hashed: [how](https://rogueteam.github.io/textiplex/indexing/ids.html).

**Integrity checks are opt-in.** `Load` checks a file's structure but does not read every byte, so it stays fast on large indexes. Call `Storage.Verify()` to check the checksum and every internal reference, for example after copying an index from another machine. A damaged index is not supposed to crash a query: damaged parts are dropped from results. This is fuzz-tested (`FuzzCorruptIndex` in `claude/reviews`) over mutated index files.

**AGPL-3.0.** textiplex is free to use under the terms of the GNU Affero General Public License v3. If you run textiplex as part of a networked service, the AGPL requires you to make the complete corresponding source of that service available to users.

**No built-in compression.** textiplex does not compress index data. How much an index takes depends on the texts: without stop words, 25 MB for 62 MB of technical documentation, and 158 MB for the 168 MB of [the comparison](#compared-with-bluge-and-bleve), whose articles are short and have many different words. Fields [with positions](#phrases-and-positions) take more. Compression is delegated to the filesystem — deploy textiplex on btrfs (`zstd`) and you get it for free with no overhead inside the hot path. textiplex does one thing and does it well; filesystem compression is a solved problem.

## Status

textiplex is under active development. The storage layer, streaming merge pipeline, BM25 query engine, and tokenizers are complete and benchmarked — together they indexed the full English Wikipedia export end to end (see [Benchmarks](#benchmarks)). Ongoing work focuses on the public API surface and ergonomics.
