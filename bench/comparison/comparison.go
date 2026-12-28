package comparison

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Kind is what a query asks for
type Kind string

const (
	Word   Kind = "word"   // The only word of the query
	Any    Kind = "any"    // Any of the words, the more the better
	All    Kind = "all"    // All of the words
	Phrase Kind = "phrase" // The words together and in order
)

// Build writes the index of articles into dir, an empty directory. The index is
// complete and in its files when it returns. Only an index with positions has
// to answer phrases.
type Build func(dir string, articles []Article, positions bool) (err error)

// Open opens the index of dir. The function search returns the ids of the best
// articles for query, limit at most, best first.
type Open func(dir string) (search Search, closeIndex func() error, err error)

type Search func(kind Kind, query string, limit int) (ids []string, err error)

// BenchmarkIndex measures build with all the articles: time, CPU time of all
// the threads, peak memory and size of the index.
func BenchmarkIndex(b *testing.B, build Build) {
	articles := Articles(b)
	var textSize int64
	for _, article := range articles {
		textSize += int64(len(article.Title) + len(article.Content))
	}

	for _, positions := range []bool{false, true} {
		name := "terms"
		if positions {
			name = "positions"
		}
		b.Run(name, func(b *testing.B) {
			b.SetBytes(textSize)
			b.ReportAllocs()

			var cpu time.Duration
			var memory, size int64
			for b.Loop() {
				b.StopTimer()
				dir := b.TempDir()
				debug.FreeOSMemory()
				memoryBefore, cpuBefore := anonymousMemory(), cpuTime()
				stop, peak := make(chan struct{}), make(chan int64)
				go watchMemory(stop, peak)
				b.StartTimer()

				err := build(dir, articles, positions)

				b.StopTimer()
				cpu += cpuTime() - cpuBefore
				close(stop)
				memory = max(memory, <-peak-memoryBefore)
				if err != nil {
					b.Fatalf("failed to index articles: %v", err)
				}
				size, err = directorySize(dir)
				if err != nil {
					b.Fatalf("failed to get the size of the index: %v", err)
				}
				os.RemoveAll(dir)
				b.StartTimer()
			}

			b.ReportMetric(cpu.Seconds()/float64(b.N), "cpu-s/op")
			b.ReportMetric(float64(memory)/1e6, "peak-MB")
			b.ReportMetric(float64(size)/1e6, "index-MB")
		})
	}
}

// BenchmarkSearch measures the 10 best articles of 1,000 queries of each kind,
// one after another.
func BenchmarkSearch(b *testing.B, build Build, open Open) {
	articles := Articles(b)
	titles := Queries(articles, 1_000)

	dir := b.TempDir()
	err := build(dir, articles, true)
	if err != nil {
		b.Fatalf("failed to index articles: %v", err)
	}
	search, closeIndex, err := open(dir)
	if err != nil {
		b.Fatalf("failed to open index: %v", err)
	}
	defer closeIndex()
	debug.FreeOSMemory()

	for _, kind := range []Kind{Word, Any, All, Phrase} {
		b.Run(string(kind), func(b *testing.B) {
			queries := slices.Clone(titles)
			if kind == Word {
				for i, title := range titles {
					queries[i] = title[strings.LastIndexByte(title, ' ')+1:]
				}
			}

			// Once without measuring, to have the index in memory
			var found int
			for _, query := range queries {
				ids, err := search(kind, query, 10)
				if err != nil {
					b.Fatalf("failed to search %q: %v", query, err)
				}
				found += len(ids)
			}

			b.ReportAllocs()
			for b.Loop() {
				for _, query := range queries {
					_, err := search(kind, query, 10)
					if err != nil {
						b.Fatalf("failed to search %q: %v", query, err)
					}
				}
			}

			b.ReportMetric(b.Elapsed().Seconds()*1e6/float64(b.N*len(queries)), "µs/query")
			b.ReportMetric(float64(found)/float64(len(queries)), "found/query")
		})
	}
}

// watchMemory sends to peak the most memory that the process has had when stop
// is closed.
func watchMemory(stop chan struct{}, peak chan int64) {
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()

	var highest int64
	for {
		select {
		case <-ticker.C:
			highest = max(highest, anonymousMemory())
		case <-stop:
			peak <- max(highest, anonymousMemory())
			return
		}
	}
}

// anonymousMemory is the memory in use of this process that is not in any file,
// in bytes: the kernel can drop the pages of files when others need the memory.
func anonymousMemory() (size int64) {
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0
	}
	_, value, _ := strings.Cut(string(status), "RssAnon:")
	fmt.Sscan(value, &size)
	return size * 1024
}

// cpuTime is the time that all the threads of this process have been running
func cpuTime() (total time.Duration) {
	var usage syscall.Rusage
	syscall.Getrusage(syscall.RUSAGE_SELF, &usage)
	return time.Duration(usage.Utime.Nano() + usage.Stime.Nano())
}

func directorySize(dir string) (size int64, err error) {
	err = filepath.WalkDir(dir, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		size += info.Size()
		return nil
	})
	return size, err
}
