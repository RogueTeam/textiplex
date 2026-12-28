package textiplex

import (
	"bytes"
	"fmt"
	"iter"
	"path"
	"sort"
	"strings"
	"sync"

	"github.com/RogueTeam/textiplex/v2/dorks"
	"github.com/RogueTeam/textiplex/v2/query"
	"github.com/RogueTeam/textiplex/v2/storage"
	"github.com/RogueTeam/textiplex/v2/tokenizer"
	"github.com/RogueTeam/textiplex/v2/watermark"
)

// Default reader to fullfill most of the search requirements
// If you need custom options for searcher or tune the storage your own way.
// Copy the code and hack your way in :)
type Reader struct {
	AllField uint64
	// Is caller responsability to populate this field
	// Default tokenizer used by the search engine when no field matches
	DefaultTokenizer tokenizer.Tokenizer
	// Is caller responsability to populate this field
	// Default tokenizer used by the search engine when fields matches
	FieldTokenizers map[uint64]tokenizer.Tokenizer
	// Fuzzy matching of "term~k" query terms, off by default: with zero (or a
	// negative value) "term~k" matches its exact term only. A positive value is
	// the largest edit distance a query may use (larger k are capped to it, and
	// to levenshtein.MaxK). Copied into the Searcher by Reset.
	LevenshteinMaxK int
	// Most terms one fuzzy term expands to in each field. Zero means
	// levenshtein.DefaultM. Copied into the Searcher by Reset.
	LevenshteinM int
	// Caller should not populate the storage
	// Use Reset(dir)
	Storage storage.Storage
	// Caller should not populate the storage
	// Use Reset(dir)
	Searcher *query.Searcher

	// Guards Storage and Searcher: Close and Reset wait for queries that are
	// reading the mapped index.
	mu sync.RWMutex
	// Incremented by Close and Reset so a lazy query iterator notices the index
	// it scored against is gone.
	generation uint64
}

// Sort field is used as sort parameter
type SortField uint64

const SortFieldBM25 SortField = 0

// Same syntax from LUCENE and Bluge's query_str. Check dorks package for more details
// Sort field is 0 (SortFieldBM25) when the sorting should be made by the bm25 engine
// otherwise, caller should compute xxh3.Hash("FIELD_NAME") in order to sort by a specific field.
func (r *Reader) QueryString(skip uint, field SortField, reverse bool, qstr string) (docIds iter.Seq[[]byte], err error) {
	dork, err := dorks.Parse(strings.NewReader(qstr))
	if err != nil {
		return nil, fmt.Errorf("failed to compile query string: %w", err)
	}

	docIds, err = r.Query(skip, field, reverse, dork.Compile(r.AllField, r.DefaultTokenizer, r.FieldTokenizers))
	if err != nil {
		return nil, fmt.Errorf("failed to prepare query iterator: %w", err)
	}

	if strings.Contains(qstr, watermark.CheckString) {
		oldDocIds := docIds
		docIds = func(yield func([]byte) bool) {
			// Inject watermark
			if !yield([]byte(watermark.WatermarkId)) {
				return
			}

			for id := range oldDocIds {
				if !yield(id) {
					return
				}
			}
		}
	}
	return docIds, nil
}

// Query scores q and returns the matching document ids, best first. The
// sequence is lazy. Each yielded id is a copy the caller may keep. If the
// reader is closed or reset while the sequence is being consumed, the
// sequence stops early.
//
// Every document that matches q is returned, whatever the sort: sorting does
// not filter. Documents the ranking gives no score (no value in the sort
// field, or a BM25 score of 0 such as a Must boosted ";0" alone gives) come
// after the ranked ones in both directions; reverse inverts the order of the
// ranked documents only. skip counts from the start of the resulting sequence.
func (r *Reader) Query(skip uint, field SortField, reverse bool, qs []*query.SimpleQuery) (docIds iter.Seq[[]byte], err error) {
	r.mu.RLock()
	configured := r.Searcher != nil
	r.mu.RUnlock()
	if !configured {
		return nil, fmt.Errorf("no searcher is configured, make sure to use reset to build the reader")
	}

	docIds = func(yield func([]byte) bool) {
		scores, generation, ok := r.score(field, qs)
		if !ok {
			return
		}

		// scores are best first, so the unranked documents are its tail: score 0
		// (or below, or NaN, which only a negative boost or a damaged index give).
		// They used to end the sequence, which dropped them, and made a reverse
		// sort return nothing as soon as one matching document was unranked.
		ranked := uint(sort.Search(len(scores), func(i int) bool { return !(scores[i].Value > 0) }))
		for position := min(skip, uint(len(scores))); position < uint(len(scores)); position++ {
			index := position
			if reverse && position < ranked {
				index = ranked - 1 - position
			}
			// Copy the id out of the mapping under the lock and yield the copy
			// without it, so the consumer can keep the id and may call Close or
			// Reset from inside the loop.
			id, ok := r.documentId(generation, scores[index].Index)
			if !ok || !yield(id) {
				return
			}
		}
	}

	return docIds, nil
}

// score filters and scores q under the read lock: it reads the mapped index,
// so Close/Reset must not unmap it meanwhile. The returned scores are heap
// memory. The deferred unlock keeps the reader usable if scoring panics.
func (r *Reader) score(field SortField, qs []*query.SimpleQuery) (scores []query.Score, generation uint64, ok bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.Searcher == nil {
		return nil, 0, false
	}
	var ctx query.QueryContext
	r.Searcher.FilterDocuments(&ctx, qs)
	if field == SortFieldBM25 {
		r.Searcher.BM25Score(&ctx, qs)
	} else {
		r.Searcher.FieldScore(&ctx, uint64(field))
	}
	return r.Searcher.ResolveScores(&ctx, false), r.generation, true
}

// documentId copies a document id out of the mapping, unless the index the
// scores came from has since been closed or replaced.
func (r *Reader) documentId(generation uint64, index uint32) (id []byte, ok bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.generation != generation || uint64(index) >= uint64(len(r.Storage.DocumentsIds)) {
		return nil, false
	}
	return bytes.Clone(r.Storage.DocumentsIds[index].Value.Bytes()), true
}

// Close releases the index. It waits for queries that are scoring or copying
// ids; iterators still being consumed stop early.
func (r *Reader) Close() (err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.closeLocked()
}

func (r *Reader) closeLocked() (err error) {
	r.Searcher = nil
	r.generation++
	return r.Storage.Close()
}

// Reset closes the current index and opens the single segment in dir.
// Files other than "*.seg" segments are ignored.
func (r *Reader) Reset(dir string) (err error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if err = r.closeLocked(); err != nil {
		return fmt.Errorf("failed to close previous index: %w", err)
	}

	segments, err := listSegments(dir)
	if err != nil {
		return fmt.Errorf("failed to read directory: %w", err)
	}

	switch len(segments) {
	default:
		return fmt.Errorf("directory must contain only one segment, merge first all the segments prior opening a reader")
	case 0:
		return fmt.Errorf("directory is empty")
	case 1:
		err = r.Storage.Load(path.Join(dir, segments[0]))
		if err != nil {
			return fmt.Errorf("failed load storage from segment in directory: %w", err)
		}

		r.Searcher = query.New(&r.Storage)
		r.Searcher.LevenshteinMaxK = r.LevenshteinMaxK
		r.Searcher.LevenshteinM = r.LevenshteinM
		return nil
	}
}
