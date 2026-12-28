package numeric

import (
	"encoding/binary"

	"github.com/RogueTeam/textiplex/v2/constraints"
)

// Encodes an unsigned integer as 8 big-endian bytes. Unlike signed integers no
// bit flipping is needed: big-endian unsigned values already sort by bytes in
// numeric order, which is what range queries and field sorting rely on.
func PutSortableUnsignedInteger[T constraints.Unsigned](dst []byte, v T) {
	binary.BigEndian.PutUint64(dst, uint64(v))
}

func DecodeUnsignedInteger(src []byte) uint64 {
	return binary.BigEndian.Uint64(src)
}
