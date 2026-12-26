package pdf

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"doc-html-translate/internal/limits"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

// Self-contained 16x16 JPEG 2000 fixtures (top half red, bottom half blue;
// RGBA fixture has alpha 255 on top and 128 on bottom).
const (
	fixtureJP2RGBHex = "0000000c6a5020200d0a870a00000014667479706a703220000000006a703220" +
		"0000002d6a703268000000166968647200000010000000100003070700000000" +
		"000f636f6c7201000000000010000000e46a703263ff4fff51002f0000000000" +
		"1000000010000000000000000000000010000000100000000000000000000307" +
		"0101070101070101ff52000c00000001000404040001ff5c0010404048485048" +
		"4850484850484850ff640025000143726561746564206279204f70656e4a5045" +
		"472076657273696f6e20322e352e34ff90000a0000000000600001ff93cfb408" +
		"045fdf800807cfb408071fa7e00409a780a7e0040069a7e00a039298babf80a7" +
		"e00a0642a1836fa7e00e0f28550743047380a7e0120c784d08032c09fac4a7e0" +
		"0a0384cf9c7f80a3ed040000d4c05bffd9"

	fixtureJP2RGBAHex = "0000000c6a5020200d0a870a00000014667479706a703220000000006a703220" +
		"0000004f6a703268000000166968647200000010000000100004070700000000" +
		"000f636f6c720100000000001000000022636465660004000000000001000100" +
		"0000020002000000030003000100000000010e6a703263ff4fff510032000000" +
		"0000100000001000000000000000000000001000000010000000000000000000" +
		"04070101070101070101070101ff52000c00000001000404040001ff5c001040" +
		"40484850484850484850484850ff640025000143726561746564206279204f70" +
		"656e4a5045472076657273696f6e20322e352e34ff90000a0000000000870001" +
		"ff93cfb408045fdf800807cfb408071fcfb40801cfa7e00409a780a7e0040069" +
		"a3ed020009afa7e00a039298babf80a7e00a0642a1836fa3ed0500039298ba7f" +
		"a7e00e0f28550743047380a7e0120c784d08032c09fac4a3ed07000f28550743" +
		"046fa7e00a0384cf9c7f80a3ed040000d4c05ba3ed04000384cf9bffd9"

	fixtureJ2KRGBHex = "ff4fff51002f0000000000100000001000000000000000000000001000000010" +
		"00000000000000000003070101070101070101ff52000c000000010004040400" +
		"01ff5c00104040484850484850484850484850ff640025000143726561746564" +
		"206279204f70656e4a5045472076657273696f6e20322e352e34ff90000a0000" +
		"000000600001ff93cfb408045fdf800807cfb408071fa7e00409a780a7e00400" +
		"69a7e00a039298babf80a7e00a0642a1836fa7e00e0f28550743047380a7e012" +
		"0c784d08032c09fac4a7e00a0384cf9c7f80a3ed040000d4c05bffd9"
)

func mustDecodeHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("decode hex fixture: %v", err)
	}
	return b
}

func assertJPXRedOverBlue(t *testing.T, img image.Image) {
	t.Helper()
	b := img.Bounds()
	if b.Dx() != 16 || b.Dy() != 16 {
		t.Fatalf("bounds = %v, want 16x16", b)
	}
	top := color.NRGBAModel.Convert(img.At(b.Min.X+8, b.Min.Y+3)).(color.NRGBA)
	bottom := color.NRGBAModel.Convert(img.At(b.Min.X+8, b.Min.Y+12)).(color.NRGBA)
	if top.R < 200 || top.G > 50 || top.B > 50 {
		t.Errorf("top pixel = %+v, want red", top)
	}
	if bottom.R > 50 || bottom.G > 50 || bottom.B < 200 {
		t.Errorf("bottom pixel = %+v, want blue", bottom)
	}
}

func buildSyntheticJ2KHeader(w, h uint32, csiz uint16) []byte {
	lsiz := uint16(38 + 3*int(csiz))
	buf := make([]byte, 4+int(lsiz))
	buf[0], buf[1] = 0xFF, 0x4F // SOC
	buf[2], buf[3] = 0xFF, 0x51 // image and tile size marker
	binary.BigEndian.PutUint16(buf[4:6], lsiz)
	binary.BigEndian.PutUint32(buf[8:12], w)
	binary.BigEndian.PutUint32(buf[12:16], h)
	binary.BigEndian.PutUint16(buf[40:42], csiz)
	for i := 0; i < int(csiz); i++ {
		buf[42+i*3] = 7 // 8-bit unsigned
		buf[43+i*3] = 1
		buf[44+i*3] = 1
	}
	return buf
}

func buildSyntheticJP2Box(boxType string, payload []byte) []byte {
	buf := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint32(buf[0:4], uint32(len(buf)))
	copy(buf[4:8], boxType)
	copy(buf[8:], payload)
	return buf
}

func buildSyntheticJP2(ihdrW, ihdrH uint32, jp2c []byte) []byte {
	ihdr := make([]byte, 14)
	binary.BigEndian.PutUint32(ihdr[0:4], ihdrH)
	binary.BigEndian.PutUint32(ihdr[4:8], ihdrW)
	binary.BigEndian.PutUint16(ihdr[8:10], 3)
	ihdr[10] = 7 // 8-bit unsigned

	var out bytes.Buffer
	out.Write(jp2Signature)
	out.Write(buildSyntheticJP2Box("jp2h", buildSyntheticJP2Box("ihdr", ihdr)))
	if len(jp2c) > 0 {
		out.Write(buildSyntheticJP2Box("jp2c", jp2c))
	}
	return out.Bytes()
}

func TestConvertJPXFile_JP2AndJ2KToJPEG(t *testing.T) {
	t.Setenv("PATH", "")

	cases := []struct {
		name string
		data []byte
	}{
		{"JP2", mustDecodeHex(t, fixtureJP2RGBHex)},
		{"J2K", mustDecodeHex(t, fixtureJ2KRGBHex)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			jpxPath := filepath.Join(dir, "sample.jpx")
			if err := os.WriteFile(jpxPath, tc.data, 0o600); err != nil {
				t.Fatal(err)
			}

			outPath, err := convertJPXFile(context.Background(), jpxPath)
			if err != nil {
				t.Fatalf("convertJPXFile(%s): %v", tc.name, err)
			}
			if filepath.Ext(outPath) != ".jpg" {
				t.Fatalf("output ext = %q, want .jpg", filepath.Ext(outPath))
			}
			if _, err := os.Stat(jpxPath); !os.IsNotExist(err) {
				t.Errorf("source .jpx still exists after conversion: err=%v", err)
			}

			f, err := os.Open(outPath)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = f.Close() }()
			decoded, err := jpeg.Decode(f)
			if err != nil {
				t.Fatalf("jpeg.Decode(%s): %v", outPath, err)
			}
			assertJPXRedOverBlue(t, decoded)
		})
	}
}

func TestConvertJPXFile_AlphaToPNG(t *testing.T) {
	t.Setenv("PATH", "")

	t.Run("WriteDecodedJPXPreservesAlphaPNG", func(t *testing.T) {
		img := image.NewRGBA(image.Rect(0, 0, 4, 4))
		for y := 0; y < 4; y++ {
			for x := 0; x < 4; x++ {
				if y < 2 {
					img.SetRGBA(x, y, color.RGBA{R: 255, G: 0, B: 0, A: 255})
				} else {
					img.SetRGBA(x, y, color.RGBA{R: 0, G: 0, B: 128, A: 128})
				}
			}
		}
		outPath, err := writeDecodedJPX(filepath.Join(t.TempDir(), "alpha"), img)
		if err != nil {
			t.Fatalf("writeDecodedJPX: %v", err)
		}
		if filepath.Ext(outPath) != ".png" {
			t.Fatalf("output ext = %q, want .png", filepath.Ext(outPath))
		}
		f, err := os.Open(outPath)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		decoded, err := png.Decode(f)
		if err != nil {
			t.Fatalf("png.Decode: %v", err)
		}
		px := color.NRGBAModel.Convert(decoded.At(2, 3)).(color.NRGBA)
		if px.A != 128 {
			t.Errorf("alpha = %d, want 128", px.A)
		}
	})

	t.Run("ConvertRGBAJP2", func(t *testing.T) {
		dir := t.TempDir()
		jpxPath := filepath.Join(dir, "rgba.jpx")
		if err := os.WriteFile(jpxPath, mustDecodeHex(t, fixtureJP2RGBAHex), 0o600); err != nil {
			t.Fatal(err)
		}
		outPath, err := convertJPXFile(context.Background(), jpxPath)
		if err != nil {
			t.Fatalf("convertJPXFile(RGBA JP2): %v", err)
		}
		if _, err := os.Stat(jpxPath); !os.IsNotExist(err) {
			t.Errorf("source .jpx still exists after conversion: err=%v", err)
		}
		f, err := os.Open(outPath)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		decoded, format, err := image.Decode(f)
		if err != nil {
			t.Fatalf("image.Decode(%s): %v", outPath, err)
		}
		if format != "png" && format != "jpeg" {
			t.Fatalf("decoded format = %q, want png or jpeg", format)
		}
		b := decoded.Bounds()
		if b.Dx() != 16 || b.Dy() != 16 {
			t.Fatalf("bounds = %v, want 16x16", b)
		}
		top := color.NRGBAModel.Convert(decoded.At(b.Min.X+8, b.Min.Y+3)).(color.NRGBA)
		bottom := color.NRGBAModel.Convert(decoded.At(b.Min.X+8, b.Min.Y+12)).(color.NRGBA)
		if top.R < 200 || top.G > 50 || top.B > 50 {
			t.Errorf("top pixel = %+v, want red", top)
		}
		if format == "png" {
			if bottom.R > 50 || bottom.G > 50 || bottom.B < 200 {
				t.Errorf("bottom pixel = %+v, want blue", bottom)
			}
			if bottom.A >= 250 {
				t.Errorf("expected non-opaque alpha in PNG output, got %d", bottom.A)
			}
		} else if bottom.B < 200 || int(bottom.B)-int(bottom.R) < 80 || int(bottom.B)-int(bottom.G) < 80 {
			// PDFium may flatten /SMaskInData alpha onto white, turning (0,0,255,128) into (~127,~127,255).
			t.Errorf("bottom pixel = %+v, want blue (possibly flattened onto white)", bottom)
		}
	})
}

func TestNormalizeExtractedPDFImages_JPX(t *testing.T) {
	t.Setenv("PATH", "")

	dir := t.TempDir()
	goodPath := filepath.Join(dir, "page_1_ok.jpx")
	badPath := filepath.Join(dir, "page_2_bad.jpx")
	if err := os.WriteFile(goodPath, mustDecodeHex(t, fixtureJP2RGBHex), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(badPath, []byte("not a jpx stream"), 0o600); err != nil {
		t.Fatal(err)
	}

	byPage := map[int][]string{
		1: {"page_1_ok.jpx"},
		2: {"page_2_bad.jpx"},
	}
	err := normalizeExtractedPDFImages(context.Background(), dir, byPage)
	if err == nil {
		t.Fatal("expected error for malformed page_2_bad.jpx")
	}
	if got := byPage[1][0]; got != "page_1_ok.jpg" {
		t.Errorf("page 1 name = %q, want page_1_ok.jpg", got)
	}
	if got := byPage[2][0]; got != "page_2_bad.jpx" {
		t.Errorf("page 2 name = %q, want original page_2_bad.jpx", got)
	}
	if _, err := os.Stat(goodPath); !os.IsNotExist(err) {
		t.Errorf("converted source %s should be removed", goodPath)
	}
	if _, err := os.Stat(badPath); err != nil {
		t.Errorf("failed source %s should remain: %v", badPath, err)
	}
}

func TestReadMRCRaster_JPXInProcess(t *testing.T) {
	t.Setenv("PATH", "")

	jp2 := mustDecodeHex(t, fixtureJP2RGBHex)
	img := model.Image{
		ObjNr:    7,
		Width:    16,
		Height:   16,
		FileType: "jpx",
		Reader:   bytes.NewReader(jp2),
	}
	decoded, err := readMRCRaster(context.Background(), img, t.TempDir())
	if err != nil {
		t.Fatalf("readMRCRaster: %v", err)
	}
	assertJPXRedOverBlue(t, decoded)

	oversized := model.Image{
		ObjNr:    8,
		Width:    40000,
		Height:   40000,
		FileType: "jpx",
		Reader:   bytes.NewReader(jp2),
	}
	if _, err := readMRCRaster(context.Background(), oversized, t.TempDir()); !errors.Is(err, limits.ErrTooLarge) {
		t.Fatalf("readMRCRaster oversized = %v, want limits.ErrTooLarge", err)
	}
}

func TestDecodeJPX_RejectsMalformedAndOversized(t *testing.T) {
	t.Setenv("PATH", "")

	malformed := []struct {
		name string
		data []byte
	}{
		{"empty", nil},
		{"garbage", []byte("not a jpeg2000 file at all")},
		{"truncatedJ2KSIZ", []byte{0xFF, 0x4F, 0xFF, 0x51, 0x00, 0x29}},
		{"truncatedJP2IHDR", append(append([]byte(nil), jp2Signature...), buildSyntheticJP2Box("jp2h", buildSyntheticJP2Box("ihdr", []byte{0, 0, 0, 1}))...)},
		{"jp2WithoutJP2C", buildSyntheticJP2(16, 16, nil)},
		{"corruptJ2KPayload", append(buildSyntheticJ2KHeader(16, 16, 3), 0xFF, 0x90, 0x00, 0x00, 0xDE, 0xAD)},
	}

	for _, tc := range malformed {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := decodeJPX(context.Background(), tc.data); err == nil {
				t.Fatalf("decodeJPX(%s) succeeded, want error", tc.name)
			}
			jpxPath := filepath.Join(t.TempDir(), tc.name+".jpx")
			if err := os.WriteFile(jpxPath, tc.data, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := convertJPXFile(context.Background(), jpxPath); err == nil {
				t.Fatalf("convertJPXFile(%s) succeeded, want error", tc.name)
			}
			if _, err := os.Stat(jpxPath); err != nil {
				t.Errorf("failed convertJPXFile(%s) removed source: %v", tc.name, err)
			}
		})
	}

	oversized := []struct {
		name string
		data []byte
	}{
		{"oversizedJ2K", buildSyntheticJ2KHeader(40000, 40000, 3)},
		{"oversizedJP2IHDR", buildSyntheticJP2(40000, 40000, buildSyntheticJ2KHeader(16, 16, 3))},
		{"smuggledOversizedJP2C", buildSyntheticJP2(16, 16, buildSyntheticJ2KHeader(40000, 40000, 3))},
	}

	for _, tc := range oversized {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := decodeJPX(context.Background(), tc.data); !errors.Is(err, limits.ErrTooLarge) {
				t.Fatalf("decodeJPX(%s) = %v, want limits.ErrTooLarge", tc.name, err)
			}
		})
	}

	t.Run("canceledContext", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := decodeJPX(ctx, mustDecodeHex(t, fixtureJP2RGBHex)); !errors.Is(err, context.Canceled) {
			t.Fatalf("decodeJPX(canceled) = %v, want context.Canceled", err)
		}
	})
}
