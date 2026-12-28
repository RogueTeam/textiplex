package fields

import (
	"bytes"
	"slices"
	"unsafe"

	"github.com/RogueTeam/textiplex/v2/pool"
	"github.com/RogueTeam/textiplex/v2/storage"
	"github.com/RogueTeam/textiplex/v2/tokenizer"
	"github.com/zeebo/xxh3"
)

func TextField(dst *storage.FieldDefinition, tokPool *pool.Pool[storage.TokenDefinition], name string, text []byte, tokenizer tokenizer.Tokenizer) (size uint64) {
	dst.Hash = xxh3.HashString(name)
	dst.Length = 0
	dst.Positions = nil

	var wideTokens []*storage.TokenDefinition
	tokensMap := make(map[uint64]*storage.TokenDefinition)
	// Tokens whose hash is already taken by a different value. xxh3 is not
	// collision resistant, so whoever controls the indexed text could
	// otherwise make one token silently count as another.
	var collided map[string]*storage.TokenDefinition
	var tokensSize uint64
	for rawToken := range tokenizer(text) {
		if rawToken == nil || len(rawToken.Value) == 0 {
			continue
		}

		dst.Length++

		tokenHash := xxh3.Hash(rawToken.Value)

		token, found := tokensMap[tokenHash]
		if found && !bytes.Equal(token.Value, rawToken.Value) {
			if collided == nil {
				collided = make(map[string]*storage.TokenDefinition)
			}
			token, found = collided[string(rawToken.Value)]
			if !found {
				token = tokPool.Get()
				wideTokens = append(wideTokens, token)
				*token = storage.TokenDefinition{Value: rawToken.Value}
				collided[string(rawToken.Value)] = token
				tokensSize += TokenSize(token)
			}
		} else if !found {
			token = tokPool.Get()
			wideTokens = append(wideTokens, token)

			*token = storage.TokenDefinition{
				Value:     rawToken.Value,
				Frequency: 0,
			}
			tokensMap[tokenHash] = token
			tokensSize += TokenSize(token)
		}

		token.Frequency++
	}

	dst.Tokens = make([]*storage.TokenDefinition, 0, len(wideTokens))
	dst.Tokens = append(dst.Tokens, wideTokens...)
	slices.SortFunc(dst.Tokens, func(a, b *storage.TokenDefinition) int { return bytes.Compare(a.Value, b.Value) })

	return BaseFieldDefinitionSize(dst) + tokensSize
}

// TextFieldWithPositions is TextField plus the position of every token: its
// index in the tokenized text and its byte offset in text. A query value of
// several terms, like "new york", then ranks the documents holding the exact
// phrase first and the ones holding its terms close together next. See
// storage.Storage.PositionsOf to read the positions, for example to highlight.
//
// Positions cost 8 bytes per token of the text on disk, so they are opt-in:
// TextField keeps indexing the text without them. Fields of both kinds can live
// in the same index, and the same field can be of one kind in some documents
// and of the other in the rest: documents without positions still match, they
// only get no phrase score. A field listed twice in one document has two texts
// and keeps no positions.
//
// The loop is the one of TextField over indexes instead of pointers, which halves
// the memory it takes to remember every token of the text.
func TextFieldWithPositions(dst *storage.FieldDefinition, tokPool *pool.Pool[storage.TokenDefinition], name string, text []byte, tokenizer tokenizer.Tokenizer) (size uint64) {
	dst.Hash = xxh3.HashString(name)
	dst.Positions = nil

	// Every token of the text, in order. A word and its separator take 6 bytes
	// or so.
	type occurrence struct {
		token  uint32 // index in wideTokens
		offset uint32
	}
	occurrences := make([]occurrence, 0, len(text)/6+1)

	var wideTokens []*storage.TokenDefinition
	tokensMap := make(map[uint64]uint32)
	// Tokens whose hash is already taken by a different value, as in TextField.
	var collided map[string]uint32
	var tokensSize uint64
	for rawToken := range tokenizer(text) {
		if rawToken == nil || len(rawToken.Value) == 0 {
			continue
		}

		// BuildFrom cuts longer tokens to this size. Cut them here already, so
		// two that end up the same token share its positions.
		value := rawToken.Value[:min(len(rawToken.Value), storage.MaxRawValueSize)]
		tokenHash := xxh3.Hash(value)

		index, found := tokensMap[tokenHash]
		if found && !bytes.Equal(wideTokens[index].Value, value) {
			if collided == nil {
				collided = make(map[string]uint32)
			}
			index, found = collided[string(value)]
			if !found {
				index = uint32(len(wideTokens))
				collided[string(value)] = index
			}
		} else if !found {
			index = uint32(len(wideTokens))
			tokensMap[tokenHash] = index
		}
		if !found {
			token := tokPool.Get()
			*token = storage.TokenDefinition{Value: value}
			wideTokens = append(wideTokens, token)
			tokensSize += TokenSize(token)
		}

		wideTokens[index].Frequency++
		occurrences = append(occurrences, occurrence{token: index, offset: rawToken.Offset})
	}
	dst.Length = uint32(len(occurrences))

	dst.Tokens = slices.Clone(wideTokens)
	slices.SortFunc(dst.Tokens, func(a, b *storage.TokenDefinition) int { return bytes.Compare(a.Value, b.Value) })

	size = BaseFieldDefinitionSize(dst) + tokensSize
	if len(occurrences) == 0 {
		return size
	}

	dst.Positions = &storage.FieldPositions{
		Positions: make([]uint32, len(occurrences)),
		Offsets:   make([]uint32, len(occurrences)),
	}

	// Group the occurrences by token. Meanwhile Frequency is where the next
	// occurrence of its token goes: it starts at the token's group and ends at
	// the next one, which gives the frequency back.
	var start uint32
	for _, token := range dst.Tokens {
		token.Frequency, start = start, start+token.Frequency
	}
	for index := range occurrences {
		token := wideTokens[occurrences[index].token]
		dst.Positions.Positions[token.Frequency] = uint32(index)
		dst.Positions.Offsets[token.Frequency] = occurrences[index].offset
		token.Frequency++
	}
	start = 0
	for _, token := range dst.Tokens {
		token.Frequency, start = token.Frequency-start, token.Frequency
	}

	// Two uint32 per occurrence
	return size + uint64(unsafe.Sizeof(storage.FieldPositions{})) + 8*uint64(len(occurrences))
}
