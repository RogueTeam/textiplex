# CLAUDE.md

For agents, and people, who change this code. `README.md` presents the library,
`docs/` is its documentation and `storage/README.md` specifies the file format. This
file explains how the code is put together and what a change has to respect. If a
change makes something here false, fix it here in the same change.

`docs/maintainers/` explains the same things at length, with the reasons and
diagrams, and `docs/extending/` has a guide for each kind of addition. Read the page
of the part you are going to touch.

## The project in one minute

textiplex is an embedded full-text search engine in Go, the module
`github.com/RogueTeam/textiplex/v2`. Documents go in as batches, every batch becomes an immutable segment file, segments are merged into
one, and queries read that file in place through mmap. It indexed the complete
English Wikipedia (25.65M documents, 70 GB of index) in bounded memory. Staying
able to do that comes before everything else.

Settled decisions. Do not undo them as part of something else:

- **Linux only.** mmap, madvise, renameat2 and fsync are used directly. No
  portability layers, no shims.
- **Files are immutable.** No updates, no deletes, nothing rewritten in place.
- **Fixed-size records mapped as Go slices.** Nothing is decoded on load and
  nothing is compressed: the filesystem does that (btrfs with zstd).
- **The values of the tokens are apart**, in `Storage.Strings`: one `[]byte` for all the
  fields, sorted and without repetitions. A `Token` says where its value is.
- **Document ids are UUIDs**, `uuid.UUID` of the standard library, directly: in
  `Document`, in the file and in the results. No type around it, and no other kind of
  id. Whoever has another kind of key turns it into one (`docs/indexing/ids.html`).
- **No stored fields.** Queries return document ids and nothing else.
- **One segment to read.** `Reader.Reset` refuses a directory with more.
- **No interfaces, no abstraction layers.** See [Coding style](#coding-style).

## Commands

```sh
go vet ./... && go test ./...        # everything; -short skips the slow ones
go test -race ./storage ./query ./dorks .
go test -run '^$' -bench . -benchmem ./query

# AVX2 scorer. FORCE_SIMD is what makes it run, the tag only compiles it.
FORCE_SIMD=1 GOEXPERIMENT=simd go test -tags simd ./query .

# Damaged index files must never panic. Any change to storage or query.
go test -run '^$' -fuzz FuzzCorruptIndex -fuzztime 5m -fuzzminimizetime 20x ./claude/reviews/

# The documentation: examples, queries, links. -update rewrites what is generated.
go test ./docs
go test ./docs -update

# The same work with textiplex, Bluge and Bleve: its tests, and the measurement,
# which leaves the results in out.txt
for module in bench/*/; do (cd $module && go test ./...); done
sh bench/run.sh

# Wikipedia (go generate ./testsuite/wikipedia downloads it, tens of GB)
TEST_HEAVY=1 WIKIPEDIA_FILENAME=... go test -run '^$' -bench 'HeavyWriter$' -benchtime 1x -timeout 0 .
```

Every directory of `bench/` is a module of its own, and the root one never imports
them. `bench/comparison` has what the engines share: 100,000 articles of Wikipedia,
the queries and the measuring. Each of the others has one engine, in a
`comparison_test.go` with a function that indexes and one that opens the index.

GitHub runs all the tests, without the benchmarks and the fuzzer, with every push to
any branch: `.github/workflows/test.yaml`. A test that fails only sometimes breaks it
for everybody: run a new one with `-count 100` if something in it changes from run to
run, like the order of a map.

## Architecture

| Package | Owns |
|---|---|
| `.` | `Writer` (segments on disk, parallel merge, crash recovery) and `Reader` (locking, lazy results). The public API |
| `dorks` | Query strings: grammar, and compiling them to `[]*query.SimpleQuery` |
| `query` | `Searcher`: filtering, BM25, phrases, sorting by a field, final order |
| `levenshtein` | Automaton over a sorted token table, for `term~k` |
| `fields` | Building documents: one constructor per kind of field, and `Batch` |
| `tokenizer` | `Token`, `Tokenizer`, the word splitter, stop words. `en`, `es`, `keyword`, `integer`, `unsigned`, `floating`, `date`, `duration` below it |
| `storage` | The file: build, save, load, merge, verify |
| `numeric` | Integers and floats as 8 bytes whose byte order is their numeric order |
| `pool`, `pointers`, `fastlog`, `constraints` | One small thing each: paged allocation, structs as bytes, approximate `ln`, generic constraints |
| `watermark` | Answer to a fixed query string that identifies textiplex. Part of the licensing: keep it |
| `testsuite` | Helpers shared by the tests of every package |
| `claude/reviews` | Regression tests for data loss, crashes and damaged files, and the fuzzer |
| `docs` | The documentation, as HTML, and the examples and tests that keep it true. See [Documentation](#documentation) |
| `options`, `tuple` | Not used by anything today |

Imports only go down:

```
.  ─► dorks ─► query ─► levenshtein ─► storage ─► pointers, pool
.  ─► fields ─► storage, tokenizer, numeric, pool
```

`storage` knows nothing about field names, tokenizers or queries: a field is a
`uint64` hash (`xxh3.HashString(name)`) and a token is bytes. Keep it that way.

### Indexing

1. A constructor in `fields` fills a `storage.FieldDefinition`: the hash, the
   unique tokens sorted by bytes with their frequencies, and the length in tokens.
   Token values usually **alias the text** they come from, so the text must not
   change until the batch is written. It returns the size in memory.
2. `Batch.Insert` collects documents with their ids and adds up `Size`, for the
   caller to decide when to flush. Nothing checks that an id is not repeated.
3. `Writer.Batch` runs `Storage.BuildFrom` and `SaveToNew` as `%016X.seg`. It is
   safe to call from several goroutines; each call is one segment.
4. `BuildFrom` keeps a btree per field from token to frequencies. Once every
   document is in, it goes field by field and token by token, in order, appending
   to the final tables and releasing what it is done with. The position of a
   document in the batch is its internal index. The values of all the fields are
   joined at the end, with a `tokensHeap`.
5. `Writer.Merge` merges pairs in parallel until one segment is left. In
   `Merger.Merge` B's documents go after A's, so A is copied as it is and every
   document index of B is shifted. It walks the tokens three times with `fieldTokens`:
   to count them, which gives every table its place in the file; field by field, to
   write what each token has; and all the fields at once in the order of the values, to
   write the strings and the tokens. There are no temporary files, and nothing is kept
   for each token from one walk to the next.

### Querying

1. `dorks.Parse` returns the dorks of the string. `Compile` turns each into
   entries of a `query.Clause` in `Musts`, `Shoulds` or `MustNots`, analyzing the
   value with the tokenizer of its field. `||`, `&&` and `&!` chain more than one
   `SimpleQuery`. A value of several terms adds a keyword per term and a `Phrase`.
2. `FilterDocuments` leaves the matching documents in `ctx.Bitmap`: the
   intersection of the Musts or, if there are none, the union of the Shoulds,
   minus the MustNots.
3. `BM25Score` or `FieldScore` fills `ctx.Scoring`, one `Score` per match.
   - `Iter` visits the tokens of a clause per field, for scoring. `IterCond`
     visits them per condition, for filtering: a word in two fields is one
     condition but two contributions.
   - `ScalarAccumulateBM25` is the hot loop: four copies, for dense or sparse
     frequencies and lengths, unrolled by eight. `AVX2AccumulateBM25` is its SIMD
     twin. A change to one usually belongs in both, and `searcher_bm25_simd.go`
     and `searcher_bm25_fallback.go` must stay in step.
   - `PhraseScore` runs last and is the only code that reads positions.
   - None of it checks that the tables of a file agree, because that would cost more
     than ranking. In a damaged one the ranking ends where something does not fit,
     with a `recover`. A storage that was never in a file still panics: it is a bug.
4. `ResolveScores` sorts best first, ties by document index.
5. `Reader.Query` yields the ids, lazily.

### The file

In order: header, document ids, token frequencies, positions (if there are any), one
block per field (header, document lengths, tokens), posting lists, strings, footer.

- `Storage.DocumentsIds` is a `[]uuid.UUID` over the file. The place of a document in
  it is its index in all the other tables.
- `Token.ValueOffset` and `ValueSize` are a range of `Storage.Strings`. Only `Token.Value`
  turns them into bytes, and it checks that they fit. Fields with the same value share
  it. The strings go last because they do not have to be aligned.
- `Token.FrequenciesIndex` and `FrequencyCount` are a range of the token
  frequencies, one per document, ascending. `Token.PostingListIndex` is a roaring
  bitmap with the same documents.
- A token frequency with positions has `Frequency` of them, right after the ones
  of the token frequency before it. `PositionBlock` has where every 64th starts;
  `Storage.PositionsOf` adds up the rest.
- `positions` and `offsets` are separate tables because scoring only needs one.

To change the format: add a `VersionV*` constant, keep reading every version since
`VersionV5`, write the new version **only when the file uses what it adds**, extend
`Verify` and the fuzz seeds, and update both READMEs and `docs/reference/file-format.html`.
Every table has a fixed stride and is mapped with `mapSlice`, which checks it fits.
Never trust a count, an index or an offset that comes from a file.

No change is too small for a new version. Before v1.9.0 the format changed several
times and the number did not, so those files could not be told from damaged ones.

Version 5 was a new start. The ones before it, up to 4 in the file, had every value
inside of its token, in 128 bytes, and before 4 the ids were text. Neither can be mapped
as they are now: `Load` rejects them with `ErrUnsupportedVersion`.

### Crash safety

A kill at any point loses and duplicates no document. It relies on order:

1. Files are written under a temporary name, synced, renamed, and the directory is
   synced (`atomicFile`). A `.seg` file is always complete.
2. A merge writes `<output>.seg.parents` with its inputs before the output can
   appear, and deletes the inputs only after it does.
3. The next `Merge` finds the record and finishes or discards that merge.

`claude/reviews/03-crash_test.go` kills merges at random points. Run it after any
change to `writer.go`, `atomic.go` or `merge.go`.

### Memory and concurrency

- Everything a loaded `Storage` hands out points into the mapping: tokens, ids,
  frequencies, positions, and bitmaps decoded with `Bitmap`. It is read-only, dies
  with `Close`, and a bitmap has to be cloned before changing it.
- `Reader` holds a read lock while it scores and while it reads an id, never while
  the consumer has control. `generation` stops iterators of a closed index.
- One process writes to a `Directory`, and `Merge` does not run along `Batch`.
- A built or loaded `Storage` is only read. State of a query lives in its
  `QueryContext`.

## Behavior people rely on

- The same query over the same index gives the same scores bit for bit, and equal
  scores come in document order: pages fetched with `skip` never overlap. This is
  why unfielded terms visit the fields in `SortedFields` order.
- Sorting and scoring never filter. Matches without a score come last in both
  directions.
- An unfielded Must is met by the term in any field.
- Phrases rank, they do not match: the same documents come back with positions or
  without.
- Fuzzy terms are off until `LevenshteinMaxK` is set.
- Index and query analyze a field with the same tokenizer. It is the caller's job.
- A token is kept complete, whatever its length, and only the complete value finds it.
- Anything wrong with the contents of a file is an error wrapping `ErrCorrupt`. A
  query over a damaged file loses results, it does not panic.
- An index without positions has none of their tables in the file.

## Coding style

The code is meant to be read top to bottom by someone who has never seen it. When
in doubt choose the boring version.

**No interfaces, no abstraction.** The only `interface` in the project are the
numeric constraints of generics. Write concrete structs and functions over them.
No builders, option functions, factories, visitors, wrappers or getters. A struct
is configured by setting its fields and its zero value works. Behavior that has to
be passed is a plain `func` type, like `Tokenizer`.

**Few functions.** A step used once stays inline, however long the function gets:
`Merge` and `buildFrom` are long and that is fine. Extract a function when it has
at least two callers today, not in case it has them later. Do not leave helpers
behind that nothing calls. Repeating a loop is better than a parameter that
switches between two behaviors.

**Shape of the code**

- Named results, `(freqs TokenFrequencies, err error)`, and early returns.
- `switch` over `if` chains, `for i := range n`, `min`, `max`, `clear`, `slices`.
- Take a pointer to the element, `token := &field.Tokens.Entries[i]`, and not a copy.
- Structs as bytes only through `pointers`. Mapped tables only through `mapSlice`.
- No panics, no logging, no global state, no new dependencies.

**Errors** are wrapped where they happen, with what was being done:
`fmt.Errorf("failed to write positions: %w", err)`. Damaged data is
`corruptf(...)`. An error a caller may want to tell apart is a variable in
`storage/atomic.go`.

**Comments** say why, and what would go wrong otherwise. State invariants where
they are relied on. Do not narrate the code or the history of a change. If a
comment gives a performance reason, measure it first.

**Names**: files are `searcher_<topic>.go`, tests and benchmarks next to them as
`_test.go` and `_bench_test.go`. Full words, `documentLengths` over `dls`.

## Performance and memory requirements

The hard limits:

1. **Whoever does not use a feature does not pay for it.** Not in time, not in
   allocations, not in the file. If it cannot be free it is opt-in, with a
   constructor or a struct field that is off by default. Positions are the example:
   they make a text index two or three times as large, so they are
   `fields.TextFieldWithPositions` and `TextField` did not change.
2. **Allocations of the existing benchmarks do not go up.** They are exact and do
   not depend on the machine:

   | Benchmark | allocs/op | B/op |
   |---|---|---|
   | `BuildFrom`, 1M documents | 21.24M | 1.25 GB |
   | `Merge`, 2 × 500K | 12.00M | 0.44 GB |
   | `LoadBytes` | 8 | 2.7 KB |
   | `SearchSelective` | 38 | 824 B |
   | `SearchShould` | 65 | 36 KB |
   | `ReaderQueryString/selective` | 125 | 8.3 KB |

3. **`Load` does not read the data.** It maps the file, slices it, walks the fields
   and adds up the lengths of the posting lists. Those 16 bytes per token are the
   only thing it may touch that grows with the index.
4. **`Merge` keeps nothing per token or per document**, neither on the heap nor in a
   temporary file. Its memory is a buffer of 1 MB per table and one bitmap at a time,
   about 10 MB. If something new needs to know a size, count it first: a walk over two
   sorted tables costs little.
5. **`BuildFrom` releases as it goes.** What it holds at once is one batch, the
   tables being built and the accumulators of the fields not built yet.
6. **Records do not grow.** One more field in these is paid millions of times:

   | On disk | Bytes | In memory | Bytes |
   |---|---|---|---|
   | `TokenFrequencyEntry` | 8 | `TokenDefinition` | 32 |
   | `DocumentLengthEntry` | 8 | `FieldDefinition` | 48 |
   | `PositionBlock` (per 64) | 16 | `tokenizer.Token` | 32 |
   | `Token` | 32 | `query.Score` | 8 |
   | `uuid.UUID` | 16 | `Document` | 40 |

   Look for padding before adding: `tokenizer.Token.Offset` was free.
7. **Hot loops do not call through anything**: no closures, no interfaces, no maps,
   no allocation per document. Prepare outside, index slices inside.

### Measuring

Compare against the tree before your change, on the same machine, with the same
benchmark. The benchmark files only use old APIs on purpose, so they can be copied
to an older tree. Before v2.1 the ids were text: that is the only thing to change in
them, and in one of v1 also `sed 's#textiplex/v2#textiplex#'`.
`text_bench_test.go` is the one with real-looking text; it also reports the size of
the index and the peak resident memory. `text_positions_bench_test.go` runs the same
with positions, `HeavyWriterWithPositions` included.

- Interleave the runs of both trees and compare medians. One run proves nothing. On
  the laptop of the README, some benchmarks of less than 50 µs changed by up to 30%
  between two runs of the same code.
- **Code alignment moves benchmarks by 5 to 13%, searches included.** Linking
  anything new can shift unrelated functions by 32 bytes. Before believing a
  difference that size, measure both trees again with a small function linked early
  (say, called from an `init` in `pointers`), at three or four sizes. If the
  difference changes sides, it is alignment. In searches that rank many documents,
  look first at the function that compares two results in `ResolveScores`: 106 bytes
  that start either at the beginning or in the middle of a 64-byte line.
- A captured variable that a `for range` over a `Tokenizer` assigns moves to the
  heap. Check with `-gcflags=-m`.
- `B/op` is traffic, not memory in use. For that look at `peak-RSS-MB`, or at
  `RssAnon` in `/proc/self/status` to leave the mapped files out.
- Report what got worse too.

To compare with other engines there is `bench/`, and
`docs/maintainers/comparison.html` says how. Everything that is the same for all of
them goes in `bench/comparison`, so that no engine is measured in another way. Use
each one in its fastest way, and in its last version. The README has the results of
one run on one machine: replace all of them or none. In the last one, the others win
in two things. Searches that many documents match, because `ResolveScores` sorts all
of them and the others keep only the best 10 as they go. And the size of the index,
because nothing in the file is compressed.

## Testing

- Tests live in `<package>_test` and use testify's `assert` as
  `assertions := assert.New(t)`, returning when going on makes no sense. Tables are
  a local `type Test struct`.
- A regression test starts with a comment that says what used to happen.
- Prefer an oracle to examples: `storage_dataloss_test.go` checks an index against a
  model of its documents, `positions_test.go` against its texts,
  `searcher_phrase_test.go` against every combination of positions, and
  `TestBM25MatchesFormula` every copy of the hot loop against the formula.
- `testsuite` has what most tests need: `MakeDoc`, `MakeField`, `MakeToken`, `MakeTokens`,
  `RoundTrip`, `RunQuery`, `TempFilename`. Look there before writing another. Tests
  tell their documents apart by a name of up to 16 bytes: `MakeId` makes the id of it,
  and `IdName` gets it back.
- Something new in `storage` is tested built, saved, loaded, saved again and merged
  in a chain, and with damaged data. Something new in a query is tested through
  `Reader.QueryString` too.
- Break the code on purpose once and see the test fail.

## Recipes

The short version. Each one has a guide in `docs/extending/`, with code that runs and
a list of everything else that has to change.

**A kind of field** (`new-field.html`): a constructor in `fields` that sets every
member of `dst`, the tokenizer that encodes a query value the same way, and a row in
both tables of the README.

**A tokenizer** (`new-tokenizer.html`): a `func(in []byte) iter.Seq[*tokenizer.Token]`.
It can reuse the same `Token` for every value. Set `Offset` to where the word starts
in `in`.

**Query syntax** (`new-syntax.html`): the grammar in `dorks.go`, the clause it
compiles to in `compile.go`, and its row in `dorks_test.go`. Strings that parse today
keep their meaning.

**A score** (`new-score.html`): a method of `Searcher` that adds to `ctx.Scoring` for
documents that are in `ctx.Bitmap`, called from `Reader.score` after `BM25Score` if a
field of `Reader` turns it on. Values in a fixed order, `Scoring.Add` with ascending
documents, and nothing at all when it does not apply.

**A version of the file** (`new-format.html`): see [The file](#the-file).

## Documentation

`docs/` is a website of plain HTML pages, written by hand. There is nothing to build:
the files open from the folder, and GitHub Pages serves them as they are (branch
`main`, folder `/docs`; `.nojekyll` turns its own processing off). Everything is in
`docs/maintainers/writing-docs.html`; this is what you need to not break it.

**When.** Whatever changes for who uses the library, or for who maintains it, changes
its page in the same commit:

| If you change | Update |
|---|---|
| Something exported | The page of its package in `docs/reference/`. `go test ./docs` fails if it is missing |
| The query language | `searching/query-language.html` and `reference/grammar.html` |
| Fields or tokenizers | `indexing/fields.html` or `analysis/tokenizers.html`, and the page of that one |
| The file | `reference/file-format.html` and `maintainers/storage.html` |
| Limits, defaults, errors | `operating/limits.html`, `reference/settings.html`, `reference/errors.html` |
| Speed or memory | `operating/performance.html` or `operating/memory.html`, with a measurement |
| How something works inside | Its page in `docs/maintainers/` |

**How.**

1. Edit the `.html`. The page is what is inside of `<main>`. It is parsed as XML, so
   every tag is closed and `&`, `<` and `>` are escaped.
2. `go test ./docs -update`. It fills in what is generated and says what is wrong.
3. Look at the page in a browser, also narrow and in dark, and at `git diff docs`. If
   the result of a query changed and you did not mean it, you broke something.

**Where things are.**

| | |
|---|---|
| `assets/nav.js` | The list of pages, in reading order. A new page goes here |
| `assets/docs.css`, `assets/docs.js` | All of the style, and everything around the text. No dependencies |
| `examples_*_test.go` | Every piece of Go of the pages, as examples that `go test` runs |
| `library_test.go` | The sample library that the queries of the tables search |
| `quickstart/main.go` | The program of `start/first-index.html` |
| `docs_test.go` | The generator and the checks |

**Never write by hand** what the test generates: the content of `data-example` and
`data-output`, the cells `class="result"`, the list of pages of `index.html`,
`a-z.html` and `assets/search.js`.

- **Code**: write an `Example_name` in `examples_*_test.go`, and in the page
  `<pre data-example="name"></pre>` and `<pre data-output="name"></pre>`. Only the
  lines between `// START` and `// END` are shown, if they are there. `func:Name` shows
  a complete function, and `fields.TextField` the comment and signature of the library.
- **Queries**: a row of a `<table class="queries">`, with the last cell empty.
- **Headings**: `<h2 id="...">`. The id is what others link to: do not change it.
  `data-index="term; other term"` adds terms to the index from A to Z and to the
  search box. Think of the word that somebody would look for.
- **Links** are relative, always. The site lives in `/textiplex/` and has to work from
  a folder too. Nothing is loaded from another server.
- **Diagrams** are SVG inside of the page, with the classes of `docs.css` and never a
  color.

**How it sounds.** Start with what the reader needs and leave the reasons for after.
Short sentences, common words, and *you*: many readers have English as a second
language. Say what does not work and what surprises. One page is about one thing, and
links to the rest. Numbers come from a measurement and say of what. No promises, no
adjectives.

## Commits and releases

- One change per commit, `feat: ...` or `fix: ...`. The changelog and the version
  come from those prefixes: do not touch `CHANGELOG.md` or the version in
  `package.json`. A bug found on the way is a `fix:` of its own.
- What breaks a program ends with a paragraph `BREAKING CHANGE: ...`, which makes a
  major version. In Go that also changes the import path: `go.mod`, every import,
  the `go.mod` of `bench/textiplex` and `bench/bluge_fork`, the README and `docs/`.
  v2.1.0 changed the ids of the documents in a minor version and v2.2.0 the tokens,
  decided on purpose because there were very few users. It is not a precedent.
- Pushing to `dev` tags a version and pushing to `main` releases it. Pushing anywhere
  runs the tests.
- The version comes from the last commit of the push only. Push one commit at a time.
- The license is AGPL-3.0, for contributions too.

## Known issues

As of 2.2.0. All of them come from before. Remove each one with its fix.

- `BM25Score` also adds the points of the queries joined with `&!`. In
  `fox &! +lake +big`, a document with *fox* and *lake* is not excluded, and it ranks
  higher for having *lake*.
- The English stop words miss *there*, *where*, *these*, *those* and *once*. Adding
  them changes what a new index has, so it needs a release that says so.
