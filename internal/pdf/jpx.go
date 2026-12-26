package pdf

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"

	"doc-html-translate/internal/fsutil"
	"doc-html-translate/internal/limits"
	"doc-html-translate/internal/pdfium"
)

const maxJPXStreamBytes int64 = 100 << 20

var jp2Signature = []byte{0x00, 0x00, 0x00, 0x0C, 'j', 'P', ' ', ' ', 0x0D, 0x0A, 0x87, 0x0A}

type jpxMeta struct {
	width       int64
	height      int64
	components  int
	bpc         int
	sMaskInData int
	isJP2       bool
}

func parseJPXHeader(data []byte) (jpxMeta, error) {
	if len(data) < 2 {
		return jpxMeta{}, errors.New("jpx: empty or truncated image stream")
	}
	if data[0] == 0xFF && data[1] == 0x4F {
		return parseJ2KCodestreamHeader(data)
	}
	if len(data) < len(jp2Signature) || !bytes.Equal(data[:len(jp2Signature)], jp2Signature) {
		return jpxMeta{}, errors.New("jpx: unrecognized JPEG 2000 signature")
	}

	var (
		hasIHDR     bool
		ihdrMeta    jpxMeta
		sMaskInData int
		hasJP2C     bool
		jp2cMeta    jpxMeta
	)

	err := walkJP2Boxes(data[len(jp2Signature):], func(boxType string, payload []byte) error {
		switch boxType {
		case "jp2h":
			return walkJP2Boxes(payload, func(subType string, subPayload []byte) error {
				switch subType {
				case "ihdr":
					if len(subPayload) < 14 {
						return errors.New("jpx: truncated ihdr box")
					}
					h := int64(binary.BigEndian.Uint32(subPayload[0:4]))
					w := int64(binary.BigEndian.Uint32(subPayload[4:8]))
					nc := int(binary.BigEndian.Uint16(subPayload[8:10]))
					if w <= 0 || h <= 0 || nc <= 0 {
						return fmt.Errorf("jpx: invalid ihdr dimensions %dx%d (%d components)", w, h, nc)
					}
					if err := limits.CheckPixels(w, h); err != nil {
						return err
					}
					bpcByte := subPayload[10]
					bpc := 8
					if bpcByte != 0xFF {
						bpc = int(bpcByte&0x7F) + 1
					}
					ihdrMeta = jpxMeta{
						width:      w,
						height:     h,
						components: nc,
						bpc:        bpc,
						isJP2:      true,
					}
					hasIHDR = true
				case "cdef":
					if len(subPayload) < 2 {
						return errors.New("jpx: truncated cdef box")
					}
					n := int(binary.BigEndian.Uint16(subPayload[0:2]))
					entries := subPayload[2:]
					for i := 0; i < n && (i+1)*6 <= len(entries); i++ {
						typ := binary.BigEndian.Uint16(entries[i*6+2 : i*6+4])
						switch typ {
						case 1:
							sMaskInData = 1
						case 2:
							if sMaskInData == 0 {
								sMaskInData = 2
							}
						}
					}
				}
				return nil
			})
		case "jp2c":
			m, err := parseJ2KCodestreamHeader(payload)
			if err != nil {
				return err
			}
			jp2cMeta = m
			hasJP2C = true
		}
		return nil
	})
	if err != nil {
		return jpxMeta{}, err
	}
	if !hasJP2C {
		return jpxMeta{}, errors.New("jpx: missing jp2c codestream box")
	}

	meta := jp2cMeta
	if hasIHDR {
		meta = ihdrMeta
	}
	meta.isJP2 = true
	meta.sMaskInData = sMaskInData
	return meta, nil
}

func parseJ2KCodestreamHeader(data []byte) (jpxMeta, error) {
	if len(data) < 42 {
		return jpxMeta{}, errors.New("jpx: truncated J2K codestream header")
	}
	if data[0] != 0xFF || data[1] != 0x4F || data[2] != 0xFF || data[3] != 0x51 {
		return jpxMeta{}, errors.New("jpx: missing J2K SOC/SIZ marker")
	}
	lsiz := int(binary.BigEndian.Uint16(data[4:6]))
	xsiz := binary.BigEndian.Uint32(data[8:12])
	ysiz := binary.BigEndian.Uint32(data[12:16])
	xosiz := binary.BigEndian.Uint32(data[16:20])
	yosiz := binary.BigEndian.Uint32(data[20:24])
	csiz := int(binary.BigEndian.Uint16(data[40:42]))
	if csiz < 1 || csiz > 16384 {
		return jpxMeta{}, fmt.Errorf("jpx: invalid component count %d", csiz)
	}
	if lsiz < 38+3*csiz || 4+lsiz > len(data) {
		return jpxMeta{}, errors.New("jpx: truncated J2K image-size segment")
	}
	if xsiz <= xosiz || ysiz <= yosiz {
		return jpxMeta{}, fmt.Errorf("jpx: invalid J2K canvas bounds (%d,%d)-(%d,%d)", xosiz, yosiz, xsiz, ysiz)
	}
	w := int64(xsiz) - int64(xosiz)
	h := int64(ysiz) - int64(yosiz)
	if err := limits.CheckPixels(w, h); err != nil {
		return jpxMeta{}, err
	}
	bpc := int(data[42]&0x7F) + 1
	return jpxMeta{
		width:      w,
		height:     h,
		components: csiz,
		bpc:        bpc,
		isJP2:      false,
	}, nil
}

func walkJP2Boxes(buf []byte, fn func(boxType string, payload []byte) error) error {
	pos := 0
	for pos < len(buf) {
		rem := len(buf) - pos
		if rem < 8 {
			return errors.New("jpx: truncated box header")
		}
		lbox := uint64(binary.BigEndian.Uint32(buf[pos : pos+4]))
		boxType := string(buf[pos+4 : pos+8])
		headerSize := uint64(8)
		var boxSize uint64
		switch lbox {
		case 0:
			boxSize = uint64(rem)
		case 1:
			if rem < 16 {
				return errors.New("jpx: truncated extended box length")
			}
			xlbox := binary.BigEndian.Uint64(buf[pos+8 : pos+16])
			if xlbox < 16 || xlbox > uint64(rem) {
				return fmt.Errorf("jpx: invalid extended box length %d", xlbox)
			}
			headerSize = 16
			boxSize = xlbox
		default:
			if lbox < 8 || lbox > uint64(rem) {
				return fmt.Errorf("jpx: invalid box length %d", lbox)
			}
			boxSize = lbox
		}
		payload := buf[pos+int(headerSize) : pos+int(boxSize)]
		if err := fn(boxType, payload); err != nil {
			return err
		}
		if lbox == 0 {
			break
		}
		pos += int(boxSize)
	}
	return nil
}

func wrapJPXInPDF(data []byte, meta jpxMeta, forceColorSpace bool) []byte {
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")

	offsets := make([]int, 6)
	startObj := func(num int) {
		offsets[num] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n", num)
	}

	startObj(1)
	buf.WriteString("<< /Type /Catalog /Pages 2 0 R >>\nendobj\n")

	startObj(2)
	buf.WriteString("<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n")

	startObj(3)
	fmt.Fprintf(&buf, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %d %d] /Resources << /XObject << /Im0 4 0 R >> >> /Contents 5 0 R >>\nendobj\n",
		meta.width, meta.height)

	var imgDict strings.Builder
	fmt.Fprintf(&imgDict, "<< /Type /XObject /Subtype /Image /Width %d /Height %d /Filter /JPXDecode /Length %d",
		meta.width, meta.height, len(data))
	if meta.isJP2 && meta.sMaskInData > 0 {
		fmt.Fprintf(&imgDict, " /SMaskInData %d", meta.sMaskInData)
	}
	if !meta.isJP2 || forceColorSpace {
		var cs string
		switch meta.components {
		case 1:
			cs = "/DeviceGray"
		case 3:
			cs = "/DeviceRGB"
		case 4:
			cs = "/DeviceCMYK"
		}
		if cs != "" {
			bpc := meta.bpc
			if bpc < 1 || bpc > 16 {
				bpc = 8
			}
			fmt.Fprintf(&imgDict, " /ColorSpace %s /BitsPerComponent %d", cs, bpc)
		}
	}
	imgDict.WriteString(" >>\nstream\n")

	startObj(4)
	buf.WriteString(imgDict.String())
	buf.Write(data)
	buf.WriteString("\nendstream\nendobj\n")

	content := fmt.Sprintf("q %d 0 0 %d 0 0 cm /Im0 Do Q", meta.width, meta.height)
	startObj(5)
	fmt.Fprintf(&buf, "<< /Length %d >>\nstream\n%s\nendstream\nendobj\n", len(content), content)

	xrefOffset := buf.Len()
	buf.WriteString("xref\n0 6\n0000000000 65535 f \n")
	for i := 1; i <= 5; i++ {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offsets[i])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size 6 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xrefOffset)
	return buf.Bytes()
}

func decodeJPX(ctx context.Context, data []byte) (*image.RGBA, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	meta, err := parseJPXHeader(data)
	if err != nil {
		return nil, err
	}

	decodeOnce := func(forceColorSpace bool) (*image.RGBA, error) {
		pdfBytes := wrapJPXInPDF(data, meta, forceColorSpace)
		doc, err := pdfium.OpenBytes(ctx, pdfBytes)
		if err != nil {
			return nil, err
		}
		defer func() { _ = doc.Close() }()

		imgs, err := doc.DecodePageImages(0)
		if err != nil {
			return nil, err
		}
		if len(imgs) != 1 || imgs[0] == nil || imgs[0].Bounds().Dx() <= 0 || imgs[0].Bounds().Dy() <= 0 {
			return nil, fmt.Errorf("jpx: pdfium decoded %d valid image(s), want 1", len(imgs))
		}
		return imgs[0], nil
	}

	img, err := decodeOnce(false)
	if err != nil && meta.isJP2 && ctx.Err() == nil && !errors.Is(err, limits.ErrTooLarge) &&
		(meta.components == 1 || meta.components == 3 || meta.components == 4) {
		return decodeOnce(true)
	}
	return img, err
}

func hasNonOpaqueAlpha(img *image.RGBA) bool {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	for y := 0; y < h; y++ {
		row := img.Pix[y*img.Stride:]
		for x := 0; x < w; x++ {
			if row[x*4+3] != 255 {
				return true
			}
		}
	}
	return false
}

func readJPXStream(r io.Reader) ([]byte, error) {
	var buf bytes.Buffer
	if _, err := limits.CopyCapped(&buf, r, "jpx image", maxJPXStreamBytes); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func readJPXFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if fi.Size() > maxJPXStreamBytes {
		return nil, limits.EntryTooLarge(filepath.Base(path), maxJPXStreamBytes)
	}
	return readJPXStream(f)
}

func writeDecodedJPX(basePath string, img *image.RGBA) (string, error) {
	if hasNonOpaqueAlpha(img) {
		outPath := basePath + ".png"
		if err := fsutil.Write(outPath, 0o644, func(w io.Writer) error {
			return png.Encode(w, img)
		}); err != nil {
			return "", err
		}
		return outPath, nil
	}
	outPath := basePath + ".jpg"
	if err := fsutil.Write(outPath, 0o644, func(w io.Writer) error {
		return jpeg.Encode(w, img, &jpeg.Options{Quality: 90})
	}); err != nil {
		return "", err
	}
	return outPath, nil
}

// convertJPXFile decodes a JPEG 2000 (.jpx) file in-process via PDFium's
// built-in OpenJPEG decoder, writes a browser-displayable .jpg (quality 90) or
// .png (when non-opaque alpha is present), removes the original, and returns
// the new output path.
func convertJPXFile(ctx context.Context, jpxPath string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	data, err := readJPXFile(jpxPath)
	if err != nil {
		return "", err
	}
	img, err := decodeJPX(ctx, data)
	if err != nil {
		return "", err
	}
	basePath := strings.TrimSuffix(jpxPath, filepath.Ext(jpxPath))
	outPath, err := writeDecodedJPX(basePath, img)
	if err != nil {
		return "", err
	}
	_ = os.Remove(jpxPath)
	return outPath, nil
}
