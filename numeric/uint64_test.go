package numeric_test

import (
	"bytes"
	"math"
	"slices"
	"testing"

	"github.com/RogueTeam/textiplex/v2/numeric"
	"github.com/stretchr/testify/assert"
)

func encodeUnsigned(v uint64) []byte {
	buf := make([]byte, 8)
	numeric.PutSortableUnsignedInteger(buf, v)
	return buf
}

func TestUnsignedIntegerByteOrderMatchesNumericOrder(t *testing.T) {
	assertions := assert.New(t)

	// Ascending, and straddling the int64 sign boundary on purpose.
	values := []uint64{
		0, 1, 2, 255, 256, 1 << 32,
		math.MaxInt64 - 1, math.MaxInt64, math.MaxInt64 + 1,
		math.MaxUint64 - 1, math.MaxUint64,
	}

	for i := 1; i < len(values); i++ {
		prev, cur := encodeUnsigned(values[i-1]), encodeUnsigned(values[i])
		assertions.Equal(-1, bytes.Compare(prev, cur), "%d must sort before %d", values[i-1], values[i])
	}

	encoded := make([][]byte, len(values))
	for i, v := range values {
		encoded[i] = encodeUnsigned(v)
	}
	shuffled := slices.Clone(encoded)
	slices.Reverse(shuffled)
	slices.SortFunc(shuffled, bytes.Compare)
	assertions.Equal(encoded, shuffled, "byte sort equals numeric sort")
}

func TestUnsignedIntegerRoundTrip(t *testing.T) {
	assertions := assert.New(t)

	for _, v := range []uint64{0, 1, 42, math.MaxInt64, math.MaxInt64 + 1, math.MaxUint64} {
		assertions.Equal(v, numeric.DecodeUnsignedInteger(encodeUnsigned(v)), "round trip %d", v)
	}
}

func TestUnsignedIntegerGenericTypes(t *testing.T) {
	assertions := assert.New(t)

	type Size uint16
	buf := make([]byte, 8)
	numeric.PutSortableUnsignedInteger(buf, Size(513))
	assertions.Equal(uint64(513), numeric.DecodeUnsignedInteger(buf))

	numeric.PutSortableUnsignedInteger(buf, uint8(math.MaxUint8))
	assertions.Equal(uint64(math.MaxUint8), numeric.DecodeUnsignedInteger(buf))
}

// The signed layout flips the top bit, so the same small number encodes to
// different bytes. This is why unsigned fields need their own query tokenizer.
func TestUnsignedIntegerLayoutDiffersFromSigned(t *testing.T) {
	assertions := assert.New(t)

	signed := make([]byte, 8)
	numeric.PutSortableInteger(signed, int64(5))
	assertions.NotEqual(signed, encodeUnsigned(5))
}
