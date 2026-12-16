package htmlgen

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"doc-html-translate/internal/epub"
	"doc-html-translate/internal/i18n"

	gohtml "golang.org/x/net/html"
)

var bmKeyVarRe = regexp.MustCompile(`var BM_KEY = "dht_bookmarks:" \+ ("[^"]*");`)

func scriptBookmarkKey(t *testing.T, page string) string {
	t.Helper()
	m := bmKeyVarRe.FindStringSubmatch(readFile(t, page))
	if m == nil {
		t.Fatalf("%s carries no bookmarks script", page)
	}
	return m[1]
}

// Golden FNV-1a 64 hashes shared with extension/test/bookmarks.test.mjs.
func TestBookmarkKeyGoldenValues(t *testing.T) {
	cases := []struct{ name, title, want string }{
		{"a.epub", "Title", "1eaeaf14054b3095"},
		{"book.epub", "War and Peace", "713f60cee68f705a"},
		{"1984.txt", "1984", "c68f35100f8ccb48"},
	}
	for _, c := range cases {
		if got := BookmarkKey(c.name, 100, c.title); got != c.want {
			t.Errorf("BookmarkKey(%q, 100, %q) = %s, want %s", c.name, c.title, got, c.want)
		}
	}
}

func TestBookmarkKeyDistinguishesBooksAndSurvivesTranslation(t *testing.T) {
	a := BookmarkKey("a.epub", 100, "Title")
	if a != BookmarkKey("a.epub", 100, "Title") {
		t.Error("BookmarkKey is not deterministic")
	}
	for _, other := range []string{
		BookmarkKey("b.epub", 100, "Title"),
		BookmarkKey("a.epub", 101, "Title"),
		BookmarkKey("a.epub", 100, "Other"),
		BookmarkKey("a.epub", 100, ""),
	} {
		if other == a {
			t.Errorf("distinct books share BookmarkKey %s", a)
		}
	}

	dir := t.TempDir()
	book := writeTextBook(t, dir, 3)
	book.BookmarkKey = BookmarkKey("book.epub", 1234, book.Title)
	if err := InjectNavBars(book, dir, "book.epub"); err != nil {
		t.Fatal(err)
	}
	book.Title = "Translated Title"
	if _, err := GenerateIndex(book, dir); err != nil {
		t.Fatal(err)
	}
	idxKey := scriptBookmarkKey(t, filepath.Join(dir, "index.html"))
	for _, ch := range []string{"ch_001.html", "ch_003.html"} {
		if got := scriptBookmarkKey(t, filepath.Join(dir, ch)); got != idxKey {
			t.Errorf("%s bookmark key %s, index key %s", ch, got, idxKey)
		}
	}
}

func TestBookmarksChromeMarkupScriptFreeAndExclusion(t *testing.T) {
	defer i18n.SetLanguage(i18n.Language())
	i18n.SetLanguage("en")

	navHTML := buildNavBarHTML(NavInfo{
		PrevHref:    "ch01.xhtml",
		NextHref:    "ch03.xhtml",
		IndexHref:   "../index.html",
		Current:     2,
		Total:       5,
		BookKey:     "pos-key",
		BookmarkKey: "bm-key",
		SelfHref:    "OEBPS/ch02.xhtml",
		PageHrefs:   []string{"OEBPS/ch01.xhtml", "OEBPS/ch02.xhtml", "OEBPS/ch03.xhtml"},
	})
	for _, want := range []string{
		`id="dht-bookmarks-button"`,
		`aria-controls="dht-bookmarks-panel"`,
		`aria-expanded="false"`,
		`id="dht-bookmarks-panel"`,
		`id="dht-bookmarks-add-form"`,
		`id="dht-bookmarks-input"`,
		`id="dht-bookmarks-add"`,
		`id="dht-bookmarks-empty"`,
		`No bookmarks in this book yet`,
		`id="dht-bookmarks-list"`,
		`id="dht-bookmarks-script"`,
		`"dht_bookmarks:" + "bm-key"`,
		`"OEBPS/ch02.xhtml"`,
	} {
		if !strings.Contains(navHTML, want) {
			t.Errorf("chapter navbar missing %q", want)
		}
	}

	// Bookmarks controls must sit inside IsReaderChrome AND inside .dht-js-only > template.
	doc, err := gohtml.Parse(strings.NewReader("<!DOCTYPE html><html><body>" + navHTML + "</body></html>"))
	if err != nil {
		t.Fatal(err)
	}
	foundBtn, foundPanel := false, false
	var walk func(*gohtml.Node, bool, bool)
	walk = func(n *gohtml.Node, inChrome, inTemplate bool) {
		if IsReaderChrome(n) {
			inChrome = true
		}
		if n.Type == gohtml.ElementNode && n.Data == "template" && n.Parent != nil && nodeHasClass(n.Parent, "dht-js-only") {
			inTemplate = true
		}
		if n.Type == gohtml.ElementNode {
			switch nodeAttr(n, "id") {
			case "dht-bookmarks-button":
				foundBtn = true
				if !inChrome || !inTemplate {
					t.Errorf("dht-bookmarks-button: inChrome=%v inTemplate=%v", inChrome, inTemplate)
				}
			case "dht-bookmarks-panel":
				foundPanel = true
				if !inChrome || !inTemplate {
					t.Errorf("dht-bookmarks-panel: inChrome=%v inTemplate=%v", inChrome, inTemplate)
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, inChrome, inTemplate)
		}
	}
	walk(doc, false, false)
	if !foundBtn || !foundPanel {
		t.Fatalf("missing bookmark controls in parsed DOM: btn=%v panel=%v", foundBtn, foundPanel)
	}

	// Search index must exclude bookmarks panel text.
	texts, _, _ := searchableNodes(doc)
	joined := strings.Join(texts, " ")
	if strings.Contains(joined, "No bookmarks in this book yet") || strings.Contains(joined, "Add bookmark") {
		t.Errorf("bookmarks panel leaked into searchableNodes: %q", joined)
	}
}

func TestBookmarksScriptEscapesAndSinglePageWiring(t *testing.T) {
	s := bookmarksScript(`k</script><img src=x>`, "a\u2028b.html", "../index.html", 1, 2, []string{"a</script>.html"})
	if strings.Contains(s, "</script><img") || strings.Contains(s, "a</script>") {
		t.Error("bookmarksScript allowed a value to break out of </script>")
	}

	dir := t.TempDir()
	book := writeTextBook(t, dir, 2)
	book.BookmarkKey = BookmarkKey("single.epub", 512, book.Title)
	out, err := GenerateSinglePage(book, dir, "single.epub")
	if err != nil {
		t.Fatal(err)
	}
	page := readFile(t, out)
	for _, want := range []string{`id="dht-bookmarks-css"`, `id="dht-bookmarks-button"`, `id="dht-bookmarks-script"`, book.BookmarkKey} {
		if !strings.Contains(page, want) {
			t.Errorf("single-page output missing %q", want)
		}
	}
	// Verify chromeIDs protects bookmark IDs on single-page merge.
	dir2 := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir2, "ch1.html"), []byte(`<!DOCTYPE html><html><body><p id="dht-bookmarks-panel">Book content</p></body></html>`), 0o644); err != nil {
		t.Fatal(err)
	}
	b2 := &epub.Book{
		Title:    "Collision",
		Manifest: []epub.ManifestItem{{ID: "c1", Href: "ch1.html", MediaType: "application/xhtml+xml"}},
		Spine:    []epub.SpineItem{{IDRef: "c1"}},
	}
	merged, err := GenerateSinglePage(b2, dir2, "col.epub")
	if err != nil {
		t.Fatal(err)
	}
	mergedHTML := readFile(t, merged)
	if !strings.Contains(mergedHTML, `id="c1-dht-bookmarks-panel"`) {
		t.Error("merge did not rename colliding book id dht-bookmarks-panel")
	}
}
