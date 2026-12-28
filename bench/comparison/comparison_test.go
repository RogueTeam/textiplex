package comparison

import (
	"flag"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// writeArticles puts articles where Articles looks for them
func writeArticles(t *testing.T, text string) {
	dir := t.TempDir()
	for _, name := range []string{"comparison", "engine"} {
		err := os.Mkdir(filepath.Join(dir, name), 0o755)
		if err != nil {
			t.Fatal(err)
		}
	}
	err := os.WriteFile(filepath.Join(dir, "comparison", Filename), []byte(text), 0o644)
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Join(dir, "engine"))
}

func TestArticles(t *testing.T) {
	writeArticles(t, "Teapot\nA pot to make tea.\nCoffee mill\nIt grinds beans.\nOne two three four five six\nToo long.\n"+
		"Sugar bowl 2\nOnly letters.\nMilk jug\nIt has milk.\n")

	articles := Articles(t)
	if len(articles) != 5 {
		t.Fatalf("expected 5 articles, got %d", len(articles))
	}
	if want := (Article{Id: "1", Title: "Coffee mill", Content: "It grinds beans."}); articles[1] != want {
		t.Errorf("expected %+v, got %+v", want, articles[1])
	}

	for count, want := range map[int][]string{
		1: {"Coffee mill"},
		2: {"Coffee mill", "Milk jug"},
		9: {"Coffee mill", "Milk jug"},
	} {
		got := Queries(articles, count)
		if !slices.Equal(got, want) {
			t.Errorf("%d queries: expected %q, got %q", count, want, got)
		}
	}
}

func TestMeasures(t *testing.T) {
	const size = 64 << 20
	memoryBefore, cpuBefore := anonymousMemory(), cpuTime()
	stop, peak := make(chan struct{}), make(chan int64)
	go watchMemory(stop, peak)

	data := make([]byte, size)
	start := time.Now()
	for cpuTime()-cpuBefore < 20*time.Millisecond {
		if time.Since(start) > 10*time.Second {
			t.Fatal("the CPU time does not advance")
		}
		for i := range data {
			data[i]++
		}
	}
	close(stop)

	if grown := <-peak - memoryBefore; grown < size*9/10 || grown > size*4 { // The race detector needs more
		t.Errorf("expected the memory to grow %d bytes, got %d", size, grown)
	}
	if spent, limit := cpuTime()-cpuBefore, time.Since(start)*time.Duration(runtime.NumCPU()); spent > limit {
		t.Errorf("expected less than %v of CPU, got %v", limit, spent)
	}

	dir := t.TempDir()
	err := os.Mkdir(filepath.Join(dir, "segments"), 0o755)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"meta", "segments/1"} {
		err = os.WriteFile(filepath.Join(dir, name), data[:1_000], 0o644)
		if err != nil {
			t.Fatal(err)
		}
	}
	got, err := directorySize(dir)
	if err != nil || got != 2_000 {
		t.Errorf("expected a directory of 2000 bytes, got %d, %v", got, err)
	}
}

// TestBenchmarks checks what the benchmarks ask from an engine
func TestBenchmarks(t *testing.T) {
	writeArticles(t, "Coffee mill\nA coffee mill grinds beans.\nMilk jug\nA jug for the milk of the coffee.\n")
	benchtime := flag.Lookup("test.benchtime").Value.String()
	flag.Set("test.benchtime", "1x")
	defer flag.Set("test.benchtime", benchtime)

	var builds []bool
	var indexed []Article
	build := func(dir string, articles []Article, positions bool) (err error) {
		builds, indexed = append(builds, positions), nil
		return Parallel(articles, func(batch []Article) (err error) {
			indexed = append(indexed, batch...)
			return os.WriteFile(filepath.Join(dir, "index"), make([]byte, 1_000), 0o644)
		})
	}
	searches := map[Kind]map[string]int{Word: {}, Any: {}, All: {}, Phrase: {}}
	open := func(dir string) (search Search, closeIndex func() error, err error) {
		search = func(kind Kind, query string, limit int) (ids []string, err error) {
			searches[kind][query]++
			for _, article := range indexed {
				if len(ids) < limit && strings.Contains(article.Content, query) {
					ids = append(ids, article.Id)
				}
			}
			return ids, nil
		}
		return search, func() error { return nil }, nil
	}

	testing.Benchmark(func(b *testing.B) {
		BenchmarkIndex(b, build)
		if b.Failed() {
			t.Error("failed to measure the index")
		}
	})
	if want := []bool{false, true}; !slices.Equal(builds, want) {
		t.Errorf("expected indexes with positions %v, got %v", want, builds)
	}

	testing.Benchmark(func(b *testing.B) {
		BenchmarkSearch(b, build, open)
		if b.Failed() {
			t.Error("failed to measure the searches")
		}
	})
	for kind, got := range searches {
		want := []string{"Coffee mill", "Milk jug"}
		if kind == Word {
			want = []string{"jug", "mill"}
		}
		queries := make([]string, 0, len(got))
		for query, times := range got {
			queries = append(queries, query)
			if times != 2 { // One of them is measured
				t.Errorf("%s %q: expected 2 searches, got %d", kind, query, times)
			}
		}
		slices.Sort(queries)
		if !slices.Equal(queries, want) {
			t.Errorf("%s: expected queries %q, got %q", kind, want, queries)
		}
	}
}
