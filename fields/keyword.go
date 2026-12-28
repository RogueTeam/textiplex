package fields

import (
	"github.com/RogueTeam/textiplex/v2/pool"
	"github.com/RogueTeam/textiplex/v2/storage"
	"github.com/zeebo/xxh3"
)

func KeywordField(dst *storage.FieldDefinition, tokPool *pool.Pool[storage.TokenDefinition], name string, value []byte) (size uint64) {
	dst.Hash = xxh3.HashString(name)
	dst.Length = 1
	dst.Positions = nil

	token := tokPool.Get()
	token.Frequency = 1
	token.Value = value
	dst.Tokens = []*storage.TokenDefinition{token}

	return BaseFieldDefinitionSize(dst) + TokenSize(token)
}
