package comic

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/nwaples/rardecode/v2"

	"doc-html-translate/internal/epub"
	"doc-html-translate/internal/fsutil"
	"doc-html-translate/internal/limits"
	"doc-html-translate/internal/logging"
)

// rarMaxDictBytes caps RAR decoder dictionary memory to protect 32-bit
// windows/386 builds from multi-gigabyte RAR5 dictionary allocations.
// Archives needing a larger dictionary fail cleanly with ErrDictionaryTooLarge
// and can fall back to an installed 7-Zip.
const rarMaxDictBytes = 128 << 20

// openCBR lists a RAR4/RAR5 (CBR) container using the pure-Go rardecode/v2
// reader (BSD-2-Clause, no unRAR restriction). Non-solid pages open on demand;
// solid RAR archives defer sequential extraction to arc.fetch so listing
// budgets are checked before any bytes are decompressed.
func openCBR(ctx context.Context, path string) (arc *archive, err error) {
	if ctx != nil {
		if cerr := ctx.Err(); cerr != nil {
			return nil, cerr
		}
	}
	defer func() {
		if rec := recover(); rec != nil {
			arc = nil
			err = fmt.Errorf("corrupt RAR archive: %v", rec)
		}
	}()

	files, lerr := rardecode.List(path, rardecode.MaxDictionarySize(rarMaxDictBytes))
	if lerr != nil {
		if mapped := mapCBRErr(path, lerr); mapped != lerr {
			return nil, mapped
		}
		return nil, fmt.Errorf("open cbr: %w", lerr)
	}

	arc = &archive{count: len(files), close: func() {}}
	hasSolid := false
	for i, f := range files {
		// rardecode.FileHeader.Mode() does not set fs.ModeSymlink on HostOSWindows,
		// so check LinkType explicitly alongside IsDir and Mode().IsRegular().
		if f.IsDir || f.LinkType != rardecode.LinkTypeNone || !f.Mode().IsRegular() {
			continue
		}
		if (f.Encrypted || f.HeaderEncrypted) && isPageEntry(f.Name) {
			return nil, epub.ErrProtected
		}
		if (f.UnKnownSize || f.UnPackedSize < 0) && isPageEntry(f.Name) {
			return nil, limits.UncheckableListing(f.Name)
		}
		if f.Solid && isPageEntry(f.Name) {
			hasSolid = true
		}
		rf := f
		arc.entries = append(arc.entries, entry{
			name: rf.Name,
			size: rf.UnPackedSize,
			idx:  i,
			open: func() (io.ReadCloser, error) { return openCBRFile(ctx, rf, path) },
		})
	}

	if hasSolid {
		arc.fetch = func(pages []entry) ([]entry, error) {
			return extractSolidRAR(ctx, path, pages, arc)
		}
	}
	return arc, nil
}

func openCBRFile(ctx context.Context, rf *rardecode.File, path string) (rc io.ReadCloser, err error) {
	if ctx != nil {
		if cerr := ctx.Err(); cerr != nil {
			return nil, cerr
		}
	}
	defer func() {
		if rec := recover(); rec != nil {
			rc = nil
			err = fmt.Errorf("corrupt RAR entry %s: %v", rf.Name, rec)
		}
	}()

	raw, oerr := rf.Open()
	if oerr != nil {
		return nil, mapCBRErr(path, oerr)
	}
	return &cbrEntryReader{ctx: ctx, rc: raw, name: rf.Name, path: path}, nil
}

// extractSolidRAR streams a solid RAR archive sequentially into a private temp
// directory, keeping only the selected pages and discarding preceding entries
// under capped budgets so the solid dictionary stays synchronized.
func extractSolidRAR(ctx context.Context, path string, pages []entry, arc *archive) (out []entry, err error) {
	if ctx != nil {
		if cerr := ctx.Err(); cerr != nil {
			return nil, cerr
		}
	}
	defer func() {
		if rec := recover(); rec != nil {
			out = nil
			err = fmt.Errorf("corrupt solid RAR archive: %v", rec)
		}
	}()

	if len(pages) == 0 {
		return nil, nil
	}

	want := make(map[int]int, len(pages))
	lastWantedIdx := -1
	for pos, pg := range pages {
		want[pg.idx] = pos
		if pg.idx > lastWantedIdx {
			lastWantedIdx = pg.idx
		}
	}

	dir, derr := os.MkdirTemp("", "doc-html-translate-comic-rar-")
	if derr != nil {
		return nil, fmt.Errorf("create temp dir: %w", derr)
	}
	keepDir := false
	defer func() {
		if !keepDir {
			_ = os.RemoveAll(dir)
		}
	}()

	rc, oerr := rardecode.OpenReader(path, rardecode.MaxDictionarySize(rarMaxDictBytes))
	if oerr != nil {
		if mapped := mapCBRErr(path, oerr); mapped != oerr {
			return nil, mapped
		}
		return nil, fmt.Errorf("open solid cbr: %w", oerr)
	}
	defer func() { _ = rc.Close() }()

	extractedPaths := make([]string, len(pages))
	drainBudget := limits.MaxArchiveTotalBytes
	extractedCount := 0
	var firstStreamErr error

	for idx := 0; idx <= lastWantedIdx; idx++ {
		if ctx != nil {
			if cerr := ctx.Err(); cerr != nil {
				return nil, cerr
			}
		}
		hdr, nerr := rc.Next()
		if errors.Is(nerr, io.EOF) {
			break
		}
		if nerr != nil {
			mapped := mapCBRErr(path, nerr)
			if isFatalCBRError(mapped) {
				return nil, mapped
			}
			if extractedCount == 0 {
				return nil, fmt.Errorf("read solid cbr: %w", mapped)
			}
			logging.Printf("  WARNING: solid RAR stream stopped early after %d page(s): %v\n", extractedCount, mapped)
			break
		}

		if pos, ok := want[idx]; ok {
			tmpPath := filepath.Join(dir, fmt.Sprintf("p_%06d%s", pos, strings.ToLower(filepath.Ext(hdr.Name))))
			var readErr error
			var writeErr error
			rr := &errReader{r: newCtxReader(ctx, rc), err: &readErr}
			werr := fsutil.Write(tmpPath, 0o644, func(w io.Writer) error {
				ew := &errWriter{w: w, err: &writeErr}
				_, cerr := limits.CopyCapped(ew, rr, hdr.Name, maxPageBytes)
				return cerr
			})
			if werr != nil {
				_ = os.Remove(tmpPath)
				if writeErr != nil || (readErr == nil && !errors.Is(werr, limits.ErrTooLarge)) {
					if isFatalCBRError(werr) {
						return nil, werr
					}
					return nil, fsutil.NewWriteIOError(dir, werr)
				}
				mapped := mapCBRErr(path, werr)
				if readErr != nil {
					mapped = mapCBRErr(path, readErr)
				}
				if isFatalCBRError(mapped) {
					return nil, mapped
				}
				if firstStreamErr == nil {
					firstStreamErr = mapped
				}
				if extractedCount == 0 && !errors.Is(werr, limits.ErrTooLarge) && isRARCodecFallbackErr(mapped) {
					return nil, mapped
				}
				logging.Printf("  WARNING: comic page %s could not be read, skipped: %v\n", hdr.Name, mapped)
				continue
			}
			extractedPaths[pos] = tmpPath
			extractedCount++
			continue
		}

		if !hdr.IsDir && hdr.LinkType == rardecode.LinkTypeNone {
			if drainBudget <= 0 {
				return nil, limits.CheckArchive(arc.count, uint64(limits.MaxArchiveTotalBytes)+1)
			}
			capBytes := min(int64(maxPageBytes), drainBudget)
			drained, derr := limits.CopyCapped(io.Discard, newCtxReader(ctx, rc), hdr.Name, capBytes)
			drainBudget -= drained
			if derr != nil {
				mapped := mapCBRErr(path, derr)
				if isFatalCBRError(mapped) || errors.Is(mapped, limits.ErrTooLarge) {
					return nil, mapped
				}
				if extractedCount == 0 {
					return nil, fmt.Errorf("read solid cbr: %w", mapped)
				}
				logging.Printf("  WARNING: solid RAR stream stopped while skipping %s: %v\n", hdr.Name, mapped)
				break
			}
		}
	}

	if extractedCount == 0 && firstStreamErr != nil {
		return nil, firstStreamErr
	}

	keepDir = true
	arc.close = func() { _ = os.RemoveAll(dir) }
	for pos, pg := range pages {
		p := extractedPaths[pos]
		if p == "" {
			continue
		}
		pagePath := p
		pg.open = func() (io.ReadCloser, error) {
			f, ferr := openFn(pagePath)
			if ferr != nil && fsutil.IsReadIOError(ferr) {
				return nil, fsutil.NewReadIOError(pagePath, ferr)
			}
			return f, ferr
		}
		out = append(out, pg)
	}
	return out, nil
}

func mapCBRErr(path string, err error) error {
	if errors.Is(err, rardecode.ErrArchiveEncrypted) || errors.Is(err, rardecode.ErrArchivedFileEncrypted) {
		return epub.ErrProtected
	}
	if fsutil.IsReadIOError(err) {
		return fsutil.NewReadIOError(path, err)
	}
	return err
}

func isFatalCBRError(err error) bool {
	var ioErr *fsutil.IOError
	return errors.As(err, &ioErr) ||
		errors.Is(err, epub.ErrProtected) ||
		errors.Is(err, context.Canceled) ||
		errors.Is(err, context.DeadlineExceeded)
}

func isRARCodecFallbackErr(err error) bool {
	return errors.Is(err, rardecode.ErrUnsupportedDecoder) ||
		errors.Is(err, rardecode.ErrDictionaryTooLarge) ||
		errors.Is(err, rardecode.ErrUnknownDecoder) ||
		errors.Is(err, rardecode.ErrUnknownVersion) ||
		errors.Is(err, rardecode.ErrMultipleDecoders)
}

type cbrEntryReader struct {
	ctx  context.Context
	rc   io.ReadCloser
	name string
	path string
}

func (r *cbrEntryReader) Read(p []byte) (n int, err error) {
	if r.ctx != nil {
		if cerr := r.ctx.Err(); cerr != nil {
			return 0, cerr
		}
	}
	defer func() {
		if rec := recover(); rec != nil {
			n = 0
			err = fmt.Errorf("corrupt RAR entry %s: %v", r.name, rec)
		}
	}()

	n, err = r.rc.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		return n, mapCBRErr(r.path, err)
	}
	return n, err
}

func (r *cbrEntryReader) Close() error {
	return r.rc.Close()
}
