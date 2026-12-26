package comic

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

var (
	pngSignature = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	jxlBoxSig    = []byte{0, 0, 0, 12, 'J', 'X', 'L', ' ', 13, 10, 135, 10}
)

// validateImageFile performs lightweight structural completeness validation for
// supported comic page formats without decoding pixel rasters (preserving the
// 386 2 GB memory ceiling). It catches truncated pages such as a PNG missing
// IEND before a broken image enters the converted book.
func validateImageFile(path, ext string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	size := info.Size()
	switch strings.ToLower(ext) {
	case ".png":
		return validatePNG(f, size)
	case ".jpg", ".jpeg":
		return validateJPEG(f, size)
	case ".gif":
		return validateGIF(f, size)
	case ".webp":
		return validateWebP(f, size)
	case ".bmp":
		return validateBMP(f, size)
	case ".jxl":
		return validateJXL(f, size)
	default:
		return nil
	}
}

// validatePNG walks chunk framing (length + ASCII type + payload + CRC) from
// the required IHDR chunk through a complete zero-length IEND chunk.
func validatePNG(r io.ReadSeeker, size int64) error {
	if size < 8+12+13+12 {
		return errors.New("truncated PNG (file too small)")
	}
	var sig [8]byte
	if _, err := io.ReadFull(r, sig[:]); err != nil {
		return fmt.Errorf("truncated PNG header: %w", err)
	}
	if !bytes.Equal(sig[:], pngSignature) {
		return errors.New("invalid PNG signature")
	}

	pos := int64(8)
	var hdr [8]byte
	for chunkIndex := 0; ; chunkIndex++ {
		if pos+12 > size {
			return errors.New("truncated PNG (missing IEND chunk)")
		}
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			return fmt.Errorf("truncated PNG chunk header: %w", err)
		}
		length := binary.BigEndian.Uint32(hdr[0:4])
		typ := hdr[4:8]
		if !isPNGChunkType(typ) {
			return errors.New("corrupt PNG chunk type")
		}
		next := pos + 8 + int64(length) + 4
		if next > size {
			return fmt.Errorf("truncated PNG chunk %q", string(typ))
		}
		if chunkIndex == 0 && (string(typ) != "IHDR" || length != 13) {
			return errors.New("invalid PNG IHDR chunk")
		}
		if string(typ) == "IEND" {
			if length != 0 {
				return errors.New("corrupt PNG IEND chunk")
			}
			return nil
		}
		pos = next
		if _, err := r.Seek(pos, io.SeekStart); err != nil {
			return fmt.Errorf("seek PNG chunk: %w", err)
		}
	}
}

func isPNGChunkType(typ []byte) bool {
	if len(typ) != 4 {
		return false
	}
	for _, b := range typ {
		if (b < 'A' || b > 'Z') && (b < 'a' || b > 'z') {
			return false
		}
	}
	return true
}

// validateJPEG checks for SOI (FF D8) at start and EOI (FF D9) at end,
// ignoring trailing zero padding bytes that some wild JPEGs carry after EOI.
func validateJPEG(r io.ReadSeeker, size int64) error {
	if size < 4 {
		return errors.New("truncated JPEG (file too small)")
	}
	var head [2]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return fmt.Errorf("truncated JPEG header: %w", err)
	}
	if head[0] != 0xFF || head[1] != 0xD8 {
		return errors.New("invalid JPEG signature")
	}
	tailLen := min(size-2, int64(64))
	if _, err := r.Seek(size-tailLen, io.SeekStart); err != nil {
		return fmt.Errorf("seek JPEG tail: %w", err)
	}
	tail := make([]byte, tailLen)
	if _, err := io.ReadFull(r, tail); err != nil {
		return fmt.Errorf("truncated JPEG tail: %w", err)
	}
	tail = bytes.TrimRight(tail, "\x00")
	if len(tail) < 2 || tail[len(tail)-2] != 0xFF || tail[len(tail)-1] != 0xD9 {
		return errors.New("truncated JPEG (missing EOI marker)")
	}
	return nil
}

// validateGIF checks the GIF87a/89a header and the 0x3B trailer byte.
func validateGIF(r io.ReadSeeker, size int64) error {
	if size < 14 {
		return errors.New("truncated GIF (file too small)")
	}
	var head [6]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return fmt.Errorf("truncated GIF header: %w", err)
	}
	if string(head[:]) != "GIF87a" && string(head[:]) != "GIF89a" {
		return errors.New("invalid GIF signature")
	}
	if _, err := r.Seek(size-1, io.SeekStart); err != nil {
		return fmt.Errorf("seek GIF trailer: %w", err)
	}
	var trailer [1]byte
	if _, err := io.ReadFull(r, trailer[:]); err != nil {
		return fmt.Errorf("truncated GIF trailer: %w", err)
	}
	if trailer[0] != 0x3B {
		return errors.New("truncated GIF (missing trailer)")
	}
	return nil
}

// validateWebP checks the RIFF/WEBP header and ensures the file is at least as
// long as the declared RIFF length plus its 8-byte header.
func validateWebP(r io.ReadSeeker, size int64) error {
	if size < 12 {
		return errors.New("truncated WebP (file too small)")
	}
	var head [12]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return fmt.Errorf("truncated WebP header: %w", err)
	}
	if string(head[0:4]) != "RIFF" || string(head[8:12]) != "WEBP" {
		return errors.New("invalid WebP signature")
	}
	riffSize := binary.LittleEndian.Uint32(head[4:8])
	if riffSize < 4 {
		return errors.New("corrupt WebP header length")
	}
	declared := int64(riffSize) + 8
	if size < declared {
		return errors.New("truncated WebP (shorter than RIFF length)")
	}
	return nil
}

// validateBMP checks the BM header, DIB header bounds, declared size (when set),
// and pixel-data offset bounds.
func validateBMP(r io.ReadSeeker, size int64) error {
	if size < 18 {
		return errors.New("truncated BMP (file too small)")
	}
	var head [18]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return fmt.Errorf("truncated BMP header: %w", err)
	}
	if head[0] != 'B' || head[1] != 'M' {
		return errors.New("invalid BMP signature")
	}
	bfSize := binary.LittleEndian.Uint32(head[2:6])
	bfOffBits := binary.LittleEndian.Uint32(head[10:14])
	dibSize := binary.LittleEndian.Uint32(head[14:18])
	if dibSize < 12 {
		return errors.New("corrupt BMP DIB header size")
	}
	if int64(bfOffBits) < int64(14)+int64(dibSize) {
		return errors.New("corrupt BMP pixel offset")
	}
	if int64(bfOffBits) >= size {
		return errors.New("truncated BMP (missing pixel data)")
	}
	if bfSize != 0 && (int64(bfSize) < int64(bfOffBits) || int64(bfSize) > size) {
		return errors.New("truncated BMP (shorter than declared size)")
	}
	return nil
}

// validateJXL checks only the raw codestream or ISO container signature, matching
// internal/jxl.Is; full decode stays in jxl.NormalizeBook.
func validateJXL(r io.ReadSeeker, size int64) error {
	if size < 2 {
		return errors.New("truncated JXL (file too small)")
	}
	n := min(size, int64(len(jxlBoxSig)))
	head := make([]byte, n)
	if _, err := io.ReadFull(r, head); err != nil {
		return fmt.Errorf("truncated JXL header: %w", err)
	}
	if bytes.HasPrefix(head, []byte{0xff, 0x0a}) || bytes.HasPrefix(head, jxlBoxSig) {
		return nil
	}
	return errors.New("invalid JXL signature")
}
