package comic

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func makeValidPNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	img := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func appendPNGChunk(buf *bytes.Buffer, typ string, data []byte) {
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(data)))
	buf.Write(lenBuf[:])
	buf.WriteString(typ)
	buf.Write(data)
	crc := crc32.NewIEEE()
	_, _ = crc.Write([]byte(typ))
	_, _ = crc.Write(data)
	var crcBuf [4]byte
	binary.BigEndian.PutUint32(crcBuf[:], crc.Sum32())
	buf.Write(crcBuf[:])
}

// makeValidPNGOfSize returns a structurally complete PNG of exactly size bytes
// (for streaming allocation tests without pixel encoding cost).
func makeValidPNGOfSize(t *testing.T, size int) []byte {
	t.Helper()
	const overhead = 8 + (12 + 13) + 12 + 12 // sig + IHDR + empty IDAT header/crc + IEND
	if size < overhead {
		t.Fatalf("size %d < minimum PNG framing overhead %d", size, overhead)
	}
	var buf bytes.Buffer
	buf.Grow(size)
	buf.Write(pngSignature)
	var ihdr [13]byte
	binary.BigEndian.PutUint32(ihdr[0:4], 1)
	binary.BigEndian.PutUint32(ihdr[4:8], 1)
	ihdr[8] = 8 // bit depth
	ihdr[9] = 2 // RGB
	appendPNGChunk(&buf, "IHDR", ihdr[:])
	payload := bytes.Repeat([]byte{0xAB}, size-overhead)
	appendPNGChunk(&buf, "IDAT", payload)
	appendPNGChunk(&buf, "IEND", nil)
	return buf.Bytes()
}

func makeValidJPEG(payload []byte) []byte {
	out := make([]byte, 0, len(payload)+4)
	out = append(out, 0xFF, 0xD8)
	out = append(out, payload...)
	out = append(out, 0xFF, 0xD9)
	return out
}

func makeValidGIF(version string) []byte {
	out := make([]byte, 14)
	copy(out[0:6], version)
	out[13] = 0x3B
	return out
}

func makeValidWebP(payloadLen int) []byte {
	total := 12 + payloadLen
	out := make([]byte, total)
	copy(out[0:4], "RIFF")
	binary.LittleEndian.PutUint32(out[4:8], uint32(4+payloadLen))
	copy(out[8:12], "WEBP")
	return out
}

func makeValidBMP(bfSizeZero bool, pixelLen int) []byte {
	const fileHdr, dibHdr = 14, 40
	off := fileHdr + dibHdr
	out := make([]byte, off+pixelLen)
	out[0], out[1] = 'B', 'M'
	if !bfSizeZero {
		binary.LittleEndian.PutUint32(out[2:6], uint32(len(out)))
	}
	binary.LittleEndian.PutUint32(out[10:14], uint32(off))
	binary.LittleEndian.PutUint32(out[14:18], dibHdr)
	return out
}

func TestValidateImageFormats(t *testing.T) {
	validPNG := makeValidPNG(t)
	badChunkPNG := append([]byte(nil), validPNG...)
	badChunkPNG[12] = '1' // invalid non-ASCII-letter chunk type byte

	cases := []struct {
		name    string
		ext     string
		data    []byte
		wantErr bool
	}{
		{"valid PNG", ".png", validPNG, false},
		{"valid PNG trailing pad", ".png", append(append([]byte(nil), validPNG...), 0, 0), false},
		{"E06 PNG truncated before IEND", ".png", validPNG[:len(validPNG)-12], true},
		{"PNG truncated inside IEND CRC", ".png", validPNG[:len(validPNG)-1], true},
		{"PNG truncated inside IDAT", ".png", validPNG[:len(validPNG)-20], true},
		{"PNG corrupt chunk type", ".png", badChunkPNG, true},
		{"PNG bad signature", ".png", append([]byte("NOTAPNG!"), make([]byte, 40)...), true},
		{"PNG too small", ".png", validPNG[:10], true},

		{"valid JPEG", ".jpg", makeValidJPEG([]byte("DATA")), false},
		{"valid JPEG uppercase ext", ".JPEG", makeValidJPEG(nil), false},
		{"valid JPEG trailing zero pad", ".jpg", append(makeValidJPEG([]byte("DATA")), 0, 0, 0), false},
		{"JPEG missing EOI", ".jpg", []byte{0xFF, 0xD8, 0x01, 0x02, 0x03}, true},
		{"JPEG cut before D9", ".jpg", []byte{0xFF, 0xD8, 0x01, 0xFF}, true},
		{"JPEG bad signature", ".jpg", []byte{0x00, 0x00, 0xFF, 0xD9}, true},
		{"JPEG too small", ".jpg", []byte{0xFF, 0xD8}, true},

		{"valid GIF87a", ".gif", makeValidGIF("GIF87a"), false},
		{"valid GIF89a", ".gif", makeValidGIF("GIF89a"), false},
		{"GIF missing trailer", ".gif", makeValidGIF("GIF89a")[:13], true},
		{"GIF wrong trailer", ".gif", append(makeValidGIF("GIF89a")[:13], 0x00), true},
		{"GIF bad signature", ".gif", append([]byte("GIF99a"), make([]byte, 8)...), true},

		{"valid WebP", ".webp", makeValidWebP(16), false},
		{"valid WebP odd pad", ".webp", append(makeValidWebP(5), 0), false},
		{"WebP truncated", ".webp", makeValidWebP(16)[:20], true},
		{"WebP bad length", ".webp", []byte{'R', 'I', 'F', 'F', 2, 0, 0, 0, 'W', 'E', 'B', 'P'}, true},
		{"WebP bad signature", ".webp", []byte{'R', 'I', 'F', 'F', 4, 0, 0, 0, 'W', 'A', 'V', 'E'}, true},

		{"valid BMP", ".bmp", makeValidBMP(false, 4), false},
		{"valid BMP zero bfSize", ".bmp", makeValidBMP(true, 4), false},
		{"BMP truncated bfSize", ".bmp", makeValidBMP(false, 16)[:58], true},
		{"BMP missing pixels", ".bmp", makeValidBMP(true, 0), true},
		{"BMP bad offset", ".bmp", func() []byte {
			b := makeValidBMP(true, 4)
			binary.LittleEndian.PutUint32(b[10:14], 14)
			return b
		}(), true},
		{"BMP bad DIB size", ".bmp", func() []byte {
			b := makeValidBMP(true, 4)
			binary.LittleEndian.PutUint32(b[14:18], 4)
			return b
		}(), true},
		{"BMP bad signature", ".bmp", append([]byte("XX"), makeValidBMP(false, 4)[2:]...), true},

		{"valid JXL codestream", ".jxl", []byte{0xff, 0x0a, 0x01, 0x02}, false},
		{"valid JXL container", ".jxl", append([]byte(nil), jxlBoxSig...), false},
		{"JXL bad signature", ".jxl", []byte{0x00, 0x00, 0x00, 0x00, 'J', 'X', 'L'}, true},
		{"JXL too small", ".jxl", []byte{0xff}, true},
	}

	dir := t.TempDir()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(dir, strings.ReplaceAll(tc.name, " ", "_")+tc.ext)
			if err := os.WriteFile(p, tc.data, 0o644); err != nil {
				t.Fatal(err)
			}
			err := validateImageFile(p, tc.ext)
			if tc.wantErr && err == nil {
				t.Fatalf("validateImageFile(%s) = nil, want error", tc.name)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("validateImageFile(%s) = %v, want nil", tc.name, err)
			}
		})
	}
}

func TestExtractSkipsTruncatedPNGAndRemovesPartialFile(t *testing.T) {
	validPNG := makeValidPNG(t)
	truncatedPNG := validPNG[:len(validPNG)-12] // E06: missing IEND
	validJPG := makeValidJPEG([]byte("GOOD"))

	cbz := makeCBZ(t, map[string][]byte{
		"page1.png": validPNG,
		"page2.png": truncatedPNG,
		"page3.jpg": validJPG,
	})
	out := t.TempDir()
	book, err := Extract(context.Background(), cbz, out)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if len(book.Spine) != 2 {
		t.Fatalf("pages = %d, want 2", len(book.Spine))
	}
	if want := []string{"page2.png"}; !reflect.DeepEqual(book.SkippedPages, want) {
		t.Fatalf("SkippedPages = %v, want %v", book.SkippedPages, want)
	}
	if _, err := os.Stat(filepath.Join(out, "page_002.png")); err == nil {
		t.Fatal("truncated partial file page_002.png was left behind")
	}
	if _, err := os.Stat(filepath.Join(out, "page_001.png")); err != nil {
		t.Fatalf("surviving page_001.png missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(out, "page_002.jpg")); err != nil {
		t.Fatalf("surviving page_002.jpg missing: %v", err)
	}
}

func TestExtractSkipsTruncatedLastPageRemovesPartialFile(t *testing.T) {
	validPNG := makeValidPNG(t)
	cbz := makeCBZ(t, map[string][]byte{
		"page1.jpg": makeValidJPEG([]byte("ONE")),
		"page2.png": validPNG[:len(validPNG)-12],
	})
	out := t.TempDir()
	book, err := Extract(context.Background(), cbz, out)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if len(book.Spine) != 1 {
		t.Fatalf("pages = %d, want 1", len(book.Spine))
	}
	if want := []string{"page2.png"}; !reflect.DeepEqual(book.SkippedPages, want) {
		t.Fatalf("SkippedPages = %v, want %v", book.SkippedPages, want)
	}
	if _, err := os.Stat(filepath.Join(out, "page_002.png")); err == nil {
		t.Fatal("truncated last page file page_002.png was left behind")
	}
}

func TestExtractAllTruncatedReturnsError(t *testing.T) {
	validPNG := makeValidPNG(t)
	cbz := makeCBZ(t, map[string][]byte{
		"page1.png": validPNG[:len(validPNG)-12],
	})
	if _, err := Extract(context.Background(), cbz, t.TempDir()); err == nil {
		t.Fatal("expected error when every page in archive is truncated")
	}
}

func TestRecordFetchSkippedCountsMissingEntries(t *testing.T) {
	requested := []entry{
		{name: "page1.png"},
		{name: "page2.png"},
		{name: "page2.png"},
		{name: "page3.jpg"},
	}
	fetched := []entry{
		{name: "page1.png"},
		{name: "page2.png"},
	}
	got := appendFetchSkipped(nil, requested, fetched)
	want := []string{"page2.png", "page3.jpg"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("appendFetchSkipped = %v, want %v", got, want)
	}
}
