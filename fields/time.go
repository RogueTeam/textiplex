package fields

import (
	"time"

	"github.com/RogueTeam/textiplex/v2/numeric"
	"github.com/RogueTeam/textiplex/v2/pool"
	"github.com/RogueTeam/textiplex/v2/storage"
	"github.com/zeebo/xxh3"
)

func TimeField(dst *storage.FieldDefinition, tokPool *pool.Pool[storage.TokenDefinition], name string, t time.Time) (size uint64) {
	dst.Hash = xxh3.HashString(name)
	dst.Length = 1
	dst.Positions = nil

	token := tokPool.Get()
	token.Frequency = 1
	token.Value = make([]byte, 8)
	dst.Tokens = []*storage.TokenDefinition{token}

	numeric.PutSortableInteger(token.Value, t.UnixNano())

	return BaseFieldDefinitionSize(dst) + TokenSize(token)
}

func DurationField(dst *storage.FieldDefinition, tokPool *pool.Pool[storage.TokenDefinition], name string, d time.Duration) (size uint64) {
	dst.Hash = xxh3.HashString(name)
	dst.Length = 1
	dst.Positions = nil

	token := tokPool.Get()
	token.Frequency = 1
	token.Value = make([]byte, 8)
	dst.Tokens = []*storage.TokenDefinition{token}

	numeric.PutSortableInteger(token.Value, d)

	return BaseFieldDefinitionSize(dst) + TokenSize(token)
}
