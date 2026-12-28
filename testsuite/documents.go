package testsuite

import (
	"bytes"
	"fmt"
	"testing"
	"uuid"

	"github.com/RogueTeam/textiplex/v2/storage"
	"github.com/stretchr/testify/assert"
)

// MakeToken creates a TokenDefinition with the given normalized value and frequency.
// The caller is responsible for normalization before passing the value.
func MakeToken[T ~string | []byte](value T, freq uint32) *storage.TokenDefinition {
	return &storage.TokenDefinition{Value: []byte(value), Frequency: freq}
}

// MakeField creates a FieldDefinition with the given xxh3 field hash, total token
// length for this document, and the list of token definitions.
func MakeField(hash uint64, length uint32, tokens ...*storage.TokenDefinition) *storage.FieldDefinition {
	return &storage.FieldDefinition{Hash: hash, Length: length, Tokens: tokens}
}

// MakeId creates an id whose bytes are a name, so that a test can tell its
// documents apart by something easier to read than a random UUID. See IdName.
func MakeId[T ~string | ~[]byte](name T) (id uuid.UUID) {
	if len(name) > len(id) {
		panic(fmt.Sprintf("%q has more bytes than an id", name))
	}
	copy(id[:], name)
	return id
}

// IdName returns the name that MakeId created the id from.
func IdName(id uuid.UUID) (name string) {
	return string(bytes.TrimRight(id[:], "\x00"))
}

// MakeDoc creates a Document with the id of the given name (see MakeId), which must
// be unique across the index, and field definitions.
func MakeDoc[T ~string | ~[]byte](name T, fields ...*storage.FieldDefinition) *storage.Document {
	return &storage.Document{Id: MakeId(name), Fields: fields}
}

// RoundTrip saves the storage to a buffer and loads it back into a fresh Storage.
// It returns the loaded storage. Any load error is returned to the caller.
func RoundTrip(tb testing.TB, s *storage.Storage) *storage.Storage {
	assertions := assert.New(tb)

	filename := TempFilename(tb, "roundtrip_*.bin")

	err := s.SaveTo(filename)
	if !assertions.NoError(err, "save into file") {
		return nil
	}

	loaded := &storage.Storage{}

	err = loaded.Load(filename)
	if !assertions.NoError(err, "failed to load file") {
		return nil
	}
	tb.Cleanup(func() {
		loaded.Close()
	})

	return loaded
}
