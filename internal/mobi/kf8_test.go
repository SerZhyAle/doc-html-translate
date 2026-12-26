package mobi

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"doc-html-translate/internal/epub"
	"doc-html-translate/internal/limits"
)

type kf8TestINDXSpec struct {
	numCtrl uint32
	tags    [][4]byte
	entries []kf8TestINDXEntry
	cncx    []string
}

type kf8TestINDXEntry struct {
	name string
	ctrl []byte
	vals [][]byte
}

func buildKF8INDXRecords(spec kf8TestINDXSpec) [][]byte {
	var primary bytes.Buffer
	var ph [56]byte
	copy(ph[0:4], "INDX")
	binary.BigEndian.PutUint32(ph[4:8], 56)
	binary.BigEndian.PutUint32(ph[24:28], 1)
	binary.BigEndian.PutUint32(ph[28:32], encodingUTF8)
	numCNCX := uint32(0)
	if len(spec.cncx) > 0 {
		numCNCX = 1
	}
	binary.BigEndian.PutUint32(ph[52:56], numCNCX)
	primary.Write(ph[:])

	var th [12]byte
	copy(th[0:4], "TAGX")
	binary.BigEndian.PutUint32(th[4:8], uint32(12+len(spec.tags)*4))
	binary.BigEndian.PutUint32(th[8:12], spec.numCtrl)
	primary.Write(th[:])
	for _, t := range spec.tags {
		primary.Write(t[:])
	}

	var sec bytes.Buffer
	var sh [28]byte
	copy(sh[0:4], "INDX")
	binary.BigEndian.PutUint32(sh[4:8], 28)
	binary.BigEndian.PutUint32(sh[24:28], uint32(len(spec.entries)))
	sec.Write(sh[:])

	offs := make([]uint16, len(spec.entries))
	for i, e := range spec.entries {
		offs[i] = uint16(sec.Len())
		sec.WriteByte(byte(len(e.name)))
		sec.WriteString(e.name)
		sec.Write(e.ctrl)
		for _, v := range e.vals {
			sec.Write(v)
		}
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

	recs := [][]byte{primary.Bytes(), secBytes}
	if len(spec.cncx) > 0 {
		var cncx bytes.Buffer
		for _, s := range spec.cncx {
			cncx.Write(putVarLen(uint32(len(s))))
			cncx.WriteString(s)
		}
		recs = append(recs, cncx.Bytes())
	}
	return recs
}

func buildKF8FDSTRecord(flows [][2]uint32) []byte {
	var buf bytes.Buffer
	var hdr [12]byte
	copy(hdr[0:4], "FDST")
	binary.BigEndian.PutUint32(hdr[4:8], 12)
	binary.BigEndian.PutUint32(hdr[8:12], uint32(len(flows)))
	buf.Write(hdr[:])
	for _, f := range flows {
		var pair [8]byte
		binary.BigEndian.PutUint32(pair[0:4], f[0])
		binary.BigEndian.PutUint32(pair[4:8], f[1])
		buf.Write(pair[:])
	}
	return buf.Bytes()
}

func buildKF8SkelRecords(skels []struct {
	name    string
	numFrag uint32
	offset  uint32
	length  uint32
}) [][]byte {
	var entries []kf8TestINDXEntry
	for _, s := range skels {
		entries = append(entries, kf8TestINDXEntry{
			name: s.name,
			ctrl: []byte{0x01 | 0x02},
			vals: [][]byte{
				putVarLen(s.numFrag),
				putVarLen(s.offset),
				putVarLen(s.length),
			},
		})
	}
	return buildKF8INDXRecords(kf8TestINDXSpec{
		numCtrl: 1,
		tags: [][4]byte{
			{1, 1, 0x01, 0},
			{6, 2, 0x02, 0},
			{0, 0, 0x00, 1},
		},
		entries: entries,
	})
}

func buildKF8FragRecords(frags []struct {
	insertOffset uint64
	fid          uint32
	offset       uint32
	length       uint32
}) [][]byte {
	var entries []kf8TestINDXEntry
	for _, f := range frags {
		entries = append(entries, kf8TestINDXEntry{
			name: fmt.Sprintf("%010d", f.insertOffset),
			ctrl: []byte{0x01 | 0x02 | 0x04},
			vals: [][]byte{
				putVarLen(0), // CNCX selector offset
				putVarLen(f.fid),
				putVarLen(f.offset),
				putVarLen(f.length),
			},
		})
	}
	return buildKF8INDXRecords(kf8TestINDXSpec{
		numCtrl: 1,
		tags: [][4]byte{
			{2, 1, 0x01, 0},
			{4, 1, 0x02, 0},
			{6, 2, 0x04, 0},
			{0, 0, 0x00, 1},
		},
		entries: entries,
		cncx:    []string{""},
	})
}

func buildKF8CNCXOffsets(labels []string) []uint32 {
	offs := make([]uint32, len(labels))
	var cur uint32
	for i, s := range labels {
		offs[i] = cur
		cur += uint32(len(putVarLen(uint32(len(s)))) + len(s))
	}
	return offs
}

func TestExtractNativeKF8_SyntheticFull(t *testing.T) {
	// Section 1: inline single-image cover SVG + stylesheet flow + SVG cover embed wrapper.
	skel1 := `<?xml version="1.0" encoding="utf-8"?><html xml:lang="en-GB"><head><meta charset="iso-8859-1"/><link rel="stylesheet" href="kindle:flow:0001?mime=text/css"/></head><body></body></html>`
	// Section 2: 2 fragments with growing insertOffset, id/name/aid/planted anchors, inline CSS + style attr.
	skel2 := `<html><head><style>.bg { background-image: url("kindle:embed:0003?mime=image/png"); }</style></head><body></body></html>`
	frag2a := `<a id="sec2_anchor"/><h2 id="ch2">Chapter Two</h2><p name="note_name" style="background: url('kindle:embed:0003?mime=image/png')">Note text</p>`
	ch2Off := uint32(strings.Index(frag2a, "<h2"))
	ch2OffB32 := strings.ToUpper(strconv.FormatUint(uint64(ch2Off), 32))
	frag1 := `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><title>Cover Image</title><image xlink:href="kindle:embed:0001?mime=image/jpeg"/></svg><img src="kindle:embed:0002?mime=image/svg+xml"/><h1>Intro</h1><p><a href="kindle:pos:fid:0001:off:0000000000">Go Sec2</a></p><p><a href="kindle:pos:fid:0001:off:` + ch2OffB32 + `">Go Ch2</a></p><p><a href="kindle:pos:fid:0002:off:0000000000">Go Aid</a></p>`
	skel1Insert := uint64(strings.Index(skel1, "</body>"))
	frag2b := `<p aid="A100">Aid paragraph</p><p>Plain target text</p>`
	plainOff := uint32(strings.Index(frag2b, "Plain target text"))

	skel2Start := uint32(len(skel1) + len(frag1))
	skel2InsertA := uint64(skel2Start) + uint64(strings.Index(skel2, "</body>"))
	skel2InsertB := skel2InsertA + uint64(len(frag2a))

	// Section 3: non-linear placeholder (numFrag == 0), must be skipped.
	skel3 := `<html><body></body></html>`

	cssFlow := `@font-face { font-family: "Test"; src: url("kindle:embed:0004?mime=font/ttf"); } body { margin: 0; }`

	flow0 := skel1 + frag1 + skel2 + frag2a + frag2b + skel3
	rawStream := flow0 + cssFlow

	jpegData := []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F'}
	svgWrapper := []byte(`<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><title>Wrapped Cover</title><image xlink:href="kindle:embed:0001?mime=image/jpeg"/></svg>`)
	pngData := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13}
	fontPlain := append([]byte{0x00, 0x01, 0x00, 0x00}, bytes.Repeat([]byte("F"), 64)...)
	fontRec := buildFontRecord(0x01|0x02, bytes.Repeat([]byte{0x42}, 16), fontPlain)

	fdstRec := buildKF8FDSTRecord([][2]uint32{
		{0, uint32(len(flow0))},
		{uint32(len(flow0)), uint32(len(rawStream))},
	})
	skelRecs := buildKF8SkelRecords([]struct {
		name    string
		numFrag uint32
		offset  uint32
		length  uint32
	}{
		{name: "SKEL0000000000", numFrag: 1, offset: 0, length: uint32(len(skel1))},
		{name: "SKEL0000000001", numFrag: 2, offset: skel2Start, length: uint32(len(skel2))},
		{name: "SKEL0000000002", numFrag: 0, offset: uint32(len(flow0) - len(skel3)), length: uint32(len(skel3))},
	})
	fragRecs := buildKF8FragRecords([]struct {
		insertOffset uint64
		fid          uint32
		offset       uint32
		length       uint32
	}{
		{insertOffset: skel1Insert, fid: 0, offset: 0, length: uint32(len(frag1))},
		{insertOffset: skel2InsertA, fid: 1, offset: 0, length: uint32(len(frag2a))},
		{insertOffset: skel2InsertB, fid: 2, offset: uint32(len(frag2a)), length: uint32(len(frag2b))},
	})
	// Append trailing zero alignment padding to FRAG CNCX record (seen in real AZW3 files).
	fragRecs[len(fragRecs)-1] = append(fragRecs[len(fragRecs)-1], 0x00, 0x00)

	ncxLabels := []string{"Intro", "Chapter &amp; Two", "Aid Section", "Plain Anchor"}
	ncxOffs := buildKF8CNCXOffsets(ncxLabels)
	ncxRecs := buildKF8INDXRecords(kf8TestINDXSpec{
		numCtrl: 2,
		tags: [][4]byte{
			{3, 1, 0x01, 0},
			{4, 1, 0x02, 0},
			{6, 2, 0x04, 0},
			{0, 0, 0x00, 1},
			{21, 1, 0x01, 0},
			{22, 1, 0x02, 0},
		},
		cncx: ncxLabels,
		entries: []kf8TestINDXEntry{
			{name: "00", ctrl: []byte{0x07, 0x00}, vals: [][]byte{putVarLen(ncxOffs[0]), putVarLen(0), putVarLen(0), putVarLen(0)}},
			{name: "01", ctrl: []byte{0x07, 0x02}, vals: [][]byte{putVarLen(ncxOffs[1]), putVarLen(0), putVarLen(1), putVarLen(uint32(strings.Index(frag2a, "<h2"))), putVarLen(2)}},
			{name: "02", ctrl: []byte{0x07, 0x01}, vals: [][]byte{putVarLen(ncxOffs[2]), putVarLen(1), putVarLen(2), putVarLen(0), putVarLen(1)}},
			{name: "03", ctrl: []byte{0x07, 0x01}, vals: [][]byte{putVarLen(ncxOffs[3]), putVarLen(1), putVarLen(2), putVarLen(plainOff), putVarLen(1)}},
		},
	})

	guideLabels := []string{"Table of Contents"}
	guideRecs := buildKF8INDXRecords(kf8TestINDXSpec{
		numCtrl: 1,
		tags: [][4]byte{
			{1, 1, 0x01, 0},
			{6, 2, 0x02, 0},
			{0, 0, 0x00, 1},
		},
		cncx: guideLabels,
		entries: []kf8TestINDXEntry{
			{name: "toc", ctrl: []byte{0x03}, vals: [][]byte{putVarLen(0), putVarLen(0), putVarLen(0)}},
		},
	})

	// Assemble records: [0]=rec0, [1]=text, [2]=FDST, [3..]=SKEL, FRAG, NCX, GUIDE, resources.
	records := [][]byte{nil, []byte(rawStream), fdstRec}
	skelIdx := uint32(len(records))
	records = append(records, skelRecs...)
	fragIdx := uint32(len(records))
	records = append(records, fragRecs...)
	ncxIdx := uint32(len(records))
	records = append(records, ncxRecs...)
	guideIdx := uint32(len(records))
	records = append(records, guideRecs...)
	resStart := uint32(len(records))
	records = append(records, jpegData, svgWrapper, pngData, fontRec)

	records[0] = buildRecord0(record0Opts{
		compression:    compressionNone,
		numTextRecords: 1,
		encoding:       encodingUTF8,
		version:        8,
		resourceStart:  resStart,
		indx:           ncxIdx,
		fdst:           2,
		numFdst:        2,
		skel:           skelIdx,
		frag:           fragIdx,
		guide:          guideIdx,
		exth: []exthSpec{
			exthStr(503, "Synthetic KF8 Book"),
			exthStr(524, "en"),
		},
	})

	rawPDB := buildSyntheticPDB("SynthKF8", bookMobiMagic, records)
	c, err := openContainer(bytes.NewReader(rawPDB), int64(len(rawPDB)), nil)
	if err != nil {
		t.Fatalf("openContainer: %v", err)
	}

	outDir := t.TempDir()
	book, err := extractNativeKF8(c, "synthetic.azw3", outDir)
	if err != nil {
		t.Fatalf("extractNativeKF8: %v", err)
	}

	if book.Title != "Synthetic KF8 Book" || book.Language != "en" {
		t.Fatalf("unexpected metadata: title=%q lang=%q", book.Title, book.Language)
	}
	if len(book.Spine) != 2 {
		t.Fatalf("expected 2 linear spine chapters, got %d", len(book.Spine))
	}

	ch1Bytes, err := os.ReadFile(filepath.Join(outDir, "chapter_001.html"))
	if err != nil {
		t.Fatalf("read chapter_001.html: %v", err)
	}
	ch1 := string(ch1Bytes)
	if strings.Contains(strings.ToLower(ch1), "kindle:") {
		t.Fatalf("chapter_001.html still contains kindle: URI:\n%s", ch1)
	}
	if strings.Contains(ch1, "<svg") {
		t.Fatalf("expected single-image SVG cover wrappers to unwrap to <img>, got:\n%s", ch1)
	}
	if !strings.Contains(ch1, `<img src="res_0001.jpg" alt="Cover Image"/>`) && !strings.Contains(ch1, `<img src="res_0001.jpg" alt="Cover Image">`) {
		t.Fatalf("expected unwrapped inline SVG cover img with alt, got:\n%s", ch1)
	}
	if !strings.Contains(ch1, `<img src="res_0001.jpg" alt="Wrapped Cover"/>`) && !strings.Contains(ch1, `<img src="res_0001.jpg" alt="Wrapped Cover">`) {
		t.Fatalf("expected unwrapped embed SVG cover img with alt, got:\n%s", ch1)
	}
	if !strings.Contains(ch1, `href="flow_0001.css"`) {
		t.Fatalf("expected rewritten CSS flow link, got:\n%s", ch1)
	}
	if !strings.Contains(ch1, `<meta charset="utf-8"/>`) && !strings.Contains(ch1, `<meta charset="utf-8">`) {
		t.Fatalf("expected UTF-8 meta tag, got:\n%s", ch1)
	}
	if !strings.Contains(ch1, `lang="en-GB"`) {
		t.Fatalf("expected xml:lang mapped to lang=en-GB, got:\n%s", ch1)
	}
	if !strings.Contains(ch1, `href="chapter_002.html#sec2_anchor"`) {
		t.Fatalf("expected cross-chapter link to #sec2_anchor, got:\n%s", ch1)
	}
	if !strings.Contains(ch1, `href="chapter_002.html#ch2"`) {
		t.Fatalf("expected cross-chapter link to #ch2, got:\n%s", ch1)
	}
	if !strings.Contains(ch1, `href="chapter_002.html#A100"`) {
		t.Fatalf("expected cross-chapter link to #A100, got:\n%s", ch1)
	}

	ch2Bytes, err := os.ReadFile(filepath.Join(outDir, "chapter_002.html"))
	if err != nil {
		t.Fatalf("read chapter_002.html: %v", err)
	}
	ch2 := string(ch2Bytes)
	if strings.Contains(strings.ToLower(ch2), "kindle:") {
		t.Fatalf("chapter_002.html still contains kindle: URI:\n%s", ch2)
	}
	if !strings.Contains(ch2, `<a id="sec2_anchor"></a>`) {
		t.Fatalf("expected expanded self-closing anchor, got:\n%s", ch2)
	}
	if !strings.Contains(ch2, `id="A100"`) {
		t.Fatalf("expected injected id=A100 on aid paragraph, got:\n%s", ch2)
	}
	if !strings.Contains(ch2, `url("res_0003.png")`) {
		t.Fatalf("expected rewritten inline style/style-attr PNG URL, got:\n%s", ch2)
	}
	if !strings.Contains(ch2, `lang="en"`) {
		t.Fatalf("expected book.Language applied to chapter_002.html, got:\n%s", ch2)
	}

	cssBytes, err := os.ReadFile(filepath.Join(outDir, "flow_0001.css"))
	if err != nil {
		t.Fatalf("read flow_0001.css: %v", err)
	}
	if !strings.Contains(string(cssBytes), `url("res_0004.ttf")`) {
		t.Fatalf("expected rewritten font URL in CSS flow, got:\n%s", string(cssBytes))
	}
	gotFont, err := os.ReadFile(filepath.Join(outDir, "res_0004.ttf"))
	if err != nil || !bytes.Equal(gotFont, fontPlain) {
		t.Fatalf("expected decoded font file res_0004.ttf, err=%v len=%d", err, len(gotFont))
	}

	// Verify nested NCX TOC entries and planted anchor target.
	if len(book.TOC) != 2 {
		t.Fatalf("expected 2 root TOC entries, got %+v", book.TOC)
	}
	if book.TOC[0].Title != "Intro" || book.TOC[0].Href != "chapter_001.html" {
		t.Fatalf("unexpected TOC[0]: %+v", book.TOC[0])
	}
	if book.TOC[1].Title != "Chapter & Two" || book.TOC[1].Href != "chapter_002.html#ch2" {
		t.Fatalf("unexpected TOC[1]: %+v", book.TOC[1])
	}
	if len(book.TOC[1].Children) != 2 {
		t.Fatalf("expected 2 TOC[1] children, got %+v", book.TOC[1].Children)
	}
	if book.TOC[1].Children[0].Href != "chapter_002.html#A100" {
		t.Fatalf("unexpected child 0 TOC href: %+v", book.TOC[1].Children[0])
	}
	plainHref := book.TOC[1].Children[1].Href
	_, plainFrag, hasFrag := strings.Cut(plainHref, "#")
	if !hasFrag || !strings.Contains(ch2, fmt.Sprintf(`id="%s"`, plainFrag)) {
		t.Fatalf("expected planted anchor for TOC child 1 (%q) in chapter_002.html:\n%s", plainHref, ch2)
	}
}

func TestExtractNativeKF8_ComboMOBIKF8(t *testing.T) {
	skel := `<html><head><link rel="stylesheet" href="kindle:flow:0001?mime=text/css"/></head><body></body></html>`
	frag := `<h1>Combo Title</h1><img src="kindle:embed:0001?mime=image/png"/>`
	css := `h1 { color: black; }`
	flow0 := skel + frag
	full := flow0 + css
	insertOff := uint64(strings.Index(skel, "</body>"))

	fdstRec := buildKF8FDSTRecord([][2]uint32{
		{0, uint32(len(flow0))},
		{uint32(len(flow0)), uint32(len(full))},
	})
	skelRecs := buildKF8SkelRecords([]struct {
		name    string
		numFrag uint32
		offset  uint32
		length  uint32
	}{
		{name: "SKEL0000000000", numFrag: 1, offset: 0, length: uint32(len(skel))},
	})
	fragRecs := buildKF8FragRecords([]struct {
		insertOffset uint64
		fid          uint32
		offset       uint32
		length       uint32
	}{
		{insertOffset: insertOff, fid: 0, offset: 0, length: uint32(len(frag))},
	})
	ncxRecs := buildKF8INDXRecords(kf8TestINDXSpec{
		numCtrl: 1,
		tags: [][4]byte{
			{3, 1, 0x01, 0},
			{4, 1, 0x02, 0},
			{6, 2, 0x04, 0},
			{0, 0, 0x00, 1},
		},
		cncx: []string{"Combo Heading"},
		entries: []kf8TestINDXEntry{
			{name: "00", ctrl: []byte{0x07}, vals: [][]byte{putVarLen(0), putVarLen(0), putVarLen(0), putVarLen(0)}},
		},
	})

	pngData := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 1, 2, 3, 4}
	// MOBI6 half at record 0..1; KF8 half starts at boundary=2; shared resource table at resStart.
	records := [][]byte{nil, []byte("legacy mobi6 text")}
	boundary := uint32(len(records))
	records = append(records, nil, []byte(full), fdstRec)
	skelLocal := uint32(len(records)) - boundary
	records = append(records, skelRecs...)
	fragLocal := uint32(len(records)) - boundary
	records = append(records, fragRecs...)
	ncxLocal := uint32(len(records)) - boundary
	records = append(records, ncxRecs...)
	resStart := uint32(len(records))
	records = append(records, pngData)

	records[0] = buildRecord0(record0Opts{
		compression:    compressionNone,
		numTextRecords: 1,
		version:        6,
		resourceStart:  resStart,
		exth:           []exthSpec{exthUint32(121, boundary)},
	})
	records[boundary] = buildRecord0(record0Opts{
		compression:    compressionNone,
		numTextRecords: 1,
		encoding:       encodingUTF8,
		version:        8,
		indx:           ncxLocal,
		fdst:           2,
		numFdst:        2,
		skel:           skelLocal,
		frag:           fragLocal,
		exth: []exthSpec{
			exthStr(503, "Combo Book"),
			exthStr(524, "uk"),
		},
	})

	raw := buildSyntheticPDB("ComboKF8", bookMobiMagic, records)
	c, err := openContainer(bytes.NewReader(raw), int64(len(raw)), nil)
	if err != nil {
		t.Fatalf("openContainer combo: %v", err)
	}
	outDir := t.TempDir()
	book, err := extractNativeKF8(c, "combo.mobi", outDir)
	if err != nil {
		t.Fatalf("extractNativeKF8 combo: %v", err)
	}
	if book.Title != "Combo Book" || book.Language != "uk" {
		t.Fatalf("unexpected combo book metadata: %+v", book)
	}
	if len(book.Spine) != 1 || len(book.TOC) != 1 || book.TOC[0].Title != "Combo Heading" {
		t.Fatalf("unexpected combo spine/TOC: spine=%d toc=%+v", len(book.Spine), book.TOC)
	}
	ch, err := os.ReadFile(filepath.Join(outDir, "chapter_001.html"))
	if err != nil {
		t.Fatalf("read combo chapter: %v", err)
	}
	if !strings.Contains(string(ch), `src="res_0001.png"`) || !strings.Contains(string(ch), `href="flow_0001.css"`) {
		t.Fatalf("expected rewritten combo assets, got:\n%s", string(ch))
	}
}

func TestExtractNativeKF8_LimitsAndEdgeCases(t *testing.T) {
	// 1. Non-KF8 container returns ErrInvalidMOBI.
	m6 := buildRecord0(record0Opts{compression: compressionNone, numTextRecords: 1, version: 6})
	m6Raw := buildSyntheticPDB("M6", bookMobiMagic, [][]byte{m6, []byte("text")})
	m6c, err := openContainer(bytes.NewReader(m6Raw), int64(len(m6Raw)), nil)
	if err != nil {
		t.Fatalf("openContainer M6: %v", err)
	}
	if _, err := extractNativeKF8(m6c, "m6.mobi", t.TempDir()); !errors.Is(err, ErrInvalidMOBI) {
		t.Fatalf("expected ErrInvalidMOBI for non-KF8 container, got %v", err)
	}

	// 2. Missing SKEL/FRAG returns ErrInvalidMOBI.
	noSkel := buildRecord0(record0Opts{compression: compressionNone, numTextRecords: 1, version: 8})
	noSkelRaw := buildSyntheticPDB("NoSkel", bookMobiMagic, [][]byte{noSkel, []byte("text")})
	nsc, err := openContainer(bytes.NewReader(noSkelRaw), int64(len(noSkelRaw)), nil)
	if err != nil {
		t.Fatalf("openContainer noSkel: %v", err)
	}
	if _, err := extractNativeKF8(nsc, "noskel.azw3", t.TempDir()); !errors.Is(err, ErrInvalidMOBI) {
		t.Fatalf("expected ErrInvalidMOBI for missing SKEL/FRAG, got %v", err)
	}

	// 3. Out-of-bounds fragment insertOffset returns ErrInvalidMOBI.
	skel := `<html><body></body></html>`
	frag := `<p>hi</p>`
	skelRecs := buildKF8SkelRecords([]struct {
		name    string
		numFrag uint32
		offset  uint32
		length  uint32
	}{{name: "S0", numFrag: 1, offset: 0, length: uint32(len(skel))}})
	fragRecs := buildKF8FragRecords([]struct {
		insertOffset uint64
		fid          uint32
		offset       uint32
		length       uint32
	}{{insertOffset: 9999, fid: 0, offset: 0, length: uint32(len(frag))}})
	badRecs := [][]byte{nil, []byte(skel + frag)}
	sIdx := uint32(len(badRecs))
	badRecs = append(badRecs, skelRecs...)
	fIdx := uint32(len(badRecs))
	badRecs = append(badRecs, fragRecs...)
	badRecs[0] = buildRecord0(record0Opts{compression: compressionNone, numTextRecords: 1, version: 8, skel: sIdx, frag: fIdx})
	badRaw := buildSyntheticPDB("BadOff", bookMobiMagic, badRecs)
	bc, err := openContainer(bytes.NewReader(badRaw), int64(len(badRaw)), nil)
	if err != nil {
		t.Fatalf("openContainer badOff: %v", err)
	}
	if _, err := extractNativeKF8(bc, "bad.azw3", t.TempDir()); !errors.Is(err, ErrInvalidMOBI) {
		t.Fatalf("expected ErrInvalidMOBI for bad insertOffset, got %v", err)
	}

	// 4. Text stream cap returns limits.ErrTooLarge.
	if _, err := kf8LoadTextStream(bc, 4); !errors.Is(err, limits.ErrTooLarge) {
		t.Fatalf("expected ErrTooLarge from kf8LoadTextStream, got %v", err)
	}

	// 5. Cyclic CSS @import and missing kindle:embed resource complete cleanly.
	skelCyc := `<html><head><link rel="stylesheet" href="kindle:flow:0001?mime=text/css"/></head><body></body></html>`
	fragCyc := `<img src="kindle:embed:0099?mime=image/jpeg"/><p>ok</p>`
	css1 := `@import url("kindle:flow:0002?mime=text/css"); body { color: red; }`
	css2 := `@import url("kindle:flow:0001?mime=text/css"); p { color: blue; }`
	flow0 := skelCyc + fragCyc
	f1Start := uint32(len(flow0))
	f1End := f1Start + uint32(len(css1))
	f2End := f1End + uint32(len(css2))
	cycStream := flow0 + css1 + css2
	fdstCyc := buildKF8FDSTRecord([][2]uint32{{0, f1Start}, {f1Start, f1End}, {f1End, f2End}})
	skelCycRecs := buildKF8SkelRecords([]struct {
		name    string
		numFrag uint32
		offset  uint32
		length  uint32
	}{{name: "S0", numFrag: 1, offset: 0, length: uint32(len(skelCyc))}})
	fragCycRecs := buildKF8FragRecords([]struct {
		insertOffset uint64
		fid          uint32
		offset       uint32
		length       uint32
	}{{insertOffset: uint64(strings.Index(skelCyc, "</body>")), fid: 0, offset: 0, length: uint32(len(fragCyc))}})
	cycRecs := [][]byte{nil, []byte(cycStream), fdstCyc}
	csIdx := uint32(len(cycRecs))
	cycRecs = append(cycRecs, skelCycRecs...)
	cfIdx := uint32(len(cycRecs))
	cycRecs = append(cycRecs, fragCycRecs...)
	cycRecs[0] = buildRecord0(record0Opts{
		compression:    compressionNone,
		numTextRecords: 1,
		version:        8,
		fdst:           2,
		numFdst:        3,
		skel:           csIdx,
		frag:           cfIdx,
		resourceStart:  uint32(len(cycRecs)),
	})
	cycRaw := buildSyntheticPDB("CycCSS", bookMobiMagic, cycRecs)
	cc, err := openContainer(bytes.NewReader(cycRaw), int64(len(cycRaw)), nil)
	if err != nil {
		t.Fatalf("openContainer cyc: %v", err)
	}
	book, err := extractNativeKF8(cc, "cyc.azw3", t.TempDir())
	if err != nil {
		t.Fatalf("extractNativeKF8 cyc: %v", err)
	}
	if len(book.Spine) != 1 {
		t.Fatalf("expected 1 chapter from cyclic CSS test, got %d", len(book.Spine))
	}
}

func TestExtractNativeKF8_TestDocAZW3(t *testing.T) {
	path := filepath.Join("..", "..", "test_doc", "azw3_Alice-in-Wonderland.azw3")
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Skip("test_doc/azw3_Alice-in-Wonderland.azw3 not present")
	}

	c, err := openContainerPath(path)
	if err != nil {
		t.Fatalf("openContainerPath: %v", err)
	}
	defer func() { _ = c.Close() }()

	outDir := t.TempDir()
	book, err := extractNativeKF8(c, path, outDir)
	if err != nil {
		t.Fatalf("extractNativeKF8: %v", err)
	}
	if strings.TrimSpace(book.Title) == "" {
		t.Fatal("expected non-empty book.Title")
	}
	if strings.TrimSpace(book.Language) == "" {
		t.Fatal("expected non-empty book.Language")
	}
	if len(book.Spine) < 5 {
		t.Fatalf("expected at least 5 spine chapters, got %d", len(book.Spine))
	}
	if len(book.TOC) == 0 {
		t.Fatal("expected non-empty book.TOC")
	}

	chapterHTML := make(map[string]string, len(book.Spine))
	for _, href := range book.SpineHrefs() {
		data, err := os.ReadFile(filepath.Join(outDir, href))
		if err != nil {
			t.Fatalf("missing chapter %s: %v", href, err)
		}
		text := string(data)
		low := strings.ToLower(text)
		if !strings.Contains(low, `<meta charset="utf-8"/>`) && !strings.Contains(low, `<meta charset="utf-8">`) {
			t.Fatalf("chapter %s missing UTF-8 meta tag", href)
		}
		if strings.Contains(low, "kindle:flow:") || strings.Contains(low, "kindle:embed:") || strings.Contains(low, "kindle:pos:") {
			t.Fatalf("chapter %s still contains unresolved kindle: URI", href)
		}
		chapterHTML[href] = text
	}

	var cssCount, imgCount int
	for _, item := range book.Manifest {
		fi, err := os.Stat(filepath.Join(outDir, item.Href))
		if err != nil || fi.Size() == 0 {
			t.Fatalf("manifest asset %s missing or empty: err=%v", item.Href, err)
		}
		switch {
		case item.MediaType == "text/css":
			cssCount++
		case strings.HasPrefix(item.MediaType, "image/"):
			imgCount++
		}
	}
	if cssCount == 0 || imgCount == 0 {
		t.Fatalf("expected extracted CSS and image assets, got css=%d img=%d", cssCount, imgCount)
	}

	var verifyTOC func([]epub.TOCEntry)
	verifyTOC = func(entries []epub.TOCEntry) {
		for _, e := range entries {
			if e.Href != "" {
				file, frag, hasFrag := strings.Cut(e.Href, "#")
				text, ok := chapterHTML[file]
				if !ok {
					t.Fatalf("TOC entry %q points to unknown chapter %q", e.Title, e.Href)
				}
				if hasFrag && frag != "" && !strings.Contains(text, fmt.Sprintf(`id="%s"`, frag)) {
					t.Fatalf("TOC entry %q fragment #%s not found in %s", e.Title, frag, file)
				}
			}
			verifyTOC(e.Children)
		}
	}
	verifyTOC(book.TOC)
}
