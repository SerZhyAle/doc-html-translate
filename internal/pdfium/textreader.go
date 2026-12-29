package pdfium

import (
	"context"
	"errors"
	"runtime"

	"github.com/klippa-app/go-pdfium/requests"
)

// fastTextThreshold is how many characters a document yields on the guarded engine before the
// fast one is started. Below it the start of a second engine costs more than it saves.
const fastTextThreshold = 20_000

// fastEngineSupported: only where wazero compiles to machine code. The 386 build interprets the
// module, has a 2 GB address space for it, and keeps the one guarded engine.
var fastEngineSupported = runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64"

// TextReader reads the characters of a PDF page by page (ticket D2HTML-0490).
//
// Reading one character takes several calls into the engine, and on a guarded engine the guard is
// most of their cost. Dropping the guard alone is not an option: compiled WebAssembly cannot be
// preempted by the Go scheduler, so a page that sends PDFium into an endless loop would block the
// next garbage collection, and with it the code that handles Ctrl+C and -stop-file.
//
// So every page is parsed on the guarded engine first. What can loop on hostile input is the parse;
// once it returned, the same module on the same bytes parses the page again on the fast engine, and
// the getters called there are bounded by the page's character count.
//
// Once the fast engine runs, the guarded one parses one page ahead, so the two parses overlap.
type TextReader struct {
	ctx     context.Context
	cancel  context.CancelFunc // stops a parse running ahead when the reader is closed
	ahead   *aheadParse
	path    string
	guard   *Document
	fast    *Document
	noFast  bool
	charSum int
}

// OpenTextFile opens the PDF at path for reading its text.
func OpenTextFile(ctx context.Context, path string) (*TextReader, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithCancel(ctx)
	guard, err := OpenFile(ctx, path)
	if err != nil {
		cancel()
		return nil, err
	}
	return &TextReader{ctx: ctx, cancel: cancel, path: path, guard: guard, noFast: !fastEngineSupported}, nil
}

// aheadParse is the guarded parse of one page, running or finished.
type aheadParse struct {
	index int
	done  chan struct{}
	page  *StructuredPageText
	count int
	err   error
}

// parse returns the guarded parse of the page, taking the one made ahead when it is that page.
func (r *TextReader) parse(pageIndex int) (*StructuredPageText, int, error) {
	if a := r.ahead; a != nil {
		r.ahead = nil
		<-a.done
		if a.index == pageIndex {
			return a.page, a.count, a.err
		}
	}
	return r.guard.parseTextPage(pageIndex)
}

func (r *TextReader) parseAhead(pageIndex int) {
	a := &aheadParse{index: pageIndex, done: make(chan struct{})}
	r.ahead = a
	go func() {
		defer close(a.done)
		a.page, a.count, a.err = r.guard.parseTextPage(a.index)
	}()
}

// PageCount returns the number of pages in the document.
func (r *TextReader) PageCount() (int, error) { return r.guard.PageCount() }

// PageChars returns the size and the characters of the 0-based page; Rects stays empty.
func (r *TextReader) PageChars(pageIndex int) (*StructuredPageText, error) {
	page, count, err := r.parse(pageIndex)
	if err != nil {
		return nil, err
	}
	if count <= 0 {
		return page, nil
	}
	r.charSum += count
	if doc := r.fastDocument(); doc != nil {
		// Past the last page this fails at once, and nobody asks for that result.
		r.parseAhead(pageIndex + 1)
		out, err := doc.structuredText(pageIndex, requests.GetPageTextStructuredModeChars)
		if err == nil {
			return out, nil
		}
		if r.ctx.Err() != nil {
			return nil, r.ctx.Err()
		}
		r.dropFast()
	}
	return r.guard.structuredText(pageIndex, requests.GetPageTextStructuredModeChars)
}

// fastDocument returns the document on the fast engine, or nil when it is not worth starting or
// did not start; the guarded engine can always do the work.
func (r *TextReader) fastDocument() *Document {
	if r.fast != nil || r.noFast || r.charSum < fastTextThreshold {
		return r.fast
	}
	rt, err := fastShared.get()
	if err == nil {
		r.fast, err = rt.OpenFile(r.ctx, r.path)
	}
	if err != nil {
		r.dropFast()
	}
	return r.fast
}

func (r *TextReader) dropFast() {
	if r.fast != nil {
		_ = r.fast.Close()
	}
	r.fast, r.noFast = nil, true
}

// Close releases both engines' documents and file handles. It is idempotent.
func (r *TextReader) Close() error {
	if a := r.ahead; a != nil {
		r.ahead = nil
		select {
		case <-a.done:
		default:
			// A page nobody asked for must not keep the caller waiting, however long it parses.
			r.cancel()
			<-a.done
		}
	}
	defer r.cancel()
	var fastErr error
	if r.fast != nil {
		fastErr = r.fast.Close()
	}
	return errors.Join(fastErr, r.guard.Close())
}
