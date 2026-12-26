package mobi

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"doc-html-translate/internal/epub"
	"doc-html-translate/internal/limits"
)

func putVarLen(val uint32) []byte {
	var tmp [4]byte
	n := 0
	v := val
	for {
		tmp[n] = byte(v & 0x7f)
		n++
		v >>= 7
		if v == 0 || n == 4 {
			break
		}
	}
	out := make([]byte, n)
	for i := 0; i < n; i++ {
		out[i] = tmp[n-1-i]
	}
	out[n-1] |= 0x80
	return out
}

func putVarLenEnd(val int) []byte {
	var tmp [4]byte
	n := 0
	v := val
	for {
		tmp[n] = byte(v & 0x7f)
		n++
		v >>= 7
		if v == 0 || n == 4 {
			break
		}
	}
	out := make([]byte, n)
	for i := 0; i < n; i++ {
		out[i] = tmp[n-1-i]
	}
	out[0] |= 0x80
	return out
}

type bitWriter struct {
	buf   []byte
	cur   byte
	count int
}

func (w *bitWriter) write(val uint32, bits int) {
	for i := bits - 1; i >= 0; i-- {
		w.cur = (w.cur << 1) | byte((val>>uint(i))&1)
		w.count++
		if w.count == 8 {
			w.buf = append(w.buf, w.cur)
			w.cur = 0
			w.count = 0
		}
	}
}

func (w *bitWriter) finish() []byte {
	if w.count > 0 {
		w.buf = append(w.buf, w.cur<<uint(8-w.count))
		w.cur = 0
		w.count = 0
	}
	return w.buf
}

func buildSyntheticPDB(name, magic string, records [][]byte) []byte {
	var buf bytes.Buffer
	var hdr [pdbHeaderSize]byte
	copy(hdr[0:32], name)
	copy(hdr[60:68], magic)
	binary.BigEndian.PutUint16(hdr[76:78], uint16(len(records)))
	buf.Write(hdr[:])

	offset := pdbHeaderSize + len(records)*pdbRecordEntrySize
	for i, rec := range records {
		var entry [pdbRecordEntrySize]byte
		binary.BigEndian.PutUint32(entry[0:4], uint32(offset))
		binary.BigEndian.PutUint32(entry[4:8], uint32(i))
		buf.Write(entry[:])
		offset += len(rec)
	}
	for _, rec := range records {
		buf.Write(rec)
	}
	return buf.Bytes()
}

type exthSpec struct {
	typ  uint32
	data []byte
}

func exthUint32(typ, val uint32) exthSpec {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], val)
	return exthSpec{typ: typ, data: b[:]}
}

func exthStr(typ uint32, s string) exthSpec {
	return exthSpec{typ: typ, data: []byte(s)}
}

type record0Opts struct {
	compression    uint16
	numTextRecords uint16
	recordSize     uint16
	encryption     uint16

	encoding       uint32
	uid            uint32
	version        uint32
	title          []byte
	localeRegion   uint8
	localeLanguage uint8
	resourceStart  uint32
	huffcdic       uint32
	numHuffcdic    uint32
	trailingFlags  uint32
	indx           uint32

	fdst    uint32
	numFdst uint32
	frag    uint32
	skel    uint32
	guide   uint32

	exth []exthSpec
}

func buildRecord0(o record0Opts) []byte {
	const mobiLen = 248 // 16 + 248 = 264 bytes covers KF8 guide at 260..264
	if o.recordSize == 0 {
		o.recordSize = 4096
	}
	if o.encoding == 0 {
		o.encoding = encodingUTF8
	}
	if o.resourceStart == 0 {
		o.resourceStart = noOffset
	}
	if o.huffcdic == 0 {
		o.huffcdic = noOffset
	}
	if o.indx == 0 {
		o.indx = noOffset
	}
	if o.fdst == 0 {
		o.fdst = noOffset
	}
	if o.frag == 0 {
		o.frag = noOffset
	}
	if o.skel == 0 {
		o.skel = noOffset
	}
	if o.guide == 0 {
		o.guide = noOffset
	}

	var exthBuf bytes.Buffer
	exthFlag := uint32(0)
	if len(o.exth) > 0 {
		exthFlag = exthFlagBit
		var body bytes.Buffer
		for _, item := range o.exth {
			var rh [8]byte
			binary.BigEndian.PutUint32(rh[0:4], item.typ)
			binary.BigEndian.PutUint32(rh[4:8], uint32(8+len(item.data)))
			body.Write(rh[:])
			body.Write(item.data)
		}
		var eh [12]byte
		copy(eh[0:4], "EXTH")
		binary.BigEndian.PutUint32(eh[4:8], uint32(12+body.Len()))
		binary.BigEndian.PutUint32(eh[8:12], uint32(len(o.exth)))
		exthBuf.Write(eh[:])
		exthBuf.Write(body.Bytes())
	}

	titleOffset := uint32(16 + mobiLen + exthBuf.Len())
	buf := make([]byte, int(titleOffset)+len(o.title))

	binary.BigEndian.PutUint16(buf[0:2], o.compression)
	binary.BigEndian.PutUint16(buf[8:10], o.numTextRecords)
	binary.BigEndian.PutUint16(buf[10:12], o.recordSize)
	binary.BigEndian.PutUint16(buf[12:14], o.encryption)

	copy(buf[16:20], "MOBI")
	binary.BigEndian.PutUint32(buf[20:24], mobiLen)
	binary.BigEndian.PutUint32(buf[24:28], 2)
	binary.BigEndian.PutUint32(buf[28:32], o.encoding)
	binary.BigEndian.PutUint32(buf[32:36], o.uid)
	binary.BigEndian.PutUint32(buf[36:40], o.version)
	binary.BigEndian.PutUint32(buf[84:88], titleOffset)
	binary.BigEndian.PutUint32(buf[88:92], uint32(len(o.title)))
	buf[94] = o.localeRegion
	buf[95] = o.localeLanguage
	binary.BigEndian.PutUint32(buf[108:112], o.resourceStart)
	binary.BigEndian.PutUint32(buf[112:116], o.huffcdic)
	binary.BigEndian.PutUint32(buf[116:120], o.numHuffcdic)
	binary.BigEndian.PutUint32(buf[128:132], exthFlag)
	binary.BigEndian.PutUint32(buf[240:244], o.trailingFlags)
	binary.BigEndian.PutUint32(buf[244:248], o.indx)

	if o.version >= 8 {
		binary.BigEndian.PutUint32(buf[192:196], o.fdst)
		binary.BigEndian.PutUint32(buf[196:200], o.numFdst)
		binary.BigEndian.PutUint32(buf[248:252], o.frag)
		binary.BigEndian.PutUint32(buf[252:256], o.skel)
		binary.BigEndian.PutUint32(buf[260:264], o.guide)
	}

	copy(buf[16+mobiLen:], exthBuf.Bytes())
	copy(buf[titleOffset:], o.title)
	return buf
}

func buildSyntheticHuffCDIC() ([]byte, []byte, []byte) {
	// 5-code prefix table:
	//   0b00  -> code 0 ("H")
	//   0b01  -> code 1 ("i")
	//   0b10  -> code 2 (compressed: "HiHi")
	//   0b110 -> code 4 ("!") via table2
	//   0b111 -> code 3 (" ") via table2
	var huff [24 + 256*4 + 32*8]byte
	copy(huff[0:4], "HUFF")
	const off1 = 24
	const off2 = off1 + 256*4
	binary.BigEndian.PutUint32(huff[8:12], off1)
	binary.BigEndian.PutUint32(huff[12:16], off2)
	for i := 0; i < 256; i++ {
		prefix := i >> 6
		var val uint32
		switch prefix {
		case 0:
			val = (0 << 8) | 0x80 | 2
		case 1:
			val = (2 << 8) | 0x80 | 2
		case 2:
			val = (4 << 8) | 0x80 | 2
		case 3:
			// Not found in table1: search table2 starting at code length 2.
			val = 2
		}
		binary.BigEndian.PutUint32(huff[off1+i*4:off1+(i+1)*4], val)
	}
	// table2[2] forces fallback to codeLength 3.
	binary.BigEndian.PutUint32(huff[off2+(2-1)*8:], 4)
	binary.BigEndian.PutUint32(huff[off2+(2-1)*8+4:], 0)
	// table2[3]: 0b110 (6) -> 10-6 = 4 ("!"), 0b111 (7) -> 10-7 = 3 (" ").
	binary.BigEndian.PutUint32(huff[off2+(3-1)*8:], 6)
	binary.BigEndian.PutUint32(huff[off2+(3-1)*8+4:], 10)

	var cw bitWriter
	cw.write(0b00, 2)
	cw.write(0b01, 2)
	cw.write(0b00, 2)
	cw.write(0b01, 2)
	compressed := cw.finish()

	buildCDIC := func(totalEntries uint32, codeLen uint32, entries []struct {
		raw  []byte
		done bool
	}) []byte {
		var body bytes.Buffer
		tableBytes := len(entries) * 2
		offsets := make([]uint16, len(entries))
		curOff := tableBytes
		var payload bytes.Buffer
		for i, e := range entries {
			offsets[i] = uint16(curOff)
			meta := uint16(len(e.raw))
			if e.done {
				meta |= 0x8000
			}
			var mb [2]byte
			binary.BigEndian.PutUint16(mb[:], meta)
			payload.Write(mb[:])
			payload.Write(e.raw)
			curOff += 2 + len(e.raw)
		}
		for _, off := range offsets {
			var ob [2]byte
			binary.BigEndian.PutUint16(ob[:], off)
			body.Write(ob[:])
		}
		body.Write(payload.Bytes())

		rec := make([]byte, 16+body.Len())
		copy(rec[0:4], "CDIC")
		binary.BigEndian.PutUint32(rec[4:8], 16)
		binary.BigEndian.PutUint32(rec[8:12], totalEntries)
		binary.BigEndian.PutUint32(rec[12:16], codeLen)
		copy(rec[16:], body.Bytes())
		return rec
	}

	cdic1 := buildCDIC(5, 2, []struct {
		raw  []byte
		done bool
	}{
		{raw: []byte("H"), done: true},
		{raw: []byte("i"), done: true},
		{raw: compressed, done: false},
		{raw: []byte(" "), done: true},
	})
	cdic2 := buildCDIC(5, 2, []struct {
		raw  []byte
		done bool
	}{
		{raw: []byte("!"), done: true},
	})
	return huff[:], cdic1, cdic2
}

func buildFontRecord(flags uint32, key []byte, payload []byte) []byte {
	raw := make([]byte, len(payload))
	copy(raw, payload)
	if flags&0x01 != 0 {
		var zbuf bytes.Buffer
		zw := zlib.NewWriter(&zbuf)
		_, _ = zw.Write(raw)
		_ = zw.Close()
		raw = zbuf.Bytes()
	}
	if flags&0x02 != 0 && len(key) > 0 {
		obfLen := 1040
		if len(key) == 16 {
			obfLen = 1024
		}
		if obfLen > len(raw) {
			obfLen = len(raw)
		}
		for i := 0; i < obfLen; i++ {
			raw[i] ^= key[i%len(key)]
		}
	}
	keyStart := uint32(24)
	dataStart := keyStart + uint32(len(key))
	rec := make([]byte, int(dataStart)+len(raw))
	copy(rec[0:4], "FONT")
	binary.BigEndian.PutUint32(rec[8:12], flags)
	binary.BigEndian.PutUint32(rec[12:16], dataStart)
	binary.BigEndian.PutUint32(rec[16:20], uint32(len(key)))
	binary.BigEndian.PutUint32(rec[20:24], keyStart)
	copy(rec[keyStart:], key)
	copy(rec[dataStart:], raw)
	return rec
}

func TestPDBParsingAndBounds(t *testing.T) {
	rec0 := buildRecord0(record0Opts{compression: compressionNone, numTextRecords: 1})
	rec1 := []byte("hello world")
	raw := buildSyntheticPDB("SampleBook", bookMobiMagic, [][]byte{rec0, rec1})

	if !isMOBIMagic(bytes.NewReader(raw), int64(len(raw))) {
		t.Fatal("expected isMOBIMagic to return true")
	}
	if isMOBIMagic(bytes.NewReader(raw[:10]), 10) {
		t.Fatal("expected isMOBIMagic to return false for short input")
	}

	tmp := filepath.Join(t.TempDir(), "sample.mobi")
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := openPDBPath(tmp)
	if err != nil {
		t.Fatalf("openPDBPath: %v", err)
	}
	defer func() { _ = p.Close() }()

	if p.header.Name != "SampleBook" {
		t.Fatalf("expected PDB name SampleBook, got %q", p.header.Name)
	}
	if p.numRecords() != 2 {
		t.Fatalf("expected 2 records, got %d", p.numRecords())
	}
	got, err := p.loadRecord(1)
	if err != nil {
		t.Fatalf("loadRecord(1): %v", err)
	}
	if string(got) != "hello world" {
		t.Fatalf("unexpected record 1 payload: %q", string(got))
	}
	magic, err := p.loadMagic(1)
	if err != nil {
		t.Fatalf("loadMagic(1): %v", err)
	}
	if magic != "hell" {
		t.Fatalf("expected magic hell, got %q", magic)
	}
	if _, err := p.loadRecord(2); err == nil {
		t.Fatal("expected error for out-of-range record index")
	}

	badMagic := buildSyntheticPDB("Bad", "TEXTREAD", [][]byte{rec1})
	if _, err := openPDB(bytes.NewReader(badMagic), int64(len(badMagic)), nil); !errors.Is(err, ErrInvalidMOBI) {
		t.Fatalf("expected ErrInvalidMOBI for bad magic, got %v", err)
	}

	if _, err := openPDB(bytes.NewReader(raw[:20]), 20, nil); !errors.Is(err, ErrInvalidMOBI) {
		t.Fatalf("expected ErrInvalidMOBI for truncated header, got %v", err)
	}

	// Out-of-bounds record offset (start before record table end).
	badOff := append([]byte(nil), raw...)
	binary.BigEndian.PutUint32(badOff[pdbHeaderSize:pdbHeaderSize+4], 10)
	if _, err := openPDB(bytes.NewReader(badOff), int64(len(badOff)), nil); !errors.Is(err, ErrInvalidMOBI) {
		t.Fatalf("expected ErrInvalidMOBI for invalid record offset, got %v", err)
	}
}

func TestLimitsGuards(t *testing.T) {
	// Total file size above MaxArchiveTotalBytes.
	var hdr [pdbHeaderSize]byte
	copy(hdr[60:68], bookMobiMagic)
	binary.BigEndian.PutUint16(hdr[76:78], 1)
	if _, err := openPDB(bytes.NewReader(hdr[:]), limits.MaxArchiveTotalBytes+1, nil); !errors.Is(err, limits.ErrTooLarge) {
		t.Fatalf("expected ErrTooLarge for huge file size, got %v", err)
	}

	// Record count above MaxArchiveEntries.
	binary.BigEndian.PutUint16(hdr[76:78], uint16(limits.MaxArchiveEntries+1))
	if _, err := openPDB(bytes.NewReader(hdr[:]), int64(len(hdr)), nil); !errors.Is(err, limits.ErrTooLarge) {
		t.Fatalf("expected ErrTooLarge for excessive record count, got %v", err)
	}

	// Single record exceeding recordCap.
	raw := buildSyntheticPDB("Cap", bookMobiMagic, [][]byte{[]byte("0123456789abcdef")})
	p, err := openPDB(bytes.NewReader(raw), int64(len(raw)), nil)
	if err != nil {
		t.Fatalf("openPDB: %v", err)
	}
	p.recordCap = 8
	if _, err := p.loadRecord(0); !errors.Is(err, limits.ErrTooLarge) {
		t.Fatalf("expected ErrTooLarge for oversized record, got %v", err)
	}

	// PalmDOC decompression cap.
	if _, err := decompressPalmDOC([]byte{0xc0 | 'A', 0xc0 | 'B'}, 3); !errors.Is(err, limits.ErrTooLarge) {
		t.Fatalf("expected ErrTooLarge from decompressPalmDOC, got %v", err)
	}

	// FONT zlib decompression cap.
	fontRec := buildFontRecord(0x01, nil, bytes.Repeat([]byte("F"), 64))
	if _, err := decodeFontRecord(fontRec, 16); !errors.Is(err, limits.ErrTooLarge) {
		t.Fatalf("expected ErrTooLarge from decodeFontRecord, got %v", err)
	}
}

func TestDRMProtectionRefusal(t *testing.T) {
	// Record 0 encrypted directly.
	encRec0 := buildRecord0(record0Opts{compression: compressionPalmDOC, encryption: 2})
	raw := buildSyntheticPDB("DRMBook", bookMobiMagic, [][]byte{encRec0, []byte("cipher")})
	if _, err := openContainer(bytes.NewReader(raw), int64(len(raw)), nil); !errors.Is(err, epub.ErrProtected) {
		t.Fatalf("expected epub.ErrProtected for encrypted MOBI, got %v", err)
	}

	// Combo MOBI/KF8 where record 0 is plain but KF8 boundary record is encrypted.
	mobiRec0 := buildRecord0(record0Opts{
		compression: compressionNone,
		version:     6,
		exth:        []exthSpec{exthUint32(121, 1)},
	})
	kf8Enc := buildRecord0(record0Opts{
		compression: compressionNone,
		version:     8,
		encryption:  1,
	})
	combo := buildSyntheticPDB("ComboDRM", bookMobiMagic, [][]byte{mobiRec0, kf8Enc})
	if _, err := openContainer(bytes.NewReader(combo), int64(len(combo)), nil); !errors.Is(err, epub.ErrProtected) {
		t.Fatalf("expected epub.ErrProtected for encrypted KF8 boundary, got %v", err)
	}
}

func TestPalmDOCAndTrailingEntries(t *testing.T) {
	// Literal 0, literal run of 3 bytes, ASCII, overlapping back-ref (dist=3, len=6), space+char.
	compressed := []byte{
		0x00,
		0x03, 'a', 'b', 'c',
		'!',
		0x80 | byte((4<<3)>>8), byte((4 << 3) | 3), // dist=4, len=6 -> copies "abc!ab"
		0xc0 | 'Z',
	}
	got, err := decompressPalmDOC(compressed, 64)
	if err != nil {
		t.Fatalf("decompressPalmDOC: %v", err)
	}
	want := append([]byte{0x00}, []byte("abc!abc!ab Z")...)
	if !bytes.Equal(got, want) {
		t.Fatalf("unexpected PalmDOC output: got %q, want %q", got, want)
	}

	if _, err := decompressPalmDOC([]byte{0x80, 0x08}, 64); !errors.Is(err, ErrInvalidMOBI) {
		t.Fatalf("expected ErrInvalidMOBI for invalid back-ref distance, got %v", err)
	}

	// Trailing entries: 2 varint entries (flag bits 1 and 2) + multibyte overlap (bit 0).
	// Wait: stripTrailingEntries strips varint entries first, then multibyte.
	payload := []byte("BOOKTEXT")
	overlap := []byte{0xaa, 0x01} // (0x01 & 3) + 1 = 2 bytes
	entry1 := append([]byte{0x11, 0x22}, putVarLenEnd(3)...)
	entry2 := append([]byte{0x33, 0x44, 0x55}, putVarLenEnd(4)...)
	full := append([]byte(nil), payload...)
	full = append(full, overlap...)
	full = append(full, entry1...)
	full = append(full, entry2...)

	trimmed := stripTrailingEntries(full, 0b111)
	if string(trimmed) != "BOOKTEXT" {
		t.Fatalf("expected BOOKTEXT after stripping trailing entries, got %q", string(trimmed))
	}

	// Oversized trailing varint must not panic.
	_ = stripTrailingEntries([]byte{0x01, 0x80 | 0x7f}, 0b010)
}

func TestHuffCDICDecompressionAndGuards(t *testing.T) {
	huff, cdic1, cdic2 := buildSyntheticHuffCDIC()
	records := [][]byte{nil, nil, huff, cdic1, cdic2}
	load := func(idx int) ([]byte, error) {
		if idx < 0 || idx >= len(records) {
			return nil, ErrInvalidMOBI
		}
		return records[idx], nil
	}

	dec, err := newHuffDecoder(2, 3, load, 64)
	if err != nil {
		t.Fatalf("newHuffDecoder: %v", err)
	}

	var bw bitWriter
	bw.write(0b00, 2)  // H
	bw.write(0b01, 2)  // i
	bw.write(0b111, 3) // " " (table2)
	bw.write(0b10, 2)  // "HiHi" (compressed CDIC entry)
	bw.write(0b110, 3) // "!" (table2)
	bw.write(0b00, 2)  // H
	bw.write(0b01, 2)  // i
	stream := bw.finish()

	out, err := dec.decompress(stream)
	if err != nil {
		t.Fatalf("dec.decompress: %v", err)
	}
	if string(out) != "Hi HiHi!Hi" {
		t.Fatalf("expected %q, got %q", "Hi HiHi!Hi", string(out))
	}
	if !dec.dict[2].decompressed {
		t.Fatal("expected compressed dictionary entry 2 to be cached")
	}

	// Output budget cap.
	capped, err := newHuffDecoder(2, 3, load, 4)
	if err != nil {
		t.Fatalf("newHuffDecoder capped: %v", err)
	}
	if _, err := capped.decompress(stream); !errors.Is(err, limits.ErrTooLarge) {
		t.Fatalf("expected ErrTooLarge from capped HUFF/CDIC, got %v", err)
	}

	// Self-referencing cycle guard.
	cyclic, err := newHuffDecoder(2, 3, load, 64)
	if err != nil {
		t.Fatalf("newHuffDecoder cyclic: %v", err)
	}
	var cycBits bitWriter
	cycBits.write(0b10, 2)
	cycBits.write(0b10, 2)
	cycBits.write(0b10, 2)
	cycBits.write(0b10, 2)
	cyclic.dict[2] = cdicEntry{data: cycBits.finish(), decompressed: false}
	if _, err := cyclic.decompress(cycBits.finish()); !errors.Is(err, ErrInvalidMOBI) {
		t.Fatalf("expected ErrInvalidMOBI on HUFF/CDIC cycle, got %v", err)
	}

	// Max recursion depth guard.
	deep, err := newHuffDecoder(2, 3, load, 64)
	if err != nil {
		t.Fatalf("newHuffDecoder deep: %v", err)
	}
	deep.maxDepth = 0
	if _, err := deep.decompress(stream); !errors.Is(err, ErrInvalidMOBI) {
		t.Fatalf("expected ErrInvalidMOBI on HUFF/CDIC depth limit, got %v", err)
	}
}

func TestHeadersMetadataComboAndResources(t *testing.T) {
	// Windows-1252 title fallback and locale table (en-GB).
	cpTitle := []byte{'C', 'a', 'f', 0xe9, ' ', '&', 'a', 'm', 'p', ';', ' ', 0x80}
	rec0 := buildRecord0(record0Opts{
		compression:    compressionNone,
		numTextRecords: 1,
		encoding:       encodingCP1252,
		uid:            42,
		version:        6,
		title:          cpTitle,
		localeLanguage: 9,
		localeRegion:   8, // 8 >> 2 == 2 -> en-GB
		resourceStart:  2,
		exth: []exthSpec{
			exthStr(100, "Jane &amp; John"),
			exthStr(101, "Acme &lt;Press&gt;"),
			exthStr(106, "2026-01-01"),
			exthUint32(202, 1), // thumbnail fallback
		},
	})
	fontData := buildFontRecord(0x01|0x02, bytes.Repeat([]byte{0x5a}, 16), []byte("FONTBYTES"))
	videoRec := append([]byte("VIDE00000000"), []byte("MP4DATA")...)
	thumbRec := []byte("THUMBIMG")
	raw := buildSyntheticPDB("CP1252", bookMobiMagic, [][]byte{
		rec0, []byte("text"), fontData, thumbRec, videoRec,
	})

	tmp := filepath.Join(t.TempDir(), "cp1252.mobi")
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := openContainerPath(tmp)
	if err != nil {
		t.Fatalf("openContainerPath CP1252: %v", err)
	}
	defer func() { _ = c.Close() }()

	if magic, err := c.loadMagic(2); err != nil || magic != "FONT" {
		t.Fatalf("expected FONT magic at record 2, got %q err=%v", magic, err)
	}
	if decoded := c.decode([]byte{'C', 'a', 'f', 0xe9}); decoded != "Café" {
		t.Fatalf("expected container decode Café, got %q", decoded)
	}

	meta := c.metadata()
	if meta.Identifier != "42" || meta.Title != "Café & €" {
		t.Fatalf("unexpected CP1252 metadata: %+v", meta)
	}
	if meta.Language != "en-GB" {
		t.Fatalf("expected locale language en-GB, got %q", meta.Language)
	}
	if len(meta.Authors) != 1 || meta.Authors[0] != "Jane & John" {
		t.Fatalf("unexpected authors: %+v", meta.Authors)
	}
	if meta.Publisher != "Acme <Press>" || meta.Date != "2026-01-01" {
		t.Fatalf("unexpected publisher/date: %+v", meta)
	}

	// Cover uses thumbnail offset 1.
	cover, hasCover, err := c.loadCover()
	if err != nil || !hasCover || string(cover) != "THUMBIMG" {
		t.Fatalf("unexpected cover result: %q, hasCover=%v, err=%v", cover, hasCover, err)
	}

	// FONT resource at index 0.
	gotFont, err := c.loadResource(0)
	if err != nil || string(gotFont) != "FONTBYTES" {
		t.Fatalf("unexpected FONT resource: %q, err=%v", gotFont, err)
	}

	// VIDE resource at index 2 skips 12-byte header.
	gotVideo, err := c.loadResource(2)
	if err != nil || string(gotVideo) != "MP4DATA" {
		t.Fatalf("unexpected VIDE resource: %q, err=%v", gotVideo, err)
	}

	// Combo MOBI6/KF8 with EXTH 121 boundary, EXTH 503 title, EXTH 524 language, EXTH 201 cover.
	mobi6 := buildRecord0(record0Opts{
		compression:    compressionNone,
		numTextRecords: 1,
		version:        6,
		resourceStart:  4,
		exth:           []exthSpec{exthUint32(121, 2)},
	})
	kf8 := buildRecord0(record0Opts{
		compression:    compressionPalmDOC,
		numTextRecords: 1,
		version:        8,
		encoding:       encodingUTF8,
		uid:            99,
		fdst:           10,
		numFdst:        2,
		frag:           11,
		skel:           12,
		guide:          13,
		exth: []exthSpec{
			exthStr(503, "KF8 &amp; Title&#39;s"),
			exthStr(524, "en_us"),
			exthUint32(201, 0),
			exthUint32(202, 1),
		},
	})
	kf8Text := []byte{0xc0 | 'O', 'K'}
	comboRaw := buildSyntheticPDB("Combo", bookMobiMagic, [][]byte{
		mobi6, []byte("m6"), kf8, kf8Text, []byte("COVERIMG"),
	})
	combo, err := openContainer(bytes.NewReader(comboRaw), int64(len(comboRaw)), nil)
	if err != nil {
		t.Fatalf("openContainer combo: %v", err)
	}
	if !combo.isKF8 || combo.start != 2 || combo.kf8 == nil || combo.kf8.FDST != 10 {
		t.Fatalf("expected combo to switch to KF8 at boundary 2, got isKF8=%v start=%d kf8=%+v", combo.isKF8, combo.start, combo.kf8)
	}
	cMeta := combo.metadata()
	if cMeta.Title != "KF8 & Title's" || cMeta.Language != "en-US" {
		t.Fatalf("unexpected combo metadata: %+v", cMeta)
	}
	if txt, err := combo.loadTextRecord(0); err != nil || string(txt) != " OK" {
		t.Fatalf("unexpected combo text record: %q, err=%v", txt, err)
	}
	if cov, ok, err := combo.loadCover(); err != nil || !ok || string(cov) != "COVERIMG" {
		t.Fatalf("expected EXTH 201 cover COVERIMG, got %q ok=%v err=%v", cov, ok, err)
	}

	// Non-DRM corrupt KF8 boundary falls back cleanly to MOBI6.
	badBoundary := buildRecord0(record0Opts{
		compression:    compressionNone,
		numTextRecords: 1,
		version:        6,
		exth:           []exthSpec{exthUint32(121, 2)},
	})
	fallbackRaw := buildSyntheticPDB("Fallback", bookMobiMagic, [][]byte{
		badBoundary, []byte("m6"), []byte("NOT_A_MOBI_HEADER"),
	})
	fb, err := openContainer(bytes.NewReader(fallbackRaw), int64(len(fallbackRaw)), nil)
	if err != nil {
		t.Fatalf("openContainer fallback: %v", err)
	}
	if fb.isKF8 || fb.start != 0 {
		t.Fatalf("expected fallback to MOBI6, got isKF8=%v start=%d", fb.isKF8, fb.start)
	}

	// Unsupported compression type.
	badComp := buildRecord0(record0Opts{compression: 99})
	badCompRaw := buildSyntheticPDB("BadComp", bookMobiMagic, [][]byte{badComp})
	if _, err := openContainer(bytes.NewReader(badCompRaw), int64(len(badCompRaw)), nil); !errors.Is(err, ErrInvalidMOBI) {
		t.Fatalf("expected ErrInvalidMOBI for unknown compression, got %v", err)
	}

	// Check Ukrainian locale mapping without EXTH 524.
	if got := resolveMobiLocale(34, 0); got != "uk" {
		t.Fatalf("expected uk locale, got %q", got)
	}
}

func TestINDXCNCXAndNCX(t *testing.T) {
	// Primary INDX header (56 bytes) + TAGX section.
	var primary bytes.Buffer
	var ph [56]byte
	copy(ph[0:4], "INDX")
	binary.BigEndian.PutUint32(ph[4:8], 56)
	binary.BigEndian.PutUint32(ph[24:28], 1) // 1 secondary INDX record
	binary.BigEndian.PutUint32(ph[28:32], encodingUTF8)
	binary.BigEndian.PutUint32(ph[52:56], 2) // 2 CNCX records
	primary.Write(ph[:])

	// 9 tag entries (8 tags + 1 end marker), 2 control bytes.
	tagRows := [][4]byte{
		{1, 1, 0x01, 0},  // offset
		{2, 1, 0x02, 0},  // size
		{3, 1, 0x04, 0},  // label CNCX index
		{4, 1, 0x08, 0},  // headingLevel
		{6, 2, 0x30, 0},  // pos [fid, off] (multi-bit mask)
		{0, 0, 0x00, 1},  // end control byte 0
		{21, 1, 0x01, 0}, // parent
		{22, 1, 0x02, 0}, // firstChild
		{23, 1, 0x04, 0}, // lastChild
	}
	var th [12]byte
	copy(th[0:4], "TAGX")
	binary.BigEndian.PutUint32(th[4:8], uint32(12+len(tagRows)*4))
	binary.BigEndian.PutUint32(th[8:12], 2)
	primary.Write(th[:])
	for _, row := range tagRows {
		primary.Write(row[:])
	}

	// CNCX record 0: "Chapter 1" at 0, "Appendix" at 10.
	var cncx0 bytes.Buffer
	cncx0.Write(putVarLen(uint32(len("Chapter 1"))))
	cncx0.WriteString("Chapter 1")
	appOff := uint32(cncx0.Len())
	cncx0.Write(putVarLen(uint32(len("Appendix"))))
	cncx0.WriteString("Appendix")

	// CNCX record 1: "Section 1.1" at 0 -> key 0x10000.
	var cncx1 bytes.Buffer
	cncx1.Write(putVarLen(uint32(len("Section 1.1"))))
	cncx1.WriteString("Section 1.1")

	buildEntry := func(name string, c0, c1 byte, vals ...byte) []byte {
		var b bytes.Buffer
		b.WriteByte(byte(len(name)))
		b.WriteString(name)
		b.WriteByte(c0)
		b.WriteByte(c1)
		b.Write(vals)
		return b.Bytes()
	}

	// Entry 0: pos uses valueBytes mode (c0 bits 4..5 == 0x30).
	posBytes := append(putVarLen(1), putVarLen(20)...)
	e0Vals := bytes.Join([][]byte{
		putVarLen(uint32(len(posBytes))),
		putVarLen(100), // offset
		putVarLen(50),  // size
		putVarLen(0),   // label offset in CNCX0
		putVarLen(0),   // headingLevel = 0
		posBytes,       // pos [1, 20]
		putVarLen(1),   // firstChild = 1
		putVarLen(1),   // lastChild = 1
	}, nil)
	e0 := buildEntry("e0", 0x01|0x02|0x04|0x08|0x30, 0x02|0x04, e0Vals...)

	// Entry 1: child of 0, label from CNCX1 (0x10000), pos uses count=1 mode (0x10).
	e1Vals := bytes.Join([][]byte{
		putVarLen(120),     // offset
		putVarLen(30),      // size
		putVarLen(0x10000), // label from CNCX1
		putVarLen(1),       // headingLevel = 1
		putVarLen(2),       // fid
		putVarLen(5),       // off
		putVarLen(0),       // parent = 0
	}, nil)
	e1 := buildEntry("e1", 0x01|0x02|0x04|0x08|0x10, 0x01, e1Vals...)

	// Entry 2: second root.
	e2Vals := bytes.Join([][]byte{
		putVarLen(200),
		putVarLen(40),
		putVarLen(appOff),
		putVarLen(0),
		putVarLen(3),
		putVarLen(0),
	}, nil)
	e2 := buildEntry("e2", 0x01|0x02|0x04|0x08|0x10, 0x00, e2Vals...)

	entries := [][]byte{e0, e1, e2}
	var sec bytes.Buffer
	var sh [28]byte
	copy(sh[0:4], "INDX")
	binary.BigEndian.PutUint32(sh[4:8], 28)
	binary.BigEndian.PutUint32(sh[24:28], uint32(len(entries)))
	sec.Write(sh[:])

	offs := make([]uint16, len(entries))
	for i, e := range entries {
		offs[i] = uint16(sec.Len())
		sec.Write(e)
	}
	idxtOff := uint32(sec.Len())
	sec.WriteString("IDXT")
	for _, off := range offs {
		var ob [2]byte
		binary.BigEndian.PutUint16(ob[:], off)
		sec.Write(ob[:])
	}
	secBytes := sec.Bytes()
	binary.BigEndian.PutUint32(secBytes[20:24], idxtOff)

	recs := [][]byte{primary.Bytes(), secBytes, cncx0.Bytes(), cncx1.Bytes()}
	load := func(idx int) ([]byte, error) {
		return recs[idx], nil
	}

	items, err := parseNCX(0, load, nil)
	if err != nil {
		t.Fatalf("parseNCX: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 root NCX items, got %d", len(items))
	}
	if items[0].Label != "Chapter 1" || items[0].Offset != 100 || items[0].Size != 50 {
		t.Fatalf("unexpected root 0: %+v", items[0])
	}
	if len(items[0].Pos) != 2 || items[0].Pos[0] != 1 || items[0].Pos[1] != 20 {
		t.Fatalf("unexpected root 0 pos: %+v", items[0].Pos)
	}
	if len(items[0].Children) != 1 || items[0].Children[0].Label != "Section 1.1" {
		t.Fatalf("unexpected root 0 children: %+v", items[0].Children)
	}
	if items[0].Children[0].Pos[0] != 2 || items[0].Children[0].Pos[1] != 5 {
		t.Fatalf("unexpected child pos: %+v", items[0].Children[0].Pos)
	}
	if items[1].Label != "Appendix" || items[1].Offset != 200 {
		t.Fatalf("unexpected root 1: %+v", items[1])
	}

	// Verify openContainer.parseNCX wiring.
	rec0 := buildRecord0(record0Opts{compression: compressionNone, indx: 1})
	all := append([][]byte{rec0}, recs...)
	raw := buildSyntheticPDB("NCXBook", bookMobiMagic, all)
	c, err := openContainer(bytes.NewReader(raw), int64(len(raw)), nil)
	if err != nil {
		t.Fatalf("openContainer NCX: %v", err)
	}
	gotNCX, err := c.parseNCX()
	if err != nil || len(gotNCX) != 2 {
		t.Fatalf("container parseNCX: len=%d err=%v", len(gotNCX), err)
	}

	// Cyclic Parent/FirstChild references must terminate cleanly.
	cycEntry0 := buildEntry("c0", 0x01|0x02|0x04|0x08, 0x01|0x02,
		bytes.Join([][]byte{
			putVarLen(0), putVarLen(1), putVarLen(0), putVarLen(0),
			putVarLen(1), putVarLen(1),
		}, nil)...)
	cycEntry1 := buildEntry("c1", 0x01|0x02|0x04|0x08, 0x01|0x02,
		bytes.Join([][]byte{
			putVarLen(1), putVarLen(1), putVarLen(0), putVarLen(1),
			putVarLen(0), putVarLen(0),
		}, nil)...)
	var cycSec bytes.Buffer
	var csh [28]byte
	copy(csh[0:4], "INDX")
	binary.BigEndian.PutUint32(csh[4:8], 28)
	binary.BigEndian.PutUint32(csh[24:28], 2)
	cycSec.Write(csh[:])
	cOff0 := uint16(cycSec.Len())
	cycSec.Write(cycEntry0)
	cOff1 := uint16(cycSec.Len())
	cycSec.Write(cycEntry1)
	cIdxt := uint32(cycSec.Len())
	cycSec.WriteString("IDXT")
	var ob [2]byte
	binary.BigEndian.PutUint16(ob[:], cOff0)
	cycSec.Write(ob[:])
	binary.BigEndian.PutUint16(ob[:], cOff1)
	cycSec.Write(ob[:])
	cycSecBytes := cycSec.Bytes()
	binary.BigEndian.PutUint32(cycSecBytes[20:24], cIdxt)
	cycRecs := [][]byte{primary.Bytes(), cycSecBytes, cncx0.Bytes(), cncx1.Bytes()}
	cycNCX, err := parseNCX(0, func(idx int) ([]byte, error) { return cycRecs[idx], nil }, nil)
	if err != nil || len(cycNCX) != 1 || len(cycNCX[0].Children) != 1 || len(cycNCX[0].Children[0].Children) != 0 {
		t.Fatalf("unexpected cyclic parseNCX result: %+v err=%v", cycNCX, err)
	}
}

func TestFontDeobfuscationAndZlib(t *testing.T) {
	// 16-byte key (1024-byte XOR) + zlib.
	plain1 := bytes.Repeat([]byte("ABCDEFGH"), 140) // 1120 bytes > 1024
	key16 := []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	rec1 := buildFontRecord(0x01|0x02, key16, plain1)
	out1, err := decodeFontRecord(rec1, 4096)
	if err != nil || !bytes.Equal(out1, plain1) {
		t.Fatalf("16-byte FONT decode failed: err=%v len=%d want=%d", err, len(out1), len(plain1))
	}

	// 20-byte key (1040-byte XOR) without zlib.
	plain2 := bytes.Repeat([]byte("0123456789"), 120) // 1200 bytes > 1040
	key20 := bytes.Repeat([]byte{0x33, 0x77}, 10)
	rec2 := buildFontRecord(0x02, key20, plain2)
	out2, err := decodeFontRecord(rec2, 4096)
	if err != nil || !bytes.Equal(out2, plain2) {
		t.Fatalf("20-byte FONT decode failed: err=%v len=%d want=%d", err, len(out2), len(plain2))
	}

	// Corrupt zlib payload returns an error.
	badZlib := make([]byte, 28)
	copy(badZlib[0:4], "FONT")
	binary.BigEndian.PutUint32(badZlib[8:12], 0x01)
	binary.BigEndian.PutUint32(badZlib[12:16], 24)
	copy(badZlib[24:], []byte{0x00, 0x01, 0x02, 0x03})
	if _, err := decodeFontRecord(badZlib, 4096); err == nil {
		t.Fatal("expected error for corrupt FONT zlib data")
	}
}
