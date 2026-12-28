// Package docs_test keeps the documentation true: its links resolve, its
// examples are the code of this directory, and the results in its tables come
// from running the library.
//
//	go test ./docs           checks all of it
//	go test ./docs -update   rewrites what is generated, after changing a page
//
// docs/maintainers/writing-docs.html explains how pages are written.
package docs_test

import (
	"bytes"
	"cmp"
	"encoding/json"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"html"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/RogueTeam/textiplex/v2"
	"github.com/RogueTeam/textiplex/v2/tokenizer"
	"github.com/RogueTeam/textiplex/v2/tokenizer/en"
	"github.com/RogueTeam/textiplex/v2/tokenizer/es"
	"github.com/RogueTeam/textiplex/v2/tokenizer/keyword"
	"github.com/zeebo/xxh3"
)

var update = flag.Bool("update", false, "rewrite the generated parts of the documentation")

type Section struct {
	ID, Heading string
	// Terms of the A-Z index, from the data-index attribute of the heading
	Terms []string
	Text  string
}

type Page struct {
	Path, Title, Head, Description string
	// The first section is what comes before any heading
	Sections []Section
	IDs      map[string]bool
	Links    []string
}

// Group is an entry of assets/nav.js
type Group struct {
	Title string
	Pages [][2]string // path and title
}

// Elements that do not separate words
var inline = map[string]bool{"a": true, "abbr": true, "b": true, "code": true, "em": true, "i": true, "kbd": true, "mark": true, "ruby": true, "span": true, "strong": true, "sub": true, "sup": true, "var": true}

func parsePage(name string, source []byte) (page *Page, err error) {
	page = &Page{Path: name, Sections: make([]Section, 1), IDs: make(map[string]bool)}
	decoder := xml.NewDecoder(bytes.NewReader(source))
	decoder.Entity = xml.HTMLEntity

	var text, heading strings.Builder
	var inMain, inHeading, inTitle bool
	var svg int
	flush := func() {
		page.Sections[len(page.Sections)-1].Text = strings.Join(strings.Fields(text.String()), " ")
		text.Reset()
	}
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			line, _ := decoder.InputPos()
			return nil, fmt.Errorf("%s:%d: %w", name, line, err)
		}
		switch token := token.(type) {
		case xml.StartElement:
			attributes := make(map[string]string)
			for _, attribute := range token.Attr {
				attributes[attribute.Name.Local] = attribute.Value
			}
			if id, found := attributes["id"]; found {
				if page.IDs[id] {
					return nil, fmt.Errorf("%s: id %q is repeated", name, id)
				}
				page.IDs[id] = true
			}
			for _, attribute := range []string{"href", "src"} {
				if link, found := attributes[attribute]; found {
					if strings.HasPrefix(link, "http") && token.Name.Local != "a" {
						return nil, fmt.Errorf("%s: loads %s: the documentation has to work offline", name, link)
					}
					page.Links = append(page.Links, link)
				}
			}
			switch token.Name.Local {
			case "main":
				inMain = true
			case "title":
				inTitle = svg == 0
			case "svg":
				svg++
			case "meta":
				if attributes["name"] == "description" {
					page.Description = attributes["content"]
				}
			case "h1", "h2", "h3":
				inHeading = true
				heading.Reset()
				if token.Name.Local == "h1" {
					if page.Title != "" {
						return nil, fmt.Errorf("%s: more than one h1", name)
					}
				} else {
					if attributes["id"] == "" {
						return nil, fmt.Errorf("%s: a heading has no id after %q", name, page.Sections[len(page.Sections)-1].Heading)
					}
					flush()
					page.Sections = append(page.Sections, Section{ID: attributes["id"]})
				}
				for term := range strings.SplitSeq(attributes["data-index"], ";") {
					if term = strings.TrimSpace(term); term != "" {
						section := &page.Sections[len(page.Sections)-1]
						section.Terms = append(section.Terms, term)
					}
				}
			}
		case xml.EndElement:
			switch token.Name.Local {
			case "main":
				inMain = false
			case "title":
				inTitle = false
			case "svg":
				svg--
			case "h1", "h2", "h3":
				inHeading = false
				page.Sections[len(page.Sections)-1].Heading = strings.Join(strings.Fields(heading.String()), " ")
				if token.Name.Local == "h1" {
					page.Title = page.Sections[0].Heading
				}
			}
			if !inline[token.Name.Local] {
				text.WriteByte(' ')
			}
		case xml.CharData:
			switch {
			case inHeading:
				heading.Write(token)
			case inTitle:
				page.Head += string(token)
			case inMain && svg == 0:
				text.Write(token)
			}
		}
	}
	flush()
	if page.Title == "" {
		return nil, fmt.Errorf("%s: no h1", name)
	}
	return page, nil
}

// packages of the library that docs/reference documents, by the page of each
var packages = map[string]string{
	"textiplex": "textiplex", "fields": "fields", "storage": "storage", "query": "query", "dorks": "dorks", "tokenizer": "tokenizer",
	"tokenizer/en": "tokenizer", "tokenizer/es": "tokenizer", "tokenizer/keyword": "tokenizer", "tokenizer/integer": "tokenizer", "tokenizer/unsigned": "tokenizer",
	"tokenizer/floating": "tokenizer", "tokenizer/date": "tokenizer", "tokenizer/duration": "tokenizer",
	"levenshtein": "other", "numeric": "other", "pool": "other", "fastlog": "other", "pointers": "other",
}

// declarations adds to code what the pages can include, by name:
//
//   - from this directory: "name", a type, a variable or the body of the function
//     Example_name; "func:name", a complete function; and a complete file by its
//     path. outputs has what each example prints
//   - from the library: "package.Name" and "package.Type.Method", the comment and
//     the declaration, without the body of the functions
func declarations(files []string, library string, code, outputs map[string]string) (err error) {
	for _, name := range files {
		source, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		if library != "" && (strings.HasSuffix(name, "_test.go") || bytes.HasPrefix(source, []byte("//go:build simd"))) {
			continue
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, name, source, parser.ParseComments)
		if err != nil {
			return err
		}
		cut := func(from, to token.Pos) string {
			return string(source[fset.Position(from).Offset:fset.Position(to).Offset])
		}
		prefix := ""
		if library != "" {
			prefix = path.Base(library) + "."
		} else {
			code[name] = cut(file.Package, file.FileEnd)
		}
		for _, decl := range file.Decls {
			from := decl.Pos()
			switch decl := decl.(type) {
			case *ast.GenDecl:
				if decl.Doc != nil {
					from = decl.Doc.Pos()
				}
				for _, spec := range decl.Specs {
					switch spec := spec.(type) {
					case *ast.TypeSpec:
						code[prefix+spec.Name.Name] = cut(from, decl.End())
					case *ast.ValueSpec:
						for _, name := range spec.Names {
							code[prefix+name.Name] = cut(from, decl.End())
						}
					}
				}
			case *ast.FuncDecl:
				if decl.Doc != nil {
					from = decl.Doc.Pos()
				}
				name := decl.Name.Name
				if library != "" {
					if decl.Recv != nil {
						receiver := decl.Recv.List[0].Type
						if pointer, isPointer := receiver.(*ast.StarExpr); isPointer {
							receiver = pointer.X
						}
						name = cut(receiver.Pos(), receiver.End()) + "." + name
						name, _, _ = strings.Cut(strings.Replace(name, "[T]", "", 1), "[")
					}
					code[prefix+name] = cut(from, decl.Body.Lbrace)
					continue
				}
				example, isExample := strings.CutPrefix(name, "Example_")
				if !isExample {
					code["func:"+name] = cut(from, decl.End())
					continue
				}
				body, output, _ := strings.Cut(cut(decl.Body.Lbrace+1, decl.Body.Rbrace), "\n\t// Output:")
				if _, shown, found := strings.Cut(body, "\t// START\n"); found {
					body, _, _ = strings.Cut(shown, "\t// END\n")
				}
				code[example] = strings.ReplaceAll("\n"+strings.Trim(body, "\n"), "\n\t", "\n")
				outputs[example] = strings.ReplaceAll(strings.ReplaceAll(strings.Trim(output, "\n"), "\t// ", ""), "\t//", "")
			}
		}
	}
	return nil
}

// escape leaves quotes alone, unlike html.EscapeString: pages are read as source
var escape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace

var (
	includePattern = regexp.MustCompile(`(?s)<pre data-(example|output)="([^"]+)">.*?</pre>`)
	tablePattern   = regexp.MustCompile(`(?s)<table class="(queries|tokens)"([^>]*)>.*?</table>`)
	rowPattern     = regexp.MustCompile(`(?m)^<tr><td><code>(.*?)</code></td>(.*)<td class="result">.*</td></tr>$`)
	optionPattern  = regexp.MustCompile(`data-(\w+)="([^"]*)"`)
	tokenizersDocs = map[string]tokenizer.Tokenizer{"en": en.Tokenizer, "en-stop": en.TokenizerWithoutStopwords, "es": es.Tokenizer, "es-stop": es.TokenizerWithoutStopwords, "keyword": keyword.Tokenizer}
)

// fill replaces the generated parts of a page: the code of the examples, and the
// last cell of the rows of the tables that show queries or tokens.
func fill(source string, code, outputs map[string]string) (filled string, err error) {
	filled = includePattern.ReplaceAllStringFunc(source, func(block string) string {
		match := includePattern.FindStringSubmatch(block)
		from := code
		if match[1] == "output" {
			from = outputs
		}
		text, found := from[match[2]]
		if !found {
			err = fmt.Errorf("there is no %s %q", match[1], match[2])
		}
		return fmt.Sprintf(`<pre data-%s="%s">%s</pre>`, match[1], match[2], escape(strings.TrimSpace(text)))
	})
	if err != nil {
		return "", err
	}

	reader := openLibrary()
	defer reader.Close()
	filled = tablePattern.ReplaceAllStringFunc(filled, func(table string) string {
		match := tablePattern.FindStringSubmatch(table)
		options := make(map[string]string)
		for _, option := range optionPattern.FindAllStringSubmatch(match[2], -1) {
			options[option[1]] = option[2]
		}
		return rowPattern.ReplaceAllStringFunc(table, func(row string) string {
			match2 := rowPattern.FindStringSubmatch(row)
			input := html.UnescapeString(match2[1])
			var results []string
			if match[1] == "tokens" {
				for token := range tokenizersDocs[options["tokenizer"]]([]byte(input)) {
					results = append(results, "<code>"+escape(string(token.Value))+"</code>")
				}
			} else {
				sort := textiplex.SortFieldBM25
				if field := options["sort"]; field != "" {
					sort = textiplex.SortField(xxh3.HashString(field))
				}
				reader.Searcher.LevenshteinMaxK, _ = strconv.Atoi(options["fuzzy"])
				ids, queryErr := reader.QueryString(0, sort, options["reverse"] != "", input)
				if queryErr != nil {
					results = append(results, "<em>error</em>")
				} else {
					for id := range ids {
						results = append(results, books[id].Name)
					}
				}
			}
			if len(results) == 0 {
				results = append(results, "<em>nothing</em>")
			}
			return fmt.Sprintf(`<tr><td><code>%s</code></td>%s<td class="result">%s</td></tr>`, match2[1], match2[2], strings.Join(results, " "))
		})
	})
	return filled, nil
}

// between replaces what source has between the comments of a generated part.
func between(source, name, content string) (replaced string, err error) {
	before, rest, found := strings.Cut(source, "<!-- "+name+" -->\n")
	_, after, found2 := strings.Cut(rest, "<!-- end of "+name+" -->")
	if !found || !found2 {
		return "", fmt.Errorf("the comments around %q are missing", name)
	}
	return before + "<!-- " + name + " -->\n" + content + "<!-- end of " + name + " -->" + after, nil
}

func TestDocs(t *testing.T) {
	code, outputs := make(map[string]string), make(map[string]string)
	files, err := filepath.Glob("*_test.go")
	if err == nil {
		err = declarations(append(files, "quickstart/main.go"), "", code, outputs)
	}
	for library := range packages {
		if err == nil {
			files, err = filepath.Glob(filepath.Join("..", strings.TrimPrefix(library, "textiplex"), "*.go"))
		}
		if err == nil {
			err = declarations(files, library, code, outputs)
		}
	}
	if err != nil {
		t.Fatal(err)
	}

	var groups []Group
	navSource, err := os.ReadFile("assets/nav.js")
	if err != nil {
		t.Fatal(err)
	}
	list := navSource[bytes.Index(navSource, []byte("docsNav = "))+len("docsNav = "):]
	if err = json.NewDecoder(bytes.NewReader(list)).Decode(&groups); err != nil {
		t.Fatalf("assets/nav.js: %v", err)
	}

	contents := make(map[string]string)
	pages := make(map[string]*Page)
	err = filepath.WalkDir(".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || filepath.Ext(name) != ".html" {
			return err
		}
		source, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		filled, err := fill(string(source), code, outputs)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			return nil
		}
		contents[name] = filled
		page, err := parsePage(name, []byte(filled))
		if err != nil {
			t.Error(err)
			return nil
		}
		pages[name] = page
		return nil
	})
	if err != nil || t.Failed() {
		t.Fatal(err)
	}

	// Every page is in the navigation once, under its own title
	order := []*Page{pages["index.html"], pages["a-z.html"]}
	var homeMap strings.Builder
	for _, group := range groups {
		fmt.Fprintf(&homeMap, "<section>\n<h3 id=\"map-%s\">%s</h3>\n<ul>\n", strings.ToLower(strings.ReplaceAll(group.Title, " ", "-")), escape(group.Title))
		for _, entry := range group.Pages {
			page, found := pages[entry[0]]
			if !found {
				t.Errorf("assets/nav.js lists %s, which does not exist", entry[0])
				continue
			}
			if slices.Contains(order, page) {
				t.Errorf("assets/nav.js lists %s twice", entry[0])
			}
			if page.Title != entry[1] {
				t.Errorf("assets/nav.js calls %s %q and its h1 is %q", entry[0], entry[1], page.Title)
			}
			order = append(order, page)
			fmt.Fprintf(&homeMap, "<li><a href=\"%s\">%s</a> %s</li>\n", entry[0], escape(page.Title), escape(page.Description))
		}
		homeMap.WriteString("</ul>\n</section>\n")
	}
	descriptions := make(map[string]string)
	for _, name := range slices.Sorted(maps.Keys(pages)) {
		page := pages[name]
		if !slices.Contains(order, page) {
			t.Errorf("%s is not in assets/nav.js", name)
		}
		if want := page.Title + " - textiplex"; page.Head != want && name != "index.html" {
			t.Errorf("%s: its title is %q, want %q", name, page.Head, want)
		}
		if other, repeated := descriptions[page.Description]; repeated || page.Description == "" {
			t.Errorf("%s: its description is empty or the one of %s", name, other)
		}
		descriptions[page.Description] = name
	}
	if t.Failed() {
		return
	}

	// The A-Z index
	type place struct{ page, link string }
	places := make(map[string][]place)
	for _, page := range order {
		for _, section := range page.Sections {
			link := page.Path
			if section.ID != "" {
				link += "#" + section.ID
			}
			for _, term := range section.Terms {
				places[term] = append(places[term], place{page.Title, link})
			}
		}
	}
	var index strings.Builder
	var group string
	letters := func(term string) string { return strings.ToLower(strings.TrimLeft(term, ` +-;:~|&!"@.<>=/_`)) }
	terms := slices.SortedFunc(maps.Keys(places), func(a, b string) int {
		return cmp.Or(strings.Compare(letters(a), letters(b)), strings.Compare(a, b))
	})
	for _, term := range terms {
		first := "Signs and numbers"
		if key := letters(term); key != "" && key[0] >= 'a' {
			first = strings.ToUpper(key[:1])
		}
		if first != group {
			if group != "" {
				index.WriteString("</ul>\n</section>\n")
			}
			group = first
			fmt.Fprintf(&index, "<section>\n<h2 id=\"%s\">%s</h2>\n<ul>\n", strings.ReplaceAll(strings.ToLower(first), " ", "-"), first)
		}
		fmt.Fprintf(&index, "<li>%s", escape(term))
		for _, place := range places[term] {
			fmt.Fprintf(&index, ", <a href=\"%s\">%s</a>", place.link, escape(place.page))
		}
		index.WriteString("</li>\n")
	}
	index.WriteString("</ul>\n</section>\n")

	for name, content := range map[string]string{"index.html": homeMap.String(), "a-z.html": index.String()} {
		if contents[name], err = between(contents[name], "generated by go test ./docs -update", content); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if pages[name], err = parsePage(name, []byte(contents[name])); err != nil {
			t.Fatal(err)
		}
	}

	// The index of the search box
	var search strings.Builder
	search.WriteString("// Generated by go test ./docs -update: path, id, page, heading, text and terms of every section\nwindow.docsSearch = [\n")
	for _, page := range order[2:] {
		for _, section := range page.Sections {
			line, err := json.Marshal([]string{page.Path, section.ID, page.Title, section.Heading, section.Text, strings.Join(section.Terms, ", ")})
			if err != nil {
				t.Fatal(err)
			}
			search.Write(line)
			search.WriteString(",\n")
		}
	}
	search.WriteString("];\n")
	contents["assets/search.js"] = search.String()

	for _, name := range slices.Sorted(maps.Keys(contents)) {
		current, _ := os.ReadFile(name)
		if string(current) == contents[name] {
			continue
		}
		if !*update {
			t.Errorf("%s is out of date: run go test ./docs -update", name)
		} else if err = os.WriteFile(name, []byte(contents[name]), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Links, once every page is final
	for _, name := range slices.Sorted(maps.Keys(pages)) {
		for _, link := range pages[name].Links {
			if strings.HasPrefix(link, "http") || strings.HasPrefix(link, "mailto:") {
				continue
			}
			target, fragment, _ := strings.Cut(link, "#")
			if target == "" {
				target = name
			} else {
				target = path.Join(path.Dir(name), target)
			}
			if page, found := pages[target]; found {
				if fragment != "" && !page.IDs[fragment] {
					t.Errorf("%s links to %s, and %s has no such id", name, link, target)
				}
			} else if _, err := os.Stat(target); err != nil {
				t.Errorf("%s links to %s, which does not exist", name, link)
			}
		}
	}
}

// Whatever the library exports is in the reference.
func TestReference(t *testing.T) {
	for library, name := range packages {
		code := make(map[string]string)
		files, err := filepath.Glob(filepath.Join("..", strings.TrimPrefix(library, "textiplex"), "*.go"))
		if err == nil {
			err = declarations(files, library, code, nil)
		}
		if err != nil {
			t.Fatal(err)
		}
		page, err := os.ReadFile("reference/" + name + ".html")
		if err != nil {
			t.Fatal(err)
		}
		for _, symbol := range slices.Sorted(maps.Keys(code)) {
			parts := strings.Split(symbol, ".")[1:]
			exported := !slices.ContainsFunc(parts, func(part string) bool { return !ast.IsExported(part) })
			if exported && !strings.Contains(string(page), parts[len(parts)-1]) {
				t.Errorf("reference/%s.html does not have %s", name, symbol)
			}
		}
	}
}

// The first program of the documentation, run as its page says.
func TestQuickstart(t *testing.T) {
	output, err := exec.Command("go", "run", "./quickstart").CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, output)
	}
	page, err := os.ReadFile("start/first-index.html")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(page), escape(strings.TrimSpace(string(output)))) {
		t.Errorf("start/first-index.html does not show what the program prints:\n%s", output)
	}
}
