package pipeline

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"

	"doc-html-translate/internal/browser"
	"doc-html-translate/internal/epub"
	"doc-html-translate/internal/fsutil"
	"doc-html-translate/internal/i18n"
	"doc-html-translate/internal/logging"
	"doc-html-translate/internal/outputpath"
)

// outputClaim is a run's hold on its output directory: the lock, what pre-existed before
// this run wrote, and what this run may delete when it fails. The rule it enforces is that
// a run only ever deletes what it created or what its own file list records - never a folder
// that merely shares the book's name, and never user files saved inside a result folder.
type outputClaim struct {
	dir         string
	created     bool // this run made the directory, so failure removes it outright when no user files exist
	preExisting outputpath.Snapshot
	cleaned     bool
	recorded    bool
	lock        *outputpath.Lock
}

// claimOutputDir creates or takes over target.Dir for a build from source, locks it and
// writes the ownership marker. On a rebuild, only files recorded in the previous file list
// are removed so user files inside the folder survive; a pre-list output keeps existing
// files intact. A pre-existing empty folder is used but, not being ours, is only ever
// emptied again - never removed.
func claimOutputDir(target outputpath.Target, source string) (*outputClaim, error) {
	c := &outputClaim{dir: target.Dir}
	if err := os.MkdirAll(filepath.Dir(target.Dir), 0o755); err != nil {
		return nil, formatOutputDirError("create output parent", target.Dir, err, false)
	}
	// Mkdir, not MkdirAll: only its success proves this run created the directory. A
	// concurrent run that got there first leaves ErrExist, and then the lock decides.
	switch err := os.Mkdir(target.Dir, 0o755); {
	case err == nil:
		c.created = true
	case !errors.Is(err, os.ErrExist):
		return nil, formatOutputDirError("create output dir", target.Dir, err, true)
	}

	lock, err := outputpath.AcquireLock(target.Dir)
	if err != nil {
		// Deliberately no cleanup: without the lock this run owns nothing in there,
		// even a directory it just created may already be another run's output.
		return nil, fmt.Errorf("%s: %w", target.Dir, err)
	}
	c.lock = lock

	// Re-check under the lock: a run that finished while we waited may have claimed
	// the directory for another document.
	switch st := outputpath.Inspect(target.Dir, source); {
	case c.created, st == outputpath.StateEmpty:
	case st.Ours():
		// Refuse while the old result is still whole and still marked finished.
		if err := outputpath.CheckRemovable(target.Dir); err != nil {
			c.release()
			return nil, fmt.Errorf("cannot rebuild, the previous result was not changed: %w", err)
		}
		// Drop the completion record before deleting anything: a clear that still fails
		// halfway must leave a folder that is ours and is rebuilt, never reopened.
		if err := outputpath.WriteMarker(target.Dir, source); err != nil {
			c.release()
			return nil, fmt.Errorf("write output marker: %w", err)
		}
		kept, hadManifest, err := outputpath.ClearOwned(target.Dir, outputpath.LockName)
		if err != nil {
			c.release()
			return nil, fmt.Errorf("clear previous output: %w", err)
		}
		if kept > 0 {
			if hadManifest {
				logging.Printf("  Kept %d extra file(s) not created by the converter in %s\n", kept, target.Dir)
			} else {
				logging.Printf("  Keeping %d existing file(s) in %s (output has no file list)\n", kept, target.Dir)
			}
		}
	default:
		c.release()
		return nil, fmt.Errorf("%s now holds other content - not writing into it", target.Dir)
	}

	if !c.created {
		snap, err := outputpath.CaptureSnapshot(target.Dir)
		if err != nil {
			c.release()
			return nil, fmt.Errorf("snapshot output dir: %w", err)
		}
		c.preExisting = snap
	}

	if err := outputpath.WriteMarker(target.Dir, source); err != nil {
		c.cleanup()
		c.release()
		return nil, fmt.Errorf("write output marker: %w", err)
	}
	return c, nil
}

// recordFiles writes the manifest of files created or replaced by this run relative to
// preExisting. It runs only while the lock is held.
func (c *outputClaim) recordFiles() error {
	if c.cleaned {
		return nil
	}
	if err := outputpath.WriteManifestDiff(c.dir, c.preExisting); err != nil {
		return err
	}
	c.recorded = true
	return nil
}

// cleanup undoes a failed build. It runs only while the lock is held.
func (c *outputClaim) cleanup() {
	c.cleaned = true
	if c.created && !c.preExisting.HasFiles() {
		_ = os.RemoveAll(c.dir)
		return
	}
	_ = outputpath.ClearNew(c.dir, c.preExisting, outputpath.LockName)
}

func (c *outputClaim) release() {
	c.lock.Release()
}

// formatOutputDirError turns OS folder-creation failures into a plain localized message
// with a next step instead of raw mkdir text. On Windows, Defender Controlled Folder
// Access reports ERROR_FILE_NOT_FOUND when creating a child inside an existing protected
// folder, so ErrNotExist with parentExists is reported as a write/protection failure.
func formatOutputDirError(action, targetDir string, err error, parentExists bool) error {
	parent := filepath.Dir(targetDir)
	if fsutil.IsNoSpace(err) {
		return formatFatalIOError(fsutil.NewWriteIOError(parent, err))
	}
	if errors.Is(err, os.ErrPermission) || (fsutil.IsWriteIOError(err) && !fsutil.IsReadIOError(err)) || (parentExists && errors.Is(err, os.ErrNotExist)) {
		return &localizedIOError{
			msg: i18n.S("cannot write to %s - the folder may be read-only or protected; choose another folder in Output folder or with --folder", fsutil.FormatLocation(parent)),
			err: fsutil.NewWriteIOError(parent, err),
		}
	}
	return fmt.Errorf("%s: %w", action, err)
}

type pathTooLongError struct {
	msg string
}

func (e *pathTooLongError) Error() string { return e.msg }
func (e *pathTooLongError) Unwrap() error { return browser.ErrPathTooLong }

// outputPathTooLongError formats a plain localized refusal when a generated HTML path
// exceeds the Windows browser path limit (browser.MaxPath), naming the path length,
// limit, and how to pick a shorter folder.
func outputPathTooLongError(p, folderFlag string) error {
	return &pathTooLongError{
		msg: i18n.S("output path is too long for the browser (%d characters, limit %d) - choose a shorter folder in Output folder or with %s",
			browser.PathLen(p), browser.MaxPath, folderFlag),
	}
}

// firstOverlongPagePath returns the first output HTML path of book (index.html or any
// chapter page) that exceeds browser.MaxPath, or "" when every page fits.
func firstOverlongPagePath(outputDir string, book *epub.Book, singlePage bool) string {
	idx := filepath.Join(outputDir, "index.html")
	if browser.PathTooLong(idx) {
		return idx
	}
	if singlePage || book == nil {
		return ""
	}
	base := filepath.FromSlash(path.Clean(filepath.ToSlash(book.BasePath)))
	for _, href := range book.SpineHrefs() {
		rel := filepath.FromSlash(path.Clean(filepath.ToSlash(href)))
		var p string
		if base != "" && base != "." {
			p = filepath.Join(outputDir, base, rel)
		} else {
			p = filepath.Join(outputDir, rel)
		}
		if browser.PathTooLong(p) {
			return p
		}
	}
	return ""
}
