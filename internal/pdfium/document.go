package pdfium

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"

	gpdfium "github.com/klippa-app/go-pdfium"
	"github.com/klippa-app/go-pdfium/references"
	"github.com/klippa-app/go-pdfium/requests"
)

// ErrClosed is returned when a method is called on a closed Document.
var ErrClosed = errors.New("pdfium: document is closed")

// CharBox describes one extracted Unicode character with PDF point coordinates
// and optional font metrics.
type CharBox struct {
	Text         string
	Angle        float64
	Left         float64
	Top          float64
	Right        float64
	Bottom       float64
	FontSize     float64
	RenderedSize float64
	FontWeight   int
	FontName     string
	FontFlags    int
}

// TextRect describes one contiguous run of same-font text on a PDF page.
type TextRect struct {
	Text         string
	Left         float64
	Top          float64
	Right        float64
	Bottom       float64
	FontSize     float64
	RenderedSize float64
	FontWeight   int
	FontName     string
	FontFlags    int
}

// StructuredPageText holds a page's dimensions alongside its characters and text rects.
type StructuredPageText struct {
	PageIndex  int
	PageWidth  float64
	PageHeight float64
	Chars      []CharBox
	Rects      []TextRect
}

// Document represents an open PDF backed by a single PDFium WebAssembly worker.
// All methods are safe for concurrent use; Close releases the worker and any
// underlying file handle.
type Document struct {
	mu        sync.Mutex
	inst      gpdfium.Pdfium
	doc       references.FPDF_DOCUMENT
	file      *os.File
	ctx       context.Context
	stopWatch func() bool
	killDone  chan struct{}
	killed    atomic.Bool
	closed    bool
	closeOnce sync.Once
	closeErr  error
}

func (d *Document) checkReadyLocked() error {
	if d.closed {
		return ErrClosed
	}
	if err := d.ctx.Err(); err != nil {
		return err
	}
	if d.killed.Load() {
		return context.Canceled
	}
	return nil
}

func (d *Document) wrapErr(op string, err error) error {
	if d.ctx.Err() != nil {
		return d.ctx.Err()
	}
	return fmt.Errorf("pdfium: %s: %w", op, err)
}

// Close releases the PDFium document, worker instance, and any backing file.
// It is idempotent and waits for an in-progress cancellation kill to finish.
func (d *Document) Close() error {
	d.closeOnce.Do(func() {
		d.mu.Lock()
		d.closed = true
		stopWatch := d.stopWatch
		killDone := d.killDone
		inst := d.inst
		doc := d.doc
		file := d.file
		d.doc = ""
		d.inst = nil
		d.file = nil
		d.mu.Unlock()

		var errs []error
		if stopWatch != nil && !stopWatch() {
			// Cancellation callback already fired and called inst.Kill().
			<-killDone
		} else if inst != nil {
			if doc != "" {
				if _, err := inst.FPDF_CloseDocument(&requests.FPDF_CloseDocument{Document: doc}); err != nil {
					errs = append(errs, err)
				}
			}
			if err := inst.Close(); err != nil {
				errs = append(errs, err)
			}
		}
		if file != nil {
			if err := file.Close(); err != nil {
				errs = append(errs, err)
			}
		}
		d.closeErr = errors.Join(errs...)
	})
	return d.closeErr
}

// PageCount returns the number of pages in the document.
func (d *Document) PageCount() (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.checkReadyLocked(); err != nil {
		return 0, err
	}
	resp, err := d.inst.FPDF_GetPageCount(&requests.FPDF_GetPageCount{Document: d.doc})
	if err != nil {
		return 0, d.wrapErr("page count", err)
	}
	return resp.PageCount, nil
}

// PageSize returns the width and height of the 0-based page in PDF points.
func (d *Document) PageSize(pageIndex int) (width, height float64, err error) {
	if pageIndex < 0 {
		return 0, 0, fmt.Errorf("pdfium: invalid page index %d", pageIndex)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.checkReadyLocked(); err != nil {
		return 0, 0, err
	}
	resp, err := d.inst.FPDF_GetPageSizeByIndex(&requests.FPDF_GetPageSizeByIndex{
		Document: d.doc,
		Index:    pageIndex,
	})
	if err != nil {
		return 0, 0, d.wrapErr("page size", err)
	}
	return resp.Width, resp.Height, nil
}

// PageText returns the plain text extracted from the 0-based page.
func (d *Document) PageText(pageIndex int) (string, error) {
	if pageIndex < 0 {
		return "", fmt.Errorf("pdfium: invalid page index %d", pageIndex)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.checkReadyLocked(); err != nil {
		return "", err
	}
	pageResp, err := d.inst.FPDF_LoadPage(&requests.FPDF_LoadPage{
		Document: d.doc,
		Index:    pageIndex,
	})
	if err != nil {
		return "", d.wrapErr("load page", err)
	}
	pageRef := pageResp.Page
	defer func() {
		_, _ = d.inst.FPDF_ClosePage(&requests.FPDF_ClosePage{Page: pageRef})
	}()

	textResp, err := d.inst.GetPageText(&requests.GetPageText{
		Page: requests.Page{ByReference: &pageRef},
	})
	if err != nil {
		return "", d.wrapErr("page text", err)
	}
	return textResp.Text, nil
}

// PageTextStructured returns the page dimensions, per-character boxes, and text
// rects with font metrics for the 0-based page.
func (d *Document) PageTextStructured(pageIndex int) (*StructuredPageText, error) {
	return d.structuredText(pageIndex, requests.GetPageTextStructuredModeBoth)
}

// parseTextPage loads the page and parses its text, reads nothing out of it, and returns the page
// size and the number of characters found.
func (d *Document) parseTextPage(pageIndex int) (*StructuredPageText, int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.checkReadyLocked(); err != nil {
		return nil, 0, err
	}
	szResp, err := d.inst.FPDF_GetPageSizeByIndex(&requests.FPDF_GetPageSizeByIndex{Document: d.doc, Index: pageIndex})
	if err != nil {
		return nil, 0, d.wrapErr("page size", err)
	}
	pageResp, err := d.inst.FPDF_LoadPage(&requests.FPDF_LoadPage{Document: d.doc, Index: pageIndex})
	if err != nil {
		return nil, 0, d.wrapErr("load page", err)
	}
	pageRef := pageResp.Page
	defer func() {
		_, _ = d.inst.FPDF_ClosePage(&requests.FPDF_ClosePage{Page: pageRef})
	}()
	textResp, err := d.inst.FPDFText_LoadPage(&requests.FPDFText_LoadPage{Page: requests.Page{ByReference: &pageRef}})
	if err != nil {
		return nil, 0, d.wrapErr("load page text", err)
	}
	defer func() {
		_, _ = d.inst.FPDFText_ClosePage(&requests.FPDFText_ClosePage{TextPage: textResp.TextPage})
	}()
	countResp, err := d.inst.FPDFText_CountChars(&requests.FPDFText_CountChars{TextPage: textResp.TextPage})
	if err != nil {
		return nil, 0, d.wrapErr("count characters", err)
	}
	return &StructuredPageText{PageIndex: pageIndex, PageWidth: szResp.Width, PageHeight: szResp.Height}, countResp.Count, nil
}

func (d *Document) structuredText(pageIndex int, mode requests.GetPageTextStructuredMode) (*StructuredPageText, error) {
	if pageIndex < 0 {
		return nil, fmt.Errorf("pdfium: invalid page index %d", pageIndex)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.checkReadyLocked(); err != nil {
		return nil, err
	}

	szResp, err := d.inst.FPDF_GetPageSizeByIndex(&requests.FPDF_GetPageSizeByIndex{
		Document: d.doc,
		Index:    pageIndex,
	})
	if err != nil {
		return nil, d.wrapErr("page size", err)
	}

	pageResp, err := d.inst.FPDF_LoadPage(&requests.FPDF_LoadPage{
		Document: d.doc,
		Index:    pageIndex,
	})
	if err != nil {
		return nil, d.wrapErr("load page", err)
	}
	pageRef := pageResp.Page
	defer func() {
		_, _ = d.inst.FPDF_ClosePage(&requests.FPDF_ClosePage{Page: pageRef})
	}()

	resp, err := d.inst.GetPageTextStructured(&requests.GetPageTextStructured{
		Page:                   requests.Page{ByReference: &pageRef},
		Mode:                   mode,
		CollectFontInformation: true,
	})
	if err != nil {
		return nil, d.wrapErr("structured page text", err)
	}

	out := &StructuredPageText{
		PageIndex:  pageIndex,
		PageWidth:  szResp.Width,
		PageHeight: szResp.Height,
		Chars:      make([]CharBox, 0, len(resp.Chars)),
		Rects:      make([]TextRect, 0, len(resp.Rects)),
	}
	for _, ch := range resp.Chars {
		if ch == nil {
			continue
		}
		box := CharBox{
			Text:   ch.Text,
			Angle:  ch.Angle,
			Left:   ch.PointPosition.Left,
			Top:    ch.PointPosition.Top,
			Right:  ch.PointPosition.Right,
			Bottom: ch.PointPosition.Bottom,
		}
		if fi := ch.FontInformation; fi != nil {
			box.FontSize = fi.Size
			box.RenderedSize = fi.RenderedSize
			box.FontWeight = fi.Weight
			box.FontName = fi.Name
			box.FontFlags = fi.Flags
		}
		out.Chars = append(out.Chars, box)
	}
	for _, rect := range resp.Rects {
		if rect == nil {
			continue
		}
		tr := TextRect{
			Text:   rect.Text,
			Left:   rect.PointPosition.Left,
			Top:    rect.PointPosition.Top,
			Right:  rect.PointPosition.Right,
			Bottom: rect.PointPosition.Bottom,
		}
		if fi := rect.FontInformation; fi != nil {
			tr.FontSize = fi.Size
			tr.RenderedSize = fi.RenderedSize
			tr.FontWeight = fi.Weight
			tr.FontName = fi.Name
			tr.FontFlags = fi.Flags
		}
		out.Rects = append(out.Rects, tr)
	}
	return out, nil
}
