package mobi

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"doc-html-translate/internal/epub"
	"doc-html-translate/internal/procrun"
)

func stubCalibre(t *testing.T, bin string, fn func(ctx context.Context, bin, mobiPath, outputDir string) (*epub.Book, error)) {
	t.Helper()
	origFind := findEbookConvertFn
	origRun := runCalibreFn
	findEbookConvertFn = func() string { return bin }
	runCalibreFn = fn
	t.Cleanup(func() {
		findEbookConvertFn = origFind
		runCalibreFn = origRun
	})
}

func disableCalibre(t *testing.T) {
	t.Helper()
	stubCalibre(t, "", func(ctx context.Context, bin, mobiPath, outputDir string) (*epub.Book, error) {
		t.Fatalf("unexpected Calibre fallback invocation with bin=%q", bin)
		return nil, errors.New("unexpected Calibre call")
	})
}

func writeTempPDB(t *testing.T, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatalf("write %s: %v", p, err)
	}
	return p
}

func buildCutoverMOBI6PDB() []byte {
	ch1 := `<html><body><h1>Chapter One</h1><p><img recindex="1" alt="Pic"/></p>`
	ch2 := `<mbp:pagebreak/><h2>Chapter Two</h2><p>Second chapter text.</p></body></html>`
	fullHTML := ch1 + ch2
	ch2Off := uint32(strings.Index(fullHTML, "<h2>"))
	ncxRecs := buildMOBI6NCXRecordsWithCNCX([]struct {
		label        string
		offset       uint32
		headingLevel uint32
		parent       int
		firstChild   int
		lastChild    int
	}{
		{label: "Chapter One", offset: uint32(strings.Index(fullHTML, "<h1>")), headingLevel: 0, parent: -1, firstChild: -1, lastChild: -1},
		{label: "Chapter Two", offset: ch2Off, headingLevel: 0, parent: -1, firstChild: -1, lastChild: -1},
	})

	recs := [][]byte{nil, []byte(fullHTML)}
	indxStart := uint32(len(recs))
	recs = append(recs, ncxRecs...)
	resStart := uint32(len(recs))
	recs = append(recs, testMOBI6PNG)
	recs[0] = buildRecord0(record0Opts{
		compression:    compressionNone,
		numTextRecords: 1,
		encoding:       encodingUTF8,
		version:        6,
		indx:           indxStart,
		resourceStart:  resStart,
		exth: []exthSpec{
			exthStr(503, "Native MOBI6 Book"),
			exthStr(524, "en-US"),
		},
	})
	return buildSyntheticPDB("CutoverM6", bookMobiMagic, recs)
}

func buildCutoverKF8PDB() []byte {
	skel := `<html><head><link rel="stylesheet" href="kindle:flow:0001?mime=text/css"/></head><body></body></html>`
	frag := `<h1>KF8 Chapter</h1><p><img src="kindle:embed:0001?mime=image/png"/></p>`
	insertOff := uint64(strings.Index(skel, "</body>"))
	flow0 := skel + frag
	cssFlow := `body { margin: 0; }`
	rawStream := flow0 + cssFlow

	fdstRec := buildKF8FDSTRecord([][2]uint32{
		{0, uint32(len(flow0))},
		{uint32(len(flow0)), uint32(len(rawStream))},
	})
	skelRecs := buildKF8SkelRecords([]struct {
		name    string
		numFrag uint32
		offset  uint32
		length  uint32
	}{
		{name: "SKEL0000000000", numFrag: 1, offset: 0, length: uint32(len(skel))},
	})
	fragRecs := buildKF8FragRecords([]struct {
		insertOffset uint64
		fid          uint32
		offset       uint32
		length       uint32
	}{
		{insertOffset: insertOff, fid: 0, offset: 0, length: uint32(len(frag))},
	})
	ncxLabels := []string{"KF8 Chapter"}
	ncxOffs := buildKF8CNCXOffsets(ncxLabels)
	ncxRecs := buildKF8INDXRecords(kf8TestINDXSpec{
		numCtrl: 2,
		tags: [][4]byte{
			{3, 1, 0x01, 0},
			{4, 1, 0x02, 0},
			{6, 2, 0x04, 0},
			{0, 0, 0x00, 1},
			{21, 1, 0x01, 0},
			{22, 1, 0x02, 0},
		},
		cncx: ncxLabels,
		entries: []kf8TestINDXEntry{
			{name: "00", ctrl: []byte{0x07, 0x00}, vals: [][]byte{putVarLen(ncxOffs[0]), putVarLen(0), putVarLen(0), putVarLen(0)}},
		},
	})

	recs := [][]byte{nil, []byte(rawStream), fdstRec}
	skelIdx := uint32(len(recs))
	recs = append(recs, skelRecs...)
	fragIdx := uint32(len(recs))
	recs = append(recs, fragRecs...)
	ncxIdx := uint32(len(recs))
	recs = append(recs, ncxRecs...)
	resStart := uint32(len(recs))
	recs = append(recs, testMOBI6PNG)
	recs[0] = buildRecord0(record0Opts{
		compression:    compressionNone,
		numTextRecords: 1,
		encoding:       encodingUTF8,
		version:        8,
		resourceStart:  resStart,
		indx:           ncxIdx,
		fdst:           2,
		numFdst:        2,
		skel:           skelIdx,
		frag:           fragIdx,
		exth: []exthSpec{
			exthStr(503, "Native KF8 Book"),
			exthStr(524, "en"),
		},
	})
	return buildSyntheticPDB("CutoverKF8", bookMobiMagic, recs)
}

func TestExtract_NativeMOBI6WithoutCalibre(t *testing.T) {
	disableCalibre(t)
	mobiPath := writeTempPDB(t, "book.mobi", buildCutoverMOBI6PDB())
	outDir := t.TempDir()

	book, err := Extract(context.Background(), mobiPath, outDir)
	if err != nil {
		t.Fatalf("Extract MOBI6: %v", err)
	}
	if book.Title != "Native MOBI6 Book" {
		t.Errorf("Title = %q, want %q", book.Title, "Native MOBI6 Book")
	}
	if book.Language != "en-US" {
		t.Errorf("Language = %q, want %q", book.Language, "en-US")
	}
	if len(book.Spine) != 2 {
		t.Fatalf("len(Spine) = %d, want 2", len(book.Spine))
	}
	if len(book.TOC) != 2 {
		t.Fatalf("len(TOC) = %d, want 2", len(book.TOC))
	}
	var hasImg bool
	for _, item := range book.Manifest {
		if strings.HasPrefix(item.MediaType, "image/") {
			if fi, err := os.Stat(filepath.Join(outDir, item.Href)); err != nil || fi.Size() == 0 {
				t.Fatalf("image %s missing or empty: err=%v", item.Href, err)
			}
			hasImg = true
		}
	}
	if !hasImg {
		t.Fatal("expected at least one extracted image in Manifest")
	}
}

func TestExtract_NativeKF8WithoutCalibre(t *testing.T) {
	disableCalibre(t)
	azw3Path := writeTempPDB(t, "book.azw3", buildCutoverKF8PDB())
	outDir := t.TempDir()

	book, err := Extract(context.Background(), azw3Path, outDir)
	if err != nil {
		t.Fatalf("Extract KF8: %v", err)
	}
	if book.Title != "Native KF8 Book" {
		t.Errorf("Title = %q, want %q", book.Title, "Native KF8 Book")
	}
	if book.Language != "en" {
		t.Errorf("Language = %q, want %q", book.Language, "en")
	}
	if len(book.Spine) != 1 {
		t.Fatalf("len(Spine) = %d, want 1", len(book.Spine))
	}
	if len(book.TOC) != 1 {
		t.Fatalf("len(TOC) = %d, want 1", len(book.TOC))
	}
	var hasCSS, hasImg bool
	for _, item := range book.Manifest {
		if fi, err := os.Stat(filepath.Join(outDir, item.Href)); err != nil || fi.Size() == 0 {
			t.Fatalf("asset %s missing or empty: err=%v", item.Href, err)
		}
		if item.MediaType == "text/css" {
			hasCSS = true
		}
		if strings.HasPrefix(item.MediaType, "image/") {
			hasImg = true
		}
	}
	if !hasCSS || !hasImg {
		t.Fatalf("expected CSS and image assets, got css=%v img=%v", hasCSS, hasImg)
	}
}

func TestExtract_ComboKF8FailFallsBackToMOBI6(t *testing.T) {
	disableCalibre(t)

	mobiHTML := `<html><body><h1>Fallback MOBI6</h1><p>Content survives KF8 failure.</p></body></html>`
	makeCombo := func(kf8Rec0 []byte) []byte {
		mobiRec0 := buildRecord0(record0Opts{
			compression:    compressionNone,
			numTextRecords: 1,
			encoding:       encodingUTF8,
			version:        6,
			exth: []exthSpec{
				exthStr(503, "Combo Fallback Book"),
				exthStr(524, "en"),
				exthUint32(121, 2),
			},
		})
		return buildSyntheticPDB("ComboFB", bookMobiMagic, [][]byte{
			mobiRec0,
			[]byte(mobiHTML),
			kf8Rec0,
		})
	}

	t.Run("kf8_open_failure", func(t *testing.T) {
		badKF8Rec0 := buildRecord0(record0Opts{
			compression:    999, // unsupported compression, non-DRM
			numTextRecords: 1,
			encoding:       encodingUTF8,
			version:        8,
		})
		path := writeTempPDB(t, "combo_open_fail.azw3", makeCombo(badKF8Rec0))
		outDir := t.TempDir()
		sentinel := filepath.Join(outDir, "user-note.txt")
		if err := os.WriteFile(sentinel, []byte("keep"), 0o600); err != nil {
			t.Fatal(err)
		}

		book, err := Extract(context.Background(), path, outDir)
		if err != nil {
			t.Fatalf("expected MOBI6 fallback success, got %v", err)
		}
		if book.Title != "Combo Fallback Book" {
			t.Errorf("Title = %q, want %q", book.Title, "Combo Fallback Book")
		}
		if _, err := os.Stat(sentinel); err != nil {
			t.Fatalf("pre-existing sentinel removed: %v", err)
		}
	})

	t.Run("kf8_extract_failure", func(t *testing.T) {
		// Opens cleanly as KF8 (version=8, valid encoding/compression) but lacks SKEL/FRAG.
		kf8Rec0 := buildRecord0(record0Opts{
			compression:    compressionNone,
			numTextRecords: 1,
			encoding:       encodingUTF8,
			version:        8,
		})
		path := writeTempPDB(t, "combo_extract_fail.azw3", makeCombo(kf8Rec0))
		outDir := t.TempDir()
		sentinel := filepath.Join(outDir, ".doc-html-translate.lock")
		if err := os.WriteFile(sentinel, []byte("lock"), 0o600); err != nil {
			t.Fatal(err)
		}

		book, err := Extract(context.Background(), path, outDir)
		if err != nil {
			t.Fatalf("expected MOBI6 fallback success, got %v", err)
		}
		if book.Title != "Combo Fallback Book" {
			t.Errorf("Title = %q, want %q", book.Title, "Combo Fallback Book")
		}
		ch, err := os.ReadFile(filepath.Join(outDir, book.SpineHrefs()[0]))
		if err != nil {
			t.Fatalf("read fallback chapter: %v", err)
		}
		if !strings.Contains(string(ch), "Fallback MOBI6") {
			t.Fatalf("fallback chapter missing MOBI6 text:\n%s", string(ch))
		}
		if _, err := os.Stat(sentinel); err != nil {
			t.Fatalf("pre-existing sentinel removed: %v", err)
		}
	})
}

func TestExtract_DRMRefusalNeverCallsCalibre(t *testing.T) {
	var called bool
	stubCalibre(t, "/fake/ebook-convert", func(ctx context.Context, bin, mobiPath, outputDir string) (*epub.Book, error) {
		called = true
		return &epub.Book{Title: "Should Not Run"}, nil
	})

	cases := []struct {
		name string
		data []byte
	}{
		{
			name: "encrypted_mobi6",
			data: buildSyntheticPDB("DRM6", bookMobiMagic, [][]byte{
				buildRecord0(record0Opts{compression: compressionPalmDOC, version: 6, encryption: 2}),
				[]byte("cipher"),
			}),
		},
		{
			name: "encrypted_kf8",
			data: buildSyntheticPDB("DRM8", bookMobiMagic, [][]byte{
				buildRecord0(record0Opts{compression: compressionNone, version: 8, encryption: 2}),
				[]byte("cipher"),
			}),
		},
		{
			name: "combo_encrypted_kf8_boundary",
			data: buildSyntheticPDB("DRMCombo", bookMobiMagic, [][]byte{
				buildRecord0(record0Opts{compression: compressionNone, version: 6, exth: []exthSpec{exthUint32(121, 1)}}),
				buildRecord0(record0Opts{compression: compressionNone, version: 8, encryption: 1}),
			}),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			called = false
			path := writeTempPDB(t, tc.name+".mobi", tc.data)
			_, err := Extract(context.Background(), path, t.TempDir())
			if !errors.Is(err, epub.ErrProtected) {
				t.Fatalf("err = %v, want epub.ErrProtected", err)
			}
			if called {
				t.Fatal("Calibre fallback must never be invoked for DRM-protected files")
			}
		})
	}
}

func TestExtract_NonDRMFallbackWhenCalibrePresent(t *testing.T) {
	badPath := writeTempPDB(t, "corrupt.mobi", []byte("PalmDOC dummy"))

	t.Run("fallback_succeeds_and_preserves_sentinels", func(t *testing.T) {
		outDir := t.TempDir()
		lockPath := filepath.Join(outDir, ".doc-html-translate.lock")
		notePath := filepath.Join(outDir, "user-note.txt")
		if err := os.WriteFile(lockPath, []byte("lock"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(notePath, []byte("user"), 0o600); err != nil {
			t.Fatal(err)
		}

		// Also confirm cleanPartialNativeFiles removes only newly created entries.
		before, existed := snapshotOutputDir(outDir)
		if !existed {
			t.Fatal("expected outDir to exist")
		}
		partialFile := filepath.Join(outDir, "partial_chapter_001.html")
		partialDir := filepath.Join(outDir, "partial_assets")
		if err := os.WriteFile(partialFile, []byte("<html/>"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(partialDir, 0o755); err != nil {
			t.Fatal(err)
		}
		cleanPartialNativeFiles(outDir, before, existed)
		if _, err := os.Stat(partialFile); !os.IsNotExist(err) {
			t.Fatalf("expected partial file removed, err=%v", err)
		}
		if _, err := os.Stat(partialDir); !os.IsNotExist(err) {
			t.Fatalf("expected partial dir removed, err=%v", err)
		}
		for _, keep := range []string{lockPath, notePath} {
			if _, err := os.Stat(keep); err != nil {
				t.Fatalf("expected pre-existing file %s kept, err=%v", keep, err)
			}
		}

		var gotBin string
		stubCalibre(t, "/fake/ebook-convert", func(ctx context.Context, bin, mobiPath, outputDir string) (*epub.Book, error) {
			gotBin = bin
			return &epub.Book{Title: "Calibre Recovered"}, nil
		})

		book, err := Extract(context.Background(), badPath, outDir)
		if err != nil {
			t.Fatalf("Extract with Calibre fallback: %v", err)
		}
		if gotBin != "/fake/ebook-convert" {
			t.Errorf("bin = %q, want %q", gotBin, "/fake/ebook-convert")
		}
		if book.Title != "Calibre Recovered" {
			t.Errorf("Title = %q, want %q", book.Title, "Calibre Recovered")
		}
		for _, keep := range []string{lockPath, notePath} {
			if _, err := os.Stat(keep); err != nil {
				t.Fatalf("expected pre-existing file %s kept after fallback, err=%v", keep, err)
			}
		}
	})

	t.Run("fallback_error_wrapped", func(t *testing.T) {
		stubCalibre(t, "/fake/ebook-convert", func(ctx context.Context, bin, mobiPath, outputDir string) (*epub.Book, error) {
			return nil, errors.New("mock calibre failure")
		})
		_, err := Extract(context.Background(), badPath, t.TempDir())
		if err == nil {
			t.Fatal("expected error when both native and Calibre fail")
		}
		msg := err.Error()
		if !strings.Contains(msg, "built-in MOBI parser failed") || !strings.Contains(msg, "Calibre fallback failed") {
			t.Fatalf("unexpected wrapped error: %v", err)
		}
	})

	t.Run("fallback_timeout_passthrough", func(t *testing.T) {
		stubCalibre(t, "/fake/ebook-convert", func(ctx context.Context, bin, mobiPath, outputDir string) (*epub.Book, error) {
			return nil, fmt.Errorf("timed out: %w", procrun.ErrTimeout)
		})
		_, err := Extract(context.Background(), badPath, t.TempDir())
		if !errors.Is(err, procrun.ErrTimeout) {
			t.Fatalf("expected procrun.ErrTimeout, got %v", err)
		}
	})
}

func TestExtract_NonDRMErrorWhenCalibreAbsent(t *testing.T) {
	disableCalibre(t)
	badPath := writeTempPDB(t, "corrupt.mobi", []byte("PalmDOC dummy"))

	_, err := Extract(context.Background(), badPath, t.TempDir())
	if err == nil {
		t.Fatal("expected error for invalid non-DRM MOBI, got nil")
	}
	if !errors.Is(err, ErrInvalidMOBI) {
		t.Fatalf("expected ErrInvalidMOBI, got %v", err)
	}
	if strings.Contains(strings.ToLower(err.Error()), "calibre") {
		t.Errorf("error must not falsely demand Calibre: %v", err)
	}
}

func TestExtract_FileNotFound(t *testing.T) {
	var called bool
	stubCalibre(t, "/fake/ebook-convert", func(ctx context.Context, bin, mobiPath, outputDir string) (*epub.Book, error) {
		called = true
		return nil, errors.New("should not run")
	})

	missing := filepath.Join(t.TempDir(), "does-not-exist.mobi")
	_, err := Extract(context.Background(), missing, t.TempDir())
	if err == nil {
		t.Fatal("expected error for non-existent file, got nil")
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected os.ErrNotExist, got %v", err)
	}
	if called {
		t.Fatal("Calibre fallback must not be invoked for missing file")
	}
}

func TestExtract_TestDocParity(t *testing.T) {
	disableCalibre(t)

	samples := []struct {
		name string
		rel  string
	}{
		{name: "mobi_alice", rel: filepath.Join("..", "..", "test_doc", "mobi_Alice-in-Wonderland.mobi")},
		{name: "azw3_alice", rel: filepath.Join("..", "..", "test_doc", "azw3_Alice-in-Wonderland.azw3")},
	}

	for _, sc := range samples {
		t.Run(sc.name, func(t *testing.T) {
			if _, err := os.Stat(sc.rel); os.IsNotExist(err) {
				t.Skipf("%s not present", sc.rel)
			}
			outDir := t.TempDir()
			book, err := Extract(context.Background(), sc.rel, outDir)
			if err != nil {
				t.Fatalf("Extract(%s): %v", sc.rel, err)
			}
			if strings.TrimSpace(book.Title) == "" || !strings.Contains(strings.ToLower(book.Title), "alice") {
				t.Errorf("unexpected Title = %q (want non-empty containing 'alice')", book.Title)
			}
			if strings.TrimSpace(book.Language) == "" {
				t.Error("expected non-empty Language")
			}
			if len(book.Spine) < 2 {
				t.Fatalf("expected multiple spine chapters, got %d", len(book.Spine))
			}

			chapterHTML := make(map[string]string, len(book.Spine))
			for _, href := range book.SpineHrefs() {
				data, err := os.ReadFile(filepath.Join(outDir, href))
				if err != nil || len(data) == 0 {
					t.Fatalf("chapter %s missing or empty: err=%v len=%d", href, err, len(data))
				}
				text := string(data)
				if !strings.Contains(strings.ToLower(text), `<meta charset="utf-8"`) {
					t.Fatalf("chapter %s missing UTF-8 meta tag", href)
				}
				chapterHTML[href] = text
			}

			var imgCount int
			for _, item := range book.Manifest {
				if strings.HasPrefix(item.MediaType, "image/") {
					fi, err := os.Stat(filepath.Join(outDir, item.Href))
					if err != nil || fi.Size() == 0 {
						t.Fatalf("image %s missing or empty: err=%v", item.Href, err)
					}
					imgCount++
				}
			}
			if imgCount == 0 {
				t.Fatal("expected at least one extracted image in Manifest")
			}

			if len(book.TOC) == 0 {
				t.Fatal("expected non-empty TOC")
			}
			var verifyTOC func([]epub.TOCEntry)
			verifyTOC = func(entries []epub.TOCEntry) {
				for _, e := range entries {
					if e.Href != "" {
						file, frag, hasFrag := strings.Cut(e.Href, "#")
						text, ok := chapterHTML[file]
						if !ok {
							t.Fatalf("TOC entry %q points to unknown chapter %q", e.Title, e.Href)
						}
						if hasFrag && frag != "" {
							dq := fmt.Sprintf(`id="%s"`, frag)
							sq := fmt.Sprintf(`id='%s'`, frag)
							if !strings.Contains(text, dq) && !strings.Contains(text, sq) {
								t.Fatalf("TOC entry %q fragment #%s not found in %s", e.Title, frag, file)
							}
						}
					}
					verifyTOC(e.Children)
				}
			}
			verifyTOC(book.TOC)
		})
	}
}
