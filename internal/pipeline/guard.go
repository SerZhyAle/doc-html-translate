package pipeline

import (
	"context"
	"errors"
	"runtime/debug"

	"doc-html-translate/internal/epub"
	"doc-html-translate/internal/events"
	"doc-html-translate/internal/i18n"
	"doc-html-translate/internal/logging"
	"doc-html-translate/internal/outputpath"
)

// ExitInternal is the code for a panic that reached the top of the pipeline. It reuses the
// parse code rather than adding one, because the exit codes are a published contract
// (OCR-INVOCATION) and a new code is an amendment there first; and a panic that escapes every
// narrower guard is, in practice, a third-party parser failing on this document, which is what
// the parse code already tells a caller: this input could not be converted.
const ExitInternal = ExitParse

// Run is RunContext without cancellation.
func (r Runner) Run() (int, error) {
	return r.RunContext(context.Background())
}

// RunContext executes the pipeline behind a last-resort panic guard, so a bug or a library panic ends
// as a logged internal error and a clean exit code instead of a Go crash dump on the console.
// The stack still goes to the run log: a recovered panic must stay diagnosable.
func (r Runner) RunContext(ctx context.Context) (code int, err error) {
	defer func() {
		if p := recover(); p != nil {
			logging.RunLogf("internal error: %v\n%s\n", p, debug.Stack())
			code, err = ExitInternal, errors.New(i18n.S("internal error while converting (details in the run log): %v", p))
		}
	}()
	code, err = r.run(ctx)
	if code == ExitInterrupted && events.Stopped(ctx) {
		code, err = ExitStopped, errors.New(i18n.S("stopped - the partial output was removed"))
	}
	return code, err
}

// overlayImagesSafe keeps the OCR stage best-effort even against a panic outside the per-image
// guard (the page rewriting, the colour sampling): the pages keep whatever overlay was written
// and the conversion goes on without the rest.
func (r Runner) overlayImagesSafe(ctx context.Context, book *epub.Book, outputDir string) (state string) {
	defer func() {
		if p := recover(); p != nil {
			logging.Printf("  WARNING: OCR overlay stopped by an internal error: %v\n", p)
			logging.RunLogf("%s\n", debug.Stack())
			state = outputpath.OCRFailed
		}
	}()
	return r.overlayImages(ctx, book, outputDir)
}
