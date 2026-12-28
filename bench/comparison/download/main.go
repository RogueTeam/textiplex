// Downloads the articles of the comparison to articles.txt: the title and the
// text of the first ones of the Simple English Wikipedia. Run it in the
// directory of the comparison:
//
//	go run ./download
//
// They come from the copy that Wikipedia publishes of its own search index, so
// they are the plain text that its search box looks into. Their license is
// CC BY-SA 4.0, and nothing of them is in this repository.
package main

import (
	"bufio"
	"compress/bzip2"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"

	"comparison"
)

const (
	source = "https://dumps.wikimedia.org/other/cirrus_search_index/"
	index  = "simplewiki_content"
)

func main() {
	err := download(source, comparison.Filename, comparison.Count)
	if err != nil {
		log.Fatal(err)
	}
}

// download writes to target the first count articles of the last copy in source.
func download(source, target string, count int) (err error) {
	copies, err := get(source)
	if err != nil {
		return fmt.Errorf("failed to list the copies: %w", err)
	}
	defer copies.Close()
	page, err := io.ReadAll(copies)
	if err != nil {
		return fmt.Errorf("failed to list the copies: %w", err)
	}

	// There is one for each week, in a directory named after its date. The last
	// one may not have this index yet.
	dates := regexp.MustCompile(`\b\d{8}\b`).FindAllString(string(page), -1)
	slices.Sort(dates)
	dates = slices.Compact(dates)

	var dump io.ReadCloser
	var url string
	err = fmt.Errorf("there are none in %s", source)
	for _, date := range slices.Backward(dates) {
		url = fmt.Sprintf("%s%s/index_name=%s/%s-%s-00000.json.bz2", source, date, index, index, date)
		dump, err = get(url)
		if err == nil {
			break
		}
	}
	if err != nil {
		return fmt.Errorf("failed to open a copy: %w", err)
	}
	defer dump.Close()
	log.Printf("downloading %d articles of %s", count, url)

	// With another name until it is complete
	file, err := os.Create(target + ".tmp")
	if err != nil {
		return fmt.Errorf("failed to create file: %w", err)
	}
	defer os.Remove(file.Name())
	defer file.Close()

	writer := bufio.NewWriter(file)
	decoder := json.NewDecoder(bzip2.NewReader(bufio.NewReader(dump)))
	oneLine := strings.NewReplacer("\n", " ", "\r", " ")
	for written := 0; written < count; {
		// Before each article goes the order to index it, which has no text
		var article struct {
			Title string `json:"title"`
			Text  string `json:"text"`
		}
		err = decoder.Decode(&article)
		if err != nil {
			return fmt.Errorf("failed to read article %d: %w", written+1, err)
		}
		if article.Text == "" {
			continue
		}

		_, err = fmt.Fprintf(writer, "%s\n%s\n", oneLine.Replace(article.Title), oneLine.Replace(article.Text))
		if err != nil {
			return fmt.Errorf("failed to write article: %w", err)
		}
		written++
		if written%10_000 == 0 {
			log.Printf("%d articles", written)
		}
	}

	err = writer.Flush()
	if err != nil {
		return fmt.Errorf("failed to write articles: %w", err)
	}
	err = os.Rename(file.Name(), target)
	if err != nil {
		return fmt.Errorf("failed to rename file: %w", err)
	}
	return nil
}

func get(url string) (body io.ReadCloser, err error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	// Wikimedia asks programs to say who they are
	req.Header.Set("User-Agent", "textiplex-comparison (https://github.com/RogueTeam/textiplex)")

	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, fmt.Errorf("%s: %s", url, res.Status)
	}
	return res.Body, nil
}
