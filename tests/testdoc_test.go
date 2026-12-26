package tests

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"doc-html-translate/internal/comic"
	"doc-html-translate/internal/config"
	"doc-html-translate/internal/pipeline"

	"github.com/nwaples/rardecode/v2"
)

// sampleMaxBytes caps the size of a single sample the corpus test will convert.
// A pathological local fixture (e.g. a ~400 MB, 2300-page scan) exhausts the
// 32-bit build's address space during conversion; this test validates format
// handling, not the memory ceiling, so oversized inputs are skipped rather than
// OOM-crashing the whole run. Override with DOC_HTML_TEST_MAX_MB (0 disables).
func sampleMaxBytes() int64 {
	maxMB := int64(200)
	if v := os.Getenv("DOC_HTML_TEST_MAX_MB"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n >= 0 {
			maxMB = n
		}
	}
	return maxMB * 1024 * 1024
}

// comicSamplePages is how many pages of a comic archive the corpus test converts. A comic is recognised page by
// page, so whole archives took 850 s of a 963 s run (D2HTML-0278); the first pages take the same path through
// the reader, the recognition and the index. Override with DOC_HTML_TEST_COMIC_PAGES (0 converts whole comics).
func comicSamplePages() int {
	if v := os.Getenv("DOC_HTML_TEST_COMIC_PAGES"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			return n
		}
	}
	return 3
}

// shortComic returns a copy of a comic archive, under the same name in a temporary folder, that holds its first
// page images; the sample itself is only read. Zip, tar, 7z and RAR containers are each shortened in their own
// container format; any unreadable container comes back as it is.
func shortComic(t *testing.T, path string, pages int) string {
	t.Helper()
	short := filepath.Join(t.TempDir(), filepath.Base(path))
	for _, copyPages := range []func(src, dst string, pages int) (int, error){shortZip, shortTar, short7z, shortRar} {
		if n, err := copyPages(path, short, pages); err == nil && n > 0 {
			t.Logf("converting the first %d page(s) of %s", n, filepath.Base(path))
			return short
		}
		_ = os.Remove(short)
	}
	return path
}

// isSamplePage matches the archive entries internal/comic reads as pages.
func isSamplePage(name string) bool {
	base := name[strings.LastIndexAny(name, `/\`)+1:]
	if strings.HasPrefix(base, ".") || strings.Contains(name, "__MACOSX") {
		return false
	}
	switch strings.ToLower(filepath.Ext(base)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".jxl":
		return true
	}
	return false
}

func shortZip(src, dst string, pages int) (copied int, err error) {
	r, err := zip.OpenReader(src)
	if err != nil {
		return 0, err
	}
	defer func() { _ = r.Close() }()
	out, err := os.Create(dst)
	if err != nil {
		return 0, err
	}
	w := zip.NewWriter(out)
	defer func() { err = errors.Join(err, w.Close(), out.Close()) }()
	for _, f := range r.File {
		if copied == pages {
			break
		}
		if !f.Mode().IsRegular() || !isSamplePage(f.Name) {
			continue
		}
		if err := w.Copy(f); err != nil {
			return copied, err
		}
		copied++
	}
	return copied, nil
}

func shortTar(src, dst string, pages int) (copied int, err error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer func() { _ = in.Close() }()
	out, err := os.Create(dst)
	if err != nil {
		return 0, err
	}
	r, w := tar.NewReader(in), tar.NewWriter(out)
	defer func() { err = errors.Join(err, w.Close(), out.Close()) }()
	for copied < pages {
		hdr, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return copied, err
		}
		if hdr.Typeflag != tar.TypeReg || !isSamplePage(hdr.Name) {
			continue
		}
		if err := w.WriteHeader(hdr); err != nil {
			return copied, err
		}
		if _, err := io.Copy(w, r); err != nil {
			return copied, err
		}
		copied++
	}
	return copied, nil
}

func hasMagic(path string, magic []byte) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, len(magic))
	n, _ := io.ReadFull(f, buf)
	return n == len(magic) && bytes.Equal(buf, magic)
}

func sevenZipTestArgs(cmd string, rest ...string) []string {
	args := []string{cmd, "-bd"}
	if runtime.GOOS == "windows" {
		args = append(args, "-sccUTF-8")
	}
	return append(args, rest...)
}

func parseSevenZipTestPages(out string, limit int) []string {
	type entry struct {
		path string
		dir  bool
		link bool
	}
	var items []entry
	var cur *entry
	started := false
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
		if !started {
			started = strings.TrimSpace(line) == "----------"
			continue
		}
		key, val, ok := strings.Cut(line, " = ")
		if !ok {
			continue
		}
		switch key {
		case "Path":
			items = append(items, entry{path: val})
			cur = &items[len(items)-1]
		case "Folder":
			if cur != nil && val == "+" {
				cur.dir = true
			}
		case "Attributes":
			if cur != nil {
				if strings.HasPrefix(val, "D") {
					cur.dir = true
				}
				for _, f := range strings.Fields(val) {
					if len(f) == 10 && f[0] == 'l' {
						cur.link = true
					}
				}
			}
		case "Symbolic Link", "Hard Link", "Link":
			if cur != nil && val != "" {
				cur.link = true
			}
		}
	}
	var pages []string
	for _, it := range items {
		if it.dir || it.link || !isSamplePage(it.path) {
			continue
		}
		pages = append(pages, it.path)
		if len(pages) == limit {
			break
		}
	}
	return pages
}

func extractFirstSevenZipPages(bin, src string, pages int) (string, []string, error) {
	out, err := exec.Command(bin, sevenZipTestArgs("l", "-slt", src)...).Output()
	if err != nil {
		return "", nil, err
	}
	chosen := parseSevenZipTestPages(string(out), pages)
	if len(chosen) == 0 {
		return "", nil, errors.New("no page entries found in archive")
	}

	listFile, err := os.CreateTemp("", "doc-html-shortlist-*.txt")
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = os.Remove(listFile.Name()) }()
	for _, name := range chosen {
		if _, err := fmt.Fprintln(listFile, name); err != nil {
			_ = listFile.Close()
			return "", nil, err
		}
	}
	if err := listFile.Close(); err != nil {
		return "", nil, err
	}

	tmpDir, err := os.MkdirTemp("", "doc-html-shortcomic-*")
	if err != nil {
		return "", nil, err
	}
	if _, err := exec.Command(bin, sevenZipTestArgs("x", src, "-y", "-spd", "-scsUTF-8", "-o"+tmpDir, "@"+listFile.Name())...).CombinedOutput(); err != nil {
		_ = os.RemoveAll(tmpDir)
		return "", nil, err
	}

	var unpacked []string
	for _, name := range chosen {
		p := filepath.Join(tmpDir, filepath.FromSlash(name))
		rel, err := filepath.Rel(tmpDir, p)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		if fi, err := os.Lstat(p); err == nil && fi.Mode().IsRegular() {
			unpacked = append(unpacked, name)
		}
	}
	if len(unpacked) == 0 {
		_ = os.RemoveAll(tmpDir)
		return "", nil, errors.New("no regular page files extracted")
	}
	return tmpDir, unpacked, nil
}

func short7z(src, dst string, pages int) (int, error) {
	if !hasMagic(src, []byte("7z\xbc\xaf\x27\x1c")) {
		return 0, errors.New("not a 7z archive")
	}
	bin := comic.SevenZipPath()
	if bin == "" {
		return 0, errors.New("7-Zip not found")
	}
	tmpDir, names, err := extractFirstSevenZipPages(bin, src, pages)
	if err != nil {
		return 0, err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	packList, err := os.CreateTemp("", "doc-html-shortpack-*.txt")
	if err != nil {
		return 0, err
	}
	defer func() { _ = os.Remove(packList.Name()) }()
	for _, name := range names {
		if _, err := fmt.Fprintln(packList, name); err != nil {
			_ = packList.Close()
			return 0, err
		}
	}
	if err := packList.Close(); err != nil {
		return 0, err
	}

	cmd := exec.Command(bin, sevenZipTestArgs("a", "-t7z", "-mx0", "-y", "-spd", "-scsUTF-8", dst, "@"+packList.Name())...)
	cmd.Dir = tmpDir
	if out, err := cmd.CombinedOutput(); err != nil {
		return 0, fmt.Errorf("7z pack: %w: %s", err, string(out))
	}
	return len(names), nil
}

type rarEntry struct {
	name string
	data []byte
}

// writeStoredRar writes a minimal valid RAR4 archive using the store method (0x30) so 7-Zip
// lists and extracts it through the real RAR code path without needing WinRAR to create it.
func writeStoredRar(dst string, entries []rarEntry) error {
	var buf bytes.Buffer
	// Marker block (RAR 1.5-4.x).
	buf.Write([]byte{0x52, 0x61, 0x72, 0x21, 0x1A, 0x07, 0x00})

	// Archive header (MAIN_HEAD).
	mainHdr := make([]byte, 13)
	mainHdr[2] = 0x73
	binary.LittleEndian.PutUint16(mainHdr[5:7], 13)
	binary.LittleEndian.PutUint16(mainHdr[0:2], uint16(crc32.ChecksumIEEE(mainHdr[2:])))
	buf.Write(mainHdr)

	for _, e := range entries {
		nameBytes := []byte(e.name)
		headSize := 32 + len(nameBytes)
		hdr := make([]byte, headSize)
		hdr[2] = 0x74                                                 // FILE_HEAD
		binary.LittleEndian.PutUint16(hdr[3:5], 0x8000)               // LONG_BLOCK (PACK_SIZE follows)
		binary.LittleEndian.PutUint16(hdr[5:7], uint16(headSize))     // HEAD_SIZE
		binary.LittleEndian.PutUint32(hdr[7:11], uint32(len(e.data))) // PACK_SIZE
		binary.LittleEndian.PutUint32(hdr[11:15], uint32(len(e.data)))
		hdr[15] = 2 // HOST_OS = Win32
		binary.LittleEndian.PutUint32(hdr[16:20], crc32.ChecksumIEEE(e.data))
		hdr[24] = 20   // UNP_VER = 2.0
		hdr[25] = 0x30 // METHOD = store
		binary.LittleEndian.PutUint16(hdr[26:28], uint16(len(nameBytes)))
		binary.LittleEndian.PutUint32(hdr[28:32], 0x20) // ATTR = archive
		copy(hdr[32:], nameBytes)
		binary.LittleEndian.PutUint16(hdr[0:2], uint16(crc32.ChecksumIEEE(hdr[2:])))
		buf.Write(hdr)
		buf.Write(e.data)
	}

	// End-of-archive block (ENDARC_HEAD).
	endHdr := make([]byte, 7)
	endHdr[2] = 0x7B
	binary.LittleEndian.PutUint16(endHdr[3:5], 0x4000)
	binary.LittleEndian.PutUint16(endHdr[5:7], 7)
	binary.LittleEndian.PutUint16(endHdr[0:2], uint16(crc32.ChecksumIEEE(endHdr[2:])))
	buf.Write(endHdr)

	return os.WriteFile(dst, buf.Bytes(), 0o644)
}

func extractFirstRARPages(src string, pages int) (string, []string, error) {
	rc, err := rardecode.OpenReader(src, rardecode.MaxDictionarySize(128<<20))
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = rc.Close() }()

	tmpDir, err := os.MkdirTemp("", "doc-html-shortrar-*")
	if err != nil {
		return "", nil, err
	}
	var unpacked []string
	for len(unpacked) < pages {
		hdr, err := rc.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			_ = os.RemoveAll(tmpDir)
			return "", nil, err
		}
		if hdr.IsDir || hdr.LinkType != rardecode.LinkTypeNone || !isSamplePage(hdr.Name) {
			continue
		}
		relName := fmt.Sprintf("page_%03d%s", len(unpacked)+1, strings.ToLower(filepath.Ext(hdr.Name)))
		dst := filepath.Join(tmpDir, relName)
		out, err := os.Create(dst)
		if err != nil {
			_ = os.RemoveAll(tmpDir)
			return "", nil, err
		}
		_, cerr := io.Copy(out, rc)
		cerr = errors.Join(cerr, out.Close())
		if cerr != nil {
			_ = os.RemoveAll(tmpDir)
			return "", nil, cerr
		}
		unpacked = append(unpacked, relName)
	}
	if len(unpacked) == 0 {
		_ = os.RemoveAll(tmpDir)
		return "", nil, errors.New("no page entries found in RAR archive")
	}
	return tmpDir, unpacked, nil
}

func shortRar(src, dst string, pages int) (int, error) {
	if !hasMagic(src, []byte("Rar!\x1a\x07")) {
		return 0, errors.New("not a RAR archive")
	}
	var (
		tmpDir string
		names  []string
		err    error
	)
	if bin := comic.SevenZipPath(); bin != "" {
		tmpDir, names, err = extractFirstSevenZipPages(bin, src, pages)
	} else {
		tmpDir, names, err = extractFirstRARPages(src, pages)
	}
	if err != nil {
		return 0, err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	entries := make([]rarEntry, 0, len(names))
	for i, name := range names {
		data, err := os.ReadFile(filepath.Join(tmpDir, filepath.FromSlash(name)))
		if err != nil {
			return 0, err
		}
		entries = append(entries, rarEntry{
			name: fmt.Sprintf("page_%03d%s", i+1, strings.ToLower(filepath.Ext(name))),
			data: data,
		})
	}
	if err := writeStoredRar(dst, entries); err != nil {
		return 0, err
	}
	return len(entries), nil
}

// testDocDir returns the directory holding the local sample documents.
// It is gitignored (see .gitignore: test_doc/), so it is present only on
// developer machines. Override with DOC_HTML_TEST_DOC for a custom location.
func testDocDir(t *testing.T) string {
	t.Helper()
	if env := os.Getenv("DOC_HTML_TEST_DOC"); env != "" {
		return env
	}
	// `go test` runs with the working directory set to this package dir
	// (<repo>/tests), so the sample folder is one level up.
	return filepath.Join("..", "test_doc")
}

// supportedExts are the input formats the pipeline knows how to convert.
// Anything else in test_doc (e.g. .docx, .jpg) is ignored by these tests.
var supportedExts = map[string]bool{
	".epub": true,
	".pdf":  true,
	".txt":  true,
	".md":   true,
	".fb2":  true,
	".rtf":  true,
	".html": true,
	".htm":  true,
	".mobi": true,
	".azw3": true,
	".cbz":  true,
	".cbr":  true,
	".cb7":  true,
	".cbt":  true,
}

// TestConvertTestDoc converts every supported sample in test_doc/ through the
// full pipeline (extract + build HTML, no translation, no browser) and asserts
// that a valid index.html is produced. Each file is a subtest so failures are
// isolated and named. The whole test skips when test_doc/ is absent, which is
// the normal state on a fresh clone (the folder is gitignored). Both whole-test
// skips start with "input absent:" - scripts/test.ps1 reads that prefix and
// reports the run as COULD NOT VERIFY rather than PASS (CHECK-VERDICT rule 2).
func TestConvertTestDoc(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping test_doc conversion in short mode")
	}

	dir := testDocDir(t)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			t.Skipf("input absent: sample directory %q not present (set DOC_HTML_TEST_DOC to override)", dir)
		}
		t.Fatalf("read sample dir %q: %v", dir, err)
	}

	var converted int
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		if !supportedExts[ext] {
			continue
		}

		name := entry.Name()
		inputPath := filepath.Join(dir, name)

		t.Run(name, func(t *testing.T) {
			// Skip inputs too large for the 32-bit build to convert without
			// exhausting its address space (see sampleMaxBytes).
			if maxB := sampleMaxBytes(); maxB > 0 {
				if fi, err := os.Stat(inputPath); err == nil && fi.Size() > maxB {
					t.Skipf("skipping %s (%d MB > %d MB cap; raise with DOC_HTML_TEST_MAX_MB)", name, fi.Size()/(1024*1024), maxB/(1024*1024))
				}
			}
			// Output goes to a throwaway temp dir so the sample folder stays
			// clean. On success it is deleted; on failure it is kept (and its
			// path logged) so the broken output can be inspected.
			outFolder, err := os.MkdirTemp("", "doc-html-testdoc-*")
			if err != nil {
				t.Fatalf("create temp output dir: %v", err)
			}
			t.Cleanup(func() {
				if t.Failed() {
					t.Logf("kept output for inspection: %s", outFolder)
					return
				}
				_ = os.RemoveAll(outFolder)
			})

			// A comic is converted from a short copy (see comicSamplePages).
			source := inputPath
			if pages := comicSamplePages(); pages > 0 && comic.IsComic(ext) {
				source = shortComic(t, inputPath, pages)
			}

			cfg := config.Config{
				InputFile:    source,
				OutputFolder: outFolder,
				NoTranslate:  true,
				NoOpen:       true,
				SourceLang:   "en",
				TargetLang:   "ru",
			}

			exitCode, err := pipeline.NewRunner(cfg).Run()
			if err != nil {
				t.Fatalf("convert %s: exit=%d err=%v", name, exitCode, err)
			}
			if exitCode != pipeline.ExitOK {
				t.Fatalf("convert %s: exit=%d, want %d", name, exitCode, pipeline.ExitOK)
			}

			// The pipeline writes an index.html under OutputFolder (in a
			// sub-dir named after the input file). Locate it without
			// reconstructing the sanitized name, then check it is non-empty.
			indexPath := findIndexHTML(outFolder)
			if indexPath == "" {
				t.Fatalf("no index.html produced for %s under %s", name, outFolder)
			}
			info, err := os.Stat(indexPath)
			if err != nil {
				t.Fatalf("stat %s: %v", indexPath, err)
			}
			if info.Size() == 0 {
				t.Fatalf("index.html for %s is empty", name)
			}
		})
		converted++
	}

	if converted == 0 {
		t.Skipf("input absent: no supported samples found in %q", dir)
	}
}

// findIndexHTML returns the path of the first index.html found anywhere under
// root, or "" if there is none.
func findIndexHTML(root string) string {
	var found string
	_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || found != "" {
			return nil
		}
		if !info.IsDir() && strings.EqualFold(info.Name(), "index.html") {
			found = path
		}
		return nil
	})
	return found
}

// TestShortComicSevenZip proves that shortComic shortens both CB7 (7z) and CBR (RAR) archives
// to the requested page count while ignoring non-page entries, and that internal/comic extracts
// the shortened archives through the real 7-Zip binary (probed via comic.SevenZipPath).
func TestShortComicSevenZip(t *testing.T) {
	bin := comic.SevenZipPath()
	if bin == "" {
		t.Skip("7-Zip not found")
	}

	var pngBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	img.Set(0, 0, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	pageBytes := pngBuf.Bytes()

	// Build a 5-page CB7 archive + metadata with 7-Zip (including spaces and # in a filename).
	cb7SrcDir := t.TempDir()
	pageNames := []string{"page 01 #cov.png", "page_02.png", "page_03.png", "page_04.png", "page_05.png"}
	for _, pageName := range pageNames {
		if err := os.WriteFile(filepath.Join(cb7SrcDir, pageName), pageBytes, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(cb7SrcDir, "ComicInfo.xml"), []byte("<ComicInfo/>"), 0o644); err != nil {
		t.Fatal(err)
	}
	cb7Path := filepath.Join(t.TempDir(), "sample.cb7")
	cmd := exec.Command(bin, sevenZipTestArgs("a", "-t7z", "-mx0", "-y", cb7Path, ".")...)
	cmd.Dir = cb7SrcDir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("create synthetic cb7: %v: %s", err, string(out))
	}

	// Build a 5-page CBR archive + metadata with writeStoredRar.
	cbrEntries := []rarEntry{{name: "ComicInfo.xml", data: []byte("<ComicInfo/>")}}
	for _, pageName := range pageNames {
		cbrEntries = append(cbrEntries, rarEntry{name: pageName, data: pageBytes})
	}
	cbrPath := filepath.Join(t.TempDir(), "sample.cbr")
	if err := writeStoredRar(cbrPath, cbrEntries); err != nil {
		t.Fatalf("create synthetic cbr: %v", err)
	}

	for _, tc := range []struct {
		name  string
		src   string
		magic []byte
	}{
		{name: "cb7", src: cb7Path, magic: []byte("7z\xbc\xaf\x27\x1c")},
		{name: "cbr", src: cbrPath, magic: []byte("Rar!\x1a\x07")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			short := shortComic(t, tc.src, 3)
			if short == tc.src {
				t.Fatalf("shortComic did not shorten %s", tc.src)
			}
			if !hasMagic(short, tc.magic) {
				t.Fatalf("shortened %s lost its container signature", tc.name)
			}
			book, err := comic.Extract(context.Background(), short, t.TempDir())
			if err != nil {
				t.Fatalf("comic.Extract(%s): %v", tc.name, err)
			}
			if len(book.Spine) != 3 {
				t.Fatalf("extracted %d pages, want 3", len(book.Spine))
			}
		})
	}
}
