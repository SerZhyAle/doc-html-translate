package comic

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/bodgit/sevenzip"

	"doc-html-translate/internal/epub"
	"doc-html-translate/internal/fsutil"
)

// openCB7 lists a 7z (CB7) container using the pure-Go bodgit/sevenzip reader
// (BSD-3-Clause). Nothing is decompressed during listing; each entry opens on
// demand when Extract streams it to disk.
func openCB7(ctx context.Context, path string) (arc *archive, err error) {
	if ctx != nil {
		if cerr := ctx.Err(); cerr != nil {
			return nil, cerr
		}
	}
	defer func() {
		if rec := recover(); rec != nil {
			arc = nil
			err = fmt.Errorf("corrupt 7z archive: %v", rec)
		}
	}()

	r, oerr := sevenzip.OpenReader(path)
	if oerr != nil {
		if mapped := mapCB7Err(path, oerr); mapped != oerr {
			return nil, mapped
		}
		return nil, fmt.Errorf("open cb7: %w", oerr)
	}

	arc = &archive{count: len(r.File), close: func() { _ = r.Close() }}
	for _, f := range r.File {
		if !f.FileInfo().Mode().IsRegular() {
			continue
		}
		file := f
		size := int64(min(file.UncompressedSize, math.MaxInt64))
		arc.entries = append(arc.entries, entry{
			name: file.Name,
			size: size,
			open: func() (io.ReadCloser, error) { return openCB7File(ctx, file, path) },
		})
	}
	return arc, nil
}

func openCB7File(ctx context.Context, f *sevenzip.File, path string) (rc io.ReadCloser, err error) {
	if ctx != nil {
		if cerr := ctx.Err(); cerr != nil {
			return nil, cerr
		}
	}
	defer func() {
		if rec := recover(); rec != nil {
			rc = nil
			err = fmt.Errorf("corrupt 7z entry %s: %v", f.Name, rec)
		}
	}()

	raw, oerr := f.Open()
	if oerr != nil {
		return nil, mapCB7Err(path, oerr)
	}
	return &cb7EntryReader{ctx: ctx, rc: raw, name: f.Name, path: path}, nil
}

func mapCB7Err(path string, err error) error {
	var readErr *sevenzip.ReadError
	if errors.As(err, &readErr) && readErr.Encrypted {
		return epub.ErrProtected
	}
	if fsutil.IsReadIOError(err) {
		return fsutil.NewReadIOError(path, err)
	}
	return err
}

type cb7EntryReader struct {
	ctx  context.Context
	rc   io.ReadCloser
	name string
	path string
}

func (r *cb7EntryReader) Read(p []byte) (n int, err error) {
	if r.ctx != nil {
		if cerr := r.ctx.Err(); cerr != nil {
			return 0, cerr
		}
	}
	defer func() {
		if rec := recover(); rec != nil {
			n = 0
			err = fmt.Errorf("corrupt 7z entry %s: %v", r.name, rec)
		}
	}()

	n, err = r.rc.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		return n, mapCB7Err(r.path, err)
	}
	return n, err
}

func (r *cb7EntryReader) Close() error {
	return r.rc.Close()
}
