package htmlgen

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"doc-html-translate/internal/i18n"
)

func TestMissingPagesNoticeMultiPage(t *testing.T) {
	origLang := i18n.Language()
	t.Cleanup(func() { i18n.SetLanguage(origLang) })

	dir := t.TempDir()
	book := writeTextBook(t, dir, 2)
	book.Language = "fr"
	book.SkippedPages = []string{"page02.png", "<script>bad</script>.jpg"}

	i18n.SetLanguage("ar")
	indexPath, err := GenerateIndex(book, dir)
	if err != nil {
		t.Fatal(err)
	}
	content := readFile(t, indexPath)
	for _, want := range []string{
		`<html lang="fr">`,
		`class="dht-missing-pages" role="note" lang="ar" dir="rtl"`,
		`الصفحات المفقودة (2):`,
		`<bdi dir="auto">page02.png</bdi>`,
		`<bdi dir="auto">&lt;script&gt;bad&lt;/script&gt;.jpg</bdi>`,
		`background: var(--dht-bar-bg);`,
		`color: var(--dht-bar-fg);`,
		`border: 1px solid var(--dht-border);`,
		`border-inline-start: 4px solid var(--dht-accent);`,
		`body > .dht-missing-pages { width: auto; margin: 0 0 1.2em; }`,
	} {
		if !strings.Contains(content, want) {
			t.Errorf("multi-page index.html missing %q", want)
		}
	}
	if strings.Contains(content, "<script>bad</script>") {
		t.Error("multi-page index.html did not escape skipped page name")
	}

	// Empty SkippedPages emits no notice markup.
	book.SkippedPages = nil
	indexPath, err = GenerateIndex(book, dir)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(readFile(t, indexPath), `class="dht-missing-pages"`) {
		t.Error("multi-page index.html rendered notice when SkippedPages is empty")
	}
}

func TestMissingPagesNoticeSinglePage(t *testing.T) {
	origLang := i18n.Language()
	t.Cleanup(func() { i18n.SetLanguage(origLang) })

	dir := t.TempDir()
	book := writeTextBook(t, dir, 2)
	book.Language = "en"
	book.SkippedPages = []string{"page02.png", "page03.jpg"}

	i18n.SetLanguage("ru")
	indexPath, err := GenerateSinglePage(book, dir, "comic.cbz")
	if err != nil {
		t.Fatal(err)
	}
	content := readFile(t, indexPath)
	noticeIdx := strings.Index(content, `class="dht-missing-pages"`)
	mainIdx := strings.Index(content, `<main class="dht-single">`)
	if noticeIdx < 0 || mainIdx < 0 || noticeIdx > mainIdx {
		t.Fatalf("expected missing-pages notice before <main>, notice=%d main=%d", noticeIdx, mainIdx)
	}
	for _, want := range []string{
		`<html lang="en">`,
		`class="dht-missing-pages" role="note" lang="ru"`,
		`Пропущенные страницы (2):`,
		`<bdi dir="auto">page02.png</bdi>`,
		`<bdi dir="auto">page03.jpg</bdi>`,
	} {
		if !strings.Contains(content, want) {
			t.Errorf("single-page index.html missing %q", want)
		}
	}
}

func TestMissingPagesNoticeSingleSurvivingPage(t *testing.T) {
	origLang := i18n.Language()
	t.Cleanup(func() { i18n.SetLanguage(origLang) })

	// 1 surviving page: redirect stub stays clean, page_001.html carries the notice.
	dir := t.TempDir()
	book := writeTextBook(t, dir, 1)
	if err := os.WriteFile(filepath.Join(dir, "ch_001.html"), []byte(`<html lang="de"><head><title>One</title></head><body><p>Text</p></body></html>`), 0o644); err != nil {
		t.Fatal(err)
	}
	book.Language = "de"
	book.SkippedPages = []string{"page02.png"}

	i18n.SetLanguage("uk")
	indexPath, err := GenerateSinglePageIndex(book, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := InjectNavBars(book, dir, "comic.cbz"); err != nil {
		t.Fatal(err)
	}
	stub := readFile(t, indexPath)
	if strings.Contains(stub, `dht-missing-pages`) {
		t.Error("redirect stub must not carry dht-missing-pages signature")
	}
	page := readFile(t, filepath.Join(dir, "ch_001.html"))
	for _, want := range []string{
		`<html lang="de">`,
		`class="dht-missing-pages" role="note" lang="uk"`,
		`Пропущені сторінки (1):`,
		`<bdi dir="auto">page02.png</bdi>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("single surviving page missing %q", want)
		}
	}

	// Multi-page books keep the notice on index.html only, not repeated on each chapter.
	multiDir := t.TempDir()
	multi := writeTextBook(t, multiDir, 2)
	multi.SkippedPages = []string{"page03.png"}
	if err := InjectNavBars(multi, multiDir, "comic.cbz"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ch_001.html", "ch_002.html"} {
		if strings.Contains(readFile(t, filepath.Join(multiDir, name)), `<aside class="dht-missing-pages"`) {
			t.Errorf("multi-page chapter %s unexpectedly repeated missing-pages notice", name)
		}
	}
}

func TestExtractSnippet_SkipsMissingPagesNotice(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "p.html")
	htmlText := `<html><body><aside class="dht-missing-pages"><p>Missing pages (1):</p><ul><li>bad.png</li></ul></aside><p>Actual text.</p></body></html>`
	if err := os.WriteFile(p, []byte(htmlText), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := extractSnippet(p); got != "Actual text." {
		t.Errorf("extractSnippet = %q, want %q", got, "Actual text.")
	}
}
