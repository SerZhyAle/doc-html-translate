package pipeline

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"doc-html-translate/internal/config"
	"doc-html-translate/internal/outputpath"
)

const sandboxMarkdown = "# One\n\nFirst chapter text.\n\n# Two\n\nSecond chapter text.\n"

// A finished run leaves an index with a TOC, the pages, and a completion record that names this
// source and the options it was built with - the three things the next run's reuse check reads.
func TestSandboxRunWritesIndexAndCompletionRecord(t *testing.T) {
	for _, tc := range []struct{ name, content string }{
		{"book.md", sandboxMarkdown},
		{"book.txt", "First paragraph.\n\nSecond paragraph.\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newPipelineSandbox(t)
			cfg := s.config(s.input(tc.name, tc.content))
			s.mustRun(cfg)

			out := s.outputDir(cfg.InputFile)
			index, err := os.ReadFile(filepath.Join(out, "index.html"))
			if err != nil {
				t.Fatalf("index.html: %v", err)
			}
			if !strings.Contains(string(index), "</html>") {
				t.Fatal("index.html is truncated")
			}
			if s.exists(filepath.Join(out, outputpath.LockName)) {
				t.Error("the run left its lock behind")
			}
			m, err := outputpath.ReadMarker(out)
			if err != nil {
				t.Fatalf("marker: %v", err)
			}
			if m.Source != cfg.InputFile || m.Complete == nil {
				t.Fatalf("marker = %+v", m)
			}
			if m.Complete.Translation != outputpath.TranslationNone {
				t.Errorf("translation = %q, want %q", m.Complete.Translation, outputpath.TranslationNone)
			}
			if m.Complete.Options != outputpath.OptionsFor(cfg) {
				t.Errorf("recorded options = %+v, want %+v", m.Complete.Options, outputpath.OptionsFor(cfg))
			}
			if r := s.reuse(cfg); r != outputpath.ReuseOK {
				t.Errorf("finished output is not reusable: reason %v", r)
			}
		})
	}
}

// The two Markdown headings become two pages, and the generated index links both.
func TestSandboxMarkdownBuildsMultiPageTOC(t *testing.T) {
	s := newPipelineSandbox(t)
	cfg := s.config(s.input("book.md", sandboxMarkdown))
	s.mustRun(cfg)

	out := s.outputDir(cfg.InputFile)
	index, err := os.ReadFile(filepath.Join(out, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	for _, page := range []string{"page_001.html", "page_002.html"} {
		if !s.exists(filepath.Join(out, page)) {
			t.Errorf("%s missing", page)
		}
		if !strings.Contains(string(index), page) {
			t.Errorf("index does not link %s", page)
		}
	}
}

// A first run that fails must not leave a folder behind: an output that exists without a
// completion record is at best clutter, and at worst a half-built book a later tool opens.
func TestSandboxFailedFirstRunLeavesNoOutput(t *testing.T) {
	for _, tc := range []struct {
		name, content string
		code          int
	}{
		// A ZIP under an unknown extension is refused by the binary sniff.
		{"report.dat", "PK\x03\x04garbage", ExitParse},
		// Known unsupported extensions are refused even if their bytes look like plain text.
		{"05-unsupported.docx", "Fake plain-text docx payload.\n", ExitParse},
		{"sheet.xlsx", "PK\x03\x04sheet", ExitParse},
		{"tool.exe", "MZ\x90\x00exe", ExitParse},
		{"bundle.zip", "plain zip placeholder", ExitParse},
		// Whitespace-only Markdown passes the size check and fails in the extractor.
		{"blank.md", "   \n\n  \n", ExitParse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newPipelineSandbox(t)
			cfg := s.config(s.input(tc.name, tc.content))
			code, err := s.run(cfg)
			if code != tc.code || err == nil {
				t.Fatalf("code = %d, err = %v; want %d with an error", code, err, tc.code)
			}
			if out := s.outputDir(cfg.InputFile); s.exists(out) {
				t.Errorf("failed run left %s behind", out)
			}
			if r := s.reuse(cfg); r != outputpath.ReuseNoRecord {
				t.Errorf("reuse after a failed run = %v, want ReuseNoRecord", r)
			}
		})
	}
}

// The dangerous failure is the rebuild of a finished output: if the old completion record
// survived, the next run would reopen the previous book as though the new source converted.
func TestSandboxFailedRebuildDropsPreviousRecord(t *testing.T) {
	s := newPipelineSandbox(t)
	in := s.input("notes.dat", "Plain text notes.\n\nSecond paragraph.\n")
	cfg := s.config(in)
	s.mustRun(cfg)
	if s.record(in) == nil {
		t.Fatal("first run left no completion record")
	}

	s.rewrite(in, "PK\x03\x04 now a zip archive, not text")
	if code, err := s.run(cfg); code != ExitParse || err == nil {
		t.Fatalf("rebuild of a binary: code = %d, err = %v; want ExitParse", code, err)
	}
	out := s.outputDir(in)
	if s.exists(filepath.Join(out, "index.html")) {
		t.Error("the failed rebuild left the previous index.html in place")
	}
	if rec := s.record(in); rec != nil {
		t.Errorf("the failed rebuild left a completion record: %+v", rec)
	}
	if s.exists(filepath.Join(out, outputpath.LockName)) {
		t.Error("the failed rebuild left its lock behind")
	}

	// Once the source is text again, the next run converts it rather than refusing the folder.
	s.rewrite(in, "Fixed text.\n")
	s.mustRun(cfg)
	// A one-page book's index.html only redirects, so the text is looked for in the page.
	if data, _ := os.ReadFile(filepath.Join(out, "page_001.html")); !strings.Contains(string(data), "Fixed text.") {
		t.Error("the run after a failed rebuild did not convert the current source")
	}
}

// Reuse is decided by the source and the result-affecting options only. A marker comment
// injected into index.html survives on reuse and disappears on rebuild; a user file survives
// both paths (D2HTML-0392).
func TestSandboxReuseAndRebuildTriggers(t *testing.T) {
	cases := []struct {
		name    string
		change  func(s *pipelineSandbox, cfg *config.Config)
		reused  bool
		comment string
	}{
		{"same source and options", func(*pipelineSandbox, *config.Config) {}, true, ""},
		{"execution-only switches", func(_ *pipelineSandbox, c *config.Config) {
			c.Verbose, c.OllamaParallel, c.MaxCost, c.UILang = true, 4, 1.5, "ru"
		}, true, "verbose, parallelism, cost limit and UI language do not change the book"},
		{"split size", func(_ *pipelineSandbox, c *config.Config) { c.SplitSize = 3000 }, false, ""},
		{"toc depth", func(_ *pipelineSandbox, c *config.Config) { c.TOCDepth = 1 }, false, ""},
		{"single page", func(_ *pipelineSandbox, c *config.Config) { c.SinglePage = true }, false, ""},
		{"source edited", func(s *pipelineSandbox, c *config.Config) {
			s.rewrite(c.InputFile, "# One\n\nEdited chapter text.\n")
		}, false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newPipelineSandbox(t)
			cfg := s.config(s.input("book.md", sandboxMarkdown))
			s.mustRun(cfg)
			index := filepath.Join(s.outputDir(cfg.InputFile), "index.html")
			origIndex, err := os.ReadFile(index)
			if err != nil {
				t.Fatal(err)
			}
			const marker = "<!-- sandbox-reuse-marker -->"
			if err := os.WriteFile(index, append(origIndex, marker...), 0o644); err != nil {
				t.Fatal(err)
			}
			before, err := os.Stat(index)
			if err != nil {
				t.Fatal(err)
			}
			sentinel := s.plantSentinel(cfg.InputFile)
			savedPage := filepath.Join(s.outputDir(cfg.InputFile), "saved", "page.html")
			writeFile(t, savedPage, "user saved page")

			tc.change(s, &cfg)
			s.mustRun(cfg)

			if !s.exists(sentinel) || !s.exists(savedPage) {
				t.Fatalf("user files did not survive %s (sentinel=%v saved=%v)", tc.name, s.exists(sentinel), s.exists(savedPage))
			}
			gotData, err := os.ReadFile(index)
			if err != nil {
				t.Fatalf("index.html after the second run: %v", err)
			}
			if gotReused := strings.Contains(string(gotData), marker); gotReused != tc.reused {
				t.Fatalf("output reused = %v, want %v %s", gotReused, tc.reused, tc.comment)
			}
			after, err := os.Stat(index)
			if err != nil {
				t.Fatalf("index.html stat after the second run: %v", err)
			}
			if tc.reused && !after.ModTime().Equal(before.ModTime()) {
				t.Error("a reused output had its index.html rewritten")
			}
			if rec := s.record(cfg.InputFile); rec == nil || rec.Options != outputpath.OptionsFor(cfg) {
				t.Errorf("record after the second run = %+v, want options %+v", rec, outputpath.OptionsFor(cfg))
			}
		})
	}
}

// -force rebuilds even when the output is reusable, keeps doing so on every run, and preserves
// user files placed inside the result folder (D2HTML-0392).
func TestSandboxForceAlwaysRebuilds(t *testing.T) {
	s := newPipelineSandbox(t)
	cfg := s.config(s.input("book.md", sandboxMarkdown))
	s.mustRun(cfg)
	userNotes := filepath.Join(s.outputDir(cfg.InputFile), "my notes.txt")
	savedPage := filepath.Join(s.outputDir(cfg.InputFile), "saved", "page.html")
	writeFile(t, userNotes, "personal notes")
	writeFile(t, savedPage, "saved html")

	forced := cfg
	forced.Force = true
	index := filepath.Join(s.outputDir(cfg.InputFile), "index.html")
	const marker = "<!-- sandbox-force-marker -->"
	for i := 1; i <= 2; i++ {
		if r := s.reuse(cfg); r != outputpath.ReuseOK {
			t.Fatalf("pass %d: output not reusable before -force (reason %v), the test proves nothing", i, r)
		}
		origIndex, err := os.ReadFile(index)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(index, append(origIndex, marker...), 0o644); err != nil {
			t.Fatal(err)
		}
		s.mustRun(forced)
		gotData, err := os.ReadFile(index)
		if err != nil {
			t.Fatalf("pass %d: -force left no index.html: %v", i, err)
		}
		if strings.Contains(string(gotData), marker) {
			t.Fatalf("pass %d: -force reused the output", i)
		}
		if !s.exists(userNotes) || !s.exists(savedPage) {
			t.Fatalf("pass %d: -force deleted user files (notes=%v saved=%v)", i, s.exists(userNotes), s.exists(savedPage))
		}
	}
	// -force is an execution switch: the rebuilt output stays reusable without it.
	if r := s.reuse(cfg); r != outputpath.ReuseOK {
		t.Errorf("output after -force is not reusable without it: reason %v", r)
	}
}

// Rebuilding a pre-manifest output (written by an older build with no file list) keeps user
// files intact and writes a manifest for subsequent rebuilds.
func TestSandboxPreManifestRebuildKeepsUserFiles(t *testing.T) {
	s := newPipelineSandbox(t)
	cfg := s.config(s.input("book.md", sandboxMarkdown))
	s.mustRun(cfg)
	out := s.outputDir(cfg.InputFile)
	if err := os.Remove(filepath.Join(out, outputpath.ManifestName)); err != nil {
		t.Fatal(err)
	}
	userNotes := filepath.Join(out, "my notes.txt")
	savedPage := filepath.Join(out, "saved", "page.html")
	writeFile(t, userNotes, "keep across upgrade")
	writeFile(t, savedPage, "keep subfolder")

	cfg.Force = true
	s.mustRun(cfg)
	if !s.exists(userNotes) || !s.exists(savedPage) {
		t.Fatalf("upgrade rebuild deleted user files (notes=%v saved=%v)", s.exists(userNotes), s.exists(savedPage))
	}
	if !s.exists(filepath.Join(out, outputpath.ManifestName)) {
		t.Fatal("rebuild did not create manifest file")
	}
}

// A failed rebuild preserves user files that were saved inside the output folder while still
// dropping the completion record.
func TestSandboxFailedRebuildKeepsUserFiles(t *testing.T) {
	s := newPipelineSandbox(t)
	in := s.input("notes.dat", "Plain text notes.\n\nSecond paragraph.\n")
	cfg := s.config(in)
	s.mustRun(cfg)
	out := s.outputDir(in)
	userNotes := filepath.Join(out, "my notes.txt")
	savedPage := filepath.Join(out, "saved", "page.html")
	writeFile(t, userNotes, "must survive failure")
	writeFile(t, savedPage, "must survive failure")

	s.rewrite(in, "PK\x03\x04 now a zip archive, not text")
	if code, err := s.run(cfg); code != ExitParse || err == nil {
		t.Fatalf("rebuild of a binary: code = %d, err = %v; want ExitParse", code, err)
	}
	if s.exists(filepath.Join(out, "index.html")) {
		t.Error("failed rebuild left previous index.html in place")
	}
	if rec := s.record(in); rec != nil {
		t.Errorf("failed rebuild left completion record: %+v", rec)
	}
	if !s.exists(userNotes) || !s.exists(savedPage) {
		t.Fatalf("failed rebuild deleted user files (notes=%v saved=%v)", s.exists(userNotes), s.exists(savedPage))
	}
}
