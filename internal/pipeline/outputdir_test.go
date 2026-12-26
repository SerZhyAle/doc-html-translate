package pipeline

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"doc-html-translate/internal/browser"
	"doc-html-translate/internal/config"
	"doc-html-translate/internal/epub"
	"doc-html-translate/internal/fsutil"
	"doc-html-translate/internal/i18n"
	"doc-html-translate/internal/outputpath"
)

func runOn(t *testing.T, input string, force bool) (int, error) {
	t.Helper()
	return NewRunner(config.Config{InputFile: input, NoOpen: true, NoTranslate: true, SinglePage: true, Force: force}).Run()
}

func writeFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustExist(t *testing.T, p string) {
	t.Helper()
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("%s missing: %v", p, err)
	}
}

func mustNotExist(t *testing.T, p string) {
	t.Helper()
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatalf("%s should not exist (err=%v)", p, err)
	}
}

// Reproduced data loss: a folder passed as input mapped its output onto itself and a
// failed plain-text read then deleted it recursively.
func TestRunRefusesFolderInputAndLeavesItIntact(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "photos")
	writeFile(t, filepath.Join(dir, "a.jpg"), "x")

	code, err := runOn(t, dir, false)
	if err == nil || code != ExitArgsError {
		t.Fatalf("code=%d err=%v, want an argument error", code, err)
	}
	mustExist(t, filepath.Join(dir, "a.jpg"))
}

func TestRunRefusesEmptyFile(t *testing.T) {
	in := filepath.Join(t.TempDir(), "empty.txt")
	writeFile(t, in, "")
	if code, err := runOn(t, in, false); err == nil || code != ExitArgsError {
		t.Fatalf("code=%d err=%v", code, err)
	}
}

// A failed conversion next to the user's own same-named folder used to delete it.
func TestFailedRunKeepsForeignSameNamedFolder(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "Tolkien.epub")
	writeFile(t, in, "not a zip")
	writeFile(t, filepath.Join(dir, "Tolkien", "notes.txt"), "mine")

	if _, err := runOn(t, in, false); err == nil {
		t.Fatal("corrupt epub converted")
	}
	mustExist(t, filepath.Join(dir, "Tolkien", "notes.txt"))
	mustNotExist(t, filepath.Join(dir, "Tolkien (epub)"))
}

// A pre-existing empty folder is used, but it was not this run's to remove.
func TestFailedRunEmptiesButKeepsPreexistingEmptyFolder(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "book.epub")
	writeFile(t, in, "not a zip")
	out := filepath.Join(dir, "book")
	if err := os.Mkdir(out, 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := runOn(t, in, false); err == nil {
		t.Fatal("corrupt epub converted")
	}
	entries, err := os.ReadDir(out)
	if err != nil {
		t.Fatalf("pre-existing folder removed: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("failed run left files behind: %v", entries)
	}
}

func TestFailedRunRemovesFolderItCreated(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "book.epub")
	writeFile(t, in, "not a zip")
	if _, err := runOn(t, in, false); err == nil {
		t.Fatal("corrupt epub converted")
	}
	mustNotExist(t, filepath.Join(dir, "book"))
}

func TestRunMarksReusesAndSeparatesOutputs(t *testing.T) {
	dir := t.TempDir()
	txt := filepath.Join(dir, "book.txt")
	writeFile(t, txt, "First paragraph.\n\nSecond paragraph.\n")
	out := filepath.Join(dir, "book")

	if code, err := runOn(t, txt, false); err != nil || code != ExitOK {
		t.Fatalf("convert: code=%d err=%v", code, err)
	}
	mustExist(t, filepath.Join(out, "index.html"))
	mustExist(t, filepath.Join(out, outputpath.MarkerName))
	mustExist(t, filepath.Join(out, outputpath.ManifestName))
	mustNotExist(t, filepath.Join(out, outputpath.LockName))

	// A user file survives both a reuse and a -force rebuild; replacing index.html proves
	// the forced rebuild actually ran.
	userFile := filepath.Join(out, "sentinel")
	writeFile(t, userFile, "keep me")
	if _, err := runOn(t, txt, false); err != nil {
		t.Fatalf("reuse: %v", err)
	}
	mustExist(t, userFile)
	writeFile(t, filepath.Join(out, "index.html"), "<!-- stale-before-force -->")
	if _, err := runOn(t, txt, true); err != nil {
		t.Fatalf("force: %v", err)
	}
	mustExist(t, userFile)
	if data, _ := os.ReadFile(filepath.Join(out, "index.html")); strings.Contains(string(data), "stale-before-force") {
		t.Fatal("-force did not rebuild index.html")
	}

	// A different document with the same base name gets its own folder.
	md := filepath.Join(dir, "book.md")
	writeFile(t, md, "# Other\n\nText.\n")
	if _, err := runOn(t, md, false); err != nil {
		t.Fatalf("md: %v", err)
	}
	mustExist(t, filepath.Join(dir, "book (md)", "index.html"))
	if data, _ := os.ReadFile(filepath.Join(out, "index.html")); !strings.Contains(string(data), "First paragraph") {
		t.Fatal("book.md overwrote book.txt's output")
	}
}

// Ticket 80: a user folder whose index.html merely mentions dht- (a saved DHT-22 page)
// used to read as a legacy output of ours, and a normal run emptied it. It is foreign:
// the run converts into a sibling and the folder survives, force included, because
// Resolve skips foreign content before -force is ever consulted.
func TestRunKeepsUserFolderMentioningDht(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "book.txt")
	writeFile(t, in, "First paragraph.\n\nSecond paragraph.\n")
	out := filepath.Join(dir, "book")
	writeFile(t, filepath.Join(out, "index.html"),
		`<!DOCTYPE html><html><body><p>dht-22 wiring notes and a photo</p></body></html>`)
	sentinel := filepath.Join(out, "wiring-photo.jpg")
	writeFile(t, sentinel, "keep")

	for _, force := range []bool{false, true} {
		if code, err := runOn(t, in, force); err != nil || code != ExitOK {
			t.Fatalf("force=%v: code=%d err=%v", force, code, err)
		}
		mustExist(t, sentinel)
		data, err := os.ReadFile(filepath.Join(out, "index.html"))
		if err != nil {
			t.Fatalf("force=%v: user page removed: %v", force, err)
		}
		if strings.Contains(string(data), "First paragraph") {
			t.Fatalf("force=%v: the run wrote into the user folder", force)
		}
		mustExist(t, filepath.Join(dir, "book (txt)", "index.html"))
	}
}

// A real legacy output (pre-marker, pre-manifest, generator-shaped) is still recognised and
// rebuilt in place by a normal run: the marker and file list appear, and files without a
// manifest entry are kept rather than silently deleted.
func TestRunRebuildsLegacyOutput(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "book.txt")
	writeFile(t, in, "First paragraph.\n\nSecond paragraph.\n")
	out := filepath.Join(dir, "book")
	writeFile(t, filepath.Join(out, "index.html"),
		`<html><head><style>nav a{color:var(--dht-link)}</style></head>`+
			`<body><nav><span class="nav-file" title="book.txt">book.txt</span></nav></body></html>`)
	extra := filepath.Join(out, "part-2.html")
	writeFile(t, extra, "old page")

	if code, err := runOn(t, in, false); err != nil || code != ExitOK {
		t.Fatalf("rebuild: code=%d err=%v", code, err)
	}
	mustExist(t, extra)
	mustExist(t, filepath.Join(out, outputpath.MarkerName))
	mustExist(t, filepath.Join(out, outputpath.ManifestName))
	if data, _ := os.ReadFile(filepath.Join(out, "index.html")); !strings.Contains(string(data), "First paragraph") {
		t.Fatal("legacy output not rebuilt")
	}
}

// A run that cannot take the lock must neither write nor delete anything.
func TestRunRefusesLockedOutputWithoutTouchingIt(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "book.epub")
	writeFile(t, in, "not a zip")
	out := filepath.Join(dir, "book")
	if err := os.Mkdir(out, 0o755); err != nil {
		t.Fatal(err)
	}
	// Another live run of this same book is mid-conversion here.
	if err := outputpath.WriteMarker(out, in); err != nil {
		t.Fatal(err)
	}
	lock, err := outputpath.AcquireLock(out)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	writeFile(t, filepath.Join(out, "in-progress.html"), "")

	for _, force := range []bool{false, true} {
		if code, err := runOn(t, in, force); err == nil || code != ExitIOError {
			t.Fatalf("force=%v: code=%d err=%v, want a lock refusal", force, code, err)
		}
		mustExist(t, filepath.Join(out, "in-progress.html"))
	}

	// Its index.html may already exist; reuse must not open a half-written output.
	writeFile(t, filepath.Join(out, "index.html"), "")
	if code, err := runOn(t, in, false); err == nil || code != ExitIOError {
		t.Fatalf("reuse: code=%d err=%v, want a lock refusal", code, err)
	}
}

func TestFormatOutputDirError(t *testing.T) {
	origLang := i18n.Language()
	t.Cleanup(func() { i18n.SetLanguage(origLang) })

	targetDir := filepath.Join(t.TempDir(), "book")
	parent := fsutil.FormatLocation(filepath.Dir(targetDir))

	cases := []struct {
		name         string
		lang         string
		action       string
		err          error
		parentExists bool
		wantParts    []string
		wantNot      []string
		wantIOErr    bool
	}{
		{
			name:         "permission denied en",
			lang:         "en",
			action:       "create output dir",
			err:          &os.PathError{Op: "mkdir", Path: targetDir, Err: os.ErrPermission},
			parentExists: true,
			wantParts:    []string{parent, "read-only or protected", "Output folder", "--folder"},
			wantNot:      []string{"create output dir", "permission denied"},
			wantIOErr:    true,
		},
		{
			name:         "permission denied uk",
			lang:         "uk",
			action:       "create output parent",
			err:          &os.PathError{Op: "mkdir", Path: targetDir, Err: os.ErrPermission},
			parentExists: false,
			wantParts:    []string{parent, "лише для читання або захищена", "--folder"},
			wantNot:      []string{"create output parent"},
			wantIOErr:    true,
		},
		{
			name:         "permission denied ru",
			lang:         "ru",
			action:       "create output dir",
			err:          &os.PathError{Op: "mkdir", Path: targetDir, Err: os.ErrPermission},
			parentExists: true,
			wantParts:    []string{parent, "только для чтения или защищена", "--folder"},
			wantNot:      []string{"create output dir"},
			wantIOErr:    true,
		},
		{
			name:         "controlled folder access not exist with existing parent",
			lang:         "en",
			action:       "create output dir",
			err:          &os.PathError{Op: "mkdir", Path: targetDir, Err: os.ErrNotExist},
			parentExists: true,
			wantParts:    []string{parent, "read-only or protected", "Output folder", "--folder"},
			wantNot:      []string{"cannot find the file specified", "create output dir"},
			wantIOErr:    true,
		},
		{
			name:         "missing parent not exist stays raw",
			lang:         "en",
			action:       "create output parent",
			err:          &os.PathError{Op: "mkdir", Path: filepath.Dir(targetDir), Err: os.ErrNotExist},
			parentExists: false,
			wantParts:    []string{"create output parent"},
			wantIOErr:    false,
		},
		{
			name:         "disk full reuses localized message",
			lang:         "en",
			action:       "create output dir",
			err:          &os.PathError{Op: "mkdir", Path: targetDir, Err: testNoSpaceCode()},
			parentExists: true,
			wantParts:    []string{"full", "free space"},
			wantIOErr:    true,
		},
		{
			name:         "unrelated error stays wrapped",
			lang:         "en",
			action:       "create output dir",
			err:          errors.New("unexpected"),
			parentExists: true,
			wantParts:    []string{"create output dir", "unexpected"},
			wantIOErr:    false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			i18n.SetLanguage(tc.lang)
			got := formatOutputDirError(tc.action, targetDir, tc.err, tc.parentExists)
			if got == nil {
				t.Fatal("got nil error")
			}
			msg := got.Error()
			for _, part := range tc.wantParts {
				if !strings.Contains(msg, part) {
					t.Errorf("err = %q, want substring %q", msg, part)
				}
			}
			for _, bad := range tc.wantNot {
				if strings.Contains(msg, bad) {
					t.Errorf("err = %q, must not contain %q", msg, bad)
				}
			}
			if !errors.Is(got, tc.err) {
				t.Errorf("err %v does not unwrap to %v", got, tc.err)
			}
			var ioErr *fsutil.IOError
			if gotIO := errors.As(got, &ioErr); gotIO != tc.wantIOErr {
				t.Errorf("errors.As(*fsutil.IOError) = %v, want %v", gotIO, tc.wantIOErr)
			}
		})
	}
}

func TestRunRefusesLongOutputPathAndConvertsWithShortFolder(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows browser path limit applies on Windows")
	}
	origLang := i18n.Language()
	t.Cleanup(func() { i18n.SetLanguage(origLang) })

	root := t.TempDir()
	deep := root
	for len([]rune(deep)) < 280 {
		deep = filepath.Join(deep, "очень длинная папка с книгами")
	}
	src := filepath.Join(deep, "LongPathBook.txt")
	writeFile(t, src, "First paragraph.\n\nSecond paragraph.\n")
	outBeside := filepath.Join(deep, "LongPathBook")

	// Verb mode refuses with ExitIOError and names --folder and the 259 limit.
	i18n.SetLanguage("en")
	code, err := NewRunner(config.Config{
		InputFile:   src,
		NoOpen:      true,
		NoTranslate: true,
		SinglePage:  true,
		VerbMode:    true,
	}).Run()
	if code != ExitIOError || err == nil || !errors.Is(err, browser.ErrPathTooLong) {
		t.Fatalf("verb long path: code=%d err=%v, want ExitIOError wrapping ErrPathTooLong", code, err)
	}
	if !strings.Contains(err.Error(), "259") || !strings.Contains(err.Error(), "--folder") {
		t.Errorf("verb err = %q, want 259 and --folder", err.Error())
	}
	mustNotExist(t, outBeside)

	// Legacy mode names -folder and localizes into Russian.
	i18n.SetLanguage("ru")
	code, err = NewRunner(config.Config{
		InputFile:   src,
		NoOpen:      true,
		NoTranslate: true,
		SinglePage:  true,
		VerbMode:    false,
	}).Run()
	if code != ExitIOError || err == nil || !errors.Is(err, browser.ErrPathTooLong) {
		t.Fatalf("legacy long path: code=%d err=%v, want ExitIOError wrapping ErrPathTooLong", code, err)
	}
	if !strings.Contains(err.Error(), "259") || !strings.Contains(err.Error(), "-folder") || strings.Contains(err.Error(), "--folder") {
		t.Errorf("legacy ru err = %q, want 259 and -folder", err.Error())
	}
	if !strings.Contains(err.Error(), "браузера") {
		t.Errorf("legacy ru err = %q, want localized Russian message", err.Error())
	}

	// Passing a short --folder converts the very same deep-path source cleanly.
	i18n.SetLanguage("en")
	shortOut := filepath.Join(t.TempDir(), "out")
	code, err = NewRunner(config.Config{
		InputFile:    src,
		OutputFolder: shortOut,
		NoOpen:       true,
		NoTranslate:  true,
		SinglePage:   true,
		VerbMode:     true,
	}).Run()
	if code != ExitOK || err != nil {
		t.Fatalf("short folder convert: code=%d err=%v", code, err)
	}
	data, rerr := os.ReadFile(filepath.Join(shortOut, "LongPathBook", "index.html"))
	if rerr != nil {
		t.Fatalf("read short-folder index.html: %v", rerr)
	}
	if !strings.Contains(string(data), "First paragraph.") {
		t.Error("converted index.html is missing the book text")
	}
}

func TestFirstOverlongPagePathCatchesNestedChapter(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows browser path limit applies on Windows")
	}
	// Output dir is 235 chars -> index.html is 246 chars (fits), but OEBPS/Text/chapter01.html is 262 chars (over 259).
	prefix := `C:\`
	outDir := prefix + strings.Repeat("a", 235-len(prefix))
	book := &epub.Book{
		BasePath: "OEBPS",
		Manifest: []epub.ManifestItem{{ID: "ch1", Href: "Text/chapter01_longname.html", MediaType: "application/xhtml+xml"}},
		Spine:    []epub.SpineItem{{IDRef: "ch1"}},
	}
	if got := firstOverlongPagePath(outDir, book, true); got != "" {
		t.Errorf("singlePage=true: got %q, want empty (index.html fits)", got)
	}
	got := firstOverlongPagePath(outDir, book, false)
	if got == "" {
		t.Fatal("singlePage=false: expected overlong chapter path to be caught")
	}
	if !strings.HasSuffix(got, "chapter01_longname.html") {
		t.Errorf("got %q, want chapter01_longname.html suffix", got)
	}
}
