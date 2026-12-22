package htmlgen

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"doc-html-translate/internal/epub"
	"doc-html-translate/internal/i18n"
)

func TestGenerateIndex(t *testing.T) {
	tmpDir := t.TempDir()

	// Create OEBPS subdir to mimic real structure
	oebpsDir := filepath.Join(tmpDir, "OEBPS")
	if err := os.MkdirAll(oebpsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oebpsDir, "chapter1.xhtml"), []byte(`<html><body><p>First OEBPS chapter snippet.</p></body></html>`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oebpsDir, "chapter2.xhtml"), []byte(`<html><body><p>Second OEBPS chapter snippet.</p></body></html>`), 0o644); err != nil {
		t.Fatal(err)
	}

	book := &epub.Book{
		Title:    "My Test Book",
		BasePath: "OEBPS",
		Manifest: []epub.ManifestItem{
			{ID: "ch1", Href: "chapter1.xhtml", MediaType: "application/xhtml+xml"},
			{ID: "ch2", Href: "chapter2.xhtml", MediaType: "application/xhtml+xml"},
			{ID: "css1", Href: "style.css", MediaType: "text/css"},
		},
		Spine: []epub.SpineItem{
			{IDRef: "ch1"},
			{IDRef: "ch2"},
		},
	}

	indexPath, err := GenerateIndex(book, tmpDir)
	if err != nil {
		t.Fatalf("GenerateIndex failed: %v", err)
	}

	if filepath.Base(indexPath) != "index.html" {
		t.Errorf("expected index.html, got %s", filepath.Base(indexPath))
	}

	data, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatalf("read index.html: %v", err)
	}

	content := string(data)

	// Check title
	if !strings.Contains(content, "My Test Book") {
		t.Error("index.html should contain book title")
	}

	// Check CSS link
	if !strings.Contains(content, "OEBPS/style.css") {
		t.Error("index.html should link to CSS")
	}

	// Check chapter links
	if !strings.Contains(content, "OEBPS/chapter1.xhtml") {
		t.Error("index.html should link to chapter1")
	}
	if !strings.Contains(content, "OEBPS/chapter2.xhtml") {
		t.Error("index.html should link to chapter2")
	}
	if !strings.Contains(content, "First OEBPS chapter snippet") {
		t.Error("index.html should read snippets from files under BasePath")
	}
	if !strings.Contains(content, "Second OEBPS chapter snippet") {
		t.Error("index.html should read all snippets from files under BasePath")
	}

	// Check chapters count
	if !strings.Contains(content, "Chapters: 2") {
		t.Error("index.html should show chapter count")
	}

	// Reading themes [12] + continue-reading [14] are wired into index.html.
	if !strings.Contains(content, "dht-theme-sel") {
		t.Error("index.html should contain the theme dropdown")
	}
	if !strings.Contains(content, "dht-continue") {
		t.Error("index.html should contain the continue-reading link")
	}
	if !strings.Contains(content, "dht-reader") {
		t.Error("index.html should contain the reader controller script")
	}
}

func TestChapterLabel(t *testing.T) {
	tests := []struct {
		href  string
		index int
		want  string
	}{
		{"chapter1.xhtml", 1, "1. chapter1"},
		{"ch_02_intro.xhtml", 2, "2. ch 02 intro"},
		{"", 3, "Chapter 3"},
	}

	for _, tt := range tests {
		got := chapterLabel(tt.href, tt.index)
		if got != tt.want {
			t.Errorf("chapterLabel(%q, %d) = %q, want %q", tt.href, tt.index, got, tt.want)
		}
	}
}

func TestExtractSnippet_Basic(t *testing.T) {
	dir := t.TempDir()
	page := `<!DOCTYPE html><html><head><title>T</title></head>
<body>
  <div class="page-header">My Book — 1 / 3</div>
  <p>The quick brown fox jumps over the lazy dog. Second sentence follows.</p>
  <p>Another paragraph here.</p>
</body></html>`
	path := filepath.Join(dir, "page_001.html")
	if err := os.WriteFile(path, []byte(page), 0o644); err != nil {
		t.Fatal(err)
	}
	got := extractSnippet(path)
	if !strings.Contains(got, "quick brown fox") {
		t.Errorf("expected first sentence in snippet, got: %q", got)
	}
	// With 2-sentence limit, second sentence should also be included
	if !strings.Contains(got, "Second sentence follows") {
		t.Errorf("expected second sentence in snippet, got: %q", got)
	}
	// Should NOT include the structural page-header text
	if strings.Contains(got, "My Book") {
		t.Errorf("snippet should skip page-header div, got: %q", got)
	}
}

func TestExtractSnippet_LongNoSentence(t *testing.T) {
	dir := t.TempDir()
	// Long text without sentence terminators → truncated with ellipsis
	long := strings.Repeat("word ", 70) // 350 chars, no punctuation → must truncate with ellipsis
	page := "<html><body><p>" + long + "</p></body></html>"
	path := filepath.Join(dir, "page.html")
	_ = os.WriteFile(path, []byte(page), 0o644)
	got := extractSnippet(path)
	if !strings.HasSuffix(got, "..") {
		t.Errorf("expected ellipsis for long unbreakable text, got: %q", got)
	}
}

func TestExtractSnippet_MissingFile(t *testing.T) {
	got := extractSnippet("/nonexistent/path/page.html")
	if got != "" {
		t.Errorf("expected empty string for missing file, got: %q", got)
	}
}

func TestGenerateIndex_WithSnippets(t *testing.T) {
	tmpDir := t.TempDir()

	// Create actual page files so extractSnippet can read them
	pages := []struct {
		file    string
		content string
	}{
		{"page_001.html", `<html><body><p>First page content here. This is the opening sentence.</p></body></html>`},
		{"page_002.html", `<html><body><p>Second page begins with this text.</p></body></html>`},
	}
	for _, p := range pages {
		if err := os.WriteFile(filepath.Join(tmpDir, p.file), []byte(p.content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	book := &epub.Book{
		Title:    "Snippet Test Book",
		BasePath: "",
		Manifest: []epub.ManifestItem{
			{ID: "p1", Href: "page_001.html", MediaType: "text/html"},
			{ID: "p2", Href: "page_002.html", MediaType: "text/html"},
		},
		Spine: []epub.SpineItem{
			{IDRef: "p1"},
			{IDRef: "p2"},
		},
	}

	indexPath, err := GenerateIndex(book, tmpDir)
	if err != nil {
		t.Fatalf("GenerateIndex: %v", err)
	}
	data, _ := os.ReadFile(indexPath)
	content := string(data)
	if !strings.Contains(content, "toc-snippet") {
		t.Error("expected toc-snippet class in TOC with page files present")
	}
	if !strings.Contains(content, "First page content here") {
		t.Errorf("expected first-page snippet in TOC, got content without it")
	}
	if !strings.Contains(content, "Second page begins") {
		t.Errorf("expected second-page snippet in TOC")
	}
	// Filename labels should NOT appear as link text when snippet is available.
	// (They still appear in href="page_001.html" attribute, so check label span specifically)
	if strings.Contains(content, ">page_001<") || strings.Contains(content, ">page_002<") {
		t.Error("filename labels should be replaced by snippet text in TOC")
	}
}

func TestGenerateIndex_FallbackLabelNotDoubleNumbered(t *testing.T) {
	tmpDir := t.TempDir()

	book := &epub.Book{
		Title: "Fallback Label Book",
		Manifest: []epub.ManifestItem{
			{ID: "p1", Href: "page_001.html", MediaType: "text/html"},
		},
		Spine: []epub.SpineItem{
			{IDRef: "p1"},
		},
	}

	indexPath, err := GenerateIndex(book, tmpDir)
	if err != nil {
		t.Fatalf("GenerateIndex: %v", err)
	}

	data, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatalf("read index.html: %v", err)
	}
	content := string(data)
	if strings.Contains(content, "1. 1. page 001") {
		t.Fatal("fallback TOC label should not be double-numbered")
	}
	if !strings.Contains(content, "1. page 001") {
		t.Fatal("fallback TOC label should keep a single chapter number")
	}
}

// The TOC page is in the book's language: it takes the language the book declares, else the first
// content page's, the way the merge does (dir from <html>, else <body>), and declares none rather
// than invent one (E30, E33, ticket 71).
func TestGenerateIndexCarriesDocumentLang(t *testing.T) {
	for _, c := range []struct{ page, bookLang, want string }{
		{`<html lang="ar" dir="rtl"><body><p>x</p></body></html>`, "", `<html lang="ar" dir="rtl">`},
		{`<html xml:lang="ru"><body><p>x</p></body></html>`, "", `<html lang="ru">`},
		{`<html lang="he"><body dir="RTL"><p>x</p></body></html>`, "", `<html lang="he" dir="rtl">`},
		{`<html><body><p>x</p></body></html>`, "uk", `<html lang="uk">`},
		{`<html lang="de"><body><p>x</p></body></html>`, "uk", `<html lang="uk">`},
		{`<html><body><p>x</p></body></html>`, "", "<html>\n"},
	} {
		dir := t.TempDir()
		for _, name := range []string{"a.html", "b.html"} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(c.page), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		book := &epub.Book{
			Title:    "Book",
			Language: c.bookLang,
			Manifest: []epub.ManifestItem{{ID: "a", Href: "a.html"}, {ID: "b", Href: "b.html"}},
			Spine:    []epub.SpineItem{{IDRef: "a"}, {IDRef: "b"}},
		}
		indexPath, err := GenerateIndex(book, dir)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := os.ReadFile(indexPath)
		if !strings.Contains(string(data), c.want) {
			t.Errorf("want %q for page %s (book lang %q)", c.want, c.page, c.bookLang)
		}
	}
}

func TestGenerateSinglePageIndexScriptFreeRedirect(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "OEBPS")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "ch1.html"), []byte("<html><head></head><body><p>Hi</p></body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	book := &epub.Book{
		Title:    "Single & <Chapter>",
		BasePath: "OEBPS",
		Manifest: []epub.ManifestItem{{ID: "c1", Href: "ch1.html"}},
		Spine:    []epub.SpineItem{{IDRef: "c1"}},
	}
	indexPath, err := GenerateSinglePageIndex(book, dir)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	stub := string(raw)
	for _, want := range []string{
		`<script>location.replace("OEBPS/ch1.html");</script>`,
		`<meta http-equiv="refresh" content="0; url=OEBPS/ch1.html">`,
		`<a href="OEBPS/ch1.html">Single &amp; &lt;Chapter&gt;</a>`,
	} {
		if !strings.Contains(stub, want) {
			t.Errorf("stub missing %q:\n%s", want, stub)
		}
	}
	for _, banned := range []string{"--dht-", "data-dht-", `class="dht-`, `id="dht-`, `class="nav-file"`} {
		if strings.Contains(stub, banned) {
			t.Errorf("stub must not carry legacy signature %q", banned)
		}
	}
}

func TestExtractSnippet_SkipsOCROverlay(t *testing.T) {
	dir := t.TempDir()
	comicPath := filepath.Join(dir, "comic.html")
	if err := os.WriteFile(comicPath, []byte(`<html><body><section class="dht-page"><div class="ocr-fig"><img src="p1.png"><div class="ocr-box">ALL CAPS BUBBLE</div></div></section></body></html>`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := extractSnippet(comicPath); got != "" {
		t.Errorf("comic OCR snippet = %q, want empty", got)
	}

	mixedPath := filepath.Join(dir, "mixed.html")
	if err := os.WriteFile(mixedPath, []byte(`<html><body><div class="ocr-fig"><img src="fig.png"><div class="ocr-box">CAPTION OCR NOISE</div></div><p>Clean prose starts here.</p></body></html>`), 0o644); err != nil {
		t.Fatal(err)
	}
	got := extractSnippet(mixedPath)
	if got != "Clean prose starts here." {
		t.Errorf("mixed snippet = %q, want %q", got, "Clean prose starts here.")
	}
}

func TestGenerateIndex_FlatComicTOCUsesPageLabels(t *testing.T) {
	dir := t.TempDir()
	for i := 1; i <= 2; i++ {
		name := "page_00" + string(rune('0'+i)) + ".html"
		body := `<html><body><section class="dht-page"><div class="ocr-fig"><img src="p.png"><div class="ocr-box">NO! RAW SPEECH BUBBLE</div></div></section></body></html>`
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	book := &epub.Book{
		Title: "Comic",
		Manifest: []epub.ManifestItem{
			{ID: "p1", Href: "page_001.html", MediaType: "text/html"},
			{ID: "p2", Href: "page_002.html", MediaType: "text/html"},
		},
		Spine: []epub.SpineItem{{IDRef: "p1"}, {IDRef: "p2"}},
	}
	idxPath, err := GenerateIndex(book, dir)
	if err != nil {
		t.Fatal(err)
	}
	content := readFile(t, idxPath)
	if strings.Contains(content, "NO! RAW SPEECH BUBBLE") {
		t.Error("flat comic TOC leaked OCR speech bubble text")
	}
	if !strings.Contains(content, ">Page 1</span>") || !strings.Contains(content, ">Page 2</span>") {
		t.Errorf("flat comic TOC missing Page 1 / Page 2 labels:\n%s", content)
	}
	if !strings.Contains(content, `<p class="meta">Pages: 2</p>`) || strings.Contains(content, "Chapters: 2") {
		t.Errorf("flat comic TOC should display Pages: 2 instead of Chapters: 2:\n%s", content)
	}
}

func TestGenerateIndex_TOCSummaryCountByContentType(t *testing.T) {
	origLang := i18n.Language()
	t.Cleanup(func() { i18n.SetLanguage(origLang) })

	comicBody := `<html><body><section class="dht-page"><div class="ocr-fig"><img src="p.png"></div></section></body></html>`
	scanBody := `<html><body><div class="pdf-page-scan"><img src="p.png"></div></body></html>`
	proseBody := `<html><body><p>Plain chapter prose.</p></body></html>`

	cases := []struct {
		name     string
		lang     string
		pages    []string
		toc      []epub.TOCEntry
		wantMeta string
	}{
		{
			name:     "comic with populated TOC",
			lang:     "en",
			pages:    []string{comicBody, comicBody, comicBody},
			toc:      []epub.TOCEntry{{Title: "Page 1", Href: "p1.html"}, {Title: "Page 2", Href: "p2.html"}, {Title: "Page 3", Href: "p3.html"}},
			wantMeta: `<p class="meta">Pages: 3</p>`,
		},
		{
			name:     "comic Russian localization",
			lang:     "ru",
			pages:    []string{comicBody, comicBody},
			wantMeta: `<p class="meta">Страниц: 2</p>`,
		},
		{
			name:     "comic Ukrainian localization",
			lang:     "uk",
			pages:    []string{comicBody, comicBody},
			wantMeta: `<p class="meta">Сторінок: 2</p>`,
		},
		{
			name:     "scanned PDF all image pages",
			lang:     "en",
			pages:    []string{scanBody, scanBody},
			wantMeta: `<p class="meta">Pages: 2</p>`,
		},
		{
			name:     "mixed comic and prose keeps Chapters",
			lang:     "en",
			pages:    []string{comicBody, proseBody},
			wantMeta: `<p class="meta">Chapters: 2</p>`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			i18n.SetLanguage(tc.lang)
			dir := t.TempDir()
			book := &epub.Book{Title: "Test", TOC: tc.toc}
			for i, body := range tc.pages {
				name := "p" + string(rune('1'+i)) + ".html"
				if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
				id := "p" + string(rune('1'+i))
				book.Manifest = append(book.Manifest, epub.ManifestItem{ID: id, Href: name, MediaType: "text/html"})
				book.Spine = append(book.Spine, epub.SpineItem{IDRef: id})
			}
			idxPath, err := GenerateIndex(book, dir)
			if err != nil {
				t.Fatal(err)
			}
			content := readFile(t, idxPath)
			if !strings.Contains(content, tc.wantMeta) {
				t.Errorf("got index.html without %q:\n%s", tc.wantMeta, content)
			}
		})
	}
}

func TestGenerateIndex_SplitBookMetaCount(t *testing.T) {
	origLang := i18n.Language()
	t.Cleanup(func() { i18n.SetLanguage(origLang) })

	prose := `<html><body><p>Chapter prose.</p></body></html>`
	cases := []struct {
		name              string
		lang              string
		splitFromChapters int
		pageCount         int
		wantMeta          string
	}{
		{"multi-chapter split en", "en", 13, 4, `<p class="meta">Chapters: 13 - Pages: 4</p>`},
		{"multi-chapter split ru", "ru", 13, 4, `<p class="meta">Глав: 13 - Страниц: 4</p>`},
		{"single-chapter split en", "en", 1, 3, `<p class="meta">Pages: 3</p>`},
		{"unsplit book keeps chapters", "en", 0, 2, `<p class="meta">Chapters: 2</p>`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			i18n.SetLanguage(tc.lang)
			dir := t.TempDir()
			book := &epub.Book{Title: "Split Book", SplitFromChapters: tc.splitFromChapters}
			for i := 1; i <= tc.pageCount; i++ {
				name := "p" + string(rune('0'+i)) + ".html"
				if err := os.WriteFile(filepath.Join(dir, name), []byte(prose), 0o644); err != nil {
					t.Fatal(err)
				}
				id := "p" + string(rune('0'+i))
				book.Manifest = append(book.Manifest, epub.ManifestItem{ID: id, Href: name, MediaType: "text/html"})
				book.Spine = append(book.Spine, epub.SpineItem{IDRef: id})
			}
			idxPath, err := GenerateIndex(book, dir)
			if err != nil {
				t.Fatal(err)
			}
			content := readFile(t, idxPath)
			if !strings.Contains(content, tc.wantMeta) {
				t.Errorf("got index.html without %q:\n%s", tc.wantMeta, content)
			}
		})
	}
}

func TestGenerateIndex_RTLDirectionWithoutRootMirror(t *testing.T) {
	origLang := i18n.Language()
	t.Cleanup(func() { i18n.SetLanguage(origLang) })

	for _, tc := range []struct {
		lang     string
		wantMeta string
		wantBar  string
	}{
		{"ar", `<p class="meta" dir="rtl">`, `class="dht-toolbar dht-js-only" lang="ar" dir="rtl"`},
		{"ur", `<p class="meta" dir="rtl">`, `class="dht-toolbar dht-js-only" lang="ur" dir="rtl"`},
		{"en", `<p class="meta">Chapters: 1</p>`, `class="dht-toolbar dht-js-only" lang="en" hidden`},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			i18n.SetLanguage(tc.lang)
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "page_001.html"), []byte("<!DOCTYPE html>\n<html><body><h1 dir=\"auto\">الفصل الأول</h1><p dir=\"auto\">نص عربي.</p></body></html>\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			book := &epub.Book{
				Title:    "أليس في بلاد العجائب",
				Manifest: []epub.ManifestItem{{ID: "p1", Href: "page_001.html", MediaType: "text/html"}},
				Spine:    []epub.SpineItem{{IDRef: "p1"}},
				TOC:      []epub.TOCEntry{{Title: "الفصل الأول", Href: "page_001.html"}},
			}
			idxPath, err := GenerateIndex(book, dir)
			if err != nil {
				t.Fatal(err)
			}
			content := readFile(t, idxPath)
			if !strings.Contains(content, "\n<html>\n") {
				t.Errorf("expected bare <html> without lang/dir:\n%s", content)
			}
			for _, want := range []string{
				`<h1 dir="auto">أليس في بلاد العجائب</h1>`,
				tc.wantMeta,
				tc.wantBar,
				`<nav dir="auto">`,
			} {
				if !strings.Contains(content, want) {
					t.Errorf("missing %q in index.html:\n%s", want, content)
				}
			}
		})
	}
}
