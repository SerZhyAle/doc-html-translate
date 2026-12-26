package comic

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"doc-html-translate/internal/fsutil"
)

func testDeviceErrno() syscall.Errno {
	if runtime.GOOS == "windows" {
		return syscall.Errno(55) // ERROR_DEV_NOT_EXIST
	}
	return syscall.EIO
}

func testSecondDeviceErrno() syscall.Errno {
	if runtime.GOOS == "windows" {
		return syscall.Errno(1117) // ERROR_IO_DEVICE
	}
	return syscall.ENODEV
}

type failingReader struct {
	data []byte
	sent bool
	err  error
}

func (f *failingReader) Read(p []byte) (int, error) {
	if !f.sent && len(f.data) > 0 {
		n := copy(p, f.data)
		f.data = f.data[n:]
		if len(f.data) == 0 {
			f.sent = true
		}
		return n, nil
	}
	return 0, f.err
}

func (f *failingReader) Close() error { return nil }

func TestWritePageSeparatesSourceReadIOFromCorruption(t *testing.T) {
	outDir := t.TempDir()
	src := filepath.Join(t.TempDir(), "book.cbz")

	// Device I/O error during pg.open() aborts with fatal IOKindRead.
	devOpenErr := &os.PathError{Op: "open", Path: src, Err: testDeviceErrno()}
	err := writePage(filepath.Join(outDir, "page_001.jpg"), src, entry{
		name: "page1.jpg",
		open: func() (io.ReadCloser, error) { return nil, devOpenErr },
	})
	var ioErr *fsutil.IOError
	if !errors.As(err, &ioErr) || ioErr.Kind != fsutil.IOKindRead || ioErr.Target != fsutil.FormatLocation(src) {
		t.Fatalf("pg.open device error = %v, want fatal read IOError naming %s", err, src)
	}

	// Device I/O error mid-CopyCapped aborts with fatal IOKindRead.
	devReadErr := &os.PathError{Op: "read", Path: src, Err: testSecondDeviceErrno()}
	err = writePage(filepath.Join(outDir, "page_001.jpg"), src, entry{
		name: "page1.jpg",
		open: func() (io.ReadCloser, error) { return &failingReader{data: []byte("abc"), err: devReadErr}, nil },
	})
	ioErr = nil
	if !errors.As(err, &ioErr) || ioErr.Kind != fsutil.IOKindRead || ioErr.Target != fsutil.FormatLocation(src) {
		t.Fatalf("CopyCapped device error = %v, want fatal read IOError naming %s", err, src)
	}

	// Archive-format corruption stays an ordinary skippable error.
	for _, corrupt := range []error{zip.ErrChecksum, flate.CorruptInputError(2), io.ErrUnexpectedEOF} {
		err = writePage(filepath.Join(outDir, "page_002.jpg"), src, entry{
			name: "page2.jpg",
			open: func() (io.ReadCloser, error) { return &failingReader{data: []byte("abc"), err: corrupt}, nil },
		})
		if err == nil {
			t.Fatalf("corrupt error %v unexpectedly succeeded", corrupt)
		}
		if errors.As(err, &ioErr) {
			t.Fatalf("corrupt error %v was misclassified as fatal IOError: %v", corrupt, err)
		}
	}

	// Output-write failure after EOF is still classified as fatal IOKindWrite.
	blockedTarget := filepath.Join(outDir, "page_003.jpg")
	if mkerr := os.Mkdir(blockedTarget, 0o755); mkerr != nil {
		t.Fatal(mkerr)
	}
	if mkerr := os.WriteFile(filepath.Join(blockedTarget, "keep"), []byte("x"), 0o644); mkerr != nil {
		t.Fatal(mkerr)
	}
	err = writePage(blockedTarget, src, entry{
		name: "page3.jpg",
		open: func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("OK")), nil },
	})
	ioErr = nil
	if !errors.As(err, &ioErr) || ioErr.Kind != fsutil.IOKindWrite || ioErr.Target != fsutil.FormatLocation(outDir) {
		t.Fatalf("write failure = %v, want fatal write IOError naming %s", err, outDir)
	}
}

func TestExtractAbortsImmediatelyOnOutputWriteFailure(t *testing.T) {
	comicPath := makeCBZ(t, map[string][]byte{
		"page1.jpg": makeValidJPEG([]byte("ONE")),
		"page2.jpg": makeValidJPEG([]byte("TWO")),
	})

	// Force page_001.jpg atomic rename to fail by occupying it with a non-empty directory.
	outImg := t.TempDir()
	blocker := filepath.Join(outImg, "page_001.jpg")
	if err := os.Mkdir(blocker, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(blocker, "keep"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Extract(context.Background(), comicPath, outImg)
	var ioErr *fsutil.IOError
	if !errors.As(err, &ioErr) || ioErr.Kind != fsutil.IOKindWrite || ioErr.Target != fsutil.FormatLocation(outImg) {
		t.Fatalf("Extract image write failure = %v, want fatal write IOError naming %s", err, outImg)
	}
	if _, serr := os.Stat(filepath.Join(outImg, "page_002.jpg")); serr == nil {
		t.Fatal("Extract continued to page_002.jpg after a fatal write failure on page_001.jpg")
	}

	// Force page_001.html write to fail the same way.
	outHTML := t.TempDir()
	htmlBlocker := filepath.Join(outHTML, "page_001.html")
	if err := os.Mkdir(htmlBlocker, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(htmlBlocker, "keep"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = Extract(context.Background(), comicPath, outHTML)
	ioErr = nil
	if !errors.As(err, &ioErr) || ioErr.Kind != fsutil.IOKindWrite || ioErr.Target != fsutil.FormatLocation(outHTML) {
		t.Fatalf("Extract html write failure = %v, want fatal write IOError naming %s", err, outHTML)
	}
	if _, serr := os.Stat(filepath.Join(outHTML, "page_002.jpg")); serr == nil {
		t.Fatal("Extract continued to page_002.jpg after a fatal html write failure on page_001.html")
	}
}

func TestExtractSkipsCorruptZipEntryAndKeepsValidPage(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w1, err := zw.CreateHeader(&zip.FileHeader{Name: "page1.jpg", Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w1.Write([]byte("BAD-CRC-PAGE")); err != nil {
		t.Fatal(err)
	}
	w2, err := zw.Create("page2.jpg")
	if err != nil {
		t.Fatal(err)
	}
	goodPage := makeValidJPEG([]byte("GOOD-PAGE"))
	if _, err := w2.Write(goodPage); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	// Flip a byte inside page1's stored payload so archive/zip fails with ErrChecksum.
	raw := buf.Bytes()
	idx := bytes.Index(raw, []byte("BAD-CRC-PAGE"))
	if idx < 0 {
		t.Fatal("stored payload not found in zip")
	}
	raw[idx] ^= 0xff

	comicPath := filepath.Join(t.TempDir(), "mixed.cbz")
	if err := os.WriteFile(comicPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	book, err := Extract(context.Background(), comicPath, out)
	if err != nil {
		t.Fatalf("Extract failed on archive with one corrupt entry: %v", err)
	}
	if len(book.Spine) != 1 {
		t.Fatalf("pages = %d, want 1 surviving page", len(book.Spine))
	}
	got, err := os.ReadFile(filepath.Join(out, "page_001.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, goodPage) {
		t.Fatalf("surviving page = %q, want %q", got, goodPage)
	}
	if len(book.SkippedPages) != 1 || book.SkippedPages[0] != "page1.jpg" {
		t.Fatalf("SkippedPages = %v, want [page1.jpg]", book.SkippedPages)
	}
}

func TestOpenExtractedDeviceIOAbortsVsMissingFile(t *testing.T) {
	origLstat, origOpen := lstatFn, openFn
	t.Cleanup(func() {
		lstatFn = origLstat
		openFn = origOpen
	})

	dir := t.TempDir()
	pages := []entry{{name: "page1.jpg"}}

	// Missing unpacked file stays skippable.
	lstatFn = func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
	got, err := openExtracted(dir, pages)
	if err != nil || len(got) != 0 {
		t.Fatalf("missing file = (%d, %v), want (0, nil)", len(got), err)
	}

	// Device I/O error on Lstat aborts with fatal IOKindRead naming the path.
	lstatFn = func(name string) (os.FileInfo, error) {
		return nil, &os.PathError{Op: "lstat", Path: name, Err: testDeviceErrno()}
	}
	_, err = openExtracted(dir, pages)
	var ioErr *fsutil.IOError
	wantPath := filepath.Join(dir, "page1.jpg")
	if !errors.As(err, &ioErr) || ioErr.Kind != fsutil.IOKindRead || ioErr.Target != fsutil.FormatLocation(wantPath) {
		t.Fatalf("Lstat device error = %v, want fatal read IOError naming %s", err, wantPath)
	}

	// Device I/O error on Open aborts with fatal IOKindRead naming the path.
	if err := os.WriteFile(wantPath, []byte("IMG"), 0o644); err != nil {
		t.Fatal(err)
	}
	lstatFn = os.Lstat
	openFn = func(name string) (*os.File, error) {
		return nil, &os.PathError{Op: "open", Path: name, Err: testSecondDeviceErrno()}
	}
	got, err = openExtracted(dir, pages)
	if err != nil || len(got) != 1 {
		t.Fatalf("openExtracted setup = (%d, %v), want (1, nil)", len(got), err)
	}
	_, err = got[0].open()
	ioErr = nil
	if !errors.As(err, &ioErr) || ioErr.Kind != fsutil.IOKindRead || ioErr.Target != fsutil.FormatLocation(wantPath) {
		t.Fatalf("Open device error = %v, want fatal read IOError naming %s", err, wantPath)
	}
}
