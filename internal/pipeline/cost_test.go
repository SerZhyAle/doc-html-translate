package pipeline

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"doc-html-translate/internal/config"
	"doc-html-translate/internal/epub"
	"doc-html-translate/internal/i18n"
	"doc-html-translate/internal/logging"
	"doc-html-translate/internal/outputpath"
	"doc-html-translate/internal/translator"
)

// cyrillicBook writes a one-page book of n Cyrillic letters: 2n bytes, n billable characters.
func cyrillicBook(t *testing.T, n int) string {
	t.Helper()
	in := filepath.Join(t.TempDir(), "k.txt")
	writeFile(t, in, strings.Repeat("я", n)+"\n")
	return in
}

type googleRun struct {
	runner   Runner
	engine   *stubEngine
	confirms int
}

func newGoogleRun(in string, maxCost float64, answer bool) *googleRun {
	g := &googleRun{engine: &stubEngine{}}
	g.runner = NewRunner(config.Config{
		InputFile: in, NoOpen: true, UseGoogle: true, SinglePage: true,
		SourceLang: "ru", TargetLang: "de", MaxCost: maxCost,
	})
	g.runner.engines.googleKey = func() (string, error) { return "key", nil }
	g.runner.engines.google = func(string) translator.Client { return g.engine }
	g.runner.engines.confirm = func(string, string) bool { g.confirms++; return answer }
	return g
}

// Done criterion 4: -max-cost 0.01 refuses a Cyrillic book only when its character cost is
// over the limit. Counted in bytes, 300 letters looked like $0.012; they cost $0.006.
func TestMaxCostCountsCharactersNotBytes(t *testing.T) {
	small := newGoogleRun(cyrillicBook(t, 300), 0.01, false)
	if code, err := small.runner.Run(); code != ExitOK || err != nil {
		t.Fatalf("small: %d %v", code, err)
	}
	if small.engine.calls == 0 {
		t.Fatal("a book within the limit was not translated")
	}
	if small.confirms != 0 {
		t.Fatal("a set -max-cost is a pre-approval, but the dialog was shown")
	}

	// 800 letters are $0.016: over the limit. Below the old 1000-byte threshold's reach too,
	// which is exactly where the guard used to be skipped.
	big := newGoogleRun(cyrillicBook(t, 800), 0.01, true)
	if code, err := big.runner.Run(); code != ExitOK || err != nil {
		t.Fatalf("big: %d %v", code, err)
	}
	if big.engine.calls != 0 {
		t.Fatal("a book over -max-cost was sent to the engine")
	}
}

// Without a limit the confirmation stays as it was: asked above the threshold, and a "no"
// leaves the book untranslated.
func TestNoLimitStillAsks(t *testing.T) {
	g := newGoogleRun(cyrillicBook(t, 1500), 0, false)
	if code, err := g.runner.Run(); code != ExitOK || err != nil {
		t.Fatalf("%d %v", code, err)
	}
	if g.confirms != 1 || g.engine.calls != 0 {
		t.Fatalf("confirms = %d, engine calls = %d", g.confirms, g.engine.calls)
	}
}

// The estimate covers everything that is sent: the pages, the title and every TOC label.
func TestBillableCharsIncludeTitleAndTOC(t *testing.T) {
	book := &epub.Book{
		Title: "Война",
		TOC: []epub.TOCEntry{
			{Title: "Глава", Children: []epub.TOCEntry{{Title: "Часть"}}},
		},
	}
	dir := t.TempDir()
	book.Manifest = []epub.ManifestItem{
		{ID: "a", Href: "a.html", MediaType: "text/html"},
		{ID: "b", Href: "b.html", MediaType: "text/html"},
		{ID: "missing", Href: "missing.html", MediaType: "text/html"},
	}
	writeFile(t, filepath.Join(dir, "a.html"), "<html><body>1234567890</body></html>")
	writeFile(t, filepath.Join(dir, "b.html"), "<html><body>1234567</body></html>")
	if got := billableChars(book, dir); got != 10+7+5+5+5 {
		t.Fatalf("billableChars = %d", got)
	}
}

func TestMaxCostRefusalEnglishProgressAndFlagSpelling(t *testing.T) {
	i18n.SetLanguage("ru")
	t.Cleanup(func() { i18n.SetLanguage("en") })

	for _, tc := range []struct {
		name     string
		verbMode bool
		wantFlag string
	}{
		{"legacy", false, "-max-cost"},
		{"verb", true, "--max-cost"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			logging.StartRunLog(&buf)
			t.Cleanup(logging.StopRunLog)

			g := newGoogleRun(cyrillicBook(t, 800), 0.01, true)
			g.runner.cfg.VerbMode = tc.verbMode
			if code, err := g.runner.Run(); code != ExitOK || err != nil {
				t.Fatalf("run: %d %v", code, err)
			}
			if g.engine.calls != 0 {
				t.Fatal("a book over -max-cost was sent to the engine")
			}
			out := buf.String()
			if !strings.Contains(out, "Translation skipped - estimated cost") {
				t.Errorf("progress output must stay English under ru locale: %q", out)
			}
			if strings.Contains(out, "Перевод пропущен") {
				t.Errorf("progress output must not mix Russian into English stdout: %q", out)
			}
			if !strings.Contains(out, "exceeds "+tc.wantFlag+" ") {
				t.Errorf("progress output missing %q: %q", tc.wantFlag, out)
			}
		})
	}
}

func TestRebuildMessageEnglishAndVerbFlags(t *testing.T) {
	i18n.SetLanguage("ru")
	t.Cleanup(func() { i18n.SetLanguage("en") })

	changed := []string{"-google/-ollama", "-multipage", "-split", "-toc-depth"}
	legacy := rebuildMessage(outputpath.ReuseOptionsChanged, changed, false)
	if !strings.Contains(legacy, "The existing output was made with different settings (-google/-ollama, -multipage, -split, -toc-depth)") {
		t.Errorf("legacy rebuildMessage = %q", legacy)
	}
	verb := rebuildMessage(outputpath.ReuseOptionsChanged, changed, true)
	if !strings.Contains(verb, "The existing output was made with different settings (--google/--ollama, --multipage, --split, --toc-depth)") {
		t.Errorf("verb rebuildMessage = %q", verb)
	}
	for _, r := range []outputpath.Reason{
		outputpath.ReuseSourceChanged, outputpath.ReusePartial, outputpath.ReuseUntranslated, outputpath.ReuseOCRIncomplete, outputpath.ReuseNoRecord,
	} {
		msg := rebuildMessage(r, nil, true)
		if strings.Contains(msg, "Готовый") || strings.Contains(msg, "Документ") {
			t.Errorf("rebuildMessage(%v) leaked Russian into English stdout: %q", r, msg)
		}
	}
}

func TestVerbModeProgressFlagHints(t *testing.T) {
	i18n.SetLanguage("ru")
	t.Cleanup(func() { i18n.SetLanguage("en") })

	var buf bytes.Buffer
	logging.StartRunLog(&buf)
	t.Cleanup(logging.StopRunLog)

	src := cyrillicBook(t, 50)
	r := NewRunner(config.Config{
		InputFile: src,
		NoOpen:    true,
		VerbMode:  true,
	})
	if code, err := r.Run(); code != ExitOK || err != nil {
		t.Fatalf("run: %d %v", code, err)
	}
	out := buf.String()
	for _, want := range []string{
		"[3/4] Translation skipped (use --google or --ollama to enable)",
		"[4/4] Browser open skipped (--noopen)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("verb-mode progress log missing %q:\n%s", want, out)
		}
	}
	for _, bad := range []string{" -google ", " -ollama ", "(-noopen)"} {
		if strings.Contains(out, bad) {
			t.Errorf("verb-mode progress log leaked legacy flag %q:\n%s", bad, out)
		}
	}
}
