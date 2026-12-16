package htmlgen

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"doc-html-translate/internal/epub"
)

// writePagedBook lays out an image-page book on disk - the shape internal/comic and
// internal/img produce - and returns it ready for GenerateSinglePage.
func writePagedBook(t *testing.T, dir string, pages int) *epub.Book {
	t.Helper()
	book := &epub.Book{Title: "Test Comic"}
	for i := 1; i <= pages; i++ {
		href := fmt.Sprintf("page_%03d.html", i)
		body := fmt.Sprintf(
			"<!DOCTYPE html><html lang=\"en\"><body>\n"+
				"  <section class=\"dht-page\" id=\"page_%03d\" aria-label=\"p%d\">\n"+
				"    <img src=\"page_%03d.jpg\" alt=\"Test Comic - page %d of %d\">\n"+
				"  </section>\n</body></html>\n", i, i, i, i, pages)
		if err := os.WriteFile(filepath.Join(dir, href), []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", href, err)
		}
		id := fmt.Sprintf("page_%03d", i)
		book.Manifest = append(book.Manifest, epub.ManifestItem{ID: id, Href: href, MediaType: "text/html"})
		book.Spine = append(book.Spine, epub.SpineItem{IDRef: id})
	}
	return book
}

// writeTextBook lays out an ordinary multi-chapter text book.
func writeTextBook(t *testing.T, dir string, chapters int) *epub.Book {
	t.Helper()
	book := &epub.Book{Title: "Test Book"}
	for i := 1; i <= chapters; i++ {
		href := fmt.Sprintf("ch_%03d.html", i)
		body := fmt.Sprintf("<!DOCTYPE html><html lang=\"en\"><body><h1>Chapter %d</h1><p>Text.</p></body></html>\n", i)
		if err := os.WriteFile(filepath.Join(dir, href), []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", href, err)
		}
		id := fmt.Sprintf("ch_%03d", i)
		book.Manifest = append(book.Manifest, epub.ManifestItem{ID: id, Href: href, MediaType: "text/html"})
		book.Spine = append(book.Spine, epub.SpineItem{IDRef: id})
	}
	return book
}

// The merged document must have exactly one <main>, however many pages were folded into
// it. Nesting one <main> per page inside the merged document's own is invalid HTML and
// breaks reader mode and screen-reader landmark navigation.
func TestGenerateSinglePageHasOneMain(t *testing.T) {
	dir := t.TempDir()
	book := writePagedBook(t, dir, 5)
	if _, err := GenerateSinglePage(book, dir, "test.cbz"); err != nil {
		t.Fatalf("GenerateSinglePage: %v", err)
	}
	merged := readFile(t, filepath.Join(dir, "index.html"))
	if got := strings.Count(merged, "<main"); got != 1 {
		t.Errorf("merged document has %d <main> elements, want exactly 1", got)
	}
	if strings.Count(merged, `class="dht-page"`) != 5 {
		t.Error("the merged document lost its per-page sections")
	}
}

// Every page keeps its anchor through the merge, and the header offers a jump box. The
// merged comic is one long scroll; without these a reader cannot reach page 30 except by
// dragging the scrollbar, and cannot link to it at all.
func TestGenerateSinglePagePageAnchorsAndSelector(t *testing.T) {
	dir := t.TempDir()
	book := writePagedBook(t, dir, 4)
	if _, err := GenerateSinglePage(book, dir, "test.cbz"); err != nil {
		t.Fatalf("GenerateSinglePage: %v", err)
	}
	merged := readFile(t, filepath.Join(dir, "index.html"))
	for i := 1; i <= 4; i++ {
		if !strings.Contains(merged, fmt.Sprintf(`id="page_%03d"`, i)) {
			t.Errorf("merged document has no anchor for page %d", i)
		}
		if !strings.Contains(merged, fmt.Sprintf(`<option value="#page_%03d">`, i)) {
			t.Errorf("page selector has no entry for page %d", i)
		}
	}
	if !strings.Contains(merged, `id="dht-page-sel"`) {
		t.Error("an image-page book has no page selector in its header")
	}
}

// The separator has to tell the truth about what it separates: a page break between comic
// pages, the chapter rule between chapters.
func TestGenerateSinglePageSeparatorMatchesBookKind(t *testing.T) {
	pagedDir := t.TempDir()
	paged := writePagedBook(t, pagedDir, 3)
	if _, err := GenerateSinglePage(paged, pagedDir, "test.cbz"); err != nil {
		t.Fatalf("GenerateSinglePage (paged): %v", err)
	}
	pagedHTML := readFile(t, filepath.Join(pagedDir, "index.html"))
	if !strings.Contains(pagedHTML, `<hr class="dht-page-sep"`) {
		t.Error("an image-page book does not use the page separator")
	}
	if strings.Contains(pagedHTML, `<hr class="dht-chapter-sep"`) {
		t.Error("an image-page book marks its page breaks as chapter breaks")
	}

	textDir := t.TempDir()
	text := writeTextBook(t, textDir, 3)
	if _, err := GenerateSinglePage(text, textDir, "test.epub"); err != nil {
		t.Fatalf("GenerateSinglePage (text): %v", err)
	}
	textHTML := readFile(t, filepath.Join(textDir, "index.html"))
	if !strings.Contains(textHTML, `<hr class="dht-chapter-sep"`) {
		t.Error("a text book lost its chapter separator")
	}
	if strings.Contains(textHTML, `id="dht-page-sel"`) {
		t.Error("a text book should not get the image-page jump box")
	}
}

// The merge absorbs every spine page, so the originals must not be left behind: nothing
// links to them, they carry no navbar, no theme and no OCR plates, so anyone who reaches
// one by guessing a filename gets a worse page than the book they asked for.
func TestGenerateSinglePageRemovesAbsorbedPages(t *testing.T) {
	dir := t.TempDir()
	book := writePagedBook(t, dir, 3)
	if _, err := GenerateSinglePage(book, dir, "test.cbz"); err != nil {
		t.Fatalf("GenerateSinglePage: %v", err)
	}
	for i := 1; i <= 3; i++ {
		orphan := filepath.Join(dir, fmt.Sprintf("page_%03d.html", i))
		if _, err := os.Stat(orphan); err == nil {
			t.Errorf("page_%03d.html survived the merge as an orphan", i)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "index.html")); err != nil {
		t.Fatalf("the merged index.html is missing: %v", err)
	}
}

// E31: The single-page merge keeps head <style> blocks and <body> attributes from every page,
// with rules scoped per-chapter so one page cannot restyle another.
func TestGenerateSinglePagePreservesScopedStylesAndBodyAttrs(t *testing.T) {
	dir := t.TempDir()
	book := &epub.Book{Title: "Style Test"}

	ch1 := `<!DOCTYPE html><html lang="en"><head><title>1</title>
<style>
  body { font-family: Georgia, serif; line-height: 1.6; }
  p { color: red; margin: 1em 0; }
  .pdf-images img.pdf-flip-y { transform: scaleY(-1); transform-origin: center; }
</style></head>
<body class="chapter-1 intro" style="background-color: #fff;" dir="ltr">
  <div class="pdf-images"><img src="p1.png" class="pdf-flip-y"></div>
  <p>Chapter 1 text</p>
</body></html>`

	ch2 := `<!DOCTYPE html><html lang="en"><head><title>2</title>
<style>
  body { font-family: Arial, sans-serif; }
  p { color: blue; margin: 2em 0; }
  .stanza { font-style: italic; }
</style></head>
<body class="chapter-2" dir="rtl">
  <p class="stanza">Chapter 2 verse</p>
</body></html>`

	if err := os.WriteFile(filepath.Join(dir, "ch_001.html"), []byte(ch1), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ch_002.html"), []byte(ch2), 0o644); err != nil {
		t.Fatal(err)
	}

	book.Manifest = []epub.ManifestItem{
		{ID: "ch_001", Href: "ch_001.html", MediaType: "text/html"},
		{ID: "ch_002", Href: "ch_002.html", MediaType: "text/html"},
	}
	book.Spine = []epub.SpineItem{{IDRef: "ch_001"}, {IDRef: "ch_002"}}

	if _, err := GenerateSinglePage(book, dir, "styles.epub"); err != nil {
		t.Fatalf("GenerateSinglePage: %v", err)
	}

	merged := readFile(t, filepath.Join(dir, "index.html"))

	// Verify head scoped stylesheet exists and carries scoped rules for both chapters
	for _, wantRule := range []string{
		`<style id="dht-scoped-css">`,
		`.dht-ch-1 { font-family: Georgia, serif; line-height: 1.6; }`,
		`.dht-ch-1 p { color: red; margin: 1em 0; }`,
		`.dht-ch-1 .pdf-images img.pdf-flip-y { transform: scaleY(-1); transform-origin: center; }`,
		`.dht-ch-2 { font-family: Arial, sans-serif; }`,
		`.dht-ch-2 p { color: blue; margin: 2em 0; }`,
		`.dht-ch-2 .stanza { font-style: italic; }`,
	} {
		if !strings.Contains(merged, wantRule) {
			t.Errorf("merged HTML missing scoped rule %q", wantRule)
		}
	}

	// Verify chapter container divs preserve original <body> classes, style and dir
	for _, wantAttr := range []string{
		`class="dht-chapter dht-ch-1 chapter-1 intro" style="background-color: #fff;" dir="ltr"`,
		`class="dht-chapter dht-ch-2 chapter-2" dir="rtl"`,
	} {
		if !strings.Contains(merged, wantAttr) {
			t.Errorf("merged HTML missing chapter container %q", wantAttr)
		}
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

// A Project Gutenberg EPUB opens with a cover wrapper declaring lang="en" whatever the book's
// language. The merged page must carry the book's language, and the wrapper keeps its own on its
// chapter div (ticket 71, corpus cases fr-epub-phantom-opera / ru-epub-moskoviya).
func TestGenerateSinglePageBookLanguageOutranksACoverWrapper(t *testing.T) {
	dir := t.TempDir()
	pages := map[string]string{
		"wrap0000.html": `<!DOCTYPE html><html lang="en"><body><img src="cover.png" alt="Cover"/></body></html>`,
		"ch1.html":      `<!DOCTYPE html><html xml:lang="fr"><body><p>Le fantôme de l'Opéra a existé.</p></body></html>`,
	}
	for name, body := range pages {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	book := &epub.Book{
		Title:    "Le Fantôme de l'Opéra",
		Language: "fr",
		Manifest: []epub.ManifestItem{{ID: "w", Href: "wrap0000.html", MediaType: "text/html"}, {ID: "c", Href: "ch1.html", MediaType: "text/html"}},
		Spine:    []epub.SpineItem{{IDRef: "w"}, {IDRef: "c"}},
	}
	out, err := GenerateSinglePage(book, dir, "book.epub")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(out)
	page := string(data)
	if !strings.Contains(page, `<html lang="fr">`) {
		t.Errorf("merged page is not labelled with the book's language:\n%.160s", page)
	}
	if !strings.Contains(page, `class="dht-chapter dht-ch-1" lang="en"`) {
		t.Errorf("the English cover wrapper lost its own language on its chapter div")
	}
	if strings.Contains(page, `class="dht-chapter dht-ch-2" lang=`) {
		t.Errorf("a chapter in the book's own language was given a redundant lang")
	}
}

// The merged page never invents a language (E30): it takes the one the book declares, else the
// first page's, else none (ticket 71: the book's own statement outranks a first page). dir is read
// from <html>, then <body>, as the TOC index reads it.
func TestGenerateSinglePageDeclaresOnlyAStatedLanguage(t *testing.T) {
	for _, c := range []struct{ page, bookLang, want string }{
		{`<!DOCTYPE html><html><body><p>x</p></body></html>`, "", "<html>\n"},
		{`<!DOCTYPE html><html><body><p>x</p></body></html>`, "ru", `<html lang="ru">` + "\n"},
		{`<!DOCTYPE html><html lang="fr"><body><p>x</p></body></html>`, "ru", `<html lang="ru">` + "\n"},
		{`<!DOCTYPE html><html lang="fr"><body><p>x</p></body></html>`, "", `<html lang="fr">` + "\n"},
		{`<!DOCTYPE html><html><body dir="rtl"><p>x</p></body></html>`, "", `<html dir="rtl">` + "\n"},
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "a.html"), []byte(c.page), 0o644); err != nil {
			t.Fatal(err)
		}
		book := &epub.Book{
			Title:    "Book",
			Language: c.bookLang,
			Manifest: []epub.ManifestItem{{ID: "a", Href: "a.html", MediaType: "text/html"}},
			Spine:    []epub.SpineItem{{IDRef: "a"}},
		}
		out, err := GenerateSinglePage(book, dir, "book.md")
		if err != nil {
			t.Fatal(err)
		}
		data, _ := os.ReadFile(out)
		if !strings.Contains(string(data), c.want) {
			t.Errorf("want %q for page %s (book lang %q), got head:\n%.120s", c.want, c.page, c.bookLang, data)
		}
	}
}

func TestGenerateSinglePageRedirectStubScriptFree(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "OEBPS")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "ch_001.html"), []byte("<!DOCTYPE html><html lang=\"en\"><body><p>Body text.</p></body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	book := &epub.Book{
		Title:    "Nested Book",
		BasePath: "OEBPS",
		Manifest: []epub.ManifestItem{{ID: "c1", Href: "ch_001.html", MediaType: "text/html"}},
		Spine:    []epub.SpineItem{{IDRef: "c1"}},
	}
	out, err := GenerateSinglePage(book, dir, "nested.epub")
	if err != nil {
		t.Fatal(err)
	}
	stub := readFile(t, out)
	for _, want := range []string{
		`<script>location.replace("OEBPS/index.html");</script>`,
		`<meta http-equiv="refresh" content="0; url=OEBPS/index.html">`,
		`<a href="OEBPS/index.html">Nested Book</a>`,
	} {
		if !strings.Contains(stub, want) {
			t.Errorf("redirect stub missing %q:\n%s", want, stub)
		}
	}
	for _, banned := range []string{"--dht-", "data-dht-", `class="dht-`, `id="dht-`, `class="nav-file"`} {
		if strings.Contains(stub, banned) {
			t.Errorf("redirect stub must not carry legacy signature %q", banned)
		}
	}
	merged := readFile(t, filepath.Join(sub, "index.html"))
	if !strings.Contains(merged, "Body text.") {
		t.Error("merged OEBPS/index.html missing book body")
	}
}
