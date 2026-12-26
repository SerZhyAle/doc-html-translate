package pdfium

import (
	"fmt"
	"image"
	"math"

	"doc-html-translate/internal/limits"

	gpdfium "github.com/klippa-app/go-pdfium"
	"github.com/klippa-app/go-pdfium/enums"
	"github.com/klippa-app/go-pdfium/references"
	"github.com/klippa-app/go-pdfium/requests"
)

// RenderPage renders the 0-based page at dpi into a Go-owned *image.RGBA that
// stays valid after Document.Close. Enforces internal/limits.CheckPixels before
// allocating the bitmap.
func (d *Document) RenderPage(pageIndex, dpi int) (*image.RGBA, error) {
	if pageIndex < 0 {
		return nil, fmt.Errorf("pdfium: invalid page index %d", pageIndex)
	}
	if dpi <= 0 {
		return nil, fmt.Errorf("pdfium: invalid dpi %d", dpi)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.checkReadyLocked(); err != nil {
		return nil, err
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

	page := requests.Page{ByReference: &pageRef}
	sz, err := d.inst.GetPageSizeInPixels(&requests.GetPageSizeInPixels{
		Page: page,
		DPI:  dpi,
	})
	if err != nil {
		return nil, d.wrapErr("page pixel size", err)
	}
	if err := limits.CheckPixels(int64(sz.Width), int64(sz.Height)); err != nil {
		return nil, err
	}

	rendered, err := d.inst.RenderPageInDPI(&requests.RenderPageInDPI{
		Page:        page,
		DPI:         dpi,
		ImageFormat: requests.RenderImageFormatRGBA,
	})
	if err != nil {
		return nil, d.wrapErr("render page", err)
	}
	defer rendered.Cleanup()

	rgba, ok := rendered.Result.RenderedImage.(*image.RGBA)
	if !ok || rgba == nil {
		return nil, fmt.Errorf("pdfium: render page returned unexpected image type %T", rendered.Result.RenderedImage)
	}
	return cloneRGBA(rgba), nil
}

// RenderPageInPixels renders the 0-based page fitted within maxWidth x maxHeight
// into a Go-owned *image.RGBA. A zero dimension scales proportionally from the
// other. Enforces internal/limits.CheckPixels before allocating the bitmap.
func (d *Document) RenderPageInPixels(pageIndex, maxWidth, maxHeight int) (*image.RGBA, error) {
	if pageIndex < 0 {
		return nil, fmt.Errorf("pdfium: invalid page index %d", pageIndex)
	}
	if maxWidth < 0 || maxHeight < 0 || (maxWidth == 0 && maxHeight == 0) {
		return nil, fmt.Errorf("pdfium: invalid render size %dx%d", maxWidth, maxHeight)
	}
	if err := limits.CheckPixels(int64(maxWidth), int64(maxHeight)); err != nil {
		return nil, err
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.checkReadyLocked(); err != nil {
		return nil, err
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

	page := requests.Page{ByReference: &pageRef}
	sz, err := d.inst.GetPageSize(&requests.GetPageSize{Page: page})
	if err != nil {
		return nil, d.wrapErr("page size", err)
	}
	targetW, targetH := fitPixels(sz.Width, sz.Height, maxWidth, maxHeight)
	if err := limits.CheckPixels(int64(targetW), int64(targetH)); err != nil {
		return nil, err
	}

	rendered, err := d.inst.RenderPageInPixels(&requests.RenderPageInPixels{
		Page:        page,
		Width:       maxWidth,
		Height:      maxHeight,
		ImageFormat: requests.RenderImageFormatRGBA,
	})
	if err != nil {
		return nil, d.wrapErr("render page in pixels", err)
	}
	defer rendered.Cleanup()

	rgba, ok := rendered.Result.RenderedImage.(*image.RGBA)
	if !ok || rgba == nil {
		return nil, fmt.Errorf("pdfium: render page returned unexpected image type %T", rendered.Result.RenderedImage)
	}
	return cloneRGBA(rgba), nil
}

// DecodePageImages decodes all embedded image objects on the 0-based page into
// Go-owned *image.RGBA bitmaps, enforcing internal/limits.CheckPixels before
// requesting each bitmap from PDFium.
func (d *Document) DecodePageImages(pageIndex int) ([]*image.RGBA, error) {
	if pageIndex < 0 {
		return nil, fmt.Errorf("pdfium: invalid page index %d", pageIndex)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.checkReadyLocked(); err != nil {
		return nil, err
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

	page := requests.Page{ByReference: &pageRef}
	countResp, err := d.inst.FPDFPage_CountObjects(&requests.FPDFPage_CountObjects{Page: page})
	if err != nil {
		return nil, d.wrapErr("count page objects", err)
	}

	var images []*image.RGBA
	for i := 0; i < countResp.Count; i++ {
		if err := d.checkReadyLocked(); err != nil {
			return nil, err
		}
		objResp, err := d.inst.FPDFPage_GetObject(&requests.FPDFPage_GetObject{
			Page:  page,
			Index: i,
		})
		if err != nil {
			return nil, d.wrapErr("get page object", err)
		}
		typeResp, err := d.inst.FPDFPageObj_GetType(&requests.FPDFPageObj_GetType{
			PageObject: objResp.PageObject,
		})
		if err != nil {
			return nil, d.wrapErr("get page object type", err)
		}
		if typeResp.Type != enums.FPDF_PAGEOBJ_IMAGE {
			continue
		}

		pxResp, err := d.inst.FPDFImageObj_GetImagePixelSize(&requests.FPDFImageObj_GetImagePixelSize{
			ImageObject: objResp.PageObject,
		})
		if err != nil {
			return nil, d.wrapErr("image pixel size", err)
		}
		if err := limits.CheckPixels(int64(pxResp.Width), int64(pxResp.Height)); err != nil {
			return nil, err
		}

		im, err := decodeImageObjectBitmap(d.inst, objResp.PageObject)
		if err != nil {
			return nil, d.wrapErr("decode image bitmap", err)
		}
		images = append(images, im)
	}
	return images, nil
}

func decodeImageObjectBitmap(inst gpdfium.Pdfium, objRef references.FPDF_PAGEOBJECT) (*image.RGBA, error) {
	bmResp, err := inst.FPDFImageObj_GetBitmap(&requests.FPDFImageObj_GetBitmap{
		ImageObject: objRef,
	})
	if err != nil {
		return nil, err
	}
	bmRef := bmResp.Bitmap
	defer func() {
		_, _ = inst.FPDFBitmap_Destroy(&requests.FPDFBitmap_Destroy{Bitmap: bmRef})
	}()

	wResp, err := inst.FPDFBitmap_GetWidth(&requests.FPDFBitmap_GetWidth{Bitmap: bmRef})
	if err != nil {
		return nil, err
	}
	hResp, err := inst.FPDFBitmap_GetHeight(&requests.FPDFBitmap_GetHeight{Bitmap: bmRef})
	if err != nil {
		return nil, err
	}
	if err := limits.CheckPixels(int64(wResp.Width), int64(hResp.Height)); err != nil {
		return nil, err
	}
	strideResp, err := inst.FPDFBitmap_GetStride(&requests.FPDFBitmap_GetStride{Bitmap: bmRef})
	if err != nil {
		return nil, err
	}
	fmtResp, err := inst.FPDFBitmap_GetFormat(&requests.FPDFBitmap_GetFormat{Bitmap: bmRef})
	if err != nil {
		return nil, err
	}
	bufResp, err := inst.FPDFBitmap_GetBuffer(&requests.FPDFBitmap_GetBuffer{Bitmap: bmRef})
	if err != nil {
		return nil, err
	}
	return bitmapBufferToRGBA(bufResp.Buffer, wResp.Width, hResp.Height, strideResp.Stride, fmtResp.Format)
}

func bitmapBufferToRGBA(buf []byte, width, height, stride int, format enums.FPDF_BITMAP_FORMAT) (*image.RGBA, error) {
	if width <= 0 || height <= 0 {
		return nil, fmt.Errorf("invalid bitmap dimensions %dx%d", width, height)
	}
	var bpp int
	switch format {
	case enums.FPDF_BITMAP_FORMAT_GRAY:
		bpp = 1
	case enums.FPDF_BITMAP_FORMAT_BGR:
		bpp = 3
	case enums.FPDF_BITMAP_FORMAT_BGRX, enums.FPDF_BITMAP_FORMAT_BGRA:
		bpp = 4
	default:
		return nil, fmt.Errorf("unsupported bitmap format %d", format)
	}
	minStride := int64(width) * int64(bpp)
	if int64(stride) < minStride {
		return nil, fmt.Errorf("invalid bitmap stride %d for width %d and %d bpp", stride, width, bpp)
	}
	if int64(stride)*int64(height) > int64(len(buf)) {
		return nil, fmt.Errorf("bitmap buffer too short: have %d bytes, need %d", len(buf), int64(stride)*int64(height))
	}

	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		srcRow := buf[y*stride:]
		dstRow := dst.Pix[y*dst.Stride:]
		switch format {
		case enums.FPDF_BITMAP_FORMAT_GRAY:
			for x := 0; x < width; x++ {
				g := srcRow[x]
				o := x * 4
				dstRow[o] = g
				dstRow[o+1] = g
				dstRow[o+2] = g
				dstRow[o+3] = 255
			}
		case enums.FPDF_BITMAP_FORMAT_BGR:
			for x := 0; x < width; x++ {
				si := x * 3
				di := x * 4
				dstRow[di] = srcRow[si+2]
				dstRow[di+1] = srcRow[si+1]
				dstRow[di+2] = srcRow[si]
				dstRow[di+3] = 255
			}
		case enums.FPDF_BITMAP_FORMAT_BGRX:
			for x := 0; x < width; x++ {
				i := x * 4
				dstRow[i] = srcRow[i+2]
				dstRow[i+1] = srcRow[i+1]
				dstRow[i+2] = srcRow[i]
				dstRow[i+3] = 255
			}
		case enums.FPDF_BITMAP_FORMAT_BGRA:
			for x := 0; x < width; x++ {
				i := x * 4
				dstRow[i] = srcRow[i+2]
				dstRow[i+1] = srcRow[i+1]
				dstRow[i+2] = srcRow[i]
				dstRow[i+3] = srcRow[i+3]
			}
		}
	}
	return dst, nil
}

func cloneRGBA(src *image.RGBA) *image.RGBA {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	rowBytes := w * 4
	for y := 0; y < h; y++ {
		copy(dst.Pix[y*dst.Stride:y*dst.Stride+rowBytes], src.Pix[y*src.Stride:y*src.Stride+rowBytes])
	}
	return dst
}

func fitPixels(ptW, ptH float64, maxW, maxH int) (int, int) {
	if ptW <= 0 || ptH <= 0 {
		return maxW, maxH
	}
	ratioW := math.MaxFloat64
	ratioH := math.MaxFloat64
	if maxW > 0 {
		ratioW = float64(maxW) / ptW
	}
	if maxH > 0 {
		ratioH = float64(maxH) / ptH
	}
	ratio := math.Min(ratioW, ratioH)
	w := int(math.Ceil(ptW * ratio))
	h := int(math.Ceil(ptH * ratio))
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	return w, h
}
