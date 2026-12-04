package storage_test

import (
	"slices"
	"testing"

	"github.com/RogueTeam/textiplex/storage"
	"github.com/RogueTeam/textiplex/testsuite"
	"github.com/stretchr/testify/assert"
)

// assertSortedFields checks that SortedFields holds exactly the fields of Map,
// each once, in ascending hash order.
func assertSortedFields(t *testing.T, table *storage.FieldsTable) {
	t.Helper()
	assertions := assert.New(t)

	hashes := make([]uint64, 0, len(table.Map))
	for hash := range table.Map {
		hashes = append(hashes, hash)
	}
	slices.Sort(hashes)

	sorted := table.SortedFields()
	if !assertions.Len(sorted, len(hashes)) {
		return
	}
	for i, hash := range hashes {
		assertions.Same(table.Map[hash], sorted[i], "position %d holds the field of hash %#x", i, hash)
	}
}

// The order is the table's, whatever order fields are set in, and setting a
// hash again replaces its field in both views.
func TestFieldsTableSet(t *testing.T) {
	assertions := assert.New(t)

	hashes := []uint64{900, 7, 1 << 63, 42, 3, 1<<63 + 5, 64, 0}
	fields := make(map[uint64]*storage.Field, len(hashes))
	for _, hash := range hashes {
		fields[hash] = &storage.Field{}
	}

	var forward, backward storage.FieldsTable
	assertions.Empty(forward.SortedFields(), "the zero value is an empty table")
	for i := range hashes {
		forward.Set(hashes[i], fields[hashes[i]])
		backward.Set(hashes[len(hashes)-1-i], fields[hashes[len(hashes)-1-i]])
		assertSortedFields(t, &forward)
	}
	assertSortedFields(t, &backward)
	assertions.Equal(forward.SortedFields(), backward.SortedFields(), "insertion order does not matter")

	replacement := &storage.Field{}
	forward.Set(42, replacement)
	assertions.Len(forward.SortedFields(), len(hashes), "a replaced hash is not added twice")
	assertions.Same(replacement, forward.Map[42])
	assertSortedFields(t, &forward)
}

// BuildFrom and Load fill the table through Set, so a built or loaded storage
// carries its fields in hash order and queries never sort them; Close drops
// the table with the rest of the storage.
func TestFieldsTableBuiltAndLoaded(t *testing.T) {
	assertions := assert.New(t)

	var docs []*storage.Document
	for i, hash := range []uint64{900, 7, 1 << 63, 42, 3, 1<<63 + 5, 64} {
		docs = append(docs, testsuite.MakeDoc(string(rune('a'+i)),
			testsuite.MakeField(hash, 1, testsuite.MakeToken("x", 1)),
			testsuite.MakeField(42, 1, testsuite.MakeToken("y", 1))))
	}

	var built storage.Storage
	if !assertions.NoError(built.BuildFrom(docs...)) {
		return
	}
	assertions.Len(built.Fields.Map, 7)
	assertSortedFields(t, &built.Fields)

	loaded := testsuite.RoundTrip(t, &built)
	if !assertions.NotNil(loaded) {
		return
	}
	assertions.Len(loaded.Fields.Map, 7)
	assertSortedFields(t, &loaded.Fields)

	assertions.NoError(loaded.Close())
	assertions.Nil(loaded.Fields.Map)
	assertions.Empty(loaded.Fields.SortedFields())

	var empty storage.Storage
	assertions.NoError(empty.BuildFrom())
	assertions.Empty(empty.Fields.Map)
	assertions.Empty(empty.Fields.SortedFields())
}
