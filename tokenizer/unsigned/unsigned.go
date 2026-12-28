package unsigned

import (
	"iter"
	"strconv"
	"unsafe"

	"github.com/RogueTeam/textiplex/v2/numeric"
	"github.com/RogueTeam/textiplex/v2/tokenizer"
)

// Tokenizer for fields indexed with fields.UnsignedIntegerField. Register it in
// Reader.FieldTokenizers for those fields: integer.Tokenizer encodes values
// with the signed layout, so its tokens never match an unsigned field, and it
// cannot parse values above math.MaxInt64.
func Tokenizer(in []byte) (seq iter.Seq[*tokenizer.Token]) {
	return func(yield func(*tokenizer.Token) bool) {
		if len(in) == 0 {
			return
		}
		v, err := strconv.ParseUint(unsafe.String(&in[0], len(in)), 10, 64)
		if err != nil {
			return
		}

		var tok = new(tokenizer.Token)
		tok.IsStem = true
		tok.Value = make([]byte, 8)
		numeric.PutSortableUnsignedInteger(tok.Value, v)

		yield(tok)
	}
}

var _ tokenizer.Tokenizer = Tokenizer
