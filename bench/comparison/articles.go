// Package comparison makes every search engine do the same work: it indexes the
// same articles and answers the same queries. Each engine is in a module of its
// own, next to this one, so that none changes the dependencies of another.
package comparison

import (
	"errors"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"unicode"
	"unsafe"
)

const (
	// Count is how many articles are indexed
	Count = 100_000

	// BatchSize is how many articles every engine gets at a time
	BatchSize = 5_000

	// Filename is where the download program writes the articles: two lines for
	// each one, the title and the text
	Filename = "articles.txt"
)

type Article struct {
	Id      string
	Title   string
	Content string
}

// Articles returns the downloaded articles. They are mapped, not read, so that
// they do not count as memory of the engine: copy them before changing anything.
func Articles(tb testing.TB) (articles []Article) {
	file, err := os.Open("../comparison/" + Filename)
	if os.IsNotExist(err) {
		tb.Skip("there are no articles, get them with: cd bench/comparison && go run ./download")
	}
	if err != nil {
		tb.Fatalf("failed to open articles: %v", err)
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		tb.Fatalf("failed to get the size of the articles: %v", err)
	}
	data, err := syscall.Mmap(int(file.Fd()), 0, int(info.Size()), syscall.PROT_READ, syscall.MAP_SHARED|syscall.MAP_POPULATE)
	if err != nil {
		tb.Fatalf("failed to map articles: %v", err)
	}

	lines := strings.Split(unsafe.String(unsafe.SliceData(data), len(data)), "\n")
	for i := 0; i+1 < len(lines); i += 2 {
		articles = append(articles, Article{Id: strconv.Itoa(i / 2), Title: lines[i], Content: lines[i+1]})
	}
	return articles
}

// Queries returns count titles of two to five words, taken evenly from all the
// articles: what people type to search is mostly the name of something. Only
// the ones without digits or symbols, which mean something to some engines.
func Queries(articles []Article, count int) (queries []string) {
	var titles []string
	for _, article := range articles {
		words := strings.Fields(article.Title)
		if len(words) < 2 || len(words) > 5 || strings.ContainsFunc(article.Title, isSymbol) {
			continue
		}
		titles = append(titles, article.Title)
	}

	count = min(count, len(titles))
	for i := range count {
		queries = append(queries, titles[i*len(titles)/count])
	}
	return queries
}

func isSymbol(r rune) bool { return !unicode.IsLetter(r) && r != ' ' }

// Parallel gives the articles to index in batches, from as many goroutines as
// processors.
func Parallel(articles []Article, index func(batch []Article) (err error)) (err error) {
	batches := slices.Collect(slices.Chunk(articles, BatchSize))
	errs := make([]error, len(batches))

	var next atomic.Int64
	var workers sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		workers.Go(func() {
			for i := next.Add(1) - 1; i < int64(len(batches)); i = next.Add(1) - 1 {
				errs[i] = index(batches[i])
			}
		})
	}
	workers.Wait()
	return errors.Join(errs...)
}
