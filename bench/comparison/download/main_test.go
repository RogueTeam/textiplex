package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestDownload(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			// The last copy is still being made
			w.Write([]byte(`<a href="../">../</a>
<a href="20261213/">20261213/</a>     13-Dec-2026 12:51    -
<a href="20261220/">20261220/</a>     20-Dec-2026 11:59    -
<a href="20261227/">20261227/</a>     27-Dec-2026 12:41    -`))
		case "/20261220/index_name=simplewiki_content/simplewiki_content-20261220-00000.json.bz2":
			http.ServeFile(w, r, "testdata/simplewiki_content.json.bz2")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	// The file has three articles with text, and one without it
	target := filepath.Join(t.TempDir(), "articles.txt")
	err := download(server.URL+"/", target, 2)
	if err != nil {
		t.Fatalf("failed to download: %v", err)
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("failed to read articles: %v", err)
	}
	const want = "Teapot\nA teapot is a pot to make tea. It has a handle and a spout.\n" +
		"Coffee mill\nA coffee mill grinds the beans — \"as fine as you like\" — by hand.\n"
	if string(got) != want {
		t.Errorf("expected:\n%s\ngot:\n%s", want, got)
	}

	// Nothing is left behind when it fails
	target = filepath.Join(t.TempDir(), "articles.txt")
	err = download(server.URL+"/", target, 4)
	if err == nil {
		t.Error("expected an error with fewer articles than asked for")
	}
	err = download(server.URL+"/nothing/", target, 1)
	if err == nil {
		t.Error("expected an error without copies")
	}
	files, err := os.ReadDir(filepath.Dir(target))
	if err != nil || len(files) != 0 {
		t.Errorf("expected no files, got %v, %v", files, err)
	}
}
