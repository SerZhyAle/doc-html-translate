package mobi

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"math/bits"

	"doc-html-translate/internal/limits"
)

const (
	maxDecompressedRecordBytes = 16 << 20
	maxHuffDepth               = 64
	maxHuffDictEntries         = 1 << 20
	maxHuffDictBytes           = int(limits.MaxTextInputBytes)
	maxHuffRecords             = 256
)

// readVarLen reads a forward 7-bit big-endian variable-length integer (up to 4 bytes).
// The high bit (0x80) marks the final byte.
func readVarLen(b []byte, pos int) (uint32, int, error) {
	if pos < 0 || pos >= len(b) {
		return 0, 0, fmt.Errorf("%w: varint out of bounds at %d", ErrInvalidMOBI, pos)
	}
	var value uint32
	limit := pos + 4
	if limit > len(b) {
		limit = len(b)
	}
	length := 0
	for i := pos; i < limit; i++ {
		by := b[i]
		value = (value << 7) | uint32(by&0x7f)
		length++
		if by&0x80 != 0 {
			return value, length, nil
		}
	}
	return 0, 0, fmt.Errorf("%w: unterminated varint at %d", ErrInvalidMOBI, pos)
}

// readVarLenFromEnd reads a backward 7-bit variable-length integer from the
// last up to 4 bytes of b. The high bit (0x80) marks the start byte.
func readVarLenFromEnd(b []byte) (int, bool) {
	if len(b) == 0 {
		return 0, false
	}
	start := len(b) - 4
	if start < 0 {
		start = 0
	}
	value := 0
	for _, by := range b[start:] {
		if by&0x80 != 0 {
			value = 0
		}
		value = (value << 7) | int(by&0x7f)
	}
	return value, value > 0
}

// stripTrailingEntries removes MOBI trailing byte entries and the optional
// multibyte UTF-8 overlap entry indicated by trailingFlags.
func stripTrailingEntries(data []byte, trailingFlags uint32) []byte {
	numTrailing := bits.OnesCount32(trailingFlags >> 1)
	for i := 0; i < numTrailing; i++ {
		n, ok := readVarLenFromEnd(data)
		if !ok || n > len(data) {
			break
		}
		data = data[:len(data)-n]
	}
	if trailingFlags&1 != 0 && len(data) > 0 {
		n := int(data[len(data)-1]&0x03) + 1
		if n <= len(data) {
			data = data[:len(data)-n]
		}
	}
	return data
}

// decompressPalmDOC expands PalmDOC LZ77 data while capping output at maxOut bytes.
func decompressPalmDOC(src []byte, maxOut int) ([]byte, error) {
	if maxOut <= 0 {
		maxOut = maxDecompressedRecordBytes
	}
	capHint := len(src) * 2
	if capHint > maxOut {
		capHint = maxOut
	}
	out := make([]byte, 0, capHint)
	for i := 0; i < len(src); i++ {
		b := src[i]
		switch {
		case b == 0:
			if len(out)+1 > maxOut {
				return nil, limits.EntryTooLarge("PalmDOC text record", int64(maxOut))
			}
			out = append(out, 0)
		case b <= 8:
			n := int(b)
			if i+n >= len(src) {
				return nil, fmt.Errorf("%w: truncated PalmDOC literal run at %d (need %d)", ErrInvalidMOBI, i, n)
			}
			if len(out)+n > maxOut {
				return nil, limits.EntryTooLarge("PalmDOC text record", int64(maxOut))
			}
			out = append(out, src[i+1:i+1+n]...)
			i += n
		case b <= 0x7f:
			if len(out)+1 > maxOut {
				return nil, limits.EntryTooLarge("PalmDOC text record", int64(maxOut))
			}
			out = append(out, b)
		case b <= 0xbf:
			if i+1 >= len(src) {
				return nil, fmt.Errorf("%w: truncated PalmDOC back-reference at %d", ErrInvalidMOBI, i)
			}
			i++
			pair := (int(b) << 8) | int(src[i])
			dist := (pair & 0x3fff) >> 3
			length := (pair & 0x07) + 3
			if dist <= 0 || dist > len(out) {
				return nil, fmt.Errorf("%w: invalid PalmDOC back-reference distance %d (output %d)", ErrInvalidMOBI, dist, len(out))
			}
			if len(out)+length > maxOut {
				return nil, limits.EntryTooLarge("PalmDOC text record", int64(maxOut))
			}
			for j := 0; j < length; j++ {
				out = append(out, out[len(out)-dist])
			}
		default:
			if len(out)+2 > maxOut {
				return nil, limits.EntryTooLarge("PalmDOC text record", int64(maxOut))
			}
			out = append(out, ' ', b^0x80)
		}
	}
	return out, nil
}

type huffTable1Entry struct {
	found      bool
	codeLength uint32
	value      uint32
}

type huffTable2Entry struct {
	minCode uint32
	value   uint32
}

type cdicEntry struct {
	data         []byte
	decompressed bool
	expanding    bool
}

type huffDecoder struct {
	table1    [256]huffTable1Entry
	table2    [33]huffTable2Entry // 1-indexed by code length (1..32)
	dict      []cdicEntry
	dictBytes int
	maxOut    int
	maxDepth  int
}

func newHuffDecoder(huffIdx, numHuff uint32, loadRecord func(int) ([]byte, error), maxOut int) (*huffDecoder, error) {
	if huffIdx == noOffset || numHuff < 2 {
		return nil, fmt.Errorf("%w: invalid HUFF/CDIC range (start %d, count %d)", ErrInvalidMOBI, huffIdx, numHuff)
	}
	if numHuff > maxHuffRecords {
		return nil, limits.EntryTooLarge("HUFF/CDIC records", maxHuffRecords)
	}
	if maxOut <= 0 {
		maxOut = maxDecompressedRecordBytes
	}

	huffRec, err := loadRecord(int(huffIdx))
	if err != nil {
		return nil, fmt.Errorf("load HUFF record: %w", err)
	}
	if len(huffRec) < 16 || string(huffRec[0:4]) != "HUFF" {
		return nil, fmt.Errorf("%w: invalid HUFF record", ErrInvalidMOBI)
	}
	offset1 := binary.BigEndian.Uint32(huffRec[8:12])
	offset2 := binary.BigEndian.Uint32(huffRec[12:16])
	if uint64(offset1)+256*4 > uint64(len(huffRec)) {
		return nil, fmt.Errorf("%w: HUFF table1 out of bounds", ErrInvalidMOBI)
	}
	if uint64(offset2)+32*8 > uint64(len(huffRec)) {
		return nil, fmt.Errorf("%w: HUFF table2 out of bounds", ErrInvalidMOBI)
	}

	h := &huffDecoder{
		maxOut:   maxOut,
		maxDepth: maxHuffDepth,
	}
	for i := 0; i < 256; i++ {
		off := int(offset1) + i*4
		x := binary.BigEndian.Uint32(huffRec[off : off+4])
		h.table1[i] = huffTable1Entry{
			found:      x&0x80 != 0,
			codeLength: x & 0x1f,
			value:      x >> 8,
		}
	}
	for i := 1; i <= 32; i++ {
		off := int(offset2) + (i-1)*8
		h.table2[i] = huffTable2Entry{
			minCode: binary.BigEndian.Uint32(huffRec[off : off+4]),
			value:   binary.BigEndian.Uint32(huffRec[off+4 : off+8]),
		}
	}

	for i := uint32(1); i < numHuff; i++ {
		rec, err := loadRecord(int(huffIdx + i))
		if err != nil {
			return nil, fmt.Errorf("load CDIC record %d: %w", i, err)
		}
		if len(rec) < 16 || string(rec[0:4]) != "CDIC" {
			return nil, fmt.Errorf("%w: invalid CDIC record %d", ErrInvalidMOBI, i)
		}
		cdicLen := binary.BigEndian.Uint32(rec[4:8])
		numEntries := binary.BigEndian.Uint32(rec[8:12])
		codeLen := binary.BigEndian.Uint32(rec[12:16])
		if cdicLen > uint32(len(rec)) {
			return nil, fmt.Errorf("%w: CDIC record %d header exceeds record length", ErrInvalidMOBI, i)
		}
		if codeLen > 20 {
			return nil, fmt.Errorf("%w: CDIC record %d invalid codeLength %d", ErrInvalidMOBI, i, codeLen)
		}
		if int(numEntries) > maxHuffDictEntries {
			return nil, limits.EntryTooLarge("HUFF/CDIC dictionary entries", maxHuffDictEntries)
		}
		if int(numEntries) < len(h.dict) {
			return nil, fmt.Errorf("%w: CDIC record %d entry count %d below loaded %d", ErrInvalidMOBI, i, numEntries, len(h.dict))
		}

		n := 1 << codeLen
		rem := int(numEntries) - len(h.dict)
		if rem < n {
			n = rem
		}
		buf := rec[int(cdicLen):]
		if uint64(n)*2 > uint64(len(buf)) {
			return nil, fmt.Errorf("%w: CDIC record %d offset table truncated", ErrInvalidMOBI, i)
		}
		for j := 0; j < n; j++ {
			entryOff := int(binary.BigEndian.Uint16(buf[j*2 : j*2+2]))
			if entryOff+2 > len(buf) {
				return nil, fmt.Errorf("%w: CDIC record %d entry %d offset out of bounds", ErrInvalidMOBI, i, j)
			}
			meta := binary.BigEndian.Uint16(buf[entryOff : entryOff+2])
			length := int(meta & 0x7fff)
			decompressed := meta&0x8000 != 0
			if entryOff+2+length > len(buf) {
				return nil, fmt.Errorf("%w: CDIC record %d entry %d data truncated", ErrInvalidMOBI, i, j)
			}
			h.dictBytes += length
			if h.dictBytes > maxHuffDictBytes {
				return nil, limits.EntryTooLarge("HUFF/CDIC dictionary", int64(maxHuffDictBytes))
			}
			val := make([]byte, length)
			copy(val, buf[entryOff+2:entryOff+2+length])
			h.dict = append(h.dict, cdicEntry{
				data:         val,
				decompressed: decompressed,
			})
		}
	}

	return h, nil
}

func read32Bits(b []byte, bitPos int) uint32 {
	startByte := bitPos >> 3
	end := bitPos + 32
	endByte := end >> 3
	var acc uint64
	for i := startByte; i <= endByte; i++ {
		acc <<= 8
		if i >= 0 && i < len(b) {
			acc |= uint64(b[i])
		}
	}
	return uint32((acc >> uint(8-(end&7))) & 0xffffffff)
}

func (h *huffDecoder) decompress(src []byte) ([]byte, error) {
	return h.decompressDepth(src, 0)
}

func (h *huffDecoder) decompressDepth(src []byte, depth int) ([]byte, error) {
	if depth > h.maxDepth {
		return nil, fmt.Errorf("%w: HUFF/CDIC recursion depth exceeded (%d)", ErrInvalidMOBI, h.maxDepth)
	}
	bitLen := len(src) * 8
	var out []byte
	for i := 0; i < bitLen; {
		bits32 := read32Bits(src, i)
		e := h.table1[bits32>>24]
		codeLen := e.codeLength
		value := e.value
		if codeLen == 0 || codeLen > 32 {
			return nil, fmt.Errorf("%w: invalid HUFF code length %d", ErrInvalidMOBI, codeLen)
		}
		if !e.found {
			for bits32>>uint(32-codeLen) < h.table2[codeLen].minCode {
				codeLen++
				if codeLen > 32 {
					return nil, fmt.Errorf("%w: HUFF code length exceeded 32 bits", ErrInvalidMOBI)
				}
			}
			value = h.table2[codeLen].value
		}
		i += int(codeLen)
		if i > bitLen {
			break
		}
		shifted := bits32 >> uint(32-codeLen)
		if value < shifted {
			return nil, fmt.Errorf("%w: invalid HUFF code lookup (value %d < %d)", ErrInvalidMOBI, value, shifted)
		}
		code := int(value - shifted)
		if code < 0 || code >= len(h.dict) {
			return nil, fmt.Errorf("%w: HUFF dictionary index %d out of range (%d)", ErrInvalidMOBI, code, len(h.dict))
		}
		entry := &h.dict[code]
		if !entry.decompressed {
			if entry.expanding {
				return nil, fmt.Errorf("%w: HUFF/CDIC cycle at dictionary entry %d", ErrInvalidMOBI, code)
			}
			entry.expanding = true
			expanded, err := h.decompressDepth(entry.data, depth+1)
			entry.expanding = false
			if err != nil {
				return nil, err
			}
			newBytes := h.dictBytes - len(entry.data) + len(expanded)
			if newBytes > maxHuffDictBytes {
				return nil, limits.EntryTooLarge("HUFF/CDIC dictionary cache", int64(maxHuffDictBytes))
			}
			h.dictBytes = newBytes
			entry.data = expanded
			entry.decompressed = true
		}
		if len(out)+len(entry.data) > h.maxOut {
			return nil, limits.EntryTooLarge("HUFF/CDIC text record", int64(h.maxOut))
		}
		out = append(out, entry.data...)
	}
	return out, nil
}

// decodeFontRecord deobfuscates and optionally zlib-decompresses a KF8 FONT resource record.
func decodeFontRecord(buf []byte, maxOut int) ([]byte, error) {
	if maxOut <= 0 {
		maxOut = maxDecompressedRecordBytes
	}
	if len(buf) < 24 || string(buf[0:4]) != "FONT" {
		return nil, fmt.Errorf("%w: invalid FONT record", ErrInvalidMOBI)
	}
	flags := binary.BigEndian.Uint32(buf[8:12])
	dataStart := binary.BigEndian.Uint32(buf[12:16])
	keyLen := binary.BigEndian.Uint32(buf[16:20])
	keyStart := binary.BigEndian.Uint32(buf[20:24])
	if dataStart > uint32(len(buf)) {
		return nil, fmt.Errorf("%w: FONT dataStart %d exceeds record length %d", ErrInvalidMOBI, dataStart, len(buf))
	}

	raw := make([]byte, len(buf)-int(dataStart))
	copy(raw, buf[int(dataStart):])

	if flags&0x02 != 0 {
		if keyLen == 0 || uint64(keyStart)+uint64(keyLen) > uint64(len(buf)) {
			return nil, fmt.Errorf("%w: invalid FONT obfuscation key range (start %d, len %d)", ErrInvalidMOBI, keyStart, keyLen)
		}
		key := buf[int(keyStart) : int(keyStart)+int(keyLen)]
		obfLen := 1040
		if keyLen == 16 {
			obfLen = 1024
		}
		if obfLen > len(raw) {
			obfLen = len(raw)
		}
		for i := 0; i < obfLen; i++ {
			raw[i] ^= key[i%len(key)]
		}
	}

	if flags&0x01 != 0 {
		zr, err := zlib.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, fmt.Errorf("open FONT zlib stream: %w", err)
		}
		var out bytes.Buffer
		_, copyErr := limits.CopyCapped(&out, zr, "FONT record", int64(maxOut))
		closeErr := zr.Close()
		if copyErr != nil {
			return nil, copyErr
		}
		if closeErr != nil {
			return nil, fmt.Errorf("close FONT zlib stream: %w", closeErr)
		}
		return out.Bytes(), nil
	}

	if len(raw) > maxOut {
		return nil, limits.EntryTooLarge("FONT record", int64(maxOut))
	}
	return raw, nil
}
