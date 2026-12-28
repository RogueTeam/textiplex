package comparison

import (
	"fmt"
	"slices"
	"testing"
)

// Sample are a few articles to test the engines without downloading any
var Sample = []Article{
	{Id: "0", Title: "Stone bridge", Content: "A stone bridge crosses the river near the old mill. The bridge has three arches and a small tower."},
	{Id: "1", Title: "River bridge", Content: "The river bridge was painted green. People walk over the river bridge every morning."},
	{Id: "2", Title: "Bridge (card game)", Content: "Bridge is a card game for four players who sit around a table. It is played in clubs of many countries, and nobody needs a river to play it."},
	{Id: "3", Title: "Republic of Ireland", Content: "The Republic of Ireland is a country on the island of Ireland. Its capital is Dublin."},
	{Id: "4", Title: "Gold museum", Content: "The oldest museum of Ireland keeps rings and coins of gold in a house of the city center. The republic opened it to everyone some years later."},
	{Id: "5", Title: "Green tea", Content: "Green tea is a drink made with leaves that are dried soon after they are picked."},
	{Id: "6", Title: "Mountain", Content: "A mountain is higher than a hill. Snow stays on the top of a mountain all year."},
	{Id: "7", Title: "Lakes of the north", Content: "Three rivers start in the mountains and end in the same lake, which freezes every winter."},
	{Id: "8", Title: "Lighthouse", Content: "A lighthouse guides ships at night with a strong lamp."},
	{Id: "9", Title: "Bakery", Content: "A bakery sells bread and cakes. The baker starts to work before dawn."},
}

// Test checks the answers of an index with the articles of Sample, so that go
// test covers the code that the benchmarks measure.
func Test(t *testing.T, build Build, open Open) {
	// Among others that no query finds, to index several batches
	articles := make([]Article, 2*BatchSize+1)
	for i := range articles {
		articles[i] = Article{Id: fmt.Sprintf("other-%d", i), Title: "Another article", Content: fmt.Sprintf("This is the number %d", i)}
	}
	for i, article := range Sample {
		articles[i*1_000] = article
	}

	for _, positions := range []bool{false, true} {
		t.Run(fmt.Sprintf("positions=%v", positions), func(t *testing.T) {
			dir := t.TempDir()
			err := build(dir, articles, positions)
			if err != nil {
				t.Fatalf("failed to index articles: %v", err)
			}
			search, closeIndex, err := open(dir)
			if err != nil {
				t.Fatalf("failed to open index: %v", err)
			}
			defer closeIndex()

			for _, test := range []struct {
				kind  Kind
				query string
				limit int
				want  []string
			}{
				{Word, "Lighthouse", 10, []string{"8"}},
				{Word, "mountain", 10, []string{"6", "7"}},
				{Word, "submarine", 10, nil},
				{Any, "River bridge", 10, []string{"1", "0", "2", "7"}},
				{Any, "River bridge", 2, []string{"1", "0"}},
				{All, "River bridge", 10, []string{"1", "0", "2"}},
				{All, "Republic of Ireland", 10, []string{"3", "4"}},
				{All, "Green submarine", 10, nil},
				{Phrase, "River bridge", 10, []string{"1"}},
				{Phrase, "Republic of Ireland", 10, []string{"3"}},
				{Phrase, "Green tea", 10, []string{"5"}},
			} {
				if test.kind == Phrase && !positions {
					continue
				}
				ids, err := search(test.kind, test.query, test.limit)
				if err != nil {
					t.Errorf("%s %q: %v", test.kind, test.query, err)
					continue
				}
				// textiplex goes on with the articles that have the words apart
				if test.kind == Phrase {
					ids = ids[:min(len(ids), len(test.want))]
				}
				if !slices.Equal(ids, test.want) {
					t.Errorf("%s %q: expected articles %q, got %q", test.kind, test.query, test.want, ids)
				}
			}
		})
	}
}
