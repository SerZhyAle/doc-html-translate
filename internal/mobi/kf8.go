package mobi

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"doc-html-translate/internal/epub"
	"doc-html-translate/internal/fsutil"
	"doc-html-translate/internal/limits"
	"doc-html-translate/internal/logging"

	gohtml "golang.org/x/net/html"
)

type kf8FDSTEntry struct {
	Start uint32
	End   uint32
}

type kf8SkelEntry struct {
	Index   int
	Name    string
	NumFrag uint32
	Offset  uint32
	Length  uint32
}

type kf8FragEntry struct {
	InsertOffset uint64
	Selector     string
	Index        uint32
	Offset       uint32
	Length       uint32
}

type kf8Section struct {
	Skel        kf8SkelEntry
	Frags       []kf8FragEntry
	ChapterHref string
	TotalLen    uint64
}

type kf8GuideEntry struct {
	Label string
	Types []string
	FID   uint32
	Off   uint32
	HasID bool
}

type kf8PosKey struct {
	FID uint32
	Off uint32
}

type kf8PosTarget struct {
	Href string
	Frag string
}

type kf8Piece struct {
	fragIdx int // -1 for skeleton bytes, 0..len(frags)-1 for fragment k
	origOff int // starting byte offset inside the original fragment/skeleton
	data    []byte
}

var (
	kf8AttrRe       = regexp.MustCompile(`(?i)\s+([a-z_:][a-z0-9_.:-]*)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>` + "`" + `]+))`)
	kf8IDAttrRe     = regexp.MustCompile(`(?i)\sid\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	kf8SafeIDCharRe = regexp.MustCompile(`[^A-Za-z0-9_.:-]+`)
)

// extractNativeKF8 extracts a DRM-free KF8/AZW3 (or combo MOBI6/KF8) container
// into normalized UTF-8 HTML5 chapters, extracted media/styles, and an epub.Book
// TOC without invoking Calibre.
func extractNativeKF8(c *mobiContainer, sourcePath, outputDir string) (*epub.Book, error) {
	if c == nil || !c.isKF8 || c.kf8 == nil {
		return nil, fmt.Errorf("%w: container is not KF8", ErrInvalidMOBI)
	}
	if c.kf8.SKEL == noOffset || c.kf8.FRAG == noOffset {
		return nil, fmt.Errorf("%w: KF8 missing SKEL or FRAG index", ErrInvalidMOBI)
	}
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return nil, fmt.Errorf("create output dir: %w", err)
	}

	fdst, err := kf8ParseFDST(c)
	if err != nil {
		return nil, err
	}

	rawText, err := kf8LoadTextStream(c, limits.MaxTextInputBytes)
	if err != nil {
		return nil, err
	}

	sections, err := kf8ParseSkelFrag(c)
	if err != nil {
		return nil, err
	}

	chapterNames := make([]string, len(sections))
	type fidLoc struct {
		secIdx  int
		fragIdx int
	}
	fidMap := make(map[uint32]fidLoc)
	for i := range sections {
		sections[i].ChapterHref = fmt.Sprintf("chapter_%03d.html", i+1)
		chapterNames[i] = sections[i].ChapterHref
		for k, frag := range sections[i].Frags {
			if _, exists := fidMap[frag.Index]; !exists {
				fidMap[frag.Index] = fidLoc{secIdx: i, fragIdx: k}
			}
		}
	}

	ncxItems, err := c.parseNCX()
	if err != nil {
		logging.Errorf("WARNING: KF8 NCX parse skipped: %v\n", err)
		ncxItems = nil
	}
	guide := kf8ParseGuide(c)

	// Collect every referenced (fid, off) pair from NCX, guide, skeletons, fragments, and HTML flows.
	posRefsBySec := make(map[int]map[int][]uint32) // secIdx -> fragIdx -> offsets
	addPosRef := func(fid, off uint32) {
		loc, ok := fidMap[fid]
		if !ok {
			return
		}
		if posRefsBySec[loc.secIdx] == nil {
			posRefsBySec[loc.secIdx] = make(map[int][]uint32)
		}
		posRefsBySec[loc.secIdx][loc.fragIdx] = append(posRefsBySec[loc.secIdx][loc.fragIdx], off)
	}
	var walkNCX func([]ncxItem)
	walkNCX = func(items []ncxItem) {
		for _, it := range items {
			if len(it.Pos) >= 2 {
				addPosRef(it.Pos[0], it.Pos[1])
			} else if len(it.Pos) == 1 {
				addPosRef(it.Pos[0], 0)
			}
			if len(it.Children) > 0 {
				walkNCX(it.Children)
			}
		}
	}
	walkNCX(ncxItems)
	for _, g := range guide {
		if g.HasID {
			addPosRef(g.FID, g.Off)
		}
	}
	for _, m := range kf8PosInlineRe.FindAllSubmatch(rawText, -1) {
		fv, err1 := strconv.ParseUint(string(m[1]), 32, 32)
		ov, err2 := strconv.ParseUint(string(m[2]), 32, 32)
		if err1 == nil && err2 == nil {
			addPosRef(uint32(fv), uint32(ov))
		}
	}

	// Pass 1: assemble each section's exact byte slices, inject/resolve anchor IDs, and
	// collect the complete (fid, off) -> chapter#frag map before rendering any links.
	posTargets := make(map[kf8PosKey]kf8PosTarget)
	assembledSections := make([][]byte, len(sections))
	for i := range sections {
		sec := &sections[i]
		assembled, err := kf8AssembleSection(sec, rawText, c.mobi.Encoding == encodingUTF8, posRefsBySec[i], posTargets)
		if err != nil {
			return nil, err
		}
		assembledSections[i] = assembled
	}

	posResolver := func(fid, off uint32) (string, bool) {
		t, ok := posTargets[kf8PosKey{FID: fid, Off: off}]
		if !ok {
			return "", false
		}
		if t.Frag != "" {
			return epub.URLPath(t.Href) + "#" + t.Frag, true
		}
		return epub.URLPath(t.Href), true
	}

	meta := c.metadata()
	title := strings.TrimSpace(meta.Title)
	if title == "" {
		base := filepath.Base(sourcePath)
		title = strings.TrimSuffix(base, filepath.Ext(base))
	}

	resolver := newKF8ResourceResolver(c, rawText, fdst, outputDir, meta.Language, chapterNames)
	resolver.posResolver = posResolver

	book := &epub.Book{
		Title:    title,
		BasePath: "",
		Language: meta.Language,
	}

	// Pass 2: decode, parse, rewrite resources/links, normalize HTML5, and write atomically.
	for i, sec := range sections {
		decoded := c.decode(assembledSections[i])
		htmlBytes := kf8XHTMLToHTMLSyntax([]byte(decoded))
		doc, err := gohtml.Parse(bytes.NewReader(htmlBytes))
		if err != nil {
			return nil, fmt.Errorf("parse KF8 section %d: %w", i, err)
		}
		if err := resolver.rewriteDOM(doc, posResolver); err != nil {
			return nil, err
		}
		kf8UnwrapCoverSVGs(doc)
		kf8NormalizeDocumentHead(doc, book.Language)

		var buf bytes.Buffer
		buf.Grow(len(htmlBytes) + len(htmlBytes)/8)
		if err := gohtml.Render(&buf, doc); err != nil {
			return nil, fmt.Errorf("render KF8 section %d: %w", i, err)
		}
		dst := filepath.Join(outputDir, sec.ChapterHref)
		if err := fsutil.WriteFile(dst, buf.Bytes(), 0o644); err != nil {
			return nil, fmt.Errorf("write KF8 section %s: %w", sec.ChapterHref, err)
		}
		id := strings.TrimSuffix(sec.ChapterHref, ".html")
		book.Manifest = append(book.Manifest, epub.ManifestItem{
			ID:        id,
			Href:      sec.ChapterHref,
			MediaType: "text/html",
		})
		book.Spine = append(book.Spine, epub.SpineItem{IDRef: id})
	}
	book.Manifest = append(book.Manifest, resolver.assets...)

	// Build TOC from NCX; fall back to guide "toc" chapter links when NCX is empty.
	book.TOC = kf8BuildTOC(ncxItems, sections, posTargets)
	if len(book.TOC) == 0 {
		book.TOC = kf8FallbackGuideTOC(guide, posTargets, outputDir)
	}

	return book, nil
}

func kf8ParseFDST(c *mobiContainer) ([]kf8FDSTEntry, error) {
	if c.kf8.FDST == noOffset {
		return nil, nil
	}
	buf, err := c.loadRecord(int(c.kf8.FDST))
	if err != nil {
		return nil, nil
	}
	if len(buf) < 12 || string(buf[0:4]) != "FDST" {
		return nil, nil
	}
	secStart := binary.BigEndian.Uint32(buf[4:8])
	if secStart < 12 {
		secStart = 12
	}
	numEntries := binary.BigEndian.Uint32(buf[8:12])
	if err := limits.CheckArchive(int(numEntries), 0); err != nil {
		return nil, err
	}
	if uint64(secStart)+uint64(numEntries)*8 > uint64(len(buf)) {
		return nil, fmt.Errorf("%w: truncated FDST table (%d entries in %d bytes)", ErrInvalidMOBI, numEntries, len(buf))
	}
	entries := make([]kf8FDSTEntry, numEntries)
	for i := uint32(0); i < numEntries; i++ {
		off := int(secStart) + int(i)*8
		start := binary.BigEndian.Uint32(buf[off : off+4])
		end := binary.BigEndian.Uint32(buf[off+4 : off+8])
		if end < start {
			return nil, fmt.Errorf("%w: invalid FDST entry %d range [%d, %d)", ErrInvalidMOBI, i, start, end)
		}
		entries[i] = kf8FDSTEntry{Start: start, End: end}
	}
	return entries, nil
}

func kf8LoadTextStream(c *mobiContainer, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 {
		maxBytes = limits.MaxTextInputBytes
	}
	count := int(c.palmdoc.NumTextRecords)
	if count == 0 {
		return nil, fmt.Errorf("%w: KF8 has zero text records", ErrInvalidMOBI)
	}
	if err := limits.CheckArchive(count, 0); err != nil {
		return nil, err
	}
	var out []byte
	for i := 0; i < count; i++ {
		chunk, err := c.loadTextRecord(i)
		if err != nil {
			return nil, fmt.Errorf("load KF8 text record %d: %w", i, err)
		}
		if int64(len(out))+int64(len(chunk)) > maxBytes {
			return nil, limits.EntryTooLarge("KF8 text stream", maxBytes)
		}
		out = append(out, chunk...)
	}
	return out, nil
}

func kf8ParseSkelFrag(c *mobiContainer) ([]kf8Section, error) {
	skelData, err := parseIndexData(int(c.kf8.SKEL), c.loadRecord, c.dec)
	if err != nil {
		return nil, fmt.Errorf("parse KF8 SKEL index: %w", err)
	}
	fragData, err := parseIndexData(int(c.kf8.FRAG), c.loadRecord, c.dec)
	if err != nil {
		return nil, fmt.Errorf("parse KF8 FRAG index: %w", err)
	}

	skelTable := make([]kf8SkelEntry, len(skelData.Table))
	for i, row := range skelData.Table {
		pos := row.Tags[6]
		if len(pos) < 2 {
			return nil, fmt.Errorf("%w: SKEL entry %d missing offset/length tag 6", ErrInvalidMOBI, i)
		}
		var numFrag uint32
		if vals := row.Tags[1]; len(vals) > 0 {
			numFrag = vals[0]
		}
		skelTable[i] = kf8SkelEntry{
			Index:   i,
			Name:    row.Name,
			NumFrag: numFrag,
			Offset:  pos[0],
			Length:  pos[1],
		}
	}

	fragTable := make([]kf8FragEntry, len(fragData.Table))
	for i, row := range fragData.Table {
		pos := row.Tags[6]
		if len(pos) < 2 {
			return nil, fmt.Errorf("%w: FRAG entry %d missing offset/length tag 6", ErrInvalidMOBI, i)
		}
		insertOff, err := strconv.ParseUint(strings.TrimSpace(row.Name), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%w: FRAG entry %d invalid insertOffset %q", ErrInvalidMOBI, i, row.Name)
		}
		var sel string
		if vals := row.Tags[2]; len(vals) > 0 {
			sel = fragData.CNCX[vals[0]]
		}
		fid := uint32(i)
		if vals := row.Tags[4]; len(vals) > 0 {
			fid = vals[0]
		}
		fragTable[i] = kf8FragEntry{
			InsertOffset: insertOff,
			Selector:     sel,
			Index:        fid,
			Offset:       pos[0],
			Length:       pos[1],
		}
	}

	var sections []kf8Section
	fragCursor := 0
	for _, skel := range skelTable {
		nextCursor := fragCursor + int(skel.NumFrag)
		if nextCursor > len(fragTable) {
			return nil, fmt.Errorf("%w: SKEL entry %d requests %d fragments past end (%d)", ErrInvalidMOBI, skel.Index, skel.NumFrag, len(fragTable))
		}
		frags := fragTable[fragCursor:nextCursor]
		fragCursor = nextCursor
		if len(frags) == 0 {
			continue // non-linear placeholder
		}
		totalLen := uint64(skel.Length)
		for _, f := range frags {
			totalLen += uint64(f.Length)
		}
		sections = append(sections, kf8Section{
			Skel:     skel,
			Frags:    frags,
			TotalLen: totalLen,
		})
	}
	if len(sections) == 0 {
		return nil, fmt.Errorf("%w: KF8 contains no linear sections", ErrInvalidMOBI)
	}
	if err := limits.CheckArchive(len(sections), 0); err != nil {
		return nil, err
	}
	return sections, nil
}

func kf8ParseGuide(c *mobiContainer) []kf8GuideEntry {
	if c.kf8.Guide == noOffset {
		return nil
	}
	data, err := parseIndexData(int(c.kf8.Guide), c.loadRecord, c.dec)
	if err != nil {
		logging.Errorf("WARNING: KF8 guide parse skipped: %v\n", err)
		return nil
	}
	out := make([]kf8GuideEntry, 0, len(data.Table))
	for _, row := range data.Table {
		entry := kf8GuideEntry{
			Types: strings.Fields(row.Name),
		}
		if vals := row.Tags[1]; len(vals) > 0 {
			entry.Label = html.UnescapeString(data.CNCX[vals[0]])
		}
		switch {
		case len(row.Tags[6]) >= 2:
			entry.FID, entry.Off, entry.HasID = row.Tags[6][0], row.Tags[6][1], true
		case len(row.Tags[6]) == 1:
			entry.FID, entry.Off, entry.HasID = row.Tags[6][0], 0, true
		case len(row.Tags[3]) >= 1:
			entry.FID, entry.Off, entry.HasID = row.Tags[3][0], 0, true
		}
		out = append(out, entry)
	}
	return out
}

func kf8AssembleSection(sec *kf8Section, rawText []byte, isUTF8 bool, refsByFrag map[int][]uint32, posTargets map[kf8PosKey]kf8PosTarget) ([]byte, error) {
	skelStart := uint64(sec.Skel.Offset)
	skelLen := uint64(sec.Skel.Length)
	if skelStart+skelLen > uint64(len(rawText)) {
		return nil, fmt.Errorf("%w: SKEL %d range [%d, %d) out of bounds (%d)", ErrInvalidMOBI, sec.Skel.Index, skelStart, skelStart+skelLen, len(rawText))
	}
	if sec.TotalLen > uint64(limits.MaxTextInputBytes) {
		return nil, limits.EntryTooLarge(fmt.Sprintf("KF8 section %s", sec.ChapterHref), limits.MaxTextInputBytes)
	}

	skelData := make([]byte, int(skelLen))
	copy(skelData, rawText[int(skelStart):int(skelStart+skelLen)])
	pieces := []kf8Piece{{fragIdx: -1, origOff: 0, data: skelData}}
	totalOrigLen := int(skelLen)

	for k, frag := range sec.Frags {
		fragStart := skelStart + skelLen + uint64(frag.Offset)
		fragEnd := fragStart + uint64(frag.Length)
		if fragEnd > uint64(len(rawText)) {
			return nil, fmt.Errorf("%w: FRAG %d range [%d, %d) out of bounds (%d)", ErrInvalidMOBI, frag.Index, fragStart, fragEnd, len(rawText))
		}
		if frag.InsertOffset < skelStart {
			return nil, fmt.Errorf("%w: FRAG %d insertOffset %d precedes SKEL offset %d", ErrInvalidMOBI, frag.Index, frag.InsertOffset, skelStart)
		}
		rel := int(frag.InsertOffset - skelStart)
		if rel > totalOrigLen {
			return nil, fmt.Errorf("%w: FRAG %d insertOffset %d exceeds assembled length %d", ErrInvalidMOBI, frag.Index, rel, totalOrigLen)
		}
		fragData := make([]byte, int(frag.Length))
		copy(fragData, rawText[int(fragStart):int(fragEnd)])
		pieces = kf8SplicePiece(pieces, rel, kf8Piece{fragIdx: k, origOff: 0, data: fragData})
		totalOrigLen += len(fragData)
	}

	// Collect existing IDs across the whole section so injected IDs never collide.
	usedIDs := make(map[string]bool)
	for _, p := range pieces {
		for _, m := range kf8IDAttrRe.FindAllSubmatch(p.data, -1) {
			id := string(m[1])
			if id == "" {
				id = string(m[2])
			}
			if id != "" {
				usedIDs[id] = true
			}
		}
	}

	// Apply anchor/ID injections per fragment in descending offset order so earlier offsets stay exact.
	if len(refsByFrag) > 0 {
		for k, offs := range refsByFrag {
			if k < 0 || k >= len(sec.Frags) || len(offs) == 0 {
				continue
			}
			frag := sec.Frags[k]
			uniq := make(map[uint32]struct{}, len(offs))
			var sortedOffs []uint32
			for _, off := range offs {
				if _, seen := uniq[off]; !seen {
					uniq[off] = struct{}{}
					sortedOffs = append(sortedOffs, off)
				}
			}
			sort.Slice(sortedOffs, func(a, b int) bool { return sortedOffs[a] > sortedOffs[b] })

			for _, off := range sortedOffs {
				fragLen := uint32(frag.Length)
				clamped := off
				if clamped > fragLen {
					clamped = fragLen
				}
				pIdx := kf8FindPieceForFragOffset(pieces, k, int(clamped))
				if pIdx < 0 {
					continue
				}
				localOff := int(clamped) - pieces[pIdx].origOff
				if localOff < 0 {
					localOff = 0
				}
				if localOff > len(pieces[pIdx].data) {
					localOff = len(pieces[pIdx].data)
				}
				if isUTF8 {
					for localOff > 0 && localOff < len(pieces[pIdx].data) && !utf8.RuneStart(pieces[pIdx].data[localOff]) {
						localOff--
					}
				}
				newData, targetFrag := kf8ResolveOrInjectAnchor(pieces[pIdx].data, localOff, frag.Index, off, k == 0 && off == 0, usedIDs)
				pieces[pIdx].data = newData
				posTargets[kf8PosKey{FID: frag.Index, Off: off}] = kf8PosTarget{
					Href: sec.ChapterHref,
					Frag: targetFrag,
				}
			}
		}
	}

	var out bytes.Buffer
	totalOut := 0
	for _, p := range pieces {
		totalOut += len(p.data)
	}
	out.Grow(totalOut)
	for _, p := range pieces {
		out.Write(p.data)
	}
	return out.Bytes(), nil
}

func kf8SplicePiece(pieces []kf8Piece, offset int, insert kf8Piece) []kf8Piece {
	pos := 0
	for i, p := range pieces {
		end := pos + len(p.data)
		if offset == pos {
			out := make([]kf8Piece, 0, len(pieces)+1)
			out = append(out, pieces[:i]...)
			out = append(out, insert)
			out = append(out, pieces[i:]...)
			return out
		}
		if offset < end {
			splitAt := offset - pos
			left := kf8Piece{fragIdx: p.fragIdx, origOff: p.origOff, data: p.data[:splitAt]}
			right := kf8Piece{fragIdx: p.fragIdx, origOff: p.origOff + splitAt, data: p.data[splitAt:]}
			out := make([]kf8Piece, 0, len(pieces)+2)
			out = append(out, pieces[:i]...)
			out = append(out, left, insert, right)
			out = append(out, pieces[i+1:]...)
			return out
		}
		pos = end
	}
	return append(pieces, insert)
}

func kf8FindPieceForFragOffset(pieces []kf8Piece, fragIdx, off int) int {
	last := -1
	for i, p := range pieces {
		if p.fragIdx != fragIdx {
			continue
		}
		last = i
		// Use origOff + len(p.data) only when still matching original boundaries (injections
		// grow p.data, and we process offsets strictly descending so earlier pieces stay untouched).
		end := p.origOff + len(p.data)
		if off >= p.origOff && off < end {
			return i
		}
	}
	return last
}

// kf8ResolveOrInjectAnchor inspects piece bytes at localOff to reuse an existing
// id/name/aid attribute when present, inject an id onto the target start tag, or
// plant an <a id="kf8pos_..."></a> anchor in text.
func kf8ResolveOrInjectAnchor(data []byte, localOff int, fid, rawOff uint32, isChapterStart bool, usedIDs map[string]bool) ([]byte, string) {
	if tagStart, tagEnd, ok := kf8LocateTargetStartTag(data, localOff); ok {
		tag := data[tagStart:tagEnd]
		if existingID, existingName, existingAID := kf8ParseTagIDs(tag); existingID != "" {
			return data, existingID
		} else if existingName != "" {
			if !usedIDs[existingName] {
				usedIDs[existingName] = true
				return kf8InjectIDAttr(data, tagEnd, existingName), existingName
			}
			return data, existingName
		} else if existingAID != "" {
			chosen := kf8AllocUniqueID(existingAID, fid, rawOff, usedIDs)
			return kf8InjectIDAttr(data, tagEnd, chosen), chosen
		}
		if isChapterStart {
			return data, ""
		}
		chosen := kf8AllocUniqueID("", fid, rawOff, usedIDs)
		return kf8InjectIDAttr(data, tagEnd, chosen), chosen
	}
	if isChapterStart {
		return data, ""
	}
	safeOff := kf8SnapOutsideEntity(data, localOff)
	chosen := kf8AllocUniqueID("", fid, rawOff, usedIDs)
	anchor := []byte(fmt.Sprintf(`<a id="%s"></a>`, chosen))
	out := make([]byte, 0, len(data)+len(anchor))
	out = append(out, data[:safeOff]...)
	out = append(out, anchor...)
	out = append(out, data[safeOff:]...)
	return out, chosen
}

// kf8LocateTargetStartTag finds a start tag containing pos or immediately following
// ASCII whitespace at pos. End tags (</..), declarations (<!..), and PIs (<?..) are skipped.
func kf8LocateTargetStartTag(data []byte, pos int) (start, end int, ok bool) {
	// Check if pos lies inside an existing <tag ...>.
	prevLT := bytes.LastIndexByte(data[:pos], '<')
	if prevLT >= 0 {
		prevGT := bytes.LastIndexByte(data[:pos], '>')
		if prevLT > prevGT {
			if closeIdx := bytes.IndexByte(data[prevLT:], '>'); closeIdx > 1 {
				candEnd := prevLT + closeIdx + 1
				if kf8IsStartTag(data[prevLT:candEnd]) {
					return prevLT, candEnd, true
				}
			}
		}
	}
	// Check if pos immediately precedes (after whitespace) a start tag.
	i := pos
	for i < len(data) && kf8IsHTMLSpace(data[i]) {
		i++
	}
	if i < len(data) && data[i] == '<' {
		if closeIdx := bytes.IndexByte(data[i:], '>'); closeIdx > 1 {
			candEnd := i + closeIdx + 1
			if kf8IsStartTag(data[i:candEnd]) {
				return i, candEnd, true
			}
		}
	}
	return 0, 0, false
}

func kf8IsStartTag(tag []byte) bool {
	if len(tag) < 3 || tag[0] != '<' || tag[len(tag)-1] != '>' {
		return false
	}
	next := tag[1]
	return (next >= 'a' && next <= 'z') || (next >= 'A' && next <= 'Z')
}

func kf8ParseTagIDs(tag []byte) (id, name, aid string) {
	for _, m := range kf8AttrRe.FindAllSubmatch(tag, -1) {
		key := strings.ToLower(string(m[1]))
		val := string(m[2])
		if val == "" {
			val = string(m[3])
		}
		if val == "" {
			val = string(m[4])
		}
		val = strings.TrimSpace(val)
		if val == "" || strings.ContainsAny(val, " \t\r\n\f") {
			continue
		}
		switch key {
		case "id":
			if id == "" {
				id = val
			}
		case "name":
			if name == "" {
				name = val
			}
		case "aid":
			if aid == "" {
				aid = val
			}
		}
	}
	return id, name, aid
}

func kf8InjectIDAttr(data []byte, tagEnd int, id string) []byte {
	insertAt := tagEnd - 1
	if insertAt > 0 && data[insertAt-1] == '/' {
		insertAt--
	}
	attr := []byte(fmt.Sprintf(` id="%s"`, html.EscapeString(id)))
	out := make([]byte, 0, len(data)+len(attr))
	out = append(out, data[:insertAt]...)
	out = append(out, attr...)
	out = append(out, data[insertAt:]...)
	return out
}

func kf8AllocUniqueID(preferred string, fid, off uint32, usedIDs map[string]bool) string {
	var base string
	if preferred != "" {
		clean := kf8SafeIDCharRe.ReplaceAllString(preferred, "_")
		if clean != "" {
			if !usedIDs[preferred] && clean == preferred {
				usedIDs[preferred] = true
				return preferred
			}
			base = "kf8aid_" + clean
		}
	}
	if base == "" {
		base = fmt.Sprintf("kf8pos_%d_%d", fid, off)
	}
	candidate := base
	for n := 2; usedIDs[candidate]; n++ {
		candidate = fmt.Sprintf("%s_%d", base, n)
	}
	usedIDs[candidate] = true
	return candidate
}

func kf8SnapOutsideEntity(data []byte, pos int) int {
	if pos <= 0 || pos >= len(data) {
		return pos
	}
	limit := pos - 12
	if limit < 0 {
		limit = 0
	}
	for i := pos - 1; i >= limit; i-- {
		if data[i] == ';' || data[i] == '<' || kf8IsHTMLSpace(data[i]) {
			return pos
		}
		if data[i] == '&' {
			return i
		}
	}
	return pos
}

func kf8BuildTOC(items []ncxItem, sections []kf8Section, posTargets map[kf8PosKey]kf8PosTarget) []epub.TOCEntry {
	if len(items) == 0 {
		return nil
	}
	var convert func([]ncxItem) []epub.TOCEntry
	convert = func(list []ncxItem) []epub.TOCEntry {
		var out []epub.TOCEntry
		for _, it := range list {
			label := strings.Join(strings.Fields(html.UnescapeString(it.Label)), " ")
			children := convert(it.Children)
			href := ""
			switch {
			case len(it.Pos) >= 2:
				if t, ok := posTargets[kf8PosKey{FID: it.Pos[0], Off: it.Pos[1]}]; ok {
					href = kf8FormatTargetHref(t)
				}
			case len(it.Pos) == 1:
				if t, ok := posTargets[kf8PosKey{FID: it.Pos[0], Off: 0}]; ok {
					href = kf8FormatTargetHref(t)
				}
			}
			if href == "" && it.HasOffset {
				for _, sec := range sections {
					start := uint64(sec.Skel.Offset)
					if uint64(it.Offset) >= start && uint64(it.Offset) < start+sec.TotalLen {
						href = epub.URLPath(sec.ChapterHref)
						break
					}
				}
			}
			if href == "" && len(children) == 0 {
				continue
			}
			out = append(out, epub.TOCEntry{
				Title:    label,
				Href:     href,
				Children: children,
			})
		}
		return out
	}
	return convert(items)
}

func kf8FormatTargetHref(t kf8PosTarget) string {
	if t.Frag != "" {
		return epub.URLPath(t.Href) + "#" + t.Frag
	}
	return epub.URLPath(t.Href)
}

func kf8FallbackGuideTOC(guide []kf8GuideEntry, posTargets map[kf8PosKey]kf8PosTarget, outputDir string) []epub.TOCEntry {
	var tocHref string
	for _, g := range guide {
		isTOC := false
		for _, t := range g.Types {
			if strings.EqualFold(t, "toc") {
				isTOC = true
				break
			}
		}
		if isTOC && g.HasID {
			if target, ok := posTargets[kf8PosKey{FID: g.FID, Off: g.Off}]; ok {
				tocHref = target.Href
				break
			}
		}
	}
	if tocHref == "" {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(outputDir, tocHref))
	if err != nil {
		return nil
	}
	doc, err := gohtml.Parse(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	var entries []epub.TOCEntry
	var walk func(*gohtml.Node)
	walk = func(n *gohtml.Node) {
		if n.Type == gohtml.ElementNode && n.Data == "a" {
			href := ""
			for _, a := range n.Attr {
				if a.Namespace == "" && a.Key == "href" {
					href = strings.TrimSpace(a.Val)
					break
				}
			}
			if strings.HasPrefix(href, "chapter_") {
				var sb strings.Builder
				var collect func(*gohtml.Node)
				collect = func(ch *gohtml.Node) {
					if ch.Type == gohtml.TextNode {
						for _, f := range strings.Fields(ch.Data) {
							if sb.Len() > 0 {
								sb.WriteByte(' ')
							}
							sb.WriteString(f)
						}
					}
					for c := ch.FirstChild; c != nil; c = c.NextSibling {
						collect(c)
					}
				}
				collect(n)
				if label := sb.String(); label != "" {
					entries = append(entries, epub.TOCEntry{Title: label, Href: href})
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return entries
}

func isLimitsErr(err error) bool {
	return errors.Is(err, limits.ErrTooLarge)
}
