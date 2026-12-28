package textiplex_test

import (
	"fmt"
	"os"
	"path"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RogueTeam/textiplex/v2"
	"github.com/RogueTeam/textiplex/v2/fields"
	"github.com/RogueTeam/textiplex/v2/pool"
	"github.com/RogueTeam/textiplex/v2/storage"
	"github.com/RogueTeam/textiplex/v2/testsuite"
	"github.com/RogueTeam/textiplex/v2/testsuite/wikipedia"
	"github.com/RogueTeam/textiplex/v2/tokenizer/en"
	"github.com/stretchr/testify/assert"
)

var DoHeavyTest = os.Getenv("TEST_HEAVY") == "1"

var DefaultTokenizer = en.TokenizerWithoutStopwords

const MaxBatchSize = 1024 * 1024 * 1024 // 1GB

// watchMemory reports the peak memory of the process from now until stop is
// called. Pages of mapped files are left out: the kernel can drop them whenever
// it needs the memory.
func watchMemory(b *testing.B) (stop func()) {
	var peak uint64
	var wg sync.WaitGroup
	done := make(chan struct{})
	wg.Go(func() {
		for {
			status, _ := os.ReadFile("/proc/self/status")
			_, line, _ := strings.Cut(string(status), "RssAnon:")
			var kb uint64
			fmt.Sscan(line, &kb)
			peak = max(peak, kb<<10)

			select {
			case <-done:
				return
			case <-time.After(100 * time.Millisecond):
			}
		}
	})
	return func() {
		close(done)
		wg.Wait()
		b.ReportMetric(float64(peak)/(1<<30), "peak-GB")
	}
}

func BenchmarkHeavyWriter(b *testing.B) { benchmarkHeavyWriter(b, fields.TextField) }

func benchmarkHeavyWriter(b *testing.B, textField textFieldFunc) {
	if !DoHeavyTest {
		b.Skip("Test heavy not set")
		return
	}

	b.StopTimer()

	var writer = textiplex.Writer{
		TemporaryDirectory: testsuite.TempDirectory(b, "temp-*"),
		Directory:          testsuite.TempDirectory(b, "segments-*"),
	}

	b.ResetTimer()
	b.ReportAllocs()
	b.StartTimer()

	b.Run("Indexing", func(b *testing.B) {
		b.StopTimer()

		maxWorkers := runtime.NumCPU()

		batchPool := sync.Pool{
			New: func() any {
				return fields.NewBatch(1_000)
			},
		}

		assertions := assert.New(b)

		pages, err := wikipedia.Pages()
		if !assertions.NoError(err, "failed to prepare pages reader") {
			return
		}

		var pagesCh = make(chan *wikipedia.Page, maxWorkers)
		go func() {
			defer close(pagesCh)

			for page := range pages {
				pagesCh <- page
			}
		}()

		b.ResetTimer()
		b.ReportAllocs()
		b.StartTimer()
		defer watchMemory(b)()
		var batchsCh = make(chan *fields.Batch, maxWorkers)

		go func() {
			defer close(batchsCh)

			fieldsPool := pool.New[storage.FieldDefinition](200)
			tokenPool := pool.New[storage.TokenDefinition](200)

			batch := batchPool.Get().(*fields.Batch)
			batch.Reset()
			var batchCount uint64

			var totalCount atomic.Int64
			var wg sync.WaitGroup
			for page := range pagesCh {
				titleField := fieldsPool.Get()
				contentField := fieldsPool.Get()

				totalFieldSize := textField(titleField, tokenPool, "title", page.Title, DefaultTokenizer)
				totalFieldSize += textField(contentField, tokenPool, "content", page.Content, DefaultTokenizer)

				batch.Insert(
					storage.DocumentId{Value: storage.RawValueFrom(strconv.AppendInt(nil, page.Id, 10))},
					totalFieldSize,
					titleField,
					contentField,
				)
				batchCount++
				oldTotalCount := totalCount.Add(1)

				if batch.Size >= MaxBatchSize {
					b.Logf("Prepared batch - document count: %d - total: %d", batchCount, oldTotalCount)
					batchsCh <- batch
					batch = batchPool.Get().(*fields.Batch)
					batch.Reset()
					batchCount = 0
				}

			}

			if batch.Size > 0 {
				b.Logf("Prepared final batch - document count: %d - total: %d", batchCount, totalCount.Load())
				batchsCh <- batch
			}

			wg.Wait()
		}()

		var errorsCh = make(chan error)
		go func() {
			var wg sync.WaitGroup

			for batch := range batchsCh {
				wg.Go(func() {
					defer func() {
						batchPool.Put(batch)
					}()

					b.Logf("Inserting batch of size %d", batch.Size)
					err := writer.Batch(batch)
					if err != nil {
						errorsCh <- err
					}
				})
			}

			wg.Wait()
			close(errorsCh)
		}()

		var allErrors []error
		for err := range errorsCh {
			allErrors = append(allErrors, err)
		}

		if !assertions.Len(allErrors, 0, "expecting no errors") {
			return
		}
	})

	// Otherwise the merge would report memory of indexing. It takes a second
	// collection because the first one leaves the batches in batchPool.
	runtime.GC()
	debug.FreeOSMemory()

	b.Run("Merge", func(b *testing.B) {
		b.StopTimer()

		assertions := assert.New(b)

		b.ResetTimer()
		b.ReportAllocs()
		b.StartTimer()
		defer watchMemory(b)()

		err := writer.Merge()
		if !assertions.Nil(err, "failed to merge") {
			return
		}

		b.StopTimer()
		segments, err := os.ReadDir(writer.Directory)
		if !assertions.NoError(err) || !assertions.Len(segments, 1) {
			return
		}
		info, err := os.Stat(path.Join(writer.Directory, segments[0].Name()))
		if !assertions.NoError(err) {
			return
		}
		b.ReportMetric(float64(info.Size())/(1<<30), "index-GB")
	})
}
