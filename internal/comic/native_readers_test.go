package comic

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"unicode/utf16"

	"doc-html-translate/internal/epub"
	"doc-html-translate/internal/limits"
	"doc-html-translate/internal/logging"
)

func disable7Zip(t *testing.T) {
	t.Helper()
	origFind, origOpen := find7ZipFn, openSevenZipFn
	find7ZipFn = func() string { return "" }
	openSevenZipFn = func(context.Context, string, string, string) (*archive, error) {
		t.Fatal("7-Zip fallback must not be invoked")
		return nil, errors.New("unexpected 7-Zip fallback")
	}
	t.Cleanup(func() {
		find7ZipFn = origFind
		openSevenZipFn = origOpen
	})
}

func encode7zUint64(b *bytes.Buffer, v uint64) {
	if v < 0x80 {
		b.WriteByte(byte(v))
		return
	}
	var raw [8]byte
	binary.LittleEndian.PutUint64(raw[:], v)
	n := 8
	for n > 1 && raw[n-1] == 0 {
		n--
	}
	mask := byte(0x80)
	first := byte(0)
	for i := 1; i < n; i++ {
		first |= mask
		mask >>= 1
	}
	if n < 8 && raw[n-1] < mask {
		b.WriteByte(first | raw[n-1])
		b.Write(raw[:n-1])
		return
	}
	// Fall back to full 8-byte encoding (prefix 0xFF).
	b.WriteByte(0xFF)
	b.Write(raw[:])
}

func encodeUTF16LENames(names []string) []byte {
	var b bytes.Buffer
	for _, name := range names {
		for _, u := range utf16.Encode([]rune(name)) {
			var le [2]byte
			binary.LittleEndian.PutUint16(le[:], u)
			b.Write(le[:])
		}
		b.Write([]byte{0, 0})
	}
	return b.Bytes()
}

type cb7Spec struct {
	name      string
	data      []byte
	claimSize uint64 // when non-zero, overrides UncompressedSize in header
	attr      uint32
}

func write7zContainer(t *testing.T, filename string, packed, header []byte) string {
	t.Helper()
	var start [20]byte
	binary.LittleEndian.PutUint64(start[0:8], uint64(len(packed)))
	binary.LittleEndian.PutUint64(start[8:16], uint64(len(header)))
	binary.LittleEndian.PutUint32(start[16:20], crc32.ChecksumIEEE(header))

	var sig [12]byte
	copy(sig[0:6], []byte{'7', 'z', 0xbc, 0xaf, 0x27, 0x1c})
	sig[6] = 0x00 // major
	sig[7] = 0x04 // minor
	binary.LittleEndian.PutUint32(sig[8:12], crc32.ChecksumIEEE(start[:]))

	var full bytes.Buffer
	full.Write(sig[:])
	full.Write(start[:])
	full.Write(packed)
	full.Write(header)

	p := filepath.Join(t.TempDir(), filename)
	if err := os.WriteFile(p, full.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// makeStoredCB7 writes a valid uncompressed (Copy coder 0x00) 7z archive in pure Go.
func makeStoredCB7(t *testing.T, filename string, specs []cb7Spec) string {
	t.Helper()
	var packed bytes.Buffer
	var totalUnpack uint64
	sizes := make([]uint64, len(specs))
	names := make([]string, len(specs))
	hasAttr := false
	for i, s := range specs {
		names[i] = s.name
		packed.Write(s.data)
		sz := uint64(len(s.data))
		if s.claimSize > 0 {
			sz = s.claimSize
		}
		sizes[i] = sz
		totalUnpack += sz
		if s.attr != 0 {
			hasAttr = true
		}
	}

	var h bytes.Buffer
	h.WriteByte(0x01) // idHeader
	h.WriteByte(0x04) // idMainStreamsInfo

	// PackInfo
	h.WriteByte(0x06) // idPackInfo
	encode7zUint64(&h, 0)
	encode7zUint64(&h, 1)
	h.WriteByte(0x09) // idSize
	encode7zUint64(&h, uint64(packed.Len()))
	h.WriteByte(0x00) // idEnd

	// UnpackInfo
	h.WriteByte(0x07) // idUnpackInfo
	h.WriteByte(0x0b) // idFolder
	encode7zUint64(&h, 1)
	h.WriteByte(0x00) // external = 0
	encode7zUint64(&h, 1)
	h.WriteByte(0x01) // coder flags: idSize=1, simple, no attrs
	h.WriteByte(0x00) // Copy coder
	h.WriteByte(0x0c) // idCodersUnpackSize
	encode7zUint64(&h, totalUnpack)
	h.WriteByte(0x00) // idEnd

	// SubStreamsInfo
	h.WriteByte(0x08) // idSubStreamsInfo
	h.WriteByte(0x0d) // idNumUnpackStream
	encode7zUint64(&h, uint64(len(specs)))
	if len(specs) > 1 {
		h.WriteByte(0x09) // idSize
		for i := range len(specs) - 1 {
			encode7zUint64(&h, sizes[i])
		}
	}
	h.WriteByte(0x00) // idEnd
	h.WriteByte(0x00) // idEnd MainStreamsInfo

	// FilesInfo
	h.WriteByte(0x05) // idFilesInfo
	encode7zUint64(&h, uint64(len(specs)))

	nameBytes := encodeUTF16LENames(names)
	h.WriteByte(0x11) // idName
	encode7zUint64(&h, uint64(1+len(nameBytes)))
	h.WriteByte(0x00) // external = 0
	h.Write(nameBytes)

	if hasAttr {
		h.WriteByte(0x15) // idWinAttributes
		encode7zUint64(&h, uint64(2+4*len(specs)))
		h.WriteByte(0x01) // allAreDefined = 1
		h.WriteByte(0x00) // external = 0
		for _, s := range specs {
			var ab [4]byte
			binary.LittleEndian.PutUint32(ab[:], s.attr)
			h.Write(ab[:])
		}
	}

	h.WriteByte(0x00) // idEnd FilesInfo
	h.WriteByte(0x00) // idEnd Header

	return write7zContainer(t, filename, packed.Bytes(), h.Bytes())
}

// makeEncryptedHeaderCB7 builds a 7z archive whose header is marked encoded
// with AES-256-CBC (0x06, 0xf1, 0x07, 0x01), matching bodgit/sevenzip's
// Encrypted ReadError detection.
func makeEncryptedHeaderCB7(t *testing.T, filename string) string {
	t.Helper()
	packed := make([]byte, 16)
	var h bytes.Buffer
	h.WriteByte(0x17) // idEncodedHeader

	// PackInfo
	h.WriteByte(0x06)
	encode7zUint64(&h, 0)
	encode7zUint64(&h, 1)
	h.WriteByte(0x09)
	encode7zUint64(&h, uint64(len(packed)))
	h.WriteByte(0x00)

	// UnpackInfo with AES-256-CBC coder
	h.WriteByte(0x07)
	h.WriteByte(0x0b)
	encode7zUint64(&h, 1)
	h.WriteByte(0x00)
	encode7zUint64(&h, 1)
	h.WriteByte(0x24) // has attributes (0x20) + id length 4
	h.Write([]byte{0x06, 0xf1, 0x07, 0x01})
	props := []byte{0x40, 0x00, 0x01} // ivFlag set -> ivLen = 1, saltLen = 0
	encode7zUint64(&h, uint64(len(props)))
	h.Write(props)
	h.WriteByte(0x0c)
	encode7zUint64(&h, 16)
	h.WriteByte(0x00)
	h.WriteByte(0x00) // idEnd EncodedHeader

	return write7zContainer(t, filename, packed, h.Bytes())
}

type rarSpec struct {
	name      string
	data      []byte
	flags     uint16
	hostOS    byte
	attr      uint32
	claimSize uint32
}

// makeStoredCBR writes a valid RAR4 stored (method 0x30) archive in pure Go.
func makeStoredCBR(t *testing.T, filename string, mainFlags uint16, specs []rarSpec) string {
	t.Helper()
	var buf bytes.Buffer
	buf.Write([]byte{0x52, 0x61, 0x72, 0x21, 0x1A, 0x07, 0x00})

	mainHdr := make([]byte, 13)
	mainHdr[2] = 0x73 // MAIN_HEAD
	binary.LittleEndian.PutUint16(mainHdr[3:5], mainFlags)
	binary.LittleEndian.PutUint16(mainHdr[5:7], 13)
	binary.LittleEndian.PutUint16(mainHdr[0:2], uint16(crc32.ChecksumIEEE(mainHdr[2:])))
	buf.Write(mainHdr)

	if mainFlags&0x0080 == 0 {
		for _, s := range specs {
			nameBytes := []byte(s.name)
			headSize := 32 + len(nameBytes)
			hdr := make([]byte, headSize)
			hdr[2] = 0x74 // FILE_HEAD
			binary.LittleEndian.PutUint16(hdr[3:5], 0x8000|s.flags)
			binary.LittleEndian.PutUint16(hdr[5:7], uint16(headSize))
			binary.LittleEndian.PutUint32(hdr[7:11], uint32(len(s.data)))
			unpSize := uint32(len(s.data))
			if s.claimSize > 0 {
				unpSize = s.claimSize
			}
			binary.LittleEndian.PutUint32(hdr[11:15], unpSize)
			hostOS := s.hostOS
			if hostOS == 0 {
				hostOS = 2 // Win32
			}
			hdr[15] = hostOS
			binary.LittleEndian.PutUint32(hdr[16:20], crc32.ChecksumIEEE(s.data))
			hdr[24] = 20   // UNP_VER = 2.0
			hdr[25] = 0x30 // METHOD = store
			binary.LittleEndian.PutUint16(hdr[26:28], uint16(len(nameBytes)))
			attr := s.attr
			if attr == 0 {
				attr = 0x20
			}
			binary.LittleEndian.PutUint32(hdr[28:32], attr)
			copy(hdr[32:], nameBytes)
			binary.LittleEndian.PutUint16(hdr[0:2], uint16(crc32.ChecksumIEEE(hdr[2:])))
			buf.Write(hdr)
			buf.Write(s.data)
		}
	}

	endHdr := make([]byte, 7)
	endHdr[2] = 0x7B // ENDARC_HEAD
	binary.LittleEndian.PutUint16(endHdr[3:5], 0x4000)
	binary.LittleEndian.PutUint16(endHdr[5:7], 7)
	binary.LittleEndian.PutUint16(endHdr[0:2], uint16(crc32.ChecksumIEEE(endHdr[2:])))
	buf.Write(endHdr)

	p := filepath.Join(t.TempDir(), filename)
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestExtractCB7BuiltInWithout7Zip(t *testing.T) {
	disable7Zip(t)
	one := makeValidJPEG([]byte("ONE"))
	two := makeValidJPEG([]byte("TWO"))
	ten := makeValidJPEG([]byte("TEN"))

	path := makeStoredCB7(t, "book.cb7", []cb7Spec{
		{name: "page10.jpg", data: ten},
		{name: "page2.jpg", data: two},
		{name: "page1.jpg", data: one},
		{name: "ComicInfo.xml", data: []byte("<meta/>")},
		{name: "Thumbs.db", data: []byte("junk")},
		{name: "__MACOSX/x.jpg", data: []byte("res")},
		{name: ".DS_Store", data: []byte("mac")},
		{name: "link.jpg", data: []byte("target"), attr: (0xA1FF << 16)},
	})

	out := t.TempDir()
	book, err := Extract(context.Background(), path, out)
	if err != nil {
		t.Fatalf("Extract CB7: %v", err)
	}
	if len(book.Spine) != 3 {
		t.Fatalf("pages = %d, want 3", len(book.Spine))
	}
	for name, want := range map[string][]byte{
		"page_001.jpg": one,
		"page_002.jpg": two,
		"page_003.jpg": ten,
	} {
		got, rerr := os.ReadFile(filepath.Join(out, name))
		if rerr != nil || !bytes.Equal(got, want) {
			t.Errorf("%s = %q (err=%v), want %q", name, got, rerr, want)
		}
	}
	htmlBytes, err := os.ReadFile(filepath.Join(out, "page_001.html"))
	if err != nil || !bytes.Contains(htmlBytes, []byte(`src="page_001.jpg"`)) {
		t.Errorf("page_001.html missing src reference (err=%v)", err)
	}
}

func TestExtractCBRBuiltInWithout7Zip(t *testing.T) {
	disable7Zip(t)
	one := makeValidJPEG([]byte("ONE"))
	two := makeValidJPEG([]byte("TWO"))
	ten := makeValidJPEG([]byte("TEN"))

	path := makeStoredCBR(t, "book.cbr", 0, []rarSpec{
		{name: "page10.jpg", data: ten},
		{name: "page2.jpg", data: two},
		{name: "page1.jpg", data: one},
		{name: "ComicInfo.xml", data: []byte("<meta/>")},
		{name: "Thumbs.db", data: []byte("junk")},
		{name: "__MACOSX/x.jpg", data: []byte("res")},
		{name: ".DS_Store", data: []byte("mac")},
		{name: "link.jpg", data: []byte("target"), hostOS: 3, attr: 0xA1FF},
	})

	out := t.TempDir()
	book, err := Extract(context.Background(), path, out)
	if err != nil {
		t.Fatalf("Extract CBR: %v", err)
	}
	if len(book.Spine) != 3 {
		t.Fatalf("pages = %d, want 3", len(book.Spine))
	}
	for name, want := range map[string][]byte{
		"page_001.jpg": one,
		"page_002.jpg": two,
		"page_003.jpg": ten,
	} {
		got, rerr := os.ReadFile(filepath.Join(out, name))
		if rerr != nil || !bytes.Equal(got, want) {
			t.Errorf("%s = %q (err=%v), want %q", name, got, rerr, want)
		}
	}
}

func TestExtractRenamedRARAnd7zAsCBZWithout7Zip(t *testing.T) {
	disable7Zip(t)
	one := makeValidJPEG([]byte("ONE"))

	rarPath := makeStoredCBR(t, "renamed-rar.cbz", 0, []rarSpec{{name: "page1.jpg", data: one}})
	book, err := Extract(context.Background(), rarPath, t.TempDir())
	if err != nil || len(book.Spine) != 1 {
		t.Fatalf("renamed RAR as .cbz: book=%v err=%v", book, err)
	}

	cb7Path := makeStoredCB7(t, "renamed-7z.cbz", []cb7Spec{{name: "page1.jpg", data: one}})
	book, err = Extract(context.Background(), cb7Path, t.TempDir())
	if err != nil || len(book.Spine) != 1 {
		t.Fatalf("renamed 7z as .cbz: book=%v err=%v", book, err)
	}
}

func TestEncryptedCBRAndCB7RefusedWithout7ZipFallback(t *testing.T) {
	origFind, origOpen := find7ZipFn, openSevenZipFn
	find7ZipFn = func() string { return `C:\fake\7z.exe` }
	openSevenZipFn = func(context.Context, string, string, string) (*archive, error) {
		t.Fatal("7-Zip fallback must never run for encrypted archives")
		return nil, errors.New("unexpected fallback")
	}
	t.Cleanup(func() {
		find7ZipFn = origFind
		openSevenZipFn = origOpen
	})

	cases := map[string]string{
		"rar encrypted header": makeStoredCBR(t, "enc-hdr.cbr", 0x0080, nil),
		"rar encrypted entry":  makeStoredCBR(t, "enc-file.cbr", 0, []rarSpec{{name: "page1.jpg", data: makeValidJPEG([]byte("X")), flags: 0x0004}}),
		"7z encrypted header":  makeEncryptedHeaderCB7(t, "enc-hdr.cb7"),
	}
	for name, path := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Extract(context.Background(), path, t.TempDir())
			if !errors.Is(err, epub.ErrProtected) {
				t.Fatalf("Extract = %v, want epub.ErrProtected", err)
			}
		})
	}
}

func TestBuiltInBombRefusedWithout7ZipFallback(t *testing.T) {
	origFind, origOpen := find7ZipFn, openSevenZipFn
	find7ZipFn = func() string { return `C:\fake\7z.exe` }
	openSevenZipFn = func(context.Context, string, string, string) (*archive, error) {
		t.Fatal("7-Zip fallback must never run for budget-refused archives")
		return nil, errors.New("unexpected fallback")
	}
	t.Cleanup(func() {
		find7ZipFn = origFind
		openSevenZipFn = origOpen
	})

	// Total size bomb: 50 pages claiming 90 MB each (> 4 GB total).
	cb7Specs := make([]cb7Spec, 50)
	rarSpecs := make([]rarSpec, 50)
	for i := range 50 {
		name := fmt.Sprintf("page%02d.jpg", i)
		cb7Specs[i] = cb7Spec{name: name, data: []byte{1}, claimSize: 90 << 20}
		rarSpecs[i] = rarSpec{name: name, data: []byte{1}, claimSize: 90 << 20}
	}
	if _, err := Extract(context.Background(), makeStoredCB7(t, "bomb.cb7", cb7Specs), t.TempDir()); !errors.Is(err, limits.ErrTooLarge) {
		t.Fatalf("CB7 total bomb = %v, want ErrTooLarge", err)
	}
	if _, err := Extract(context.Background(), makeStoredCBR(t, "bomb.cbr", 0, rarSpecs), t.TempDir()); !errors.Is(err, limits.ErrTooLarge) {
		t.Fatalf("CBR total bomb = %v, want ErrTooLarge", err)
	}

	// Entry count bomb: MaxArchiveEntries + 1 entries.
	manyRAR := make([]rarSpec, limits.MaxArchiveEntries+1)
	for i := range manyRAR {
		manyRAR[i] = rarSpec{name: fmt.Sprintf("p%d.jpg", i), data: []byte{1}}
	}
	if _, err := Extract(context.Background(), makeStoredCBR(t, "many.cbr", 0, manyRAR), t.TempDir()); !errors.Is(err, limits.ErrTooLarge) {
		t.Fatalf("CBR entry bomb = %v, want ErrTooLarge", err)
	}
}

func TestMalformedCB7AndCBRDoNotPanicOrClaim7Zip(t *testing.T) {
	disable7Zip(t)
	for name, data := range map[string][]byte{
		"bad.cb7": []byte("7z\xbc\xaf\x27\x1c\x00\x04garbage"),
		"bad.cbr": []byte("Rar!\x1a\x07\x00\xff\xff\xff"),
	} {
		path := writeFile(t, name, data)
		_, err := Extract(context.Background(), path, t.TempDir())
		if err == nil {
			t.Fatalf("%s: expected error for malformed archive", name)
		}
		if strings.Contains(err.Error(), "7-Zip not found") {
			t.Errorf("%s: error unexpectedly demanded 7-Zip: %v", name, err)
		}
	}
}

func TestSevenZipFallbackUsedOnNonProtectedFailure(t *testing.T) {
	origFind, origOpen := find7ZipFn, openSevenZipFn
	find7ZipFn = func() string { return `C:\fake\7z.exe` }
	t.Cleanup(func() {
		find7ZipFn = origFind
		openSevenZipFn = origOpen
	})

	path := writeFile(t, "fallback.cb7", []byte("7z\xbc\xaf\x27\x1c\x00\x04bad"))
	out := t.TempDir()
	keepFile := filepath.Join(out, "keep.txt")
	if err := os.WriteFile(keepFile, []byte("preexisting"), 0o644); err != nil {
		t.Fatal(err)
	}

	var logBuf bytes.Buffer
	logging.StartRunLog(&logBuf)
	defer logging.StopRunLog()

	called := 0
	pageData := makeValidJPEG([]byte("FALLBACK"))
	openSevenZipFn = func(_ context.Context, _ string, _ string, kind string) (*archive, error) {
		called++
		if kind != container7z {
			t.Errorf("fallback kind = %q, want %q", kind, container7z)
		}
		return &archive{
			count: 1,
			entries: []entry{{
				name: "page1.jpg",
				size: int64(len(pageData)),
				open: func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(pageData)), nil },
			}},
			close: func() {},
		}, nil
	}

	book, err := Extract(context.Background(), path, out)
	if err != nil {
		t.Fatalf("Extract fallback: %v", err)
	}
	if called != 1 || len(book.Spine) != 1 {
		t.Fatalf("called=%d pages=%d, want called=1 pages=1", called, len(book.Spine))
	}
	if !strings.Contains(logBuf.String(), "falling back to 7-Zip") {
		t.Errorf("expected fallback warning in log, got:\n%s", logBuf.String())
	}
	if _, err := os.Stat(keepFile); err != nil {
		t.Errorf("pre-existing file was removed: %v", err)
	}

	// Verify combined error when both native reader and 7-Zip fallback fail.
	openSevenZipFn = func(context.Context, string, string, string) (*archive, error) {
		return nil, errors.New("simulated 7z failure")
	}
	_, err = Extract(context.Background(), path, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "built-in 7z reader failed") || !strings.Contains(err.Error(), "simulated 7z failure") {
		t.Fatalf("combined fallback error = %v", err)
	}
}

func TestExtractRealCorpusCB7AndCBRWithout7Zip(t *testing.T) {
	disable7Zip(t)

	cb7Path := filepath.Join("..", "..", "test_doc", "cb7-tiny_Nyoka-the-Jungle-Girl-071.cb7")
	if _, err := os.Stat(cb7Path); err == nil {
		t.Run("cb7-nyoka", func(t *testing.T) {
			out := t.TempDir()
			book, err := Extract(context.Background(), cb7Path, out)
			if err != nil {
				t.Fatalf("Extract cb7 without 7-Zip: %v", err)
			}
			if len(book.Spine) == 0 {
				t.Fatal("cb7 extracted 0 pages")
			}
		})
	} else {
		t.Logf("skipping cb7 corpus check: %v", err)
	}

	cbrPath := filepath.Join("..", "..", "test_doc", "cbr-mid_Plastic-Man-v1-017.cbr")
	if _, err := os.Stat(cbrPath); err == nil {
		t.Run("cbr-plastic-man", func(t *testing.T) {
			arc, err := openCBR(context.Background(), cbrPath)
			if err != nil {
				t.Fatalf("openCBR without 7-Zip: %v", err)
			}
			defer arc.close()
			pages, err := selectPages(arc)
			if err != nil || len(pages) == 0 {
				t.Fatalf("selectPages cbr: count=%d err=%v", len(pages), err)
			}
			if arc.fetch != nil {
				pages, err = arc.fetch(pages[:min(3, len(pages))])
				if err != nil || len(pages) == 0 {
					t.Fatalf("fetch solid cbr: count=%d err=%v", len(pages), err)
				}
			} else {
				pages = pages[:min(3, len(pages))]
			}
			sort.SliceStable(pages, func(i, j int) bool { return naturalLess(pages[i].name, pages[j].name) })
			out := t.TempDir()
			for i, pg := range pages {
				if err := writePage(filepath.Join(out, fmt.Sprintf("page_%03d%s", i+1, strings.ToLower(filepath.Ext(pg.name)))), cbrPath, pg); err != nil {
					t.Fatalf("writePage %s: %v", pg.name, err)
				}
			}
		})
	} else {
		t.Logf("skipping cbr corpus check: %v", err)
	}
}
