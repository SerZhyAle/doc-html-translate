package pdfium

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"doc-html-translate/internal/limits"

	"github.com/go-pdf/fpdf"
	"github.com/klippa-app/go-pdfium/enums"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

func buildSyntheticPDF(t *testing.T, pages []string) []byte {
	t.Helper()
	pdf := fpdf.New("P", "pt", "A4", "")
	for i, text := range pages {
		pdf.AddPage()
		pdf.SetFont("Arial", "B", 18)
		pdf.CellFormat(0, 28, fmt.Sprintf("Chapter %d", i+1), "", 1, "C", false, 0, "")
		pdf.SetFont("Arial", "", 12)
		pdf.MultiCell(0, 18, text, "", "L", false)
	}
	var buf bytes.Buffer
	if err := pdf.Output(&buf); err != nil {
		t.Fatalf("build synthetic pdf: %v", err)
	}
	return buf.Bytes()
}

func buildPDFWithEmbeddedImage(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	red := color.RGBA{R: 255, G: 0, B: 0, A: 255}
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.SetRGBA(x, y, red)
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}

	pdf := fpdf.New("P", "pt", "A4", "")
	pdf.AddPage()
	opts := fpdf.ImageOptions{ImageType: "PNG", ReadDpi: false}
	pdf.RegisterImageOptionsReader("red.png", opts, &pngBuf)
	pdf.ImageOptions("red.png", 36, 36, 64, 64, false, opts, 0, "")

	var out bytes.Buffer
	if err := pdf.Output(&out); err != nil {
		t.Fatalf("build image pdf: %v", err)
	}
	return out.Bytes()
}

func buildOversizedImageMetadataPDF(width, height int) []byte {
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")

	offsets := make([]int, 6)
	writeObj := func(num int, body string) {
		offsets[num] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", num, body)
	}

	writeObj(1, "<< /Type /Catalog /Pages 2 0 R >>")
	writeObj(2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>")
	writeObj(3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << /XObject << /Im0 4 0 R >> >> /Contents 5 0 R >>")
	writeObj(4, fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceGray /BitsPerComponent 8 /Length 0 >>\nstream\n\nendstream", width, height))
	content := "q 100 0 0 100 0 0 cm /Im0 Do Q"
	writeObj(5, fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content))

	xrefOffset := buf.Len()
	buf.WriteString("xref\n0 6\n0000000000 65535 f \n")
	for i := 1; i <= 5; i++ {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offsets[i])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size 6 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xrefOffset)
	return buf.Bytes()
}

func TestOpenBytesAndFileSyntheticPDF(t *testing.T) {
	data := buildSyntheticPDF(t, []string{
		"Hello PDFium first page body text.",
		"Second page verification content.",
	})
	path := filepath.Join(t.TempDir(), "sample.pdf")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		open func(context.Context) (*Document, error)
	}{
		{"OpenBytes", func(ctx context.Context) (*Document, error) { return OpenBytes(ctx, data) }},
		{"OpenFile", func(ctx context.Context) (*Document, error) { return OpenFile(ctx, path) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := tc.open(context.Background())
			if err != nil {
				t.Fatalf("open failed: %v", err)
			}
			count, err := doc.PageCount()
			if err != nil {
				t.Fatalf("PageCount: %v", err)
			}
			if count != 2 {
				t.Fatalf("PageCount = %d, want 2", count)
			}

			w, h, err := doc.PageSize(0)
			if err != nil {
				t.Fatalf("PageSize: %v", err)
			}
			if w <= 590 || w >= 600 || h <= 840 || h >= 845 {
				t.Fatalf("PageSize(0) = %fx%f, want ~595x842 (A4)", w, h)
			}

			txt0, err := doc.PageText(0)
			if err != nil {
				t.Fatalf("PageText(0): %v", err)
			}
			if !strings.Contains(txt0, "Hello PDFium first page") {
				t.Fatalf("PageText(0) = %q, missing expected text", txt0)
			}
			txt1, err := doc.PageText(1)
			if err != nil {
				t.Fatalf("PageText(1): %v", err)
			}
			if !strings.Contains(txt1, "Second page verification") {
				t.Fatalf("PageText(1) = %q, missing expected text", txt1)
			}

			structured, err := doc.PageTextStructured(0)
			if err != nil {
				t.Fatalf("PageTextStructured(0): %v", err)
			}
			if structured.PageWidth <= 0 || structured.PageHeight <= 0 {
				t.Fatalf("unexpected page dimensions: %fx%f", structured.PageWidth, structured.PageHeight)
			}
			if len(structured.Chars) == 0 || len(structured.Rects) == 0 {
				t.Fatalf("expected non-empty chars and rects, got chars=%d rects=%d", len(structured.Chars), len(structured.Rects))
			}
			var foundBox, foundFont bool
			for _, ch := range structured.Chars {
				if ch.Right > ch.Left && ch.Top > ch.Bottom {
					foundBox = true
				}
				if ch.FontSize > 0 {
					foundFont = true
				}
			}
			if !foundBox {
				t.Fatal("no char had a positive bounding box (Right > Left && Top > Bottom)")
			}
			if !foundFont {
				t.Fatal("no char had positive FontSize")
			}

			if err := doc.Close(); err != nil {
				t.Fatalf("first Close: %v", err)
			}
			if err := doc.Close(); err != nil {
				t.Fatalf("second Close: %v", err)
			}
			if _, err := doc.PageCount(); !errors.Is(err, ErrClosed) {
				t.Fatalf("PageCount after Close = %v, want ErrClosed", err)
			}
		})
	}
}

func TestOpenAES256EmptyPassword(t *testing.T) {
	dir := t.TempDir()
	plainPath := filepath.Join(dir, "plain.pdf")
	encPath := filepath.Join(dir, "enc.pdf")
	if err := os.WriteFile(plainPath, buildSyntheticPDF(t, []string{"Encrypted AES-256 payload"}), 0o600); err != nil {
		t.Fatal(err)
	}
	conf := model.NewAESConfiguration("", "owner-secret", 256)
	if err := api.EncryptFile(context.Background(), plainPath, encPath, conf); err != nil {
		t.Fatalf("encrypt fixture: %v", err)
	}
	encBytes, err := os.ReadFile(encPath)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		open func() (*Document, error)
	}{
		{"OpenFile", func() (*Document, error) { return OpenFile(context.Background(), encPath) }},
		{"OpenBytes", func() (*Document, error) { return OpenBytes(context.Background(), encBytes) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := tc.open()
			if err != nil {
				t.Fatalf("open encrypted PDF: %v", err)
			}
			defer func() { _ = doc.Close() }()
			count, err := doc.PageCount()
			if err != nil || count != 1 {
				t.Fatalf("PageCount = %d, err = %v; want 1, nil", count, err)
			}
			txt, err := doc.PageText(0)
			if err != nil {
				t.Fatalf("PageText(0): %v", err)
			}
			if !strings.Contains(txt, "Encrypted AES-256 payload") {
				t.Fatalf("PageText(0) = %q, missing decrypted text", txt)
			}
		})
	}
}

func TestRenderPageAndPixelLimits(t *testing.T) {
	doc, err := OpenBytes(context.Background(), buildSyntheticPDF(t, []string{"Render limit test"}))
	if err != nil {
		t.Fatalf("OpenBytes: %v", err)
	}

	imgDPI, err := doc.RenderPage(0, 72)
	if err != nil {
		_ = doc.Close()
		t.Fatalf("RenderPage(0, 72): %v", err)
	}
	if imgDPI.Bounds().Dx() <= 0 || imgDPI.Bounds().Dy() <= 0 {
		_ = doc.Close()
		t.Fatalf("unexpected DPI render bounds: %v", imgDPI.Bounds())
	}

	imgPx, err := doc.RenderPageInPixels(0, 200, 300)
	if err != nil {
		_ = doc.Close()
		t.Fatalf("RenderPageInPixels: %v", err)
	}
	if imgPx.Bounds().Dx() <= 0 || imgPx.Bounds().Dx() > 200 || imgPx.Bounds().Dy() <= 0 || imgPx.Bounds().Dy() > 300 {
		_ = doc.Close()
		t.Fatalf("unexpected pixel render bounds: %v", imgPx.Bounds())
	}

	if _, err := doc.RenderPage(0, 7200); !errors.Is(err, limits.ErrTooLarge) {
		_ = doc.Close()
		t.Fatalf("RenderPage oversized = %v, want limits.ErrTooLarge", err)
	}
	if _, err := doc.RenderPageInPixels(0, 40000, 40000); !errors.Is(err, limits.ErrTooLarge) {
		_ = doc.Close()
		t.Fatalf("RenderPageInPixels oversized = %v, want limits.ErrTooLarge", err)
	}

	if err := doc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Returned bitmaps must remain readable after Document.Close frees Wasm memory.
	_ = imgDPI.RGBAAt(0, 0)
	_ = imgPx.RGBAAt(0, 0)
}

func TestDecodePageImagesAndPixelLimits(t *testing.T) {
	doc, err := OpenBytes(context.Background(), buildPDFWithEmbeddedImage(t))
	if err != nil {
		t.Fatalf("OpenBytes image PDF: %v", err)
	}
	imgs, err := doc.DecodePageImages(0)
	if err != nil {
		_ = doc.Close()
		t.Fatalf("DecodePageImages: %v", err)
	}
	if err := doc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if len(imgs) != 1 {
		t.Fatalf("got %d images, want 1", len(imgs))
	}
	im := imgs[0]
	if im.Bounds().Dx() != 16 || im.Bounds().Dy() != 16 {
		t.Fatalf("image bounds = %v, want 16x16", im.Bounds())
	}
	px := im.RGBAAt(8, 8)
	if px.R < 240 || px.G > 15 || px.B > 15 || px.A != 255 {
		t.Fatalf("center pixel = %+v, want opaque red", px)
	}

	oversized, err := OpenBytes(context.Background(), buildOversizedImageMetadataPDF(40000, 40000))
	if err != nil {
		t.Fatalf("OpenBytes oversized PDF: %v", err)
	}
	defer func() { _ = oversized.Close() }()
	if _, err := oversized.DecodePageImages(0); !errors.Is(err, limits.ErrTooLarge) {
		t.Fatalf("DecodePageImages oversized = %v, want limits.ErrTooLarge", err)
	}
}

func TestBitmapBufferToRGBA(t *testing.T) {
	gray, err := bitmapBufferToRGBA([]byte{120, 0, 0, 0}, 1, 1, 4, enums.FPDF_BITMAP_FORMAT_GRAY)
	if err != nil || gray.RGBAAt(0, 0) != (color.RGBA{R: 120, G: 120, B: 120, A: 255}) {
		t.Fatalf("GRAY = %+v, err = %v", gray, err)
	}
	bgr, err := bitmapBufferToRGBA([]byte{10, 20, 30, 0}, 1, 1, 4, enums.FPDF_BITMAP_FORMAT_BGR)
	if err != nil || bgr.RGBAAt(0, 0) != (color.RGBA{R: 30, G: 20, B: 10, A: 255}) {
		t.Fatalf("BGR = %+v, err = %v", bgr, err)
	}
	bgrx, err := bitmapBufferToRGBA([]byte{10, 20, 30, 0}, 1, 1, 4, enums.FPDF_BITMAP_FORMAT_BGRX)
	if err != nil || bgrx.RGBAAt(0, 0) != (color.RGBA{R: 30, G: 20, B: 10, A: 255}) {
		t.Fatalf("BGRX = %+v, err = %v", bgrx, err)
	}
	bgra, err := bitmapBufferToRGBA([]byte{10, 20, 30, 128}, 1, 1, 4, enums.FPDF_BITMAP_FORMAT_BGRA)
	if err != nil || bgra.RGBAAt(0, 0) != (color.RGBA{R: 30, G: 20, B: 10, A: 128}) {
		t.Fatalf("BGRA = %+v, err = %v", bgra, err)
	}
	if _, err := bitmapBufferToRGBA([]byte{1, 2}, 1, 1, 4, enums.FPDF_BITMAP_FORMAT_BGRA); err == nil {
		t.Fatal("expected error for short buffer")
	}
	if _, err := bitmapBufferToRGBA([]byte{1, 2, 3, 4}, 1, 1, 4, enums.FPDF_BITMAP_FORMAT_UNKNOWN); err == nil {
		t.Fatal("expected error for unsupported format")
	}
}

func TestContextCancellationCleanup(t *testing.T) {
	data := buildSyntheticPDF(t, []string{"Cancellation test"})
	path := filepath.Join(t.TempDir(), "cancel.pdf")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	canceledCtx, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	if _, err := OpenBytes(canceledCtx, data); !errors.Is(err, context.Canceled) {
		t.Fatalf("OpenBytes(canceled) = %v, want context.Canceled", err)
	}
	if _, err := OpenFile(canceledCtx, path); !errors.Is(err, context.Canceled) {
		t.Fatalf("OpenFile(canceled) = %v, want context.Canceled", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	doc, err := OpenBytes(ctx, data)
	if err != nil {
		t.Fatalf("OpenBytes: %v", err)
	}
	if count, err := doc.PageCount(); err != nil || count != 1 {
		t.Fatalf("PageCount before cancel = %d, err = %v; want 1, nil", count, err)
	}
	cancel()
	if _, err := doc.PageCount(); !errors.Is(err, context.Canceled) {
		t.Fatalf("PageCount after cancel = %v, want context.Canceled", err)
	}
	if err := doc.Close(); err != nil {
		t.Fatalf("Close after cancel: %v", err)
	}

	// Non-cancelable context must close without waiting on a nil-channel AfterFunc.
	bgDoc, err := OpenBytes(context.Background(), data)
	if err != nil {
		t.Fatalf("OpenBytes(Background): %v", err)
	}
	if err := bgDoc.Close(); err != nil {
		t.Fatalf("Close(Background): %v", err)
	}
}
