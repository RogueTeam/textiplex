package textiplex_test

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/RogueTeam/textiplex/v2"
	"github.com/RogueTeam/textiplex/v2/fields"
	"github.com/RogueTeam/textiplex/v2/pool"
	"github.com/RogueTeam/textiplex/v2/storage"
	"github.com/RogueTeam/textiplex/v2/testsuite"
	"github.com/RogueTeam/textiplex/v2/tokenizer"
	"github.com/RogueTeam/textiplex/v2/tokenizer/en"
)

// These benchmarks index and query running text, which the keyword corpora of
// the other benchmarks do not: hundreds of tokens per field, most of them
// repeated. They only use APIs that predate positions, so the same file runs on
// older trees for a before/after comparison. text_positions_bench_test.go runs
// them again over fields with positions.

const (
	textBenchDocs     = 20_000
	textBenchWords    = 300 // per document
	textBenchVocab    = 50_000
	textBenchSegments = 4
)

type textFieldFunc = func(dst *storage.FieldDefinition, tokPool *pool.Pool[storage.TokenDefinition], name string, text []byte, tokenizer tokenizer.Tokenizer) (size uint64)

// prepareTextCorpus returns the same English-like documents on every call:
// words made of syllables, drawn from a Zipf distribution. vocab is sorted by
// how common the word is.
func prepareTextCorpus() (docs [][]byte, vocab []string) {
	r := rand.New(rand.NewPCG(11, 13))
	syllables := []string{"ba", "con", "der", "el", "fi", "gra", "hu", "in", "jo", "ka", "lum", "mo", "ne", "or", "pre", "qui", "ra", "sto", "ter", "un", "ver", "wi", "ya", "zen"}

	seen := make(map[string]struct{}, textBenchVocab)
	for len(vocab) < textBenchVocab {
		var word string
		for range 2 + r.IntN(3) {
			word += syllables[r.IntN(len(syllables))]
		}
		if _, found := seen[word]; !found {
			seen[word] = struct{}{}
			vocab = append(vocab, word)
		}
	}

	zipf := rand.NewZipf(r, 1.1, 2.7, textBenchVocab-1)
	docs = make([][]byte, textBenchDocs)
	for i := range docs {
		var text strings.Builder
		for w := range textBenchWords {
			word := vocab[zipf.Uint64()]
			if w%12 == 0 {
				word = strings.ToUpper(word[:1]) + word[1:]
			}
			text.WriteString(word)
			text.WriteByte(" .,"[max(0, r.IntN(12)-9)])
			text.WriteByte(' ')
		}
		docs[i] = []byte(text.String())
	}
	return docs, vocab
}

// writeTextIndex indexes docs in textBenchSegments batches and merges them.
func writeTextIndex(b *testing.B, writer *textiplex.Writer, docs [][]byte, textField textFieldFunc) {
	perSegment := len(docs) / textBenchSegments
	for segment := range textBenchSegments {
		tokenPool := pool.New[storage.TokenDefinition](1024)
		fieldPool := pool.New[storage.FieldDefinition](1024)
		batch := fields.NewBatch(perSegment)
		for i := segment * perSegment; i < (segment+1)*perSegment; i++ {
			field := fieldPool.Get()
			size := textField(field, tokenPool, "body", docs[i], en.Tokenizer)
			batch.Insert(storage.DocumentId{Value: storage.RawValueFrom(fmt.Appendf(nil, "doc-%06d", i))}, size, field)
		}
		if err := writer.Batch(batch); err != nil {
			b.Fatal(err)
		}
	}
	if err := writer.Merge(); err != nil {
		b.Fatal(err)
	}
}

// benchmarkTextWriter measures text to merged index: tokenizing, building and
// saving every segment, and merging them. Besides time and allocations it
// reports the size of the index and the peak resident memory of the process,
// which unlike B/op counts what was live at once (mapped files included).
func benchmarkTextWriter(b *testing.B, textField textFieldFunc) {
	docs, _ := prepareTextCorpus()
	var textSize, indexSize int64
	for _, doc := range docs {
		textSize += int64(len(doc))
	}

	var peak uint64
	b.SetBytes(textSize)
	b.ReportAllocs()
	for b.Loop() {
		b.StopTimer()
		writer := textiplex.Writer{
			TemporaryDirectory: testsuite.TempDirectory(b, "tmp-*"),
			Directory:          testsuite.TempDirectory(b, "data-*"),
		}
		debug.FreeOSMemory()
		os.WriteFile("/proc/self/clear_refs", []byte("5"), 0) // peak = current
		b.StartTimer()

		writeTextIndex(b, &writer, docs, textField)

		b.StopTimer()
		status, _ := os.ReadFile("/proc/self/status")
		_, line, _ := strings.Cut(string(status), "VmHWM:")
		var kb uint64
		fmt.Sscan(line, &kb)
		peak = max(peak, kb<<10)

		entries, err := os.ReadDir(writer.Directory)
		if err != nil || len(entries) != 1 {
			b.Fatalf("expecting one segment: %v %v", entries, err)
		}
		info, err := os.Stat(path.Join(writer.Directory, entries[0].Name()))
		if err != nil {
			b.Fatal(err)
		}
		indexSize = info.Size()
		os.RemoveAll(writer.Directory)
		os.RemoveAll(writer.TemporaryDirectory)
		b.StartTimer()
	}
	b.ReportMetric(float64(peak)/(1<<20), "peak-RSS-MB")
	b.ReportMetric(float64(indexSize)/(1<<20), "index-MB")
	b.ReportMetric(float64(indexSize)/float64(textSize), "index/text")
}

// benchmarkTextReader measures Reader.QueryString over the text index, first
// page of ten ids. The quoted queries score their terms as a bag of words, plus
// as a phrase when the index has positions.
func benchmarkTextReader(b *testing.B, textField textFieldFunc) {
	docs, vocab := prepareTextCorpus()
	writer := textiplex.Writer{TemporaryDirectory: b.TempDir(), Directory: b.TempDir()}
	writeTextIndex(b, &writer, docs, textField)

	reader := &textiplex.Reader{DefaultTokenizer: en.Tokenizer}
	if err := reader.Reset(writer.Directory); err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { reader.Close() })

	for _, tc := range []struct{ name, query string }{
		{"rare", vocab[20_000]},
		{"should", vocab[0] + " " + vocab[1]},
		{"must", "+" + vocab[10] + " +" + vocab[20]},
		{"must-not", "+" + vocab[10] + " " + vocab[20] + " -" + vocab[30]},
		{"quoted-common", `"` + vocab[0] + " " + vocab[1] + `"`},
		{"quoted-medium", `"` + vocab[100] + " " + vocab[200] + `"`},
		{"quoted-must", `+"` + vocab[10] + " " + vocab[20] + `"`},
		{"quoted-five", `+"` + strings.Join(vocab[:5], " ") + `"`},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				seq, err := reader.QueryString(0, textiplex.SortFieldBM25, false, tc.query)
				if err != nil {
					b.Fatal(err)
				}
				n := 0
				for range seq {
					if n++; n == 10 {
						break
					}
				}
			}
		})
	}
}

func BenchmarkTextWriter(b *testing.B) { benchmarkTextWriter(b, fields.TextField) }

func BenchmarkTextReader(b *testing.B) { benchmarkTextReader(b, fields.TextField) }
