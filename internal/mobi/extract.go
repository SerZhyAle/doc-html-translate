// Package mobi handles MOBI/AZW3/KF8 file conversion and extraction.
// It uses the built-in pure-Go MOBI6/KF8 parser by default and retains
// user-installed Calibre ebook-convert as an optional fallback for non-DRM
// edge-case parse failures. DRM-protected files fail with epub.ErrProtected.
package mobi

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"doc-html-translate/internal/epub"
	"doc-html-translate/internal/fsutil"
	"doc-html-translate/internal/limits"
	"doc-html-translate/internal/logging"
	"doc-html-translate/internal/procrun"
)

var (
	findEbookConvertFn = findEbookConvert
	runCalibreFn       = extractWithCalibre
)

// findEbookConvert locates the Calibre ebook-convert binary via PATH or
// well-known installation paths.
func findEbookConvert() string {
	if p, err := exec.LookPath("ebook-convert"); err == nil {
		return p
	}
	for _, p := range []string{
		`C:\Program Files\Calibre2\ebook-convert.exe`,
		`C:\Program Files (x86)\Calibre2\ebook-convert.exe`,
		`C:\Program Files\Calibre\ebook-convert.exe`,
		`/usr/bin/ebook-convert`,
		`/usr/local/bin/ebook-convert`,
		`/Applications/calibre.app/Contents/MacOS/ebook-convert`,
	} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// Available reports the same Calibre lookup used by Extract.
func Available() bool { return findEbookConvert() != "" }

// Path is the ebook-convert Extract would run, or "" when Calibre is not found. It is the same lookup as Available; the
// capabilities report (internal/readiness) reads the tool's version through it.
func Path() string { return findEbookConvert() }

func snapshotOutputDir(dir string) (before map[string]struct{}, existed bool) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false
	}
	before = make(map[string]struct{}, len(entries))
	for _, e := range entries {
		before[e.Name()] = struct{}{}
	}
	return before, true
}

func cleanPartialNativeFiles(dir string, before map[string]struct{}, existed bool) {
	if !existed {
		_ = os.RemoveAll(dir)
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if _, keep := before[e.Name()]; !keep {
			_ = os.RemoveAll(filepath.Join(dir, e.Name()))
		}
	}
}

func isNoCalibreFallbackErr(err error) bool {
	if errors.Is(err, epub.ErrProtected) ||
		errors.Is(err, os.ErrNotExist) ||
		errors.Is(err, os.ErrPermission) ||
		errors.Is(err, limits.ErrTooLarge) ||
		errors.Is(err, limits.ErrNotEnoughMemory) {
		return true
	}
	var ioErr *fsutil.IOError
	return errors.As(err, &ioErr) || fsutil.IsReadIOError(err) || fsutil.IsWriteIOError(err)
}

func extractNative(mobiPath, outputDir string) (*epub.Book, error) {
	before, existed := snapshotOutputDir(outputDir)

	c, err := openContainerPath(mobiPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Close() }()

	if c.isKF8 {
		book, kf8Err := extractNativeKF8(c, mobiPath, outputDir)
		if kf8Err == nil {
			return book, nil
		}
		cleanPartialNativeFiles(outputDir, before, existed)
		if errors.Is(kf8Err, epub.ErrProtected) {
			return nil, kf8Err
		}
		if c.start > 0 {
			logging.Printf("  WARNING: native KF8 extraction failed (%v) - falling back to MOBI6 stream..\n", kf8Err)
			c6, err6 := initContainerMOBI6(c.pdb)
			if err6 == nil {
				book6, err6 := extractNativeMOBI6(c6, mobiPath, outputDir)
				if err6 == nil {
					return book6, nil
				}
				cleanPartialNativeFiles(outputDir, before, existed)
				if errors.Is(err6, epub.ErrProtected) {
					return nil, err6
				}
				return nil, fmt.Errorf("KF8 extraction failed (%v); MOBI6 fallback failed: %w", kf8Err, err6)
			}
			if errors.Is(err6, epub.ErrProtected) {
				return nil, err6
			}
		}
		return nil, kf8Err
	}

	book, err := extractNativeMOBI6(c, mobiPath, outputDir)
	if err != nil {
		cleanPartialNativeFiles(outputDir, before, existed)
		return nil, err
	}
	return book, nil
}

// Extract parses a DRM-free MOBI, AZW3, or KF8 file with the built-in pure-Go
// extractor. On DRM protection it fails immediately with epub.ErrProtected
// without invoking Calibre. On a non-DRM parse failure, it falls back to
// user-installed Calibre ebook-convert when available.
func Extract(ctx context.Context, mobiPath, outputDir string) (*epub.Book, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}

	book, nativeErr := extractNative(mobiPath, outputDir)
	if nativeErr == nil {
		return book, nil
	}

	if isNoCalibreFallbackErr(nativeErr) || (ctx != nil && ctx.Err() != nil) {
		return nil, nativeErr
	}

	bin := findEbookConvertFn()
	if bin == "" {
		return nil, nativeErr
	}

	logging.Printf("  WARNING: built-in MOBI parser failed (%v) - falling back to Calibre ebook-convert..\n", nativeErr)
	book, calibreErr := runCalibreFn(ctx, bin, mobiPath, outputDir)
	if calibreErr != nil {
		if errors.Is(calibreErr, procrun.ErrTimeout) {
			return nil, calibreErr
		}
		return nil, fmt.Errorf("built-in MOBI parser failed (%v); Calibre fallback failed: %w", nativeErr, calibreErr)
	}
	return book, nil
}

func extractWithCalibre(ctx context.Context, bin, mobiPath, outputDir string) (*epub.Book, error) {
	tmpDir, err := os.MkdirTemp("", "doc-html-translate-mobi-")
	if err != nil {
		return nil, fmt.Errorf("create temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	baseName := filepath.Base(mobiPath)
	baseName = baseName[:len(baseName)-len(filepath.Ext(baseName))]
	epubPath := filepath.Join(tmpDir, baseName+".epub")

	logging.Println("  Converting MOBI → EPUB via Calibre ebook-convert..")
	if _, cmdErr := procrun.Run(ctx, procrun.Cmd{
		Tool:      "ebook-convert",
		Path:      bin,
		Args:      []string{mobiPath, epubPath},
		Timeout:   procrun.Calibre.ForFile(mobiPath),
		MaxStderr: 500,
	}); cmdErr != nil {
		if errors.Is(cmdErr, procrun.ErrTimeout) {
			return nil, cmdErr
		}
		return nil, fmt.Errorf("ebook-convert failed (file may be DRM-protected): %w", cmdErr)
	}

	if _, err := os.Stat(epubPath); err != nil {
		return nil, fmt.Errorf("ebook-convert produced no output EPUB at %s", epubPath)
	}

	logging.Println("  Extracting converted EPUB..")
	book, err := epub.Extract(epubPath, outputDir)
	if err != nil {
		return nil, fmt.Errorf("extract converted epub: %w", err)
	}

	return book, nil
}
