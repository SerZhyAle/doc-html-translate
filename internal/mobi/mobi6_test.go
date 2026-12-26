package mobi

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"doc-html-translate/internal/epub"
	"doc-html-translate/internal/limits"
)

var (
	testMOBI6JPEG = []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01}
	testMOBI6PNG  = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0x00, 0x00, 0x0d, 'I', 'H', 'D', 'R'}
	testMOBI6GIF  = []byte("GIF89a\x01\x00\x01\x00\x80\x00\x00\x00\x00\x00\xff\xff\xff;")
	testMOBI6WEBP = []byte("RIFF\x10\x00\x00\x00WEBPvp8x\x00\x00\x00\x00")
	testMOBI6SVG  = []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><rect width="10" height="10"/></svg>`)
)

func buildMOBI6NCXRecordsWithCNCX(entries []struct {
	label        string
	offset       uint32
	headingLevel uint32
	parent       int
	firstChild   int
	lastChild    int
}) [][]byte {
	var cncx bytes.Buffer
	cncxOffs := make([]uint32, len(entries))
	for i, e := range entries {
		cncxOffs[i] = uint32(cncx.Len())
		cncx.Write(putVarLen(uint32(len(e.label))))
		cncx.WriteString(e.label)
	}

	var indxEntries []kf8TestINDXEntry
	for i, e := range entries {
		ctrl := byte(0x01 | 0x02 | 0x04 | 0x08)
		vals := [][]byte{
			putVarLen(e.offset),
			putVarLen(10),
			putVarLen(cncxOffs[i]),
			putVarLen(e.headingLevel),
		}
		if e.parent >= 0 {
			ctrl |= 0x10
			vals = append(vals, putVarLen(uint32(e.parent)))
		}
		if e.firstChild >= 0 {
			ctrl |= 0x20
			vals = append(vals, putVarLen(uint32(e.firstChild)))
		}
		if e.lastChild >= 0 {
			ctrl |= 0x40
			vals = append(vals, putVarLen(uint32(e.lastChild)))
		}
		indxEntries = append(indxEntries, kf8TestINDXEntry{
			name: fmt.Sprintf("n%d", i),
			ctrl: []byte{ctrl},
			vals: vals,
		})
	}

	recs := buildKF8INDXRecords(kf8TestINDXSpec{
		numCtrl: 1,
		tags: [][4]byte{
			{1, 1, 0x01, 0},
			{2, 1, 0x02, 0},
			{3, 1, 0x04, 0},
			{4, 1, 0x08, 0},
			{21, 1, 0x10, 0},
			{22, 1, 0x20, 0},
			{23, 1, 0x40, 0},
			{0, 0, 0x00, 1},
		},
		entries: indxEntries,
	})
	binary.BigEndian.PutUint32(recs[0][52:56], 1)
	return append(recs, cncx.Bytes())
}

func TestExtractNativeMOBI6_SyntheticFull(t *testing.T) {
	ch1Prefix := `<html><head><title>Synthetic</title><guide><reference type="toc" title="TOC" filepos=0000000000 /></guide></head><body><h1>Chapter One</h1><p><img recindex="1" alt="Cover"/><img recindex="02"/><img recindex="3"/><img recindex="4"/><img recindex="5"/></p>`
	ch2Prefix := `<mbp:pagebreak/><h2>Chapter Two</h2><p>Target paragraph here.</p>`
	ch2TargetOff := len(ch1Prefix) + strings.Index(ch2Prefix, "<h2>")
	ch1SelfPrefix := `<p id="sec1">Section 1.1</p>`
	ch1SelfTargetOff := len(ch1Prefix) + strings.Index(ch1SelfPrefix, "<p ")
	ch1Body := fmt.Sprintf(`%s<p><a filepos=%010d>Go Ch2</a> <a filepos="%d">Go Sec</a> <a href="filepos:%d">Go Ch3</a></p>`, ch1SelfPrefix, ch2TargetOff, ch1SelfTargetOff, 0)
	ch3Body := `<pagebreak><h2>Chapter Three</h2><p>Final page.</p></body></html>`

	ch3Off := len(ch1Prefix) + len(ch1Body) + len(ch2Prefix)
	ch1Body = strings.Replace(ch1Body, `href="filepos:0"`, fmt.Sprintf(`href="filepos:%d"`, ch3Off), 1)
	fullHTML := ch1Prefix + ch1Body + ch2Prefix + ch3Body

	// Recompute offsets with final string lengths.
	ch2TargetOff = strings.Index(fullHTML, "<h2>Chapter Two</h2>")
	ch1SelfTargetOff = strings.Index(fullHTML, `<p id="sec1">`)
	ch3Off = strings.Index(fullHTML, "<h2>Chapter Three</h2>")
	fullHTML = fmt.Sprintf(
		`%s%s<p><a filepos=%010d>Go Ch2</a> <a filepos="%d">Go Sec</a> <a href="filepos:%d">Go Ch3</a></p>%s%s`,
		ch1Prefix, ch1SelfPrefix, ch2TargetOff, ch1SelfTargetOff, ch3Off, ch2Prefix, ch3Body,
	)

	// Recompute exact offsets after formatted lengths stabilized.
	ch2TargetOff = strings.Index(fullHTML, "<h2>Chapter Two</h2>")
	ch1SelfTargetOff = strings.Index(fullHTML, `<p id="sec1">`)
	ch3Off = strings.Index(fullHTML, "<h2>Chapter Three</h2>")
	ncxRecs := buildMOBI6NCXRecordsWithCNCX([]struct {
		label        string
		offset       uint32
		headingLevel uint32
		parent       int
		firstChild   int
		lastChild    int
	}{
		{label: "Chapter One", offset: uint32(strings.Index(fullHTML, "<h1>")), headingLevel: 0, parent: -1, firstChild: 1, lastChild: 1},
		{label: "Section 1.1", offset: uint32(ch1SelfTargetOff), headingLevel: 1, parent: 0, firstChild: -1, lastChild: -1},
		{label: "Chapter Two", offset: uint32(ch2TargetOff), headingLevel: 0, parent: -1, firstChild: -1, lastChild: -1},
		{label: "Chapter Three", offset: uint32(ch3Off), headingLevel: 0, parent: -1, firstChild: -1, lastChild: -1},
	})

	mid := len(fullHTML) / 2
	recs := [][]byte{nil, []byte(fullHTML[:mid]), []byte(fullHTML[mid:])}
	indxStart := uint32(len(recs))
	recs = append(recs, ncxRecs...)
	resStart := uint32(len(recs))
	recs = append(recs, testMOBI6JPEG, testMOBI6PNG, testMOBI6GIF, testMOBI6WEBP, testMOBI6SVG)
	recs[0] = buildRecord0(record0Opts{
		compression:    compressionNone,
		numTextRecords: 2,
		encoding:       encodingUTF8,
		version:        6,
		indx:           indxStart,
		resourceStart:  resStart,
		exth: []exthSpec{
			exthStr(503, "Synthetic &amp; MOBI6"),
			exthStr(524, "en-US"),
			exthUint32(201, 0),
		},
	})

	raw := buildSyntheticPDB("SynthMOBI6", bookMobiMagic, recs)
	c, err := openContainer(bytes.NewReader(raw), int64(len(raw)), nil)
	if err != nil {
		t.Fatalf("openContainer: %v", err)
	}

	outDir := t.TempDir()
	book, err := extractNativeMOBI6(c, "synth.mobi", outDir)
	if err != nil {
		t.Fatalf("extractNativeMOBI6: %v", err)
	}
	if book.Title != "Synthetic & MOBI6" {
		t.Fatalf("unexpected title: %q", book.Title)
	}
	if book.Language != "en-US" {
		t.Fatalf("unexpected language: %q", book.Language)
	}
	if len(book.Spine) != 3 {
		t.Fatalf("expected 3 spine chapters, got %d", len(book.Spine))
	}
	if len(book.TOC) != 3 || len(book.TOC[0].Children) != 1 {
		t.Fatalf("unexpected TOC hierarchy: %+v", book.TOC)
	}

	var coverItem *epub.ManifestItem
	exts := map[string]bool{}
	for i := range book.Manifest {
		item := &book.Manifest[i]
		if item.Properties == "cover-image" {
			coverItem = item
		}
		if strings.HasPrefix(item.MediaType, "image/") {
			exts[filepath.Ext(item.Href)] = true
		}
	}
	if coverItem == nil || coverItem.Href != "cover.jpg" {
		t.Fatalf("expected cover.jpg manifest item with cover-image, got %+v", coverItem)
	}
	for _, wantExt := range []string{".jpg", ".png", ".gif", ".webp", ".svg"} {
		if !exts[wantExt] {
			t.Fatalf("missing extracted image extension %s in manifest %+v", wantExt, book.Manifest)
		}
	}

	ch1Bytes, err := os.ReadFile(filepath.Join(outDir, "chapter_001.html"))
	if err != nil {
		t.Fatalf("read chapter_001: %v", err)
	}
	ch1 := string(ch1Bytes)
	if !strings.HasPrefix(ch1, "<!DOCTYPE html>") {
		t.Fatalf("chapter_001 missing doctype: %q", ch1[:min(len(ch1), 40)])
	}
	for _, want := range []string{
		`lang="en-US"`,
		`<meta charset="utf-8"`,
		`src="cover.jpg"`,
		`src="img_0002.png"`,
		`src="img_0003.gif"`,
		`src="img_0004.webp"`,
		`src="img_0005.svg"`,
		fmt.Sprintf(`href="chapter_002.html#filepos%d"`, ch2TargetOff),
		fmt.Sprintf(`href="chapter_001.html#filepos%d"`, ch1SelfTargetOff),
		fmt.Sprintf(`href="chapter_003.html#filepos%d"`, ch3Off),
		fmt.Sprintf(`id="filepos%d"`, ch1SelfTargetOff),
	} {
		if !strings.Contains(ch1, want) {
			t.Fatalf("chapter_001 missing %q\ncontent:\n%s", want, ch1)
		}
	}
	for _, forbidden := range []string{"<guide", "recindex=", "filepos=", "<mbp:pagebreak", "<pagebreak"} {
		if strings.Contains(strings.ToLower(ch1), forbidden) {
			t.Fatalf("chapter_001 still contains %q", forbidden)
		}
	}
	// Cover resource 0 must not be extracted twice.
	imgCount := 0
	for _, item := range book.Manifest {
		if strings.HasPrefix(item.MediaType, "image/") {
			imgCount++
		}
	}
	if imgCount != 5 {
		t.Fatalf("expected exactly 5 unique image manifest items (cover deduplicated), got %d", imgCount)
	}

	ch2Bytes, err := os.ReadFile(filepath.Join(outDir, "chapter_002.html"))
	if err != nil {
		t.Fatalf("read chapter_002: %v", err)
	}
	if !strings.Contains(string(ch2Bytes), fmt.Sprintf(`id="filepos%d"`, ch2TargetOff)) {
		t.Fatalf("chapter_002 missing anchor id=filepos%d:\n%s", ch2TargetOff, string(ch2Bytes))
	}
}

func TestExtractNativeMOBI6_GuideTOCHierarchyAndThumbCover(t *testing.T) {
	prefix := `<html><head><guide><reference type="toc" title="Contents" filepos=0000000000 /></guide></head><body><h1>Intro</h1>`
	ch1 := `<mbp:pagebreak/><h1>Part I</h1>`
	sec1 := `<p>Section 1.1</p>`
	sub1 := `<p>Sub 1.1.1</p>`
	ch2 := `<mbp:pagebreak/><h1>Part II</h1>`

	part1Off := len(prefix) + 500
	sec1Off := part1Off + 10
	sub1Off := sec1Off + 10
	part2Off := sub1Off + 10
	tocStartOff := len(prefix)
	buildHTML := func(tocOff, p1, s1, sb1, p2 int) string {
		p := fmt.Sprintf(`<html><head><guide><reference type="toc" title="Contents" filepos=%010d /></guide></head><body><h1>Intro</h1>`, tocOff)
		toc := fmt.Sprintf(
			`<div id="toc">TOC</div><p><a filepos="%d">Part I</a></p><blockquote><p><a filepos="%d">Section 1.1</a></p><blockquote><p><a filepos="%d">Sub 1.1.1</a></p></blockquote></blockquote><p><a filepos="%d">Part II</a></p>`,
			p1, s1, sb1, p2,
		)
		return p + toc + ch1 + sec1 + sub1 + ch2 + `</body></html>`
	}
	doc := buildHTML(tocStartOff, part1Off, sec1Off, sub1Off, part2Off)
	for i := 0; i < 4; i++ {
		tocStartOff = strings.Index(doc, `<div id="toc">`)
		part1Off = strings.Index(doc, `<h1>Part I</h1>`)
		sec1Off = strings.Index(doc, sec1)
		sub1Off = strings.Index(doc, sub1)
		part2Off = strings.Index(doc, `<h1>Part II</h1>`)
		doc = buildHTML(tocStartOff, part1Off, sec1Off, sub1Off, part2Off)
	}

	recs := [][]byte{nil, []byte(doc), testMOBI6PNG}
	recs[0] = buildRecord0(record0Opts{
		compression:    compressionNone,
		numTextRecords: 1,
		encoding:       encodingUTF8,
		version:        6,
		resourceStart:  2,
		exth: []exthSpec{
			exthStr(503, "Guide TOC Book"),
			exthUint32(201, 99), // invalid cover offset -> falls back to EXTH 202
			exthUint32(202, 0),
		},
	})
	raw := buildSyntheticPDB("GuideTOC", bookMobiMagic, recs)
	c, err := openContainer(bytes.NewReader(raw), int64(len(raw)), nil)
	if err != nil {
		t.Fatalf("openContainer: %v", err)
	}
	outDir := t.TempDir()
	book, err := extractNativeMOBI6(c, "guide.mobi", outDir)
	if err != nil {
		t.Fatalf("extractNativeMOBI6: %v", err)
	}
	if len(book.TOC) != 2 {
		t.Fatalf("expected 2 root TOC entries, got %+v", book.TOC)
	}
	if book.TOC[0].Title != "Part I" || len(book.TOC[0].Children) != 1 {
		t.Fatalf("unexpected Part I TOC node: %+v", book.TOC[0])
	}
	if book.TOC[0].Children[0].Title != "Section 1.1" || len(book.TOC[0].Children[0].Children) != 1 {
		t.Fatalf("unexpected Section 1.1 TOC node: %+v", book.TOC[0].Children[0])
	}
	if book.TOC[0].Children[0].Children[0].Title != "Sub 1.1.1" {
		t.Fatalf("unexpected Sub 1.1.1 TOC node: %+v", book.TOC[0].Children[0].Children[0])
	}
	if book.TOC[1].Title != "Part II" || len(book.TOC[1].Children) != 0 {
		t.Fatalf("unexpected Part II TOC node: %+v", book.TOC[1])
	}

	var foundCover bool
	for _, item := range book.Manifest {
		if item.Properties == "cover-image" && item.Href == "cover.png" {
			foundCover = true
		}
	}
	if !foundCover {
		t.Fatalf("expected EXTH 202 fallback cover.png in manifest, got %+v", book.Manifest)
	}
}

func TestExtractNativeMOBI6_Windows1252Offsets(t *testing.T) {
	// Smart quotes (0x93, 0x94), em-dash (0x97), and e-acute (0xe9) are single bytes
	// in Windows-1252 and multi-byte in UTF-8.
	part1 := append([]byte("<html><body><p>\x93Caf\xe9\x94 \x97 intro "), []byte(`<a filepos="000000">Jump</a></p>`)...)
	target := []byte("<p>Exact target after CP1252 bytes.</p></body></html>")
	targetOff := len(part1)
	part1 = []byte(strings.Replace(string(part1), "000000", fmt.Sprintf("%06d", targetOff), 1))
	payload := append(append([]byte(nil), part1...), target...)

	recs := [][]byte{nil, payload}
	recs[0] = buildRecord0(record0Opts{
		compression:    compressionNone,
		numTextRecords: 1,
		encoding:       encodingCP1252,
		version:        6,
		localeLanguage: 12, // fr
		localeRegion:   4,  // fr-FR
		title:          []byte("Caf\xe9"),
	})
	raw := buildSyntheticPDB("CP1252Book", bookMobiMagic, recs)
	c, err := openContainer(bytes.NewReader(raw), int64(len(raw)), nil)
	if err != nil {
		t.Fatalf("openContainer: %v", err)
	}
	outDir := t.TempDir()
	book, err := extractNativeMOBI6(c, "cp1252.mobi", outDir)
	if err != nil {
		t.Fatalf("extractNativeMOBI6: %v", err)
	}
	if book.Title != "Café" || book.Language != "fr-FR" {
		t.Fatalf("unexpected CP1252 metadata: title=%q lang=%q", book.Title, book.Language)
	}
	ch, err := os.ReadFile(filepath.Join(outDir, "chapter_001.html"))
	if err != nil {
		t.Fatalf("read chapter_001: %v", err)
	}
	text := string(ch)
	wantAnchor := fmt.Sprintf(`<a id="filepos%d"></a><p>Exact target`, targetOff)
	if !strings.Contains(text, wantAnchor) {
		t.Fatalf("expected exact anchor before target paragraph (%q), got:\n%s", wantAnchor, text)
	}
	if !strings.Contains(text, "\u201cCaf\u00e9\u201d \u2014 intro") {
		t.Fatalf("expected decoded UTF-8 CP1252 punctuation, got:\n%s", text)
	}
}

func TestExtractNativeMOBI6_MissingResourcesAndFallbackTOC(t *testing.T) {
	body := `<html><body><p>Hello</p><img recindex="0" src="bad0"/><img recindex="55" src="bad55"/></body></html>`
	recs := [][]byte{nil, []byte(body)}
	recs[0] = buildRecord0(record0Opts{
		compression:    compressionNone,
		numTextRecords: 1,
		encoding:       encodingUTF8,
		version:        6,
		resourceStart:  2,
		exth: []exthSpec{
			exthUint32(201, 42),
		},
	})
	raw := buildSyntheticPDB("MissingRes", bookMobiMagic, recs)
	c, err := openContainer(bytes.NewReader(raw), int64(len(raw)), nil)
	if err != nil {
		t.Fatalf("openContainer: %v", err)
	}
	outDir := t.TempDir()
	book, err := extractNativeMOBI6(c, "missing.mobi", outDir)
	if err != nil {
		t.Fatalf("extractNativeMOBI6: %v", err)
	}
	if len(book.TOC) != 0 {
		t.Fatalf("expected empty TOC fallback, got %+v", book.TOC)
	}
	if len(book.Spine) != 1 {
		t.Fatalf("expected 1 spine chapter, got %d", len(book.Spine))
	}
	ch, err := os.ReadFile(filepath.Join(outDir, "chapter_001.html"))
	if err != nil {
		t.Fatalf("read chapter_001: %v", err)
	}
	if strings.Contains(string(ch), "recindex=") || strings.Contains(string(ch), "bad0") || strings.Contains(string(ch), "bad55") {
		t.Fatalf("expected broken recindex attributes cleared, got:\n%s", string(ch))
	}
}

func TestExtractNativeMOBI6_LimitsAndGuards(t *testing.T) {
	if _, err := extractNativeMOBI6(nil, "x.mobi", t.TempDir()); !errors.Is(err, ErrInvalidMOBI) {
		t.Fatalf("expected ErrInvalidMOBI for nil container, got %v", err)
	}

	kf8Rec0 := buildRecord0(record0Opts{compression: compressionNone, numTextRecords: 1, version: 8})
	kf8Raw := buildSyntheticPDB("KF8", bookMobiMagic, [][]byte{kf8Rec0, []byte("<html/>")})
	kc, err := openContainer(bytes.NewReader(kf8Raw), int64(len(kf8Raw)), nil)
	if err != nil {
		t.Fatalf("openContainer kf8: %v", err)
	}
	if _, err := extractNativeMOBI6(kc, "x.azw3", t.TempDir()); !errors.Is(err, ErrInvalidMOBI) {
		t.Fatalf("expected ErrInvalidMOBI for KF8 container, got %v", err)
	}

	zeroRec0 := buildRecord0(record0Opts{compression: compressionNone, numTextRecords: 0, version: 6})
	zeroRaw := buildSyntheticPDB("Zero", bookMobiMagic, [][]byte{zeroRec0})
	zc, err := openContainer(bytes.NewReader(zeroRaw), int64(len(zeroRaw)), nil)
	if err != nil {
		t.Fatalf("openContainer zero: %v", err)
	}
	if _, err := extractNativeMOBI6(zc, "zero.mobi", t.TempDir()); !errors.Is(err, ErrInvalidMOBI) {
		t.Fatalf("expected ErrInvalidMOBI for zero text records, got %v", err)
	}

	bigHTML := `<html><body><p>` + strings.Repeat("A", 128) + `<img recindex="1"/></p></body></html>`
	recs := [][]byte{nil, []byte(bigHTML), bytes.Repeat([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, 8)}
	recs[0] = buildRecord0(record0Opts{
		compression:    compressionNone,
		numTextRecords: 1,
		version:        6,
		resourceStart:  2,
	})
	raw := buildSyntheticPDB("Limits", bookMobiMagic, recs)
	lc, err := openContainer(bytes.NewReader(raw), int64(len(raw)), nil)
	if err != nil {
		t.Fatalf("openContainer limits: %v", err)
	}

	if _, err := extractNativeMOBI6WithOpts(lc, "lim.mobi", t.TempDir(), mobi6ExtractOpts{maxTextBytes: 32}); !errors.Is(err, limits.ErrTooLarge) {
		t.Fatalf("expected ErrTooLarge for maxTextBytes, got %v", err)
	}
	if _, err := extractNativeMOBI6WithOpts(lc, "lim.mobi", t.TempDir(), mobi6ExtractOpts{maxAssetBytes: 16}); !errors.Is(err, limits.ErrTooLarge) {
		t.Fatalf("expected ErrTooLarge for maxAssetBytes, got %v", err)
	}
	if _, err := extractNativeMOBI6WithOpts(lc, "lim.mobi", t.TempDir(), mobi6ExtractOpts{maxTotalBytes: 40}); !errors.Is(err, limits.ErrTooLarge) {
		t.Fatalf("expected ErrTooLarge for maxTotalBytes, got %v", err)
	}
}

func TestExtractNativeMOBI6_TestDocAlice(t *testing.T) {
	path := filepath.Join("..", "..", "test_doc", "mobi_Alice-in-Wonderland.mobi")
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Skip("test_doc/mobi_Alice-in-Wonderland.mobi not present")
	}

	c, err := openContainerPath(path)
	if err != nil {
		t.Fatalf("openContainerPath: %v", err)
	}
	defer func() { _ = c.Close() }()

	outDir := t.TempDir()
	book, err := extractNativeMOBI6(c, path, outDir)
	if err != nil {
		t.Fatalf("extractNativeMOBI6: %v", err)
	}
	if strings.TrimSpace(book.Title) == "" {
		t.Fatal("expected non-empty book.Title")
	}
	if strings.TrimSpace(book.Language) == "" {
		t.Fatal("expected non-empty book.Language")
	}
	if len(book.Spine) < 2 {
		t.Fatalf("expected multiple spine chapters, got %d", len(book.Spine))
	}
	if len(book.TOC) == 0 {
		t.Fatal("expected non-empty book.TOC")
	}

	var hasCover bool
	for _, item := range book.Manifest {
		if item.Properties == "cover-image" {
			fi, err := os.Stat(filepath.Join(outDir, item.Href))
			if err != nil || fi.Size() == 0 {
				t.Fatalf("cover %s missing or empty: err=%v", item.Href, err)
			}
			hasCover = true
		}
	}
	if !hasCover {
		t.Fatal("expected extracted cover-image manifest item")
	}

	chapterHTML := make(map[string]string, len(book.Spine))
	for _, href := range book.SpineHrefs() {
		data, err := os.ReadFile(filepath.Join(outDir, href))
		if err != nil {
			t.Fatalf("missing chapter %s: %v", href, err)
		}
		text := string(data)
		low := strings.ToLower(text)
		if !strings.Contains(low, `<meta charset="utf-8"`) {
			t.Fatalf("chapter %s missing UTF-8 meta tag", href)
		}
		for _, forbidden := range []string{"filepos=", "recindex=", "<mbp:pagebreak", "<pagebreak"} {
			if strings.Contains(low, forbidden) {
				t.Fatalf("chapter %s still contains %q", href, forbidden)
			}
		}
		chapterHTML[href] = text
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
