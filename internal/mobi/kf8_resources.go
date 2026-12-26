package mobi

import (
	"bytes"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"doc-html-translate/internal/epub"
	"doc-html-translate/internal/fsutil"
	"doc-html-translate/internal/limits"
	"doc-html-translate/internal/logging"

	gohtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

var (
	kf8ResourceRe       = regexp.MustCompile(`(?i)^kindle:(flow|embed):([0-9a-z]+)(?:\?mime=([a-z0-9.+-]+/[a-z0-9.+-]+))?$`)
	kf8ResourceInlineRe = regexp.MustCompile(`(?i)kindle:(flow|embed):([0-9a-z]+)(?:\?mime=([a-z0-9.+-]+/[a-z0-9.+-]+))?`)
	kf8PosExactRe       = regexp.MustCompile(`(?i)^kindle:pos:fid:([0-9a-z]+):off:([0-9a-z]+)$`)
	kf8PosInlineRe      = regexp.MustCompile(`(?i)kindle:pos:fid:([0-9a-z]+):off:([0-9a-z]+)`)
)

// kf8ParseResourceURI parses a kindle:flow: or kindle:embed: URI (with optional ?mime=..).
// The resource id is encoded in base-32 as emitted by Kindlegen / foliate-js.
func kf8ParseResourceURI(raw string) (kind string, id uint32, mimeType string, ok bool) {
	m := kf8ResourceRe.FindStringSubmatch(strings.TrimSpace(raw))
	if m == nil {
		return "", 0, "", false
	}
	parsed, err := strconv.ParseUint(m[2], 32, 32)
	if err != nil {
		return "", 0, "", false
	}
	return strings.ToLower(m[1]), uint32(parsed), strings.ToLower(strings.TrimSpace(m[3])), true
}

// kf8ParsePosURI parses a kindle:pos:fid:<b32>:off:<b32> internal position URI.
func kf8ParsePosURI(raw string) (fid uint32, off uint32, ok bool) {
	m := kf8PosExactRe.FindStringSubmatch(strings.TrimSpace(raw))
	if m == nil {
		return 0, 0, false
	}
	fv, err := strconv.ParseUint(m[1], 32, 32)
	if err != nil {
		return 0, 0, false
	}
	ov, err := strconv.ParseUint(m[2], 32, 32)
	if err != nil {
		return 0, 0, false
	}
	return uint32(fv), uint32(ov), true
}

type kf8ResKey struct {
	kind string
	id   uint32
}

type kf8ResolvedResource struct {
	filename         string
	mediaType        string
	unwrappedImgHref string
	unwrappedImgAlt  string
	inlineSVG        *gohtml.Node
	written          bool
	failed           bool
}

type kf8ResourceResolver struct {
	c             *mobiContainer
	rawText       []byte
	fdst          []kf8FDSTEntry
	outputDir     string
	bookLang      string
	usedNames     map[string]bool
	cache         map[kf8ResKey]*kf8ResolvedResource
	inProgress    map[kf8ResKey]bool
	assets        []epub.ManifestItem
	writtenFiles  int
	writtenBytes  uint64
	maxAssetBytes int64
	posResolver   func(fid, off uint32) (string, bool)
}

func newKF8ResourceResolver(c *mobiContainer, rawText []byte, fdst []kf8FDSTEntry, outputDir, bookLang string, reserved []string) *kf8ResourceResolver {
	used := make(map[string]bool, len(reserved)+1)
	used["index.html"] = true
	for _, name := range reserved {
		used[strings.ToLower(name)] = true
	}
	return &kf8ResourceResolver{
		c:             c,
		rawText:       rawText,
		fdst:          fdst,
		outputDir:     outputDir,
		bookLang:      bookLang,
		usedNames:     used,
		cache:         make(map[kf8ResKey]*kf8ResolvedResource),
		inProgress:    make(map[kf8ResKey]bool),
		maxAssetBytes: limits.MaxTextInputBytes,
	}
}

func (r *kf8ResourceResolver) allocFilename(kind string, id uint32, ext string) string {
	prefix := "res"
	if kind == "flow" {
		prefix = "flow"
	}
	base := fmt.Sprintf("%s_%04d", prefix, id)
	candidate := base + ext
	for n := 2; r.usedNames[strings.ToLower(candidate)]; n++ {
		candidate = fmt.Sprintf("%s_%d%s", base, n, ext)
	}
	r.usedNames[strings.ToLower(candidate)] = true
	return candidate
}

func (r *kf8ResourceResolver) writeAssetFile(kind string, id uint32, ext, mediaType string, data []byte) (string, error) {
	if r.maxAssetBytes > 0 && int64(len(data)) > r.maxAssetBytes {
		return "", limits.EntryTooLarge(fmt.Sprintf("KF8 %s %d", kind, id), r.maxAssetBytes)
	}
	if err := limits.CheckArchive(r.writtenFiles+1, r.writtenBytes+uint64(len(data))); err != nil {
		return "", err
	}
	name := r.allocFilename(kind, id, ext)
	dst := filepath.Join(r.outputDir, name)
	if err := fsutil.WriteFile(dst, data, 0o644); err != nil {
		return "", fmt.Errorf("write KF8 %s %d: %w", kind, id, err)
	}
	r.writtenFiles++
	r.writtenBytes += uint64(len(data))
	r.assets = append(r.assets, epub.ManifestItem{
		ID:        strings.TrimSuffix(name, ext),
		Href:      name,
		MediaType: mediaType,
	})
	return name, nil
}

func (r *kf8ResourceResolver) loadRaw(kind string, id uint32) ([]byte, error) {
	switch kind {
	case "flow":
		if int(id) >= len(r.fdst) {
			return nil, fmt.Errorf("%w: KF8 flow %d out of range (%d)", ErrInvalidMOBI, id, len(r.fdst))
		}
		entry := r.fdst[id]
		if entry.End < entry.Start || uint64(entry.End) > uint64(len(r.rawText)) {
			return nil, fmt.Errorf("%w: KF8 flow %d range [%d, %d) out of bounds (%d)", ErrInvalidMOBI, id, entry.Start, entry.End, len(r.rawText))
		}
		return r.rawText[entry.Start:entry.End], nil
	case "embed":
		if id == 0 {
			return nil, fmt.Errorf("%w: invalid KF8 embed index 0", ErrInvalidMOBI)
		}
		return r.c.loadResource(int(id) - 1)
	default:
		return nil, fmt.Errorf("%w: unknown KF8 resource kind %q", ErrInvalidMOBI, kind)
	}
}

func (r *kf8ResourceResolver) resolve(rawURI string) (*kf8ResolvedResource, error) {
	kind, id, declaredMIME, ok := kf8ParseResourceURI(rawURI)
	if !ok {
		return nil, nil
	}
	key := kf8ResKey{kind: kind, id: id}
	if cached, exists := r.cache[key]; exists {
		return cached, nil
	}
	if r.inProgress[key] {
		return &kf8ResolvedResource{failed: true}, nil
	}
	r.inProgress[key] = true
	defer delete(r.inProgress, key)

	raw, err := r.loadRaw(kind, id)
	if err != nil {
		if isLimitsErr(err) {
			return nil, err
		}
		logging.Errorf("WARNING: skip KF8 %s %d: %v\n", kind, id, err)
		res := &kf8ResolvedResource{failed: true}
		r.cache[key] = res
		return res, nil
	}
	if r.maxAssetBytes > 0 && int64(len(raw)) > r.maxAssetBytes {
		return nil, limits.EntryTooLarge(fmt.Sprintf("KF8 %s %d", kind, id), r.maxAssetBytes)
	}

	ext, mediaType := kf8SniffExtAndMIME(declaredMIME, raw, kind == "flow")
	res := &kf8ResolvedResource{mediaType: mediaType}
	// Cache placeholder before recursive resolution so re-entrant self-references stop cleanly.
	r.cache[key] = res

	switch mediaType {
	case "text/css":
		cssText := r.c.decode(raw)
		rewritten, err := r.rewriteCSSText(cssText)
		if err != nil {
			delete(r.cache, key)
			return nil, err
		}
		name, err := r.writeAssetFile(kind, id, ".css", mediaType, []byte(rewritten))
		if err != nil {
			delete(r.cache, key)
			return nil, err
		}
		res.filename = name
		res.written = true

	case "image/svg+xml":
		svgText := r.c.decode(raw)
		rewritten, err := r.rewriteInlineResourceURIs(svgText)
		if err != nil {
			delete(r.cache, key)
			return nil, err
		}
		doc, parseErr := gohtml.Parse(bytes.NewReader(kf8XHTMLToHTMLSyntax([]byte(rewritten))))
		if parseErr == nil {
			if svgNode := kf8FindSVGElement(doc); svgNode != nil {
				if href, single := kf8SingleImageHref(svgNode); single {
					// Single-image SVG cover wrapper: point callers straight at the inner image
					// so CSS object-fit and EXIF orientation apply without writing a broken wrapper.
					res.unwrappedImgHref = href
					res.unwrappedImgAlt = kf8SVGTitleText(svgNode)
					res.filename = href
					return res, nil
				}
				if kf8SVGHasImageElement(svgNode) {
					res.inlineSVG = kf8CloneNode(svgNode)
				}
			}
		}
		// Write the rewritten SVG file for CSS url() or non-inlined references; complex
		// SVGs with <image> children still get inlined into HTML DOM by the caller.
		name, err := r.writeAssetFile(kind, id, ".svg", mediaType, []byte(rewritten))
		if err != nil {
			delete(r.cache, key)
			return nil, err
		}
		res.filename = name
		res.written = true

	case "text/html", "application/xhtml+xml":
		htmlText := r.c.decode(raw)
		doc, parseErr := gohtml.Parse(bytes.NewReader(kf8XHTMLToHTMLSyntax([]byte(htmlText))))
		if parseErr != nil {
			name, err := r.writeAssetFile(kind, id, ".html", "text/html", []byte(htmlText))
			if err != nil {
				delete(r.cache, key)
				return nil, err
			}
			res.filename = name
			res.mediaType = "text/html"
			res.written = true
			return res, nil
		}
		if err := r.rewriteDOM(doc, r.posResolver); err != nil {
			delete(r.cache, key)
			return nil, err
		}
		kf8UnwrapCoverSVGs(doc)
		kf8NormalizeDocumentHead(doc, r.bookLang)
		var buf bytes.Buffer
		if err := gohtml.Render(&buf, doc); err != nil {
			delete(r.cache, key)
			return nil, err
		}
		name, err := r.writeAssetFile(kind, id, ".html", "text/html", buf.Bytes())
		if err != nil {
			delete(r.cache, key)
			return nil, err
		}
		res.filename = name
		res.mediaType = "text/html"
		res.written = true

	default:
		name, err := r.writeAssetFile(kind, id, ext, mediaType, raw)
		if err != nil {
			delete(r.cache, key)
			return nil, err
		}
		res.filename = name
		res.written = true
	}

	return res, nil
}

func (r *kf8ResourceResolver) targetHref(res *kf8ResolvedResource) (string, bool) {
	if res == nil || res.failed {
		return "", false
	}
	if res.unwrappedImgHref != "" {
		return res.unwrappedImgHref, true
	}
	if res.filename == "" {
		return "", false
	}
	return epub.URLPath(res.filename), true
}

func (r *kf8ResourceResolver) rewriteCSSText(css string) (string, error) {
	var firstErr error
	out, _ := epub.RewriteCSSURLs(css, func(ref string) (string, bool) {
		if firstErr != nil {
			return "", false
		}
		trimmed := strings.TrimSpace(ref)
		if !kf8ResourceRe.MatchString(trimmed) {
			return "", false
		}
		res, err := r.resolve(trimmed)
		if err != nil {
			firstErr = err
			return "", false
		}
		return r.targetHref(res)
	})
	if firstErr != nil {
		return "", firstErr
	}
	return out, nil
}

func (r *kf8ResourceResolver) rewriteInlineResourceURIs(text string) (string, error) {
	var firstErr error
	out := kf8ResourceInlineRe.ReplaceAllStringFunc(text, func(match string) string {
		if firstErr != nil {
			return match
		}
		res, err := r.resolve(match)
		if err != nil {
			firstErr = err
			return match
		}
		if href, ok := r.targetHref(res); ok {
			return href
		}
		return match
	})
	if firstErr != nil {
		return "", firstErr
	}
	return out, nil
}

// rewriteDOM resolves kindle:flow:, kindle:embed:, and kindle:pos: references
// across styles, images, inline SVGs, and URL-bearing attributes.
func (r *kf8ResourceResolver) rewriteDOM(doc *gohtml.Node, posResolver func(fid, off uint32) (string, bool)) error {
	var firstErr error
	type imgReplacement struct {
		old *gohtml.Node
		svg *gohtml.Node
	}
	var replacements []imgReplacement

	var walk func(*gohtml.Node)
	walk = func(n *gohtml.Node) {
		if firstErr != nil {
			return
		}
		if n.Type == gohtml.ElementNode {
			// Rewrite inline <style> blocks.
			if n.DataAtom == atom.Style && n.Namespace == "" {
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					if c.Type == gohtml.TextNode {
						rewritten, err := r.rewriteCSSText(c.Data)
						if err != nil {
							firstErr = err
							return
						}
						c.Data = rewritten
					}
				}
			}
			// Rewrite style="..." attributes.
			for i := range n.Attr {
				if n.Attr[i].Namespace == "" && n.Attr[i].Key == "style" && strings.Contains(strings.ToLower(n.Attr[i].Val), "kindle:") {
					rewritten, err := r.rewriteCSSText(n.Attr[i].Val)
					if err != nil {
						firstErr = err
						return
					}
					n.Attr[i].Val = rewritten
				}
			}
			// Special handling for <img src="kindle:embed:..."> (SVG wrapper unwrap / inline SVG).
			if n.DataAtom == atom.Img && n.Namespace == "" {
				srcIdx := -1
				altIdx := -1
				recIdx := -1
				for i := range n.Attr {
					if n.Attr[i].Namespace != "" {
						continue
					}
					switch n.Attr[i].Key {
					case "src":
						srcIdx = i
					case "alt":
						altIdx = i
					case "recindex":
						recIdx = i
					}
				}
				srcVal := ""
				if srcIdx >= 0 {
					srcVal = strings.TrimSpace(n.Attr[srcIdx].Val)
				}
				if srcVal == "" && recIdx >= 0 {
					if idx, err := strconv.ParseUint(strings.TrimSpace(n.Attr[recIdx].Val), 10, 32); err == nil && idx > 0 {
						srcVal = fmt.Sprintf("kindle:embed:%s", strconv.FormatUint(idx, 32))
					}
				}
				if kf8ResourceRe.MatchString(srcVal) {
					res, err := r.resolve(srcVal)
					if err != nil {
						firstErr = err
						return
					}
					if res != nil && !res.failed {
						if res.inlineSVG != nil {
							replacements = append(replacements, imgReplacement{old: n, svg: kf8CloneNode(res.inlineSVG)})
						} else if href, ok := r.targetHref(res); ok {
							if srcIdx >= 0 {
								n.Attr[srcIdx].Val = href
							} else {
								n.Attr = append(n.Attr, gohtml.Attribute{Key: "src", Val: href})
							}
							if res.unwrappedImgAlt != "" && altIdx < 0 {
								n.Attr = append(n.Attr, gohtml.Attribute{Key: "alt", Val: res.unwrappedImgAlt})
							}
						}
					} else if srcIdx >= 0 {
						n.Attr[srcIdx].Val = ""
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

	for _, rep := range replacements {
		if rep.old.Parent != nil {
			rep.old.Parent.InsertBefore(rep.svg, rep.old)
			rep.old.Parent.RemoveChild(rep.old)
		}
	}

	// Rewrite all remaining URL-bearing attributes (links, stylesheets, SVG images, srcset, etc.).
	epub.RewriteURLs(doc, func(value string) (string, bool) {
		if firstErr != nil {
			return "", false
		}
		trimmed := strings.TrimSpace(value)
		if !strings.Contains(strings.ToLower(trimmed), "kindle:") {
			return "", false
		}
		if kf8ResourceRe.MatchString(trimmed) {
			res, err := r.resolve(trimmed)
			if err != nil {
				firstErr = err
				return "", false
			}
			if href, ok := r.targetHref(res); ok {
				return href, true
			}
			return "", true
		}
		if fid, off, ok := kf8ParsePosURI(trimmed); ok {
			if posResolver != nil {
				if target, found := posResolver(fid, off); found {
					return target, true
				}
			}
			return "#", true
		}
		return "", false
	})
	return firstErr
}

func kf8SniffExtAndMIME(declaredMIME string, data []byte, isFlow bool) (ext, mediaType string) {
	mt := strings.ToLower(strings.TrimSpace(declaredMIME))
	if mt != "" {
		if ext = kf8ExtForMIME(mt); ext != "" {
			return ext, mt
		}
	}
	if len(data) >= 4 {
		switch {
		case data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff:
			return ".jpg", "image/jpeg"
		case bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}):
			return ".png", "image/png"
		case bytes.HasPrefix(data, []byte("GIF87a")) || bytes.HasPrefix(data, []byte("GIF89a")):
			return ".gif", "image/gif"
		case len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP":
			return ".webp", "image/webp"
		case data[0] == 0xff && data[1] == 0x0a:
			return ".jxl", "image/jxl"
		case len(data) >= 12 && string(data[4:8]) == "JXL ":
			return ".jxl", "image/jxl"
		case data[0] == 'B' && data[1] == 'M':
			return ".bmp", "image/bmp"
		case string(data[0:4]) == "OTTO":
			return ".otf", "font/otf"
		case bytes.Equal(data[0:4], []byte{0x00, 0x01, 0x00, 0x00}) || string(data[0:4]) == "true":
			return ".ttf", "font/ttf"
		case string(data[0:4]) == "wOFF":
			return ".woff", "font/woff"
		case string(data[0:4]) == "wOF2":
			return ".woff2", "font/woff2"
		case bytes.HasPrefix(data, []byte("ID3")) || (data[0] == 0xff && (data[1]&0xe0) == 0xe0):
			return ".mp3", "audio/mpeg"
		case len(data) >= 8 && string(data[4:8]) == "ftyp":
			return ".mp4", "video/mp4"
		}
	}
	trimmed := bytes.TrimSpace(data)
	low := bytes.ToLower(trimmed)
	if bytes.HasPrefix(low, []byte("<svg")) || (bytes.HasPrefix(low, []byte("<?xml")) && bytes.Contains(low, []byte("<svg"))) {
		return ".svg", "image/svg+xml"
	}
	if bytes.HasPrefix(low, []byte("<!doctype html")) || bytes.HasPrefix(low, []byte("<html")) || (bytes.HasPrefix(low, []byte("<?xml")) && bytes.Contains(low, []byte("<html"))) {
		return ".html", "text/html"
	}
	if isFlow && len(trimmed) > 0 && !bytes.ContainsRune(trimmed[:min(len(trimmed), 256)], 0) {
		if bytes.Contains(trimmed, []byte("{")) && bytes.Contains(trimmed, []byte("}")) && bytes.Contains(trimmed, []byte(":")) {
			return ".css", "text/css"
		}
	}
	detected := strings.ToLower(strings.TrimSpace(strings.Split(http.DetectContentType(data), ";")[0]))
	if ext = kf8ExtForMIME(detected); ext != "" {
		return ext, detected
	}
	return ".bin", "application/octet-stream"
}

func kf8ExtForMIME(mt string) string {
	switch mt {
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	case "image/svg+xml":
		return ".svg"
	case "image/jxl":
		return ".jxl"
	case "image/bmp", "image/x-ms-bmp":
		return ".bmp"
	case "text/css":
		return ".css"
	case "text/html", "application/xhtml+xml":
		return ".html"
	case "font/ttf", "application/x-font-ttf", "application/font-sfnt":
		return ".ttf"
	case "font/otf", "application/x-font-opentype", "application/vnd.ms-opentype":
		return ".otf"
	case "font/woff", "application/font-woff", "application/x-font-woff":
		return ".woff"
	case "font/woff2":
		return ".woff2"
	case "audio/mpeg", "audio/mp3":
		return ".mp3"
	case "audio/mp4", "audio/x-m4a":
		return ".m4a"
	case "video/mp4":
		return ".mp4"
	default:
		return ""
	}
}

var kf8VoidElements = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true,
	"img": true, "input": true, "keygen": true, "link": true, "meta": true,
	"param": true, "source": true, "track": true, "wbr": true,
}

// kf8XHTMLToHTMLSyntax drops XML declarations and expands non-void XHTML self-closing
// tags outside <svg>/<math> so golang.org/x/net/html parses them as XML would.
func kf8XHTMLToHTMLSyntax(data []byte) []byte {
	z := gohtml.NewTokenizer(bytes.NewReader(data))
	var out bytes.Buffer
	out.Grow(len(data) + len(data)/16)
	foreign := 0
	for {
		tt := z.Next()
		switch tt {
		case gohtml.ErrorToken:
			return out.Bytes()
		case gohtml.CommentToken:
			raw := z.Raw()
			if bytes.HasPrefix(raw, []byte("<?xml")) && len(raw) >= 6 && kf8IsHTMLSpace(raw[5]) {
				continue
			}
		case gohtml.StartTagToken:
			if name, _ := z.TagName(); string(name) == "svg" || string(name) == "math" {
				foreign++
			}
		case gohtml.EndTagToken:
			if name, _ := z.TagName(); (string(name) == "svg" || string(name) == "math") && foreign > 0 {
				foreign--
			}
		case gohtml.SelfClosingTagToken:
			z.NextIsNotRawText()
			if foreign > 0 {
				break
			}
			raw := z.Raw()
			name, _ := z.TagName()
			if kf8VoidElements[string(name)] {
				break
			}
			start := bytes.TrimRight(bytes.TrimSuffix(raw, []byte("/>")), " \t\r\n\f")
			out.Write(start)
			out.WriteString("></")
			out.Write(name)
			out.WriteByte('>')
			continue
		}
		out.Write(z.Raw())
	}
}

func kf8IsHTMLSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}

func kf8FindElement(n *gohtml.Node, a atom.Atom) *gohtml.Node {
	if n.Type == gohtml.ElementNode && n.DataAtom == a && n.Namespace == "" {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if f := kf8FindElement(c, a); f != nil {
			return f
		}
	}
	return nil
}

func kf8FindSVGElement(n *gohtml.Node) *gohtml.Node {
	if n.Type == gohtml.ElementNode && n.Data == "svg" && (n.Namespace == "svg" || n.Namespace == "") {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if f := kf8FindSVGElement(c); f != nil {
			return f
		}
	}
	return nil
}

func kf8SVGHasImageElement(n *gohtml.Node) bool {
	if n.Type == gohtml.ElementNode && n.Data == "image" {
		return true
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if kf8SVGHasImageElement(c) {
			return true
		}
	}
	return false
}

// kf8UnwrapCoverSVGs replaces single-image SVG cover wrappers with plain <img>,
// matching internal/epub/normalize.go's rewriteCoverSVGs semantics.
func kf8UnwrapCoverSVGs(doc *gohtml.Node) bool {
	var svgs []*gohtml.Node
	var collect func(*gohtml.Node)
	collect = func(n *gohtml.Node) {
		if n.Type == gohtml.ElementNode && n.Namespace == "svg" && n.Data == "svg" {
			svgs = append(svgs, n)
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			collect(c)
		}
	}
	collect(doc)

	changed := false
	for _, svg := range svgs {
		href, ok := kf8SingleImageHref(svg)
		if !ok || svg.Parent == nil {
			continue
		}
		img := &gohtml.Node{
			Type:     gohtml.ElementNode,
			Data:     "img",
			DataAtom: atom.Img,
			Attr:     []gohtml.Attribute{{Key: "src", Val: href}, {Key: "alt", Val: kf8SVGTitleText(svg)}},
		}
		svg.Parent.InsertBefore(img, svg)
		svg.Parent.RemoveChild(svg)
		changed = true
	}
	return changed
}

func kf8SingleImageHref(svg *gohtml.Node) (string, bool) {
	href, images := "", 0
	for c := svg.FirstChild; c != nil; c = c.NextSibling {
		switch c.Type {
		case gohtml.TextNode:
			if strings.TrimSpace(c.Data) != "" {
				return "", false
			}
		case gohtml.ElementNode:
			switch c.Data {
			case "title", "desc", "defs", "metadata":
			case "image":
				images++
				href = kf8SVGImageHref(c)
			default:
				return "", false
			}
		}
	}
	if images != 1 || href == "" {
		return "", false
	}
	return href, true
}

func kf8SVGImageHref(image *gohtml.Node) string {
	plain := ""
	for _, a := range image.Attr {
		if a.Key != "href" {
			continue
		}
		if a.Namespace == "xlink" {
			return strings.TrimSpace(a.Val)
		}
		if a.Namespace == "" {
			plain = strings.TrimSpace(a.Val)
		}
	}
	return plain
}

func kf8SVGTitleText(svg *gohtml.Node) string {
	for c := svg.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == gohtml.ElementNode && c.Data == "title" {
			var sb strings.Builder
			var walk func(*gohtml.Node)
			walk = func(n *gohtml.Node) {
				if n.Type == gohtml.TextNode {
					for _, f := range strings.Fields(n.Data) {
						if sb.Len() > 0 {
							sb.WriteByte(' ')
						}
						sb.WriteString(f)
					}
				}
				for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
					walk(ch)
				}
			}
			walk(c)
			return sb.String()
		}
	}
	return ""
}

func kf8CloneNode(n *gohtml.Node) *gohtml.Node {
	if n == nil {
		return nil
	}
	clone := &gohtml.Node{
		Type:      n.Type,
		DataAtom:  n.DataAtom,
		Data:      n.Data,
		Namespace: n.Namespace,
		Attr:      append([]gohtml.Attribute(nil), n.Attr...),
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		clone.AppendChild(kf8CloneNode(c))
	}
	return clone
}

func kf8NormalizeDocumentHead(doc *gohtml.Node, bookLang string) {
	if root := kf8FindElement(doc, atom.Html); root != nil {
		hasLang := false
		xmlLang := ""
		for _, a := range root.Attr {
			if a.Namespace == "" && a.Key == "lang" {
				hasLang = true
				break
			}
			if (a.Namespace == "" && a.Key == "xml:lang") || (a.Namespace == "xml" && a.Key == "lang") {
				xmlLang = a.Val
			}
		}
		if !hasLang {
			switch {
			case xmlLang != "":
				root.Attr = append(root.Attr, gohtml.Attribute{Key: "lang", Val: xmlLang})
			case bookLang != "":
				root.Attr = append(root.Attr, gohtml.Attribute{Key: "lang", Val: bookLang})
			}
		}
	}

	head := kf8FindElement(doc, atom.Head)
	if head == nil {
		return
	}
	for c := head.FirstChild; c != nil; {
		next := c.NextSibling
		if c.Type == gohtml.ElementNode && c.DataAtom == atom.Meta && kf8DeclaresCharset(c) {
			head.RemoveChild(c)
		}
		c = next
	}
	meta := &gohtml.Node{
		Type:     gohtml.ElementNode,
		Data:     "meta",
		DataAtom: atom.Meta,
		Attr:     []gohtml.Attribute{{Key: "charset", Val: "utf-8"}},
	}
	head.InsertBefore(meta, head.FirstChild)
}

func kf8DeclaresCharset(meta *gohtml.Node) bool {
	for _, a := range meta.Attr {
		if a.Key == "charset" {
			return true
		}
		if a.Key == "http-equiv" && strings.EqualFold(strings.TrimSpace(a.Val), "content-type") {
			return true
		}
	}
	return false
}
