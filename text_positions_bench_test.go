package textiplex_test

import (
	"testing"

	"github.com/RogueTeam/textiplex/v2/fields"
)

// The benchmarks of text_bench_test.go and writer_heavy_bench_test.go over
// fields with positions. The difference with BenchmarkTextWriter,
// BenchmarkTextReader and BenchmarkHeavyWriter is what the feature costs to
// whoever enables it.

func BenchmarkTextWriterWithPositions(b *testing.B) {
	benchmarkTextWriter(b, fields.TextFieldWithPositions)
}

func BenchmarkTextReaderWithPositions(b *testing.B) {
	benchmarkTextReader(b, fields.TextFieldWithPositions)
}

func BenchmarkHeavyWriterWithPositions(b *testing.B) {
	benchmarkHeavyWriter(b, fields.TextFieldWithPositions)
}
