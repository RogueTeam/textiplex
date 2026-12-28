package fields

import (
	"github.com/RogueTeam/textiplex/v2/constraints"
	"github.com/RogueTeam/textiplex/v2/numeric"
	"github.com/RogueTeam/textiplex/v2/pool"
	"github.com/RogueTeam/textiplex/v2/storage"
	"github.com/zeebo/xxh3"
)

func IntegerField[T constraints.Signed](dst *storage.FieldDefinition, tokPool *pool.Pool[storage.TokenDefinition], name string, v T) (size uint64) {
	dst.Hash = xxh3.HashString(name)
	dst.Length = 1
	dst.Positions = nil

	token := tokPool.Get()
	token.Frequency = 1
	token.Value = make([]byte, 8)
	dst.Tokens = []*storage.TokenDefinition{token}

	numeric.PutSortableInteger(token.Value, v)

	return BaseFieldDefinitionSize(dst) + TokenSize(token)
}

// Query unsigned fields with tokenizer/unsigned, not tokenizer/integer: the two
// use different byte layouts. Do not index the same field name with both
// IntegerField and UnsignedIntegerField.
func UnsignedIntegerField[T constraints.Unsigned](dst *storage.FieldDefinition, tokPool *pool.Pool[storage.TokenDefinition], name string, v T) (size uint64) {
	dst.Hash = xxh3.HashString(name)
	dst.Length = 1
	dst.Positions = nil

	token := tokPool.Get()
	token.Frequency = 1
	token.Value = make([]byte, 8)
	dst.Tokens = []*storage.TokenDefinition{token}

	numeric.PutSortableUnsignedInteger(token.Value, v)

	return BaseFieldDefinitionSize(dst) + TokenSize(token)
}

func FloatField[T constraints.Float](dst *storage.FieldDefinition, tokPool *pool.Pool[storage.TokenDefinition], name string, v T) (size uint64) {
	dst.Hash = xxh3.HashString(name)
	dst.Length = 1
	dst.Positions = nil

	token := tokPool.Get()
	token.Frequency = 1
	token.Value = make([]byte, 8)
	dst.Tokens = []*storage.TokenDefinition{token}

	numeric.PutSortableFloat(token.Value, v)

	return BaseFieldDefinitionSize(dst) + TokenSize(token)
}
