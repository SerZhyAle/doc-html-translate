package mobi

import (
	"bytes"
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
	"golang.org/x/net/html/atom"
)

var (
	mobi6PagebreakOpenRe  = regexp.MustCompile(`(?i)<\s*(?:mbp:)?pagebreak\b[^>]*>`)
	mobi6PagebreakCloseRe = regexp.MustCompile(`(?i)</\s*(?:mbp:)?pagebreak\s*>`)
	mobi6ReferenceTagRe   = regexp.MustCompile(`(?i)<reference\b[^>]*>`)
	mobi6FileposAttrRe    = regexp.MustCompile(`(?i)<[^<>]+\bfilepos\s*=\s*(?:"\s*(\d+)\s*"|'\s*(\d+)\s*'|(\d+))[^<>]*>`)
	mobi6FileposHrefRe    = regexp.MustCompile(`(?i)\bhref\s*=\s*(?:"\s*filepos:(\d+)\s*"|'\s*filepos:(\d+)\s*'|filepos:(\d+))`)
	mobi6ExistingIDRe     = regexp.MustCompile(`(?i)\bid\s*=\s*(?:"(filepos\d+)"|'(filepos\d+)'|(filepos\d+))`)
	mobi6BodyOpenRe       = regexp.MustCompile(`(?i)<body\b[^>]*>`)
	mobi6HeadCloseRe      = regexp.MustCompile(`(?i)</head\s*>`)
	mobi6HTMLOpenRe       = regexp.MustCompile(`(?i)<html\b[^>]*>`)
	mobi6BodyCloseRe      = regexp.MustCompile(`(?i)</body\s*>`)
	mobi6HTMLCloseRe      = regexp.MustCompile(`(?i)</html\s*>`)
)

const mobi6DefaultStyle = `blockquote{margin-block-start:0;margin-block-end:0;margin-inline-start:1em;margin-inline-end:0;}`

type mobi6ExtractOpts struct {
	maxTextBytes  int64
	maxAssetBytes int64
	maxTotalBytes uint64
}

type mobi6Section struct {
	Start       int
	End         int
	Raw         []byte
	ChapterHref string
}

type mobi6ExtractedResource struct {
	filename string
	failed   bool
}

type mobi6ResourceExtractor struct {
	c             *mobiContainer
	outputDir     string
	usedNames     map[string]bool
	cache         map[int]*mobi6ExtractedResource
	assets        []epub.ManifestItem
	writtenFiles  int
	writtenBytes  uint64
	maxAssetBytes int64
	maxTotalBytes uint64
}

type mobi6TOCNode struct {
	title    string
	href     string
	children []*mobi6TOCNode
}

// extractNativeMOBI6 extracts a DRM-free MOBI6 container into normalized UTF-8
// HTML5 chapters, extracted cover and embedded media resources, rewritten
// cross-chapter filepos links/anchors, and an epub.Book TOC without Calibre.
func extractNativeMOBI6(c *mobiContainer, sourcePath, outputDir string) (*epub.Book, error) {
	return extractNativeMOBI6WithOpts(c, sourcePath, outputDir, mobi6ExtractOpts{})
}

func extractNativeMOBI6WithOpts(c *mobiContainer, sourcePath, outputDir string, opts mobi6ExtractOpts) (*epub.Book, error) {
	if c == nil {
		return nil, fmt.Errorf("%w: nil MOBI6 container", ErrInvalidMOBI)
	}
	if c.isKF8 {
		return nil, fmt.Errorf("%w: container is KF8, not MOBI6", ErrInvalidMOBI)
	}
	if opts.maxTextBytes <= 0 {
		opts.maxTextBytes = limits.MaxTextInputBytes
	}
	if opts.maxAssetBytes <= 0 {
		opts.maxAssetBytes = limits.MaxTextInputBytes
	}
	if opts.maxTotalBytes == 0 {
		opts.maxTotalBytes = uint64(limits.MaxArchiveTotalBytes)
	}
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return nil, fmt.Errorf("create output dir: %w", err)
	}

	rawText, err := mobi6LoadTextStream(c, opts.maxTextBytes)
	if err != nil {
		return nil, err
	}

	sections, err := mobi6SplitSections(rawText, c.dec)
	if err != nil {
		return nil, err
	}

	ncxItems, err := c.parseNCX()
	if err != nil {
		logging.Errorf("WARNING: MOBI6 NCX parse skipped: %v\n", err)
		ncxItems = nil
	}

	tocGuideOffset, hasTOCGuidance := mobi6FindGuideTOCOffset(rawText, c.dec)

	neededOffsets := make(map[int]struct{})
	for _, m := range mobi6FileposAttrRe.FindAllSubmatch(rawText, -1) {
		if off, ok := mobi6ParseMatchInt(m[1:]); ok {
			neededOffsets[off] = struct{}{}
		}
	}
	for _, m := range mobi6FileposHrefRe.FindAllSubmatch(rawText, -1) {
		if off, ok := mobi6ParseMatchInt(m[1:]); ok {
			neededOffsets[off] = struct{}{}
		}
	}
	var walkNCX func([]ncxItem)
	walkNCX = func(items []ncxItem) {
		for _, it := range items {
			if it.HasOffset {
				neededOffsets[int(it.Offset)] = struct{}{}
			}
			if len(it.Children) > 0 {
				walkNCX(it.Children)
			}
		}
	}
	walkNCX(ncxItems)
	if hasTOCGuidance {
		neededOffsets[tocGuideOffset] = struct{}{}
	}

	offsetsBySec := make(map[int][]int)
	for off := range neededOffsets {
		secIdx, _ := mobi6FindSection(sections, off)
		offsetsBySec[secIdx] = append(offsetsBySec[secIdx], off)
	}

	resolveFilepos := func(offset int) string {
		secIdx, _ := mobi6FindSection(sections, offset)
		return fmt.Sprintf("%s#filepos%d", epub.URLPath(sections[secIdx].ChapterHref), offset)
	}

	reserved := make([]string, len(sections))
	for i := range sections {
		reserved[i] = sections[i].ChapterHref
	}

	extractor := newMOBI6ResourceExtractor(c, outputDir, reserved, opts.maxAssetBytes, opts.maxTotalBytes)
	if err := extractor.extractCover(); err != nil {
		return nil, err
	}

	meta := c.metadata()
	title := strings.TrimSpace(meta.Title)
	if title == "" {
		base := filepath.Base(sourcePath)
		title = strings.TrimSuffix(base, filepath.Ext(base))
	}

	book := &epub.Book{
		Title:    title,
		BasePath: "",
		Language: meta.Language,
	}

	ncxTOC := mobi6BuildNCXTOC(ncxItems, resolveFilepos)
	var guideTOC []epub.TOCEntry
	tocSecIdx := -1
	if hasTOCGuidance {
		tocSecIdx, _ = mobi6FindSection(sections, tocGuideOffset)
	}
	isUTF8 := c.mobi.Encoding == encodingUTF8

	for i, sec := range sections {
		anchored := mobi6PlantAnchors(sec.Raw, offsetsBySec[i], sec.Start, isUTF8)
		decoded := c.decode(anchored)
		stripped := mobi6StripPagebreaks(decoded)
		htmlBytes := kf8XHTMLToHTMLSyntax([]byte(stripped))

		doc, err := gohtml.Parse(bytes.NewReader(htmlBytes))
		if err != nil {
			return nil, fmt.Errorf("parse MOBI6 section %d: %w", i, err)
		}

		if len(ncxTOC) == 0 && hasTOCGuidance && i == tocSecIdx {
			guideTOC = mobi6ExtractGuideTOCFromDOM(doc, fmt.Sprintf("filepos%d", tocGuideOffset), resolveFilepos)
		}

		if err := mobi6RewriteDOM(doc, extractor, resolveFilepos); err != nil {
			return nil, err
		}
		kf8UnwrapCoverSVGs(doc)
		kf8NormalizeDocumentHead(doc, book.Language)
		mobi6EnsureDoctype(doc)
		mobi6InjectDefaultStyle(doc)

		var buf bytes.Buffer
		buf.Grow(len(htmlBytes) + len(htmlBytes)/8)
		if err := gohtml.Render(&buf, doc); err != nil {
			return nil, fmt.Errorf("render MOBI6 section %d: %w", i, err)
		}
		data := buf.Bytes()
		if err := extractor.checkWriteLimits(sec.ChapterHref, len(data), opts.maxTextBytes); err != nil {
			return nil, err
		}
		dst := filepath.Join(outputDir, sec.ChapterHref)
		if err := fsutil.WriteFile(dst, data, 0o644); err != nil {
			return nil, fmt.Errorf("write MOBI6 section %s: %w", sec.ChapterHref, err)
		}
		extractor.writtenFiles++
		extractor.writtenBytes += uint64(len(data))

		id := strings.TrimSuffix(sec.ChapterHref, ".html")
		book.Manifest = append(book.Manifest, epub.ManifestItem{
			ID:        id,
			Href:      sec.ChapterHref,
			MediaType: "text/html",
		})
		book.Spine = append(book.Spine, epub.SpineItem{IDRef: id})
	}

	book.Manifest = append(book.Manifest, extractor.assets...)
	if len(ncxTOC) > 0 {
		book.TOC = ncxTOC
	} else if len(guideTOC) > 0 {
		book.TOC = guideTOC
	}

	return book, nil
}

func mobi6LoadTextStream(c *mobiContainer, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 {
		maxBytes = limits.MaxTextInputBytes
	}
	count := int(c.palmdoc.NumTextRecords)
	if count == 0 {
		return nil, fmt.Errorf("%w: MOBI6 has zero text records", ErrInvalidMOBI)
	}
	if err := limits.CheckArchive(count, 0); err != nil {
		return nil, err
	}
	var out []byte
	for i := 0; i < count; i++ {
		chunk, err := c.loadTextRecord(i)
		if err != nil {
			return nil, fmt.Errorf("load MOBI6 text record %d: %w", i, err)
		}
		if int64(len(out))+int64(len(chunk)) > maxBytes {
			return nil, limits.EntryTooLarge("MOBI6 text stream", maxBytes)
		}
		out = append(out, chunk...)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: MOBI6 text stream is empty", ErrInvalidMOBI)
	}
	return out, nil
}

func mobi6SplitSections(rawText []byte, dec *mobiDecoder) ([]mobi6Section, error) {
	matches := mobi6PagebreakOpenRe.FindAllIndex(rawText, -1)
	starts := []int{0}
	for _, m := range matches {
		if m[0] > 0 {
			starts = append(starts, m[0])
		}
	}
	if err := limits.CheckArchive(len(starts), 0); err != nil {
		return nil, err
	}

	var sections []mobi6Section
	for i, start := range starts {
		end := len(rawText)
		if i+1 < len(starts) {
			end = starts[i+1]
		}
		chunk := rawText[start:end]
		if !mobi6HasVisibleContent(chunk, dec) {
			continue
		}
		sections = append(sections, mobi6Section{
			Start: start,
			End:   end,
			Raw:   chunk,
		})
	}
	if len(sections) == 0 {
		sections = []mobi6Section{{
			Start: 0,
			End:   len(rawText),
			Raw:   rawText,
		}}
	}
	for i := range sections {
		sections[i].ChapterHref = fmt.Sprintf("chapter_%03d.html", i+1)
	}
	return sections, nil
}

func mobi6HasVisibleContent(chunk []byte, dec *mobiDecoder) bool {
	decoded := dec.decode(chunk)
	stripped := mobi6StripPagebreaks(decoded)
	doc, err := gohtml.Parse(bytes.NewReader(kf8XHTMLToHTMLSyntax([]byte(stripped))))
	if err != nil {
		return strings.TrimSpace(stripped) != ""
	}
	body := kf8FindElement(doc, atom.Body)
	if body == nil {
		return false
	}
	var hasVisible func(*gohtml.Node) bool
	hasVisible = func(n *gohtml.Node) bool {
		switch n.Type {
		case gohtml.TextNode:
			return strings.TrimSpace(n.Data) != ""
		case gohtml.ElementNode:
			switch strings.ToLower(n.Data) {
			case "guide", "reference", "script", "style", "head", "title", "meta", "link":
				return false
			case "img", "svg", "video", "audio", "canvas", "object", "embed", "hr", "iframe", "math":
				return true
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if hasVisible(c) {
				return true
			}
		}
		return false
	}
	return hasVisible(body)
}

func mobi6StripPagebreaks(s string) string {
	s = mobi6PagebreakOpenRe.ReplaceAllString(s, "")
	return mobi6PagebreakCloseRe.ReplaceAllString(s, "")
}

func mobi6FindGuideTOCOffset(rawText []byte, dec *mobiDecoder) (int, bool) {
	for _, rawTag := range mobi6ReferenceTagRe.FindAll(rawText, -1) {
		tag := dec.decode(rawTag)
		var refType, refFilepos string
		for _, m := range kf8AttrRe.FindAllStringSubmatch(tag, -1) {
			key := strings.ToLower(m[1])
			val := m[2]
			if val == "" {
				val = m[3]
			}
			if val == "" {
				val = m[4]
			}
			val = strings.TrimSpace(val)
			switch key {
			case "type":
				refType = val
			case "filepos":
				refFilepos = val
			}
		}
		if refFilepos == "" {
			continue
		}
		isTOC := false
		for _, tok := range strings.Fields(refType) {
			if strings.EqualFold(tok, "toc") {
				isTOC = true
				break
			}
		}
		if !isTOC {
			continue
		}
		off, err := strconv.Atoi(refFilepos)
		if err == nil && off >= 0 {
			return off, true
		}
	}
	return 0, false
}

func mobi6ParseMatchInt(groups [][]byte) (int, bool) {
	for _, g := range groups {
		if len(g) == 0 {
			continue
		}
		v, err := strconv.Atoi(string(g))
		if err == nil && v >= 0 {
			return v, true
		}
	}
	return 0, false
}

func mobi6FindSection(sections []mobi6Section, offset int) (secIdx, localOff int) {
	if len(sections) == 0 {
		return 0, 0
	}
	if offset < 0 {
		return 0, 0
	}
	for i, sec := range sections {
		if offset < sec.End {
			local := offset - sec.Start
			if local < 0 {
				local = 0
			}
			return i, local
		}
	}
	last := len(sections) - 1
	return last, len(sections[last].Raw)
}

func newMOBI6ResourceExtractor(c *mobiContainer, outputDir string, reserved []string, maxAssetBytes int64, maxTotalBytes uint64) *mobi6ResourceExtractor {
	used := make(map[string]bool, len(reserved)+1)
	used["index.html"] = true
	for _, name := range reserved {
		used[strings.ToLower(name)] = true
	}
	return &mobi6ResourceExtractor{
		c:             c,
		outputDir:     outputDir,
		usedNames:     used,
		cache:         make(map[int]*mobi6ExtractedResource),
		maxAssetBytes: maxAssetBytes,
		maxTotalBytes: maxTotalBytes,
	}
}

func (r *mobi6ResourceExtractor) allocName(base, ext string) string {
	candidate := base + ext
	for n := 2; r.usedNames[strings.ToLower(candidate)]; n++ {
		candidate = fmt.Sprintf("%s_%d%s", base, n, ext)
	}
	r.usedNames[strings.ToLower(candidate)] = true
	return candidate
}

func (r *mobi6ResourceExtractor) checkWriteLimits(name string, size int, entryCap int64) error {
	if entryCap > 0 && int64(size) > entryCap {
		return limits.EntryTooLarge(name, entryCap)
	}
	if r.maxTotalBytes > 0 && r.writtenBytes+uint64(size) > r.maxTotalBytes {
		return limits.EntryTooLarge("MOBI6 extracted output", int64(r.maxTotalBytes))
	}
	return limits.CheckArchive(r.writtenFiles+1, r.writtenBytes+uint64(size))
}

func (r *mobi6ResourceExtractor) writeAsset(base, ext, mediaType, props string, data []byte) (string, error) {
	name := r.allocName(base, ext)
	if err := r.checkWriteLimits(name, len(data), r.maxAssetBytes); err != nil {
		return "", err
	}
	dst := filepath.Join(r.outputDir, name)
	if err := fsutil.WriteFile(dst, data, 0o644); err != nil {
		return "", fmt.Errorf("write MOBI6 resource %s: %w", name, err)
	}
	r.writtenFiles++
	r.writtenBytes += uint64(len(data))
	r.assets = append(r.assets, epub.ManifestItem{
		ID:         strings.TrimSuffix(name, ext),
		Href:       name,
		MediaType:  mediaType,
		Properties: props,
	})
	return name, nil
}

func (r *mobi6ResourceExtractor) extractCover() error {
	if r.c.exth == nil {
		return nil
	}
	var candidates []int
	if r.c.exth.HasCoverOffset && r.c.exth.CoverOffset < noOffset {
		candidates = append(candidates, int(r.c.exth.CoverOffset))
	}
	if r.c.exth.HasThumbnailOffset && r.c.exth.ThumbnailOffset < noOffset {
		thumb := int(r.c.exth.ThumbnailOffset)
		if len(candidates) == 0 || candidates[0] != thumb {
			candidates = append(candidates, thumb)
		}
	}
	for _, resIdx := range candidates {
		raw, err := r.c.loadResource(resIdx)
		if err != nil {
			if isLimitsErr(err) {
				return err
			}
			logging.Errorf("WARNING: skip MOBI6 cover resource %d: %v\n", resIdx, err)
			continue
		}
		if len(raw) == 0 {
			logging.Errorf("WARNING: skip empty MOBI6 cover resource %d\n", resIdx)
			continue
		}
		ext, mediaType := kf8SniffExtAndMIME("", raw, false)
		name, err := r.writeAsset("cover", ext, mediaType, "cover-image", raw)
		if err != nil {
			return err
		}
		r.cache[resIdx] = &mobi6ExtractedResource{filename: name}
		return nil
	}
	return nil
}

func (r *mobi6ResourceExtractor) extractRecindex(recIndex uint32) (string, bool, error) {
	if recIndex == 0 {
		logging.Errorf("WARNING: skip invalid MOBI6 recindex 0\n")
		return "", false, nil
	}
	resIdx := int(recIndex) - 1
	if cached, ok := r.cache[resIdx]; ok {
		if cached.failed {
			return "", false, nil
		}
		return epub.URLPath(cached.filename), true, nil
	}

	raw, err := r.c.loadResource(resIdx)
	if err != nil {
		if isLimitsErr(err) {
			return "", false, err
		}
		logging.Errorf("WARNING: skip MOBI6 resource recindex %d: %v\n", recIndex, err)
		r.cache[resIdx] = &mobi6ExtractedResource{failed: true}
		return "", false, nil
	}
	if len(raw) == 0 {
		logging.Errorf("WARNING: skip empty MOBI6 resource recindex %d\n", recIndex)
		r.cache[resIdx] = &mobi6ExtractedResource{failed: true}
		return "", false, nil
	}

	ext, mediaType := kf8SniffExtAndMIME("", raw, false)
	prefix := "res"
	if strings.HasPrefix(mediaType, "image/") {
		prefix = "img"
	}
	base := fmt.Sprintf("%s_%04d", prefix, recIndex)
	name, err := r.writeAsset(base, ext, mediaType, "", raw)
	if err != nil {
		return "", false, err
	}
	r.cache[resIdx] = &mobi6ExtractedResource{filename: name}
	return epub.URLPath(name), true, nil
}

func mobi6PlantAnchors(raw []byte, offsets []int, sectionStart int, isUTF8 bool) []byte {
	if len(offsets) == 0 {
		return raw
	}

	minBodyPos := 0
	if m := mobi6BodyOpenRe.FindIndex(raw); m != nil {
		minBodyPos = m[1]
	} else if m := mobi6HeadCloseRe.FindIndex(raw); m != nil {
		minBodyPos = m[1]
	} else if m := mobi6HTMLOpenRe.FindIndex(raw); m != nil {
		minBodyPos = m[1]
	}

	maxBodyPos := len(raw)
	if m := mobi6BodyCloseRe.FindIndex(raw); m != nil {
		maxBodyPos = m[0]
	} else if m := mobi6HTMLCloseRe.FindIndex(raw); m != nil {
		maxBodyPos = m[0]
	}
	if maxBodyPos < minBodyPos {
		maxBodyPos = len(raw)
	}

	existing := make(map[string]bool)
	for _, m := range mobi6ExistingIDRe.FindAllSubmatch(raw, -1) {
		for _, g := range m[1:] {
			if len(g) > 0 {
				existing[strings.ToLower(string(g))] = true
				break
			}
		}
	}

	type insertion struct {
		pos    int
		offset int
		id     string
	}
	var inserts []insertion
	seen := make(map[int]bool, len(offsets))
	for _, off := range offsets {
		if seen[off] {
			continue
		}
		seen[off] = true
		id := fmt.Sprintf("filepos%d", off)
		if existing[strings.ToLower(id)] {
			continue
		}
		pos := off - sectionStart
		if pos < 0 {
			pos = 0
		}
		if pos > len(raw) {
			pos = len(raw)
		}
		if pos < minBodyPos {
			pos = minBodyPos
		}
		if pos > maxBodyPos {
			pos = maxBodyPos
		}
		if isUTF8 {
			for pos > minBodyPos && pos < len(raw) && !utf8.RuneStart(raw[pos]) {
				pos--
			}
		}
		if prevLT := bytes.LastIndexByte(raw[:pos], '<'); prevLT >= 0 {
			prevGT := bytes.LastIndexByte(raw[:pos], '>')
			if prevLT > prevGT {
				pos = prevLT
			}
		}
		if pos < minBodyPos {
			pos = minBodyPos
		}
		pos = kf8SnapOutsideEntity(raw, pos)
		if pos < minBodyPos {
			pos = minBodyPos
		}
		inserts = append(inserts, insertion{pos: pos, offset: off, id: id})
	}
	if len(inserts) == 0 {
		return raw
	}

	sort.Slice(inserts, func(i, j int) bool {
		if inserts[i].pos != inserts[j].pos {
			return inserts[i].pos < inserts[j].pos
		}
		return inserts[i].offset < inserts[j].offset
	})

	var out bytes.Buffer
	out.Grow(len(raw) + len(inserts)*24)
	cursor := 0
	for _, ins := range inserts {
		if ins.pos > cursor {
			out.Write(raw[cursor:ins.pos])
			cursor = ins.pos
		}
		fmt.Fprintf(&out, `<a id="%s"></a>`, ins.id)
	}
	if cursor < len(raw) {
		out.Write(raw[cursor:])
	}
	return out.Bytes()
}

func mobi6BuildNCXTOC(items []ncxItem, resolveFilepos func(int) string) []epub.TOCEntry {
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
			if it.HasOffset {
				href = resolveFilepos(int(it.Offset))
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

func mobi6ExtractGuideTOCFromDOM(doc *gohtml.Node, anchorID string, resolveFilepos func(int) string) []epub.TOCEntry {
	collectLinks := func(afterAnchor string) []*gohtml.Node {
		seenAnchor := afterAnchor == ""
		var links []*gohtml.Node
		var walk func(*gohtml.Node)
		walk = func(n *gohtml.Node) {
			if n.Type == gohtml.ElementNode {
				if !seenAnchor {
					for _, a := range n.Attr {
						if a.Namespace == "" && a.Key == "id" && a.Val == afterAnchor {
							seenAnchor = true
							break
						}
					}
				}
				if seenAnchor && n.DataAtom == atom.A && n.Namespace == "" {
					if _, ok := mobi6GetUintAttr(n, "filepos"); ok {
						links = append(links, n)
					}
				}
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
		}
		walk(doc)
		return links
	}

	links := collectLinks(anchorID)
	if len(links) == 0 && anchorID != "" {
		links = collectLinks("")
	}
	if len(links) == 0 {
		return nil
	}

	var roots []*mobi6TOCNode
	var lastItem *mobi6TOCNode
	lastLevel := 0
	lastIndent := 0
	lastLevelOfIndent := make(map[int]int)
	lastParentOfLevel := make(map[int]*mobi6TOCNode)

	for _, a := range links {
		off, ok := mobi6GetUintAttr(a, "filepos")
		if !ok {
			continue
		}
		label := mobi6NodeText(a)
		if label == "" {
			continue
		}
		indent := mobi6ElementIndent(a)
		item := &mobi6TOCNode{
			title: label,
			href:  resolveFilepos(int(off)),
		}
		if lastItem == nil {
			roots = append(roots, item)
			lastItem = item
			lastLevel = 0
			lastIndent = indent
			lastLevelOfIndent[indent] = 0
			continue
		}

		var level int
		switch {
		case indent > lastIndent:
			level = lastLevel + 1
		case indent == lastIndent:
			level = lastLevel
		default:
			if lvl, found := lastLevelOfIndent[indent]; found {
				level = lvl
			} else if lastLevel > 0 {
				level = lastLevel - 1
			} else {
				level = 0
			}
		}

		if level > lastLevel {
			lastItem.children = append(lastItem.children, item)
			lastParentOfLevel[level] = lastItem
		} else {
			if parent := lastParentOfLevel[level]; parent != nil {
				parent.children = append(parent.children, item)
			} else {
				roots = append(roots, item)
			}
			for lvl := range lastParentOfLevel {
				if lvl > level {
					delete(lastParentOfLevel, lvl)
				}
			}
			for ind, lvl := range lastLevelOfIndent {
				if lvl > level {
					delete(lastLevelOfIndent, ind)
				}
			}
		}

		lastItem = item
		lastLevel = level
		lastIndent = indent
		lastLevelOfIndent[indent] = level
	}

	return mobi6ConvertTOCNodes(roots)
}

func mobi6ConvertTOCNodes(nodes []*mobi6TOCNode) []epub.TOCEntry {
	if len(nodes) == 0 {
		return nil
	}
	out := make([]epub.TOCEntry, len(nodes))
	for i, n := range nodes {
		out[i] = epub.TOCEntry{
			Title:    n.title,
			Href:     n.href,
			Children: mobi6ConvertTOCNodes(n.children),
		}
	}
	return out
}

func mobi6ElementIndent(n *gohtml.Node) int {
	indent := 0
	for p := n.Parent; p != nil; p = p.Parent {
		if p.Type != gohtml.ElementNode || p.Namespace != "" {
			continue
		}
		switch p.DataAtom {
		case atom.P:
			indent += 3
		case atom.Blockquote, atom.Ul, atom.Ol:
			indent += 4
		}
	}
	return indent
}

func mobi6NodeText(n *gohtml.Node) string {
	var sb strings.Builder
	var walk func(*gohtml.Node)
	walk = func(cur *gohtml.Node) {
		if cur.Type == gohtml.TextNode {
			for _, f := range strings.Fields(cur.Data) {
				if sb.Len() > 0 {
					sb.WriteByte(' ')
				}
				sb.WriteString(f)
			}
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return sb.String()
}

func mobi6GetUintAttr(n *gohtml.Node, key string) (uint32, bool) {
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == key {
			v, err := strconv.ParseUint(strings.TrimSpace(a.Val), 10, 32)
			if err == nil {
				return uint32(v), true
			}
			return 0, false
		}
	}
	return 0, false
}

func mobi6SetAttr(n *gohtml.Node, key, val string) {
	for i := range n.Attr {
		if n.Attr[i].Namespace == "" && n.Attr[i].Key == key {
			n.Attr[i].Val = val
			return
		}
	}
	n.Attr = append(n.Attr, gohtml.Attribute{Key: key, Val: val})
}

func mobi6RemoveAttr(n *gohtml.Node, key string) {
	out := n.Attr[:0]
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == key {
			continue
		}
		out = append(out, a)
	}
	n.Attr = out
}

func mobi6RewriteDOM(doc *gohtml.Node, extractor *mobi6ResourceExtractor, resolveFilepos func(int) string) error {
	var guides []*gohtml.Node
	var firstErr error

	var walk func(*gohtml.Node)
	walk = func(n *gohtml.Node) {
		if firstErr != nil {
			return
		}
		if n.Type == gohtml.ElementNode && n.Namespace == "" {
			if n.Data == "guide" {
				guides = append(guides, n)
				return
			}

			if n.DataAtom == atom.Img {
				if recVal, hasRec := mobi6AttrVal(n, "recindex"); hasRec {
					idx, err := strconv.ParseUint(strings.TrimSpace(recVal), 10, 32)
					if err != nil {
						logging.Errorf("WARNING: skip invalid MOBI6 img recindex %q\n", recVal)
						mobi6SetAttr(n, "src", "")
					} else {
						href, ok, err := extractor.extractRecindex(uint32(idx))
						if err != nil {
							firstErr = err
							return
						}
						if ok {
							mobi6SetAttr(n, "src", href)
						} else {
							mobi6SetAttr(n, "src", "")
						}
					}
					mobi6RemoveAttr(n, "recindex")
				}
			}

			if mediaVal, hasMedia := mobi6AttrVal(n, "mediarecindex"); hasMedia {
				if idx, err := strconv.ParseUint(strings.TrimSpace(mediaVal), 10, 32); err == nil {
					href, ok, err := extractor.extractRecindex(uint32(idx))
					if err != nil {
						firstErr = err
						return
					}
					if ok {
						mobi6SetAttr(n, "src", href)
					} else {
						mobi6SetAttr(n, "src", "")
					}
				} else {
					mobi6SetAttr(n, "src", "")
				}
				mobi6RemoveAttr(n, "mediarecindex")
				if posterVal, hasPoster := mobi6AttrVal(n, "recindex"); hasPoster {
					if idx, err := strconv.ParseUint(strings.TrimSpace(posterVal), 10, 32); err == nil {
						href, ok, err := extractor.extractRecindex(uint32(idx))
						if err != nil {
							firstErr = err
							return
						}
						if ok {
							mobi6SetAttr(n, "poster", href)
						}
					}
					mobi6RemoveAttr(n, "recindex")
				}
			}

			if fpVal, hasFP := mobi6AttrVal(n, "filepos"); hasFP {
				if off, err := strconv.Atoi(strings.TrimSpace(fpVal)); err == nil && off >= 0 {
					mobi6SetAttr(n, "href", resolveFilepos(off))
				}
				mobi6RemoveAttr(n, "filepos")
			}

			if hrefVal, hasHref := mobi6AttrVal(n, "href"); hasHref {
				trimmed := strings.TrimSpace(hrefVal)
				if len(trimmed) > len("filepos:") && strings.EqualFold(trimmed[:len("filepos:")], "filepos:") {
					if off, err := strconv.Atoi(strings.TrimSpace(trimmed[len("filepos:"):])); err == nil && off >= 0 {
						mobi6SetAttr(n, "href", resolveFilepos(off))
					}
				}
			}
		}

		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	if firstErr != nil {
		return firstErr
	}

	for _, g := range guides {
		if g.Parent != nil {
			g.Parent.RemoveChild(g)
		}
	}
	return nil
}

func mobi6AttrVal(n *gohtml.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == key {
			return a.Val, true
		}
	}
	return "", false
}

func mobi6EnsureDoctype(doc *gohtml.Node) {
	if doc.FirstChild != nil && doc.FirstChild.Type == gohtml.DoctypeNode {
		return
	}
	doctype := &gohtml.Node{
		Type: gohtml.DoctypeNode,
		Data: "html",
	}
	doc.InsertBefore(doctype, doc.FirstChild)
}

func mobi6InjectDefaultStyle(doc *gohtml.Node) {
	head := kf8FindElement(doc, atom.Head)
	if head == nil {
		return
	}
	style := &gohtml.Node{
		Type:     gohtml.ElementNode,
		Data:     "style",
		DataAtom: atom.Style,
	}
	style.AppendChild(&gohtml.Node{
		Type: gohtml.TextNode,
		Data: mobi6DefaultStyle,
	})
	head.AppendChild(style)
}
