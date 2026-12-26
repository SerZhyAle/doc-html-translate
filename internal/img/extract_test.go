package img

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/image/tiff"

	"doc-html-translate/internal/fsutil"
)

func TestIsImage(t *testing.T) {
	for _, ext := range []string{".png", ".jpg", ".jpeg", ".webp", ".jxl", ".gif", ".bmp", ".tif", ".tiff"} {
		if !IsImage(ext) {
			t.Errorf("IsImage(%q) = false, want true", ext)
		}
	}
	for _, ext := range []string{".pdf", ".epub", ".txt", "", ".PNG"} {
		if IsImage(ext) {
			t.Errorf("IsImage(%q) = true, want false", ext)
		}
	}
}

func TestExtract(t *testing.T) {
	dir := t.TempDir()

	// A tiny PNG to stand in for the input image.
	imgPath := filepath.Join(dir, "My Photo.png")
	writePNG(t, imgPath, 4, 3)

	outDir := filepath.Join(dir, "out")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}

	book, err := Extract(imgPath, outDir)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}

	// One-spine book so the pipeline runs its single-page + OCR-overlay flow.
	if got := len(book.Spine); got != 1 {
		t.Fatalf("Spine length = %d, want 1", got)
	}
	if book.Title != "My Photo" {
		t.Errorf("Title = %q, want %q", book.Title, "My Photo")
	}
	if cf := book.ContentFiles(); len(cf) != 1 || cf[0].Href != "page_001.html" {
		t.Errorf("ContentFiles = %+v, want single page_001.html", cf)
	}

	// The image was copied next to the page under its original name.
	if _, err := os.Stat(filepath.Join(outDir, "My Photo.png")); err != nil {
		t.Errorf("image not copied into output dir: %v", err)
	}

	// The generated page references the copied image so the OCR overlay can find it.
	pageHTML, err := os.ReadFile(filepath.Join(outDir, "page_001.html"))
	if err != nil {
		t.Fatalf("read page: %v", err)
	}
	if !strings.Contains(string(pageHTML), `src="My%20Photo.png"`) {
		t.Errorf("page does not reference the image:\n%s", pageHTML)
	}
}

// The src is a URL, so a file name holding "#" or "%" is percent-encoded: raw, "scan#1.png"
// would load "scan" with fragment "1.png", and "50%.png" is a malformed escape.
func TestExtractEncodesImageSrc(t *testing.T) {
	for name, want := range map[string]string{
		"scan#1.png": `src="scan%231.png"`,
		"50%.png":    `src="50%25.png"`,
	} {
		srcDir, outDir := t.TempDir(), t.TempDir()
		imgPath := filepath.Join(srcDir, name)
		writePNG(t, imgPath, 4, 3)
		if _, err := Extract(imgPath, outDir); err != nil {
			t.Fatalf("Extract(%q): %v", name, err)
		}
		pageHTML, err := os.ReadFile(filepath.Join(outDir, "page_001.html"))
		if err != nil {
			t.Fatalf("read page: %v", err)
		}
		if !strings.Contains(string(pageHTML), want) {
			t.Errorf("%s: page lacks %s:\n%s", name, want, pageHTML)
		}
	}
}

// Chrome cannot decode TIFF, so a .tif input is transcoded to PNG. The output must be a PNG
// the browser can show, referenced by the page - never the copied .tif.
func TestExtractTIFFTranscodesToPNG(t *testing.T) {
	dir := t.TempDir()
	tifPath := filepath.Join(dir, "scan.tif")
	writeTIFF(t, tifPath, 8, 8)

	outDir := filepath.Join(dir, "out")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	book, err := Extract(tifPath, outDir)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if got := len(book.Spine); got != 1 {
		t.Fatalf("Spine length = %d, want 1", got)
	}
	// A PNG was written and the page points at it; the .tif was NOT copied through.
	if _, err := os.Stat(filepath.Join(outDir, "page_001.png")); err != nil {
		t.Errorf("transcoded PNG not written: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outDir, "scan.tif")); err == nil {
		t.Errorf("the unshowable .tif was copied into the output")
	}
	pageHTML, _ := os.ReadFile(filepath.Join(outDir, "page_001.html"))
	if !strings.Contains(string(pageHTML), `src="page_001.png"`) {
		t.Errorf("page does not reference the PNG:\n%s", pageHTML)
	}
}

// A multi-page TIFF becomes one PNG page per frame, instead of stacking every frame's OCR
// plates onto a single image. Verified against the real 3-frame corpus fixture (a hand-built
// multi-frame TIFF is fragile - x/image/tiff's decoder is strict about required tags - so this
// uses the genuine article, and skips if the generated fixtures are not present).
func TestExtractMultiFrameTIFFOnePagePerFrame(t *testing.T) {
	tifPath := `P:\WINDOWS\EPUB_2_HTML\test_doc\_generated\img-tiff-3page_Nyoka.tiff`
	if _, err := os.Stat(tifPath); err != nil {
		t.Skipf("multi-frame fixture not present: %v", err)
	}

	// Confirm the fixture really is multi-frame, so a pass means what we think it does.
	data, err := os.ReadFile(tifPath)
	if err != nil {
		t.Fatal(err)
	}
	offsets, _, err := tiffFrameOffsets(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("tiffFrameOffsets: %v", err)
	}
	if len(offsets) < 2 {
		t.Fatalf("fixture has %d frame(s), expected a multi-frame TIFF", len(offsets))
	}

	outDir := t.TempDir()
	book, err := Extract(tifPath, outDir)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if got := len(book.Spine); got != len(offsets) {
		t.Fatalf("Spine length = %d, want %d (one page per frame)", got, len(offsets))
	}
	for i := 1; i <= len(offsets); i++ {
		name := fmt.Sprintf("page_%03d", i)
		if _, err := os.Stat(filepath.Join(outDir, name+".png")); err != nil {
			t.Errorf("frame %d PNG missing: %v", i, err)
		}
		if _, err := os.Stat(filepath.Join(outDir, name+".html")); err != nil {
			t.Errorf("frame %d page missing: %v", i, err)
		}
	}
}

// solidImage returns a solid-colour w x h RGBA image.
func solidImage(w, h int, c color.Color) image.Image {
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			im.Set(x, y, c)
		}
	}
	return im
}

// writePNG writes a solid-colour PNG of the given size.
func writePNG(t *testing.T, path string, w, h int) {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, solidImage(w, h, color.White)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeTIFF writes a single-frame solid-colour TIFF of the given size.
func writeTIFF(t *testing.T, path string, w, h int) {
	t.Helper()
	var buf bytes.Buffer
	if err := tiff.Encode(&buf, solidImage(w, h, color.RGBA{200, 30, 30, 255}), nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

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

type failingReaderAt struct {
	r      io.ReaderAt
	failAt int64
	err    error
}

func (f *failingReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if off >= f.failAt {
		return 0, f.err
	}
	return f.r.ReadAt(p, off)
}

type failingSeqReader struct {
	data []byte
	sent bool
	err  error
}

func (f *failingSeqReader) Read(p []byte) (int, error) {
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

// buildMultiFrameTIFF chains hand-built little-endian IFDs where each frame is either a valid
// uncompressed greyscale frame, an oversized frame (pixel bomb), or a corrupt frame (bad compression).
func buildMultiFrameTIFF(frames []struct {
	w, h        uint32
	compression uint16
}) []byte {
	type ifdEntry struct {
		tag, typ uint16
		count    uint32
		value    uint32
	}
	const short, long = 3, 4
	le := binary.LittleEndian
	var b bytes.Buffer
	b.Write([]byte{'I', 'I', 42, 0})
	stripDataOff := uint32(8)
	firstIFDOff := stripDataOff + 256
	_ = binary.Write(&b, le, firstIFDOff)
	b.Write(make([]byte, 256))

	for i, fr := range frames {
		entries := []ifdEntry{
			{256, long, 1, fr.w},                    // ImageWidth
			{257, long, 1, fr.h},                    // ImageLength
			{258, short, 1, 8},                      // BitsPerSample
			{259, short, 1, uint32(fr.compression)}, // Compression
			{262, short, 1, 1},                      // Photometric: BlackIsZero
			{273, long, 1, stripDataOff},            // StripOffsets
			{277, short, 1, 1},                      // SamplesPerPixel
			{278, long, 1, fr.h},                    // RowsPerStrip
			{279, long, 1, 256},                     // StripByteCounts
		}
		_ = binary.Write(&b, le, uint16(len(entries)))
		for _, e := range entries {
			_ = binary.Write(&b, le, e)
		}
		nextOff := uint32(0)
		if i+1 < len(frames) {
			nextOff = uint32(b.Len()) + 4
		}
		_ = binary.Write(&b, le, nextOff)
	}
	return b.Bytes()
}

func makeNonEmptyDirBlocker(t *testing.T, path string) {
	t.Helper()
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "keep"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestEncodePNGAndCopyFileWriteFailureReturnsIOError(t *testing.T) {
	outDir := t.TempDir()
	img := solidImage(4, 4, color.White)

	pngTarget := filepath.Join(outDir, "page_001.png")
	makeNonEmptyDirBlocker(t, pngTarget)
	err := encodePNG(pngTarget, img)
	var ioErr *fsutil.IOError
	if !errors.As(err, &ioErr) || ioErr.Kind != fsutil.IOKindWrite || ioErr.Target != fsutil.FormatLocation(outDir) {
		t.Fatalf("encodePNG write failure = %v, want fatal write IOError naming %s", err, outDir)
	}

	srcDir := t.TempDir()
	srcPath := filepath.Join(srcDir, "pic.png")
	writePNG(t, srcPath, 4, 4)

	copyTarget := filepath.Join(outDir, "pic.png")
	makeNonEmptyDirBlocker(t, copyTarget)
	err = copyFile(srcPath, copyTarget)
	ioErr = nil
	if !errors.As(err, &ioErr) || ioErr.Kind != fsutil.IOKindWrite || ioErr.Target != fsutil.FormatLocation(outDir) {
		t.Fatalf("copyFile write failure = %v, want fatal write IOError naming %s", err, outDir)
	}

	// Source read OS/device error in copyReader returns fatal read IOError naming the source.
	devErr := &os.PathError{Op: "read", Path: srcPath, Err: testDeviceErrno()}
	err = copyReader(srcPath, &failingSeqReader{data: []byte("abc"), err: devErr}, filepath.Join(outDir, "out.png"))
	ioErr = nil
	if !errors.As(err, &ioErr) || ioErr.Kind != fsutil.IOKindRead || ioErr.Target != fsutil.FormatLocation(srcPath) {
		t.Fatalf("copyReader device error = %v, want fatal read IOError naming %s", err, srcPath)
	}
	if _, serr := os.Stat(filepath.Join(outDir, "out.png")); serr == nil {
		t.Fatal("copyReader left partial output file after source read error")
	}

	// Non-TIFF page HTML write failure wraps as fatal write IOError.
	htmlOutDir := t.TempDir()
	makeNonEmptyDirBlocker(t, filepath.Join(htmlOutDir, "page_001.html"))
	_, err = Extract(srcPath, htmlOutDir)
	ioErr = nil
	if !errors.As(err, &ioErr) || ioErr.Kind != fsutil.IOKindWrite || ioErr.Target != fsutil.FormatLocation(htmlOutDir) {
		t.Fatalf("Extract html write failure = %v, want fatal write IOError naming %s", err, htmlOutDir)
	}
}

func TestTIFFFrameOffsetsReadIOErrorAbortsVsEOF(t *testing.T) {
	data := buildMultiFrameTIFF([]struct {
		w, h        uint32
		compression uint16
	}{
		{8, 8, 1},
		{8, 8, 1},
	})
	firstIFDOff := int64(binary.LittleEndian.Uint32(data[4:8]))
	nextPtrOff := firstIFDOff + 2 + 9*12
	devErr := &os.PathError{Op: "read", Path: "scan.tif", Err: testDeviceErrno()}

	// Device I/O error reading IFD entry count aborts immediately instead of breaking.
	_, _, err := tiffFrameOffsets(&failingReaderAt{r: bytes.NewReader(data), failAt: firstIFDOff, err: devErr}, int64(len(data)))
	if !fsutil.IsReadIOError(err) {
		t.Fatalf("tiffFrameOffsets IFD count device error = %v, want read IO error", err)
	}

	// Device I/O error reading next-IFD pointer aborts immediately instead of returning only frame 1.
	_, _, err = tiffFrameOffsets(&failingReaderAt{r: bytes.NewReader(data), failAt: nextPtrOff, err: devErr}, int64(len(data)))
	if !fsutil.IsReadIOError(err) {
		t.Fatalf("tiffFrameOffsets next-IFD device error = %v, want read IO error", err)
	}

	// Plain io.EOF on the next-IFD pointer still ends the walk cleanly with frame 1.
	offsets, _, err := tiffFrameOffsets(&failingReaderAt{r: bytes.NewReader(data), failAt: nextPtrOff, err: io.EOF}, int64(len(data)))
	if err != nil || len(offsets) != 1 {
		t.Fatalf("tiffFrameOffsets next-IFD EOF = (%v, %v), want 1 offset and nil error", offsets, err)
	}
}

func TestExtractTIFFSourceIOErrorAbortsImmediately(t *testing.T) {
	data := buildMultiFrameTIFF([]struct {
		w, h        uint32
		compression uint16
	}{
		{8, 8, 1},
		{8, 8, 1},
	})
	firstIFDOff := int64(binary.LittleEndian.Uint32(data[4:8]))
	secondIFDOff := int64(binary.LittleEndian.Uint32(data[firstIFDOff+2+9*12 : firstIFDOff+2+9*12+4]))
	src := filepath.Join(t.TempDir(), "detached.tiff")
	outDir := t.TempDir()

	// Succeed during tiffFrameOffsets, then fail with a device I/O error during decodeTIFFFrame of frame 2.
	var frame2Fails bool
	devErr := &os.PathError{Op: "read", Path: src, Err: testSecondDeviceErrno()}
	r := &conditionalReaderAt{
		r: bytes.NewReader(data),
		fn: func(off int64) error {
			if frame2Fails && off >= secondIFDOff {
				return devErr
			}
			return nil
		},
	}
	// Device I/O error during limits.TIFFFrameSize probe aborts decodeTIFFFrame.
	frame2Fails = true
	_, derr := decodeTIFFFrame(r, int64(len(data)), binary.LittleEndian, uint32(secondIFDOff))
	if !fsutil.IsReadIOError(derr) {
		t.Fatalf("decodeTIFFFrame probe device error = %v, want read IO error", derr)
	}

	// Device I/O error mid-tiff.Decode (on strip data offset 8, after probe succeeds) aborts decodeTIFFFrame.
	rMid := &conditionalReaderAt{
		r: bytes.NewReader(data),
		fn: func(off int64) error {
			if off == 8 {
				return devErr
			}
			return nil
		},
	}
	_, derr = decodeTIFFFrame(rMid, int64(len(data)), binary.LittleEndian, uint32(secondIFDOff))
	if !fsutil.IsReadIOError(derr) {
		t.Fatalf("decodeTIFFFrame mid-decode device error = %v, want read IO error", derr)
	}

	var seenSecond int
	r2 := &conditionalReaderAt{
		r: bytes.NewReader(data),
		fn: func(off int64) error {
			if off == secondIFDOff {
				seenSecond++
				if seenSecond >= 2 {
					return devErr
				}
			}
			return nil
		},
	}
	_, err := extractTIFFReader(r2, int64(len(data)), src, outDir, "detached")
	var ioErr *fsutil.IOError
	if !errors.As(err, &ioErr) || ioErr.Kind != fsutil.IOKindRead || ioErr.Target != fsutil.FormatLocation(src) {
		t.Fatalf("extractTIFFReader mid-frame device error = %v, want fatal read IOError naming %s", err, src)
	}
}

type conditionalReaderAt struct {
	r  io.ReaderAt
	fn func(off int64) error
}

func (c *conditionalReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if err := c.fn(off); err != nil {
		return 0, err
	}
	return c.r.ReadAt(p, off)
}

func TestExtractTIFFSkipsCorruptAndOversizedFramesInSkippedPages(t *testing.T) {
	data := buildMultiFrameTIFF([]struct {
		w, h        uint32
		compression uint16
	}{
		{8, 8, 1},         // valid
		{8, 8, 9999},      // corrupt/unsupported compression
		{60000, 60000, 1}, // oversized pixel bomb
		{8, 8, 1},         // valid
	})
	src := filepath.Join(t.TempDir(), "scan.tiff")
	outDir := t.TempDir()

	book, err := extractTIFFReader(bytes.NewReader(data), int64(len(data)), src, outDir, "scan")
	if err != nil {
		t.Fatalf("extractTIFFReader: %v", err)
	}
	if len(book.Spine) != 2 {
		t.Fatalf("Spine length = %d, want 2 surviving frames", len(book.Spine))
	}
	wantSkipped := []string{"scan.tiff (frame 2)", "scan.tiff (frame 3)"}
	if !reflect.DeepEqual(book.SkippedPages, wantSkipped) {
		t.Fatalf("SkippedPages = %v, want %v", book.SkippedPages, wantSkipped)
	}
}

func TestExtractTIFFWriteFailureAbortsWithIOError(t *testing.T) {
	data := buildMultiFrameTIFF([]struct {
		w, h        uint32
		compression uint16
	}{
		{8, 8, 1},
		{8, 8, 1},
	})
	src := filepath.Join(t.TempDir(), "scan.tiff")

	outPNG := t.TempDir()
	makeNonEmptyDirBlocker(t, filepath.Join(outPNG, "page_001.png"))
	_, err := extractTIFFReader(bytes.NewReader(data), int64(len(data)), src, outPNG, "scan")
	var ioErr *fsutil.IOError
	if !errors.As(err, &ioErr) || ioErr.Kind != fsutil.IOKindWrite || ioErr.Target != fsutil.FormatLocation(outPNG) {
		t.Fatalf("extractTIFFReader png write failure = %v, want fatal write IOError naming %s", err, outPNG)
	}
	if _, serr := os.Stat(filepath.Join(outPNG, "page_002.png")); serr == nil {
		t.Fatal("extractTIFFReader continued to frame 2 after png write failure")
	}

	outHTML := t.TempDir()
	makeNonEmptyDirBlocker(t, filepath.Join(outHTML, "page_001.html"))
	_, err = extractTIFFReader(bytes.NewReader(data), int64(len(data)), src, outHTML, "scan")
	ioErr = nil
	if !errors.As(err, &ioErr) || ioErr.Kind != fsutil.IOKindWrite || ioErr.Target != fsutil.FormatLocation(outHTML) {
		t.Fatalf("extractTIFFReader html write failure = %v, want fatal write IOError naming %s", err, outHTML)
	}
	if _, serr := os.Stat(filepath.Join(outHTML, "page_002.png")); serr == nil {
		t.Fatal("extractTIFFReader continued to frame 2 after html write failure")
	}
}
