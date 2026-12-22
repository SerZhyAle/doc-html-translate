package htmlgen

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"doc-html-translate/internal/epub"
	"doc-html-translate/internal/i18n"
)

func nestedTOCBook() *epub.Book {
	return &epub.Book{
		Title:    "Depth Book",
		BasePath: "",
		Manifest: []epub.ManifestItem{
			{ID: "p1", Href: "page_001.html", MediaType: "text/html"},
			{ID: "p2", Href: "page_002.html", MediaType: "text/html"},
		},
		Spine: []epub.SpineItem{{IDRef: "p1"}, {IDRef: "p2"}},
		TOC: []epub.TOCEntry{
			{Title: "Chapter 1", Href: "page_001.html", Children: []epub.TOCEntry{
				{Title: "Section 1.1", Href: "page_001.html#a", Children: []epub.TOCEntry{
					{Title: "Sub 1.1.1", Href: "page_001.html#b"},
				}},
			}},
			{Title: "Chapter 2", Href: "page_002.html"},
		},
	}
}

func TestGenerateIndex_MultiLevelDepth(t *testing.T) {
	tests := []struct {
		depth       int
		mustContain []string
		mustNotHave []string
		wantDetails bool
	}{
		{depth: 0, mustContain: []string{"Chapter 1", "Section 1.1", "Sub 1.1.1", `href="page_001.html#b"`}, wantDetails: true},
		{depth: 1, mustContain: []string{"Chapter 1", "Chapter 2"}, mustNotHave: []string{"Section 1.1", "Sub 1.1.1"}, wantDetails: false},
		{depth: 2, mustContain: []string{"Chapter 1", "Section 1.1"}, mustNotHave: []string{"Sub 1.1.1"}, wantDetails: true},
	}

	for _, tc := range tests {
		dir := t.TempDir()
		idxPath, err := GenerateIndexWithSnippetsDepth(nestedTOCBook(), dir, nil, tc.depth)
		if err != nil {
			t.Fatalf("depth %d: %v", tc.depth, err)
		}
		data, _ := os.ReadFile(idxPath)
		content := string(data)

		for _, s := range tc.mustContain {
			if !strings.Contains(content, s) {
				t.Errorf("depth %d: expected %q in index.html", tc.depth, s)
			}
		}
		for _, s := range tc.mustNotHave {
			if strings.Contains(content, s) {
				t.Errorf("depth %d: did not expect %q in index.html", tc.depth, s)
			}
		}
		if got := strings.Contains(content, "<details"); got != tc.wantDetails {
			t.Errorf("depth %d: <details> present=%v, want %v", tc.depth, got, tc.wantDetails)
		}
	}
}

func TestRenderTOC_BasePathPrefix(t *testing.T) {
	book := &epub.Book{
		Title:    "B",
		BasePath: "OEBPS",
		Manifest: []epub.ManifestItem{{ID: "c", Href: "ch.html", MediaType: "text/html"}},
		Spine:    []epub.SpineItem{{IDRef: "c"}},
		TOC:      []epub.TOCEntry{{Title: "Ch", Href: "ch.html#x"}},
	}
	dir := t.TempDir()
	idxPath, err := GenerateIndex(book, dir)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(idxPath)
	if !strings.Contains(string(data), `href="OEBPS/ch.html#x"`) {
		t.Errorf("expected base-prefixed href OEBPS/ch.html#x, got:\n%s", data)
	}
}

func TestBuildFallbackTOC_HeadingScanAndAnchors(t *testing.T) {
	dir := t.TempDir()
	page := `<!DOCTYPE html><html><head><title>P</title></head><body>
  <div class="page-header">Page 1 / 1</div>
  <h1>Alpha</h1><p>text</p>
  <h2 id="keep">Beta</h2><p>text</p>
  <h2>Gamma</h2>
  <div class="dht-navbar"><h3>NAVSKIP</h3></div>
</body></html>`
	if err := os.WriteFile(filepath.Join(dir, "page_001.html"), []byte(page), 0o644); err != nil {
		t.Fatal(err)
	}

	book := &epub.Book{
		Title:    "Scan",
		BasePath: "",
		Manifest: []epub.ManifestItem{{ID: "p1", Href: "page_001.html", MediaType: "text/html"}},
		Spine:    []epub.SpineItem{{IDRef: "p1"}},
	}

	toc := BuildFallbackTOC(book, dir, nil)

	if len(toc) != 1 {
		t.Fatalf("expected 1 top-level page entry, got %d", len(toc))
	}
	alpha := toc[0]
	if alpha.Title != "Alpha" || alpha.Href != "page_001.html" {
		t.Errorf("page entry = %+v, want Alpha linking to the page", alpha)
	}
	if len(alpha.Children) != 2 {
		t.Fatalf("expected Beta+Gamma under Alpha, got %d", len(alpha.Children))
	}
	if beta := alpha.Children[0]; beta.Href != "page_001.html#keep" {
		t.Errorf("Beta href = %q, want page_001.html#keep (existing id preserved)", beta.Href)
	}
	if gamma := alpha.Children[1]; gamma.Href != "page_001.html#gamma" {
		t.Errorf("Gamma href = %q, want page_001.html#gamma (slug injected)", gamma.Href)
	}

	// The navbar heading must never appear in the TOC.
	if strings.Contains(tocString(toc), "NAVSKIP") {
		t.Error("structural (navbar) heading leaked into TOC")
	}

	// The injected id must have been written back to the file.
	data, _ := os.ReadFile(filepath.Join(dir, "page_001.html"))
	if !strings.Contains(string(data), `id="gamma"`) {
		t.Error("expected injected id=\"gamma\" persisted to page file")
	}

	// Idempotent: a second scan yields the same hrefs (no churn, no duplicate ids).
	toc2 := BuildFallbackTOC(book, dir, nil)
	if tocString(toc) != tocString(toc2) {
		t.Errorf("fallback TOC not idempotent:\n first: %s\nsecond: %s", tocString(toc), tocString(toc2))
	}
}

// openingHeadingBook writes three pages: one opens with a heading, one reaches its heading
// after text, one opens with a heading and holds a second heading of the same level.
func openingHeadingBook(t *testing.T, dir string) *epub.Book {
	t.Helper()
	pages := []string{
		`<html><body><div class="page-header">Page 1 / 3</div><h2>One</h2><p>Hello world.</p><h3>Deeper</h3></body></html>`,
		`<html><body><p>Lead text.</p><h2>Two</h2></body></html>`,
		`<html><body><h2>Three</h2><p>More.</p><h2>Four</h2></body></html>`,
	}
	book := &epub.Book{Title: "Opening"}
	for i, page := range pages {
		href := fmt.Sprintf("page_%03d.html", i+1)
		if err := os.WriteFile(filepath.Join(dir, href), []byte(page), 0o644); err != nil {
			t.Fatal(err)
		}
		book.Manifest = append(book.Manifest, epub.ManifestItem{ID: href, Href: href, MediaType: "text/html"})
		book.Spine = append(book.Spine, epub.SpineItem{IDRef: href})
	}
	return book
}

// A page that opens with a heading is that heading's entry: not a second entry above it made of
// the heading glued to the page's first words (D2HTML-0172).
func TestBuildFallbackTOC_PageNamedByOpeningHeading(t *testing.T) {
	dir := t.TempDir()
	book := openingHeadingBook(t, dir)
	// The translation stage hands over the same glued snippet; the heading still names the page.
	snippets := map[string]string{"page_001.html": "One Hello world."}

	got := tocString(BuildFallbackTOC(book, dir, snippets))
	want := "One|page_001.html\n" +
		" Deeper|page_001.html#deeper\n" +
		"Lead text. Two|page_002.html\n" +
		" Two|page_002.html#two\n" +
		"Three|page_003.html\n" +
		"Four|page_003.html#four\n"
	if got != want {
		t.Errorf("fallback TOC:\n got:\n%s want:\n%s", got, want)
	}
}

// Guessed headings (PDF layout) may be a running header, so they never name a page.
func TestBuildFallbackTOC_GuessedHeadingsKeepSnippet(t *testing.T) {
	dir := t.TempDir()
	book := openingHeadingBook(t, dir)
	book.GuessedHeadings = true

	toc := BuildFallbackTOC(book, dir, nil)

	if len(toc) != 3 {
		t.Fatalf("expected one entry per page, got %d: %+v", len(toc), toc)
	}
	if toc[0].Title != "One Hello world. Deeper" || len(toc[0].Children) != 1 || toc[0].Children[0].Title != "One" {
		t.Errorf("page 1 = %+v, want the snippet with One below it", toc[0])
	}
}

func TestSlugify(t *testing.T) {
	cases := map[string]string{
		"Hello World":  "hello-world",
		"  Trim--Me  ": "trim-me",
		"Заголовок":    "", // non-ascii -> empty (caller uses counter fallback)
		"A & B / C":    "a-b-c",
	}
	for in, want := range cases {
		if got := slugify(in); got != want {
			t.Errorf("slugify(%q) = %q, want %q", in, got, want)
		}
	}
}

// tocString renders a TOC tree to a compact string for comparison/inspection.
func tocString(entries []epub.TOCEntry) string {
	var sb strings.Builder
	var walk func([]epub.TOCEntry, int)
	walk = func(es []epub.TOCEntry, depth int) {
		for _, e := range es {
			sb.WriteString(strings.Repeat(" ", depth))
			sb.WriteString(e.Title + "|" + e.Href + "\n")
			walk(e.Children, depth+1)
		}
	}
	walk(entries, 0)
	return sb.String()
}

func TestBuildFallbackTOC_ImageAndComicPagesUsePageLabels(t *testing.T) {
	origLang := i18n.Language()
	t.Cleanup(func() { i18n.SetLanguage(origLang) })

	dir := t.TempDir()
	pages := []struct {
		href string
		html string
	}{
		{
			"page_001.html",
			`<html><body><section class="dht-page" id="page_001"><div class="ocr-fig"><img src="p1.png"><div class="ocr-box">RAW BUBBLE ONE</div></div></section></body></html>`,
		},
		{
			"page_002.html",
			`<html><body><div class="pdf-images pdf-page-scan"><div class="ocr-fig"><img src="p2.png"><div class="ocr-box">RAW SCAN TEXT</div></div></div></body></html>`,
		},
		{
			"page_003.html",
			`<html><body><p>Ordinary prose paragraph.</p></body></html>`,
		},
	}
	book := &epub.Book{Title: "Mixed"}
	for _, p := range pages {
		if err := os.WriteFile(filepath.Join(dir, p.href), []byte(p.html), 0o644); err != nil {
			t.Fatal(err)
		}
		book.Manifest = append(book.Manifest, epub.ManifestItem{ID: p.href, Href: p.href, MediaType: "text/html"})
		book.Spine = append(book.Spine, epub.SpineItem{IDRef: p.href})
	}
	// Even if upstream translation populated snippets, image pages must use clean Page N labels.
	snippets := map[string]string{
		"page_001.html": "NO! THERE IS SOMETHING ELSE GOING ON",
		"page_002.html": "SCANNED OCR NOISE",
		"page_003.html": "Translated prose paragraph.",
	}

	i18n.SetLanguage("en")
	tocEN := BuildFallbackTOC(book, dir, snippets)
	wantEN := "Page 1|page_001.html\nPage 2|page_002.html\nTranslated prose paragraph.|page_003.html\n"
	if got := tocString(tocEN); got != wantEN {
		t.Errorf("en fallback TOC:\n got:\n%s want:\n%s", got, wantEN)
	}

	i18n.SetLanguage("ru")
	tocRU := BuildFallbackTOC(book, dir, snippets)
	wantRU := "Страница 1|page_001.html\nСтраница 2|page_002.html\nTranslated prose paragraph.|page_003.html\n"
	if got := tocString(tocRU); got != wantRU {
		t.Errorf("ru fallback TOC:\n got:\n%s want:\n%s", got, wantRU)
	}
}
