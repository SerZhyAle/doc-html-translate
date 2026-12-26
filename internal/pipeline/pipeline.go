package pipeline

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"doc-html-translate/internal/browser"
	"doc-html-translate/internal/comic"
	"doc-html-translate/internal/config"
	"doc-html-translate/internal/dialog"
	"doc-html-translate/internal/epub"
	"doc-html-translate/internal/events"
	"doc-html-translate/internal/fb2"
	"doc-html-translate/internal/fdsec"
	"doc-html-translate/internal/fsutil"
	"doc-html-translate/internal/htmlconv"
	"doc-html-translate/internal/htmlgen"
	"doc-html-translate/internal/htmlsplit"
	"doc-html-translate/internal/i18n"
	"doc-html-translate/internal/img"
	"doc-html-translate/internal/jxl"
	"doc-html-translate/internal/limits"
	"doc-html-translate/internal/logging"
	"doc-html-translate/internal/md"
	"doc-html-translate/internal/mobi"
	"doc-html-translate/internal/ocr"
	"doc-html-translate/internal/outputpath"
	"doc-html-translate/internal/pdf"
	"doc-html-translate/internal/report"
	"doc-html-translate/internal/resultviewer"
	"doc-html-translate/internal/rtf"
	"doc-html-translate/internal/txt"
)

// ExitCode constants for structured error handling. The values are a published contract for the
// programs that call this CLI - OCR-INVOCATION.md section 1 - so a code never changes meaning and
// a new one is a contract amendment first.
const (
	ExitOK        = 0
	ExitArgsError = 1
	ExitIOError   = 2
	ExitEPUB      = 3
	ExitParse     = 3 // alias: same code for any parse error (EPUB or PDF)
	ExitAPI       = 4 // translation failed or stopped part-way; the book is still produced
	// ExitInterrupted is the shell's code for a run stopped by Ctrl+C, which the Ollama path
	// already returned before cancellation became cooperative.
	ExitInterrupted = 130
	// ExitStopped ends a run the caller stopped through -stop-file: the partial output is removed and no defect was
	// proven (CLI-EVENT-STREAM rule 11 code 16). Returned only when -stop-file was given (D2HTML-0292).
	ExitStopped = 16
)

var (
	openResultFn      = resultviewer.OpenResult
	comicExtractFn    = comic.Extract
	ocrLocateFn       = ocr.Locate
	ocrMissingLangsFn = ocr.MissingLangs
)

type Runner struct {
	cfg     config.Config
	engines engines
}

func NewRunner(cfg config.Config) Runner {
	return Runner{cfg: cfg, engines: defaultEngines()}
}

// flag formats a CLI option hint in the spelling the caller used: --name in verb mode (`convert`),
// -name in legacy bare mode.
func (r Runner) flag(name string) string {
	if r.cfg.VerbMode {
		return "--" + name
	}
	return "-" + name
}

// run executes the file-to-HTML pipeline; RunContext wraps it in the panic guard. Cancelling
// ctx (Ctrl+C) stops it between steps, pages, batches and OCR images; the output then has no
// completion record, so the next run rebuilds it instead of opening it.
// Steps: [1] Check existing / Extract -> [2] Build HTML -> [3] Translate -> [4] Open browser.
func (r Runner) run(ctx context.Context) (int, error) {
	dialog.Progress("checking", 0, 0)
	inputPath, err := filepath.Abs(r.cfg.InputFile)
	if err != nil {
		return ExitIOError, fmt.Errorf("resolve input path: %w", err)
	}
	// The run log is read by the author: the book's name stays out of it (DIAGNOSTIC-REPORT 8 B).
	report.HideDocument(inputPath)

	info, err := os.Stat(inputPath)
	switch {
	case os.IsNotExist(err):
		return ExitArgsError, fmt.Errorf("file not found: %s", inputPath)
	case err != nil:
		return ExitIOError, fmt.Errorf("cannot read input: %w", err)
	case info.IsDir():
		// A folder maps its output onto itself (no extension to strip), and a failed
		// "plain text" read of it then deleted the folder with everything in it.
		return ExitArgsError, fmt.Errorf("%s is a folder, not a document - pass a file", inputPath)
	case !info.Mode().IsRegular():
		return ExitArgsError, fmt.Errorf("%s is not a regular file", inputPath)
	case info.Size() == 0:
		return ExitArgsError, fmt.Errorf("%s is empty (0 bytes)", inputPath)
	}
	if f, err := os.Open(inputPath); err != nil {
		return ExitIOError, fmt.Errorf("cannot read input: %w", err)
	} else {
		_ = f.Close()
	}

	// Output directory: same location as file (or -folder path), named after the file
	// (without extension) - unless that name is taken by another document or by a
	// folder that is not ours, in which case a suffixed sibling is used.
	target, err := outputpath.Resolve(inputPath, r.cfg.OutputFolder)
	if err != nil {
		return ExitIOError, err
	}
	outputDir := target.Dir
	report.HideFolder(outputDir)
	report.HideFolder(target.Preferred)
	if outputDir != target.Preferred {
		logging.Printf("  %s is taken by other content - using %s\n", target.Preferred, outputDir)
	}
	indexPath := filepath.Join(outputDir, "index.html")
	if browser.PathTooLong(indexPath) {
		return ExitIOError, outputPathTooLongError(indexPath, r.flag("folder"))
	}

	// R4: an output that finished, from this very document, with the same result-affecting
	// options is opened as it is. Anything else - interrupted, partially translated, built with
	// other settings - is rebuilt, and the log says why.
	if _, err := os.Stat(indexPath); err == nil && target.State.Ours() && !r.cfg.Force {
		if outputpath.Locked(outputDir) {
			return ExitIOError, fmt.Errorf("%s: %w", outputDir, outputpath.ErrLocked)
		}
		reason, changed := outputpath.CheckReuse(outputDir, inputPath, outputpath.OptionsFor(r.cfg))
		if reason == outputpath.ReuseOCRIncomplete && !r.canRetryOCR(ctx) {
			if m, merr := outputpath.ReadMarker(outputDir); merr == nil && m.Complete != nil {
				if pagePath := outputpath.PageFile(outputDir, m.Complete); browser.PathTooLong(pagePath) {
					return ExitIOError, outputPathTooLongError(pagePath, r.flag("folder"))
				}
			}
			logging.Printf("Book already extracted (OCR is still unavailable): %s\n", outputDir)
			dialog.Progress("reused", 0, 0)
			if err := r.openFinished(ctx, outputDir, indexPath); err != nil {
				return ExitIOError, err
			}
			logging.Println("Done.")
			return ExitOK, nil
		}
		if reason != outputpath.ReuseOK {
			logging.Println(rebuildMessage(reason, changed, r.cfg.VerbMode))
			return r.build(ctx, inputPath, target)
		}
		if m, merr := outputpath.ReadMarker(outputDir); merr == nil && m.Complete != nil {
			if pagePath := outputpath.PageFile(outputDir, m.Complete); browser.PathTooLong(pagePath) {
				return ExitIOError, outputPathTooLongError(pagePath, r.flag("folder"))
			}
		}
		logging.Printf("Book already extracted: %s\n", outputDir)
		dialog.Progress("reused", 0, 0)
		if err := r.openFinished(ctx, outputDir, indexPath); err != nil {
			return ExitIOError, err
		}
		logging.Println("Done.")
		return ExitOK, nil
	}
	if target.State.Ours() && r.cfg.Force {
		logging.Printf("Book already extracted, forcing rebuild: %s\n", outputDir)
	}
	return r.build(ctx, inputPath, target)
}

// build converts inputPath into target.Dir from scratch.
func (r Runner) build(ctx context.Context, inputPath string, target outputpath.Target) (code int, err error) {
	dialog.Progress("extracting", 0, 0)
	outputDir := target.Dir
	ext := strings.ToLower(filepath.Ext(inputPath))

	// A FileDO secret file is decrypted first, before any output folder is claimed, so every
	// refusal that can come before the password does, and one that cannot leaves nothing behind.
	// The container stays the identity of the run (inputPath); srcPath is only the bytes the
	// extractor reads, and the plain copy is gone as soon as extraction has read it.
	srcPath := inputPath
	var plain *fdsec.Plain
	if fdsec.IsContainer(ext) {
		var code int
		var uerr error
		plain, code, uerr = r.unwrapContainer(ctx, inputPath)
		if uerr != nil {
			return code, uerr
		}
		defer plain.Remove()
		srcPath, ext = plain.Path, plain.Ext
	}

	// Step 1: Extract (format-specific)
	claim, cerr := claimOutputDir(target, inputPath)
	if cerr != nil {
		return ExitIOError, cerr
	}
	defer claim.release()
	cleanup := claim.cleanup
	// A stop the caller asked for through -stop-file leaves no partial output behind (CLI-EVENT-STREAM rule 15);
	// Ctrl+C keeps it, unmarked, for the next run to rebuild, and records the files this run wrote so user
	// files in the folder survive the next rebuild. Deferred after release, so it runs under the lock.
	defer func() {
		if code == ExitInterrupted && events.Stopped(ctx) {
			cleanup()
			return
		}
		if !claim.cleaned && !claim.recorded {
			if merr := claim.recordFiles(); merr != nil {
				logging.Errorf("  WARNING: could not record output files: %v\n", merr)
			}
		}
	}()

	var book *epub.Book
	// A standalone image has no text to extract: wrap it in a one-page HTML doc and
	// force the OCR overlay below, so the browser shows the picture with translatable
	// text plates laid over it (mirrors the extension's image OCR overlay).
	forceOCR := false
	if img.IsImage(ext) {
		logging.Println("[1/4] Preparing image..")
		book, err = img.Extract(srcPath, outputDir)
		if err != nil {
			cleanup()
			var ioErr *fsutil.IOError
			if errors.As(err, &ioErr) {
				return ExitIOError, formatFatalIOError(ioErr)
			}
			return ExitParse, fmt.Errorf("prepare image: %w", err)
		}
		forceOCR = true
	} else if comic.IsComic(ext) {
		// A comic archive is a container of page images with no text layer: wrap each
		// page in a one-page HTML doc and force the OCR overlay below, so the browser
		// shows every page with translatable text plates over the bubbles. Opening a
		// comic *is* the request to read its text, so OCR is forced here rather than
		// left to -ocr (same rationale as a standalone image).
		logging.Println("[1/4] Extracting comic archive..")
		book, err = comicExtractFn(ctx, srcPath, outputDir)
		if err != nil {
			cleanup()
			if errors.Is(err, epub.ErrProtected) {
				return ExitParse, err
			}
			return extractFailed(ctx, fmt.Errorf("extract comic: %w", err))
		}
		forceOCR = true
	} else {
		switch ext {
		case ".epub":
			logging.Println("[1/4] Extracting EPUB..")
			book, err = epub.Extract(srcPath, outputDir)
			if err != nil {
				cleanup()
				if errors.Is(err, epub.ErrProtected) {
					return ExitEPUB, err
				}
				return ExitEPUB, fmt.Errorf("extract epub: %w", err)
			}
			logging.Printf("  Title: %s\n", book.Title)
			logging.Printf("  Chapters: %d\n", len(book.Spine))
		case ".pdf":
			logging.Println("[1/4] Extracting PDF..")
			book, err = pdf.Extract(ctx, srcPath, outputDir)
			if err != nil {
				cleanup()
				return extractFailed(ctx, fmt.Errorf("extract pdf: %w", err))
			}
		case ".txt":
			if head, herr := readHead(srcPath, 4096); herr == nil {
				if desc := txt.LooksBinary(head); desc != "" {
					cleanup()
					return ExitParse, fmt.Errorf("%s looks like %s, not a text document - refusing to convert it into garbage",
						filepath.Base(inputPath), desc)
				}
			}
			logging.Println("[1/4] Extracting TXT..")
			book, err = txt.Extract(srcPath, outputDir)
			if err != nil {
				cleanup()
				return extractFailed(ctx, fmt.Errorf("extract txt: %w", err))
			}
		case ".md":
			logging.Println("[1/4] Extracting Markdown..")
			book, err = md.Extract(srcPath, outputDir)
			if err != nil {
				cleanup()
				return extractFailed(ctx, fmt.Errorf("extract markdown: %w", err))
			}
		case ".fb2":
			logging.Println("[1/4] Extracting FB2..")
			book, err = fb2.Extract(srcPath, outputDir)
			if err != nil {
				cleanup()
				return extractFailed(ctx, fmt.Errorf("extract fb2: %w", err))
			}
		case ".rtf":
			logging.Println("[1/4] Extracting RTF..")
			book, err = rtf.Extract(srcPath, outputDir)
			if err != nil {
				cleanup()
				return extractFailed(ctx, fmt.Errorf("extract rtf: %w", err))
			}
		case ".html", ".htm":
			logging.Println("[1/4] Extracting HTML..")
			book, err = htmlconv.Extract(srcPath, outputDir)
			if err != nil {
				cleanup()
				return extractFailed(ctx, fmt.Errorf("extract html: %w", err))
			}
		case ".mobi", ".azw3":
			logging.Println("[1/4] Extracting MOBI..")
			book, err = mobi.Extract(ctx, srcPath, outputDir)
			if err != nil {
				cleanup()
				if errors.Is(err, epub.ErrProtected) {
					return ExitParse, err
				}
				return extractFailed(ctx, fmt.Errorf("extract mobi: %w", err))
			}
		default:
			// Unknown extension: refuse known unsupported binary/office/archive/executable
			// formats unconditionally, and sniff any other unknown extension with LooksBinary
			// before falling back to plain text. This keeps genuine text files under unknown
			// extensions (e.g. .log, .dat) working while refusing .docx/.zip/.exe even if
			// their bytes happen to look textual.
			if KnownUnsupportedExtension(ext) {
				cleanup()
				return ExitParse, fmt.Errorf("unsupported format %q for %s - refusing to convert it as plain text",
					ext, filepath.Base(inputPath))
			}
			if head, herr := readHead(srcPath, 4096); herr == nil {
				if desc := txt.LooksBinary(head); desc != "" {
					cleanup()
					return ExitParse, fmt.Errorf("%s looks like %s, not a text document - refusing to convert it into garbage",
						filepath.Base(inputPath), desc)
				}
			}
			logging.Printf("[1/4] Unknown extension %q - reading as plain text..\n", ext)
			book, err = txt.Extract(srcPath, outputDir)
			if err != nil {
				cleanup()
				return extractFailed(ctx, fmt.Errorf("extract as txt: %w", err))
			}
		}
	}
	if err := jxl.NormalizeBook(ctx, book, outputDir); err != nil {
		cleanup()
		return extractFailed(ctx, fmt.Errorf("convert JPEG XL pictures: %w", err))
	}
	plain.Remove() // nil-safe: only a FileDO secret file has a plain copy
	if ctx.Err() != nil {
		return interrupted()
	}

	// Optional: split oversized pages at paragraph boundaries so browser
	// translation extensions (Chrome GT: ~5000 chars) can handle each page.
	// Single-page mode merges everything into one file anyway, so splitting is moot.
	if r.cfg.SplitSize > 0 && !r.cfg.SinglePage {
		n, err := htmlsplit.SplitIfNeeded(book, outputDir, r.cfg.SplitSize)
		if err != nil {
			cleanup()
			return ExitIOError, fmt.Errorf("split pages: %w", err)
		}
		if n > 0 {
			logging.Printf("  Split: %d additional pages created (%d total, max %d chars each)\n",
				n, len(book.Spine), r.cfg.SplitSize)
		}
	}

	if overlong := firstOverlongPagePath(outputDir, book, r.cfg.SinglePage); overlong != "" {
		cleanup()
		return ExitIOError, outputPathTooLongError(overlong, r.flag("folder"))
	}

	// Checkpoint the extracted/normalized/split files before long OCR and translation steps,
	// so even a hard kill preserves what this run created for the next rebuild to clear.
	if merr := claim.recordFiles(); merr != nil {
		logging.Errorf("  WARNING: could not record output files: %v\n", merr)
	}
	claim.recorded = false

	// Fixed here, before translation rewrites the title: every page and index.html must
	// namespace the saved reading position under this one key. The page count is taken
	// after the split, so a layout change does not offer a position in a page that is gone.
	var srcSize int64
	if fi, statErr := os.Stat(inputPath); statErr == nil {
		srcSize = fi.Size()
	}
	book.ReaderKey = htmlgen.ReaderKey(filepath.Base(inputPath), srcSize, book.Title, len(book.Spine))
	book.BookmarkKey = htmlgen.BookmarkKey(filepath.Base(inputPath), srcSize, book.Title)

	// Step 2: Inject navigation bars (must happen before translation).
	logging.Println("[2/4] Building HTML structure..")
	dialog.Progress("building", 0, 0)
	var generatedIndex string
	switch {
	case r.cfg.SinglePage:
		// Merge the whole document into one HTML page with an in-page contents panel.
		generatedIndex, err = htmlgen.GenerateSinglePageWithDepth(book, outputDir, filepath.Base(inputPath), r.cfg.TOCDepth)
		if err != nil {
			return ExitIOError, fmt.Errorf("generate single page: %w", err)
		}
		logging.Println("  Single-page mode - all content merged with in-page navigation.")
	case len(book.Spine) == 1:
		// A one-chapter result still needs the reader controls on its content page.
		generatedIndex, err = htmlgen.GenerateSinglePageIndex(book, outputDir)
		if err != nil {
			return ExitIOError, fmt.Errorf("generate single-page index: %w", err)
		}
		if err := htmlgen.InjectNavBars(book, outputDir, filepath.Base(inputPath)); err != nil {
			return ExitIOError, fmt.Errorf("inject reader controls: %w", err)
		}
		logging.Println("  Single page - reader controls added; TOC and page turns skipped.")
	default:
		if err := htmlgen.InjectNavBars(book, outputDir, filepath.Base(inputPath)); err != nil {
			return ExitIOError, fmt.Errorf("inject navbars: %w", err)
		}
		logging.Printf("  Navigation: %d pages\n", len(book.SpineHrefs()))
	}

	// Optional: OCR document images and overlay translatable text plates. Runs before
	// translation so the overlay text is translated too. Best-effort - never fatal.
	var ocrState string
	if ((r.cfg.OCR && SupportsImageOCR(ext)) || forceOCR) && ctx.Err() == nil {
		ocrState = r.overlayImagesSafe(ctx, book, outputDir)
	}
	if ctx.Err() != nil {
		return interrupted()
	}

	// Step 3: Translation
	outcome := r.translate(ctx, book, outputDir)
	if ctx.Err() != nil {
		return interrupted()
	}

	// Generate TOC after translation so snippets reflect translated text.
	dialog.Progress("saving", 0, 0)
	if len(book.Spine) > 1 {
		// No authored TOC (NCX/nav for EPUB, bookmarks for PDF)? Synthesize a
		// multi-level TOC from the headings on the now-final pages, injecting
		// stable anchors. Runs on the translated files so labels are translated.
		if len(book.TOC) == 0 {
			book.TOC = htmlgen.BuildFallbackTOC(book, outputDir, outcome.snippets)
		}

		generatedIndex, err = htmlgen.GenerateIndexWithSnippetsDepth(book, outputDir, outcome.snippets, r.cfg.TOCDepth)
		if err != nil {
			return ExitIOError, fmt.Errorf("generate index: %w", err)
		}
		logging.Printf("  TOC created: %s\n", generatedIndex)
		if err := htmlgen.WriteSearchIndex(book, outputDir); err != nil {
			return ExitIOError, fmt.Errorf("write search index: %w", err)
		}
	}

	// Record every converter-created file before marking completion, so future rebuilds and
	// deletion keep user files saved inside the output folder.
	if merr := claim.recordFiles(); merr != nil {
		logging.Errorf("  WARNING: could not record output files: %v\n", merr)
	}

	// The very last write: from here on the output counts as finished and may be reopened.
	// Without it the next run rebuilds, so a failure to write it costs time, not correctness.
	if err := outputpath.MarkComplete(outputDir, inputPath, outputpath.Completion{
		ToolVersion: logging.AppVersion,
		Options:     outputpath.OptionsFor(r.cfg),
		OCRForced:   forceOCR,
		OCR:         ocrState,
		Translation: outcome.state,
		Entry:       contentEntryRel(book, r.cfg.SinglePage),
	}); err != nil {
		logging.Errorf("  WARNING: could not record the finished output: %v\n", err)
		dialog.Progress("warning", 0, 0)
	} else if plain != nil {
		// The result sits beside the user's documents in the clear: say so, once.
		logging.Printf("Note: the converted pages in %s are not encrypted.\n", outputDir)
	}

	if len(book.SkippedPages) > 0 {
		logging.Printf("  WARNING: %s\n", i18n.S("Skipped unreadable or incomplete pages (%d): %s",
			len(book.SkippedPages), strings.Join(book.SkippedPages, ", ")))
	}

	// Step 4: Open result - a partial translation is still opened, it is the book the
	// reader asked for with some pages in the source language.
	if err := r.openFinished(ctx, outputDir, generatedIndex); err != nil {
		return ExitIOError, err
	}

	if outcome.state == outputpath.TranslationPartial {
		return ExitAPI, outcome.partialError()
	}
	if outcome.err != nil {
		return ExitAPI, outcome.err
	}
	logging.Println("Done.")
	return ExitOK, nil
}

func (r Runner) openFinished(ctx context.Context, outputDir, indexPath string) error {
	if r.cfg.NoOpen {
		logging.Printf("[4/4] Browser open skipped (%s)\n", r.flag("noopen"))
		return nil
	}
	if r.cfg.OpenWith == config.OpenWithViewer {
		logging.Println("[4/4] Opening in Fast Media Sorter & Sharing..")
	} else {
		logging.Println("[4/4] Opening in browser..")
	}
	outcome, err := openResultFn(ctx, outputDir, indexPath, resultviewer.OpenOptions{
		OpenWith:   r.cfg.OpenWith,
		ViewerPath: r.cfg.ViewerPath,
		Lang:       "en",
	})
	if outcome.FallbackMessage != "" {
		logging.Println(outcome.FallbackMessage)
	}
	if err != nil {
		if errors.Is(err, browser.ErrPathTooLong) {
			return outputPathTooLongError(indexPath, r.flag("folder"))
		}
		return fmt.Errorf("open browser: %w", err)
	}
	return nil
}

// extractFailed classifies an extraction that returned an error. A helper killed because the
// run was cancelled fails like a broken file, but the reader pressed Ctrl+C: that is an
// interrupted run, not a parse failure. Fatal filesystem or device I/O errors exit with
// ExitIOError (2, OCR-INVOCATION section 1) and a plain localized message naming the target
// or source disk/folder.
func extractFailed(ctx context.Context, err error) (int, error) {
	if ctx.Err() != nil {
		return interrupted()
	}
	if errors.Is(err, limits.ErrNotEnoughMemory) {
		return ExitIOError, unwrapNotEnoughMemory(err)
	}
	var ioErr *fsutil.IOError
	if errors.As(err, &ioErr) {
		return ExitIOError, formatFatalIOError(ioErr)
	}
	return ExitParse, err
}

func unwrapNotEnoughMemory(err error) error {
	for cur := err; cur != nil; cur = errors.Unwrap(cur) {
		if errors.Is(cur, limits.ErrNotEnoughMemory) {
			next := errors.Unwrap(cur)
			if next == nil || !errors.Is(next, limits.ErrNotEnoughMemory) {
				return cur
			}
		}
	}
	return err
}

type localizedIOError struct {
	msg string
	err *fsutil.IOError
}

func (e *localizedIOError) Error() string { return e.msg }
func (e *localizedIOError) Unwrap() error { return e.err }

func formatFatalIOError(ioErr *fsutil.IOError) error {
	if ioErr.Kind == fsutil.IOKindRead {
		target := ioErr.Target
		if target == "" {
			target = fsutil.FormatLocation(ioErr.Path)
		}
		return &localizedIOError{
			msg: i18n.S("cannot read source from %s - check that the drive is connected and try again", target),
			err: ioErr,
		}
	}
	if fsutil.IsNoSpace(ioErr) {
		target := fsutil.FormatDiskAndPath(ioErr.Path)
		if target == "" {
			target = ioErr.Target
		}
		return &localizedIOError{
			msg: i18n.S("cannot write output - disk %s is full; free space or choose another folder", target),
			err: ioErr,
		}
	}
	target := ioErr.Target
	if target == "" {
		target = fsutil.FormatLocation(ioErr.Path)
	}
	return &localizedIOError{
		msg: i18n.S("cannot write output to %s - check permissions and free space, then try again", target),
		err: ioErr,
	}
}

func interrupted() (int, error) {
	return ExitInterrupted, fmt.Errorf("%s", i18n.S("interrupted - the output is incomplete and will be rebuilt on the next run"))
}

// contentEntryRel returns the slash-separated path relative to outputDir of the first page
// that holds the document's content (OCR-INVOCATION 1.3 Part 1 item A.2).
func contentEntryRel(book *epub.Book, singlePage bool) string {
	base := path.Clean(filepath.ToSlash(book.BasePath))
	joinBase := func(href string) string {
		h := path.Clean(filepath.ToSlash(href))
		if base != "" && base != "." {
			return path.Clean(base + "/" + h)
		}
		return h
	}
	if singlePage {
		return joinBase("index.html")
	}
	spine := book.SpineHrefs()
	if len(spine) == 1 {
		return joinBase(spine[0])
	}
	return "index.html"
}

// readHead returns up to n leading bytes of a file, for format sniffing. A short read (the
// file is smaller than n) is not an error - it returns what there was.
func readHead(path string, n int) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, n)
	got, err := io.ReadFull(f, buf)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return nil, err
	}
	return buf[:got], nil
}
