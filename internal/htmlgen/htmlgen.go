// Package htmlgen generates index.html from parsed EPUB metadata.
package htmlgen

import (
	"bytes"
	"fmt"
	"html"
	"os"
	"path" // hrefs are URLs, not OS paths
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"doc-html-translate/internal/epub"
	"doc-html-translate/internal/fsutil"
	"doc-html-translate/internal/i18n"

	gohtml "golang.org/x/net/html"
)

// GenerateIndex creates index.html in outputDir with a table of contents
// based on the book's spine order. CSS files from the manifest are linked.
func GenerateIndex(book *epub.Book, outputDir string) (string, error) {
	return GenerateIndexWithSnippetsDepth(book, outputDir, nil, 0)
}

// GenerateIndexWithSnippets creates index.html in outputDir with a table of contents.
// Precomputed snippets are used when available. TOC nesting is unlimited.
func GenerateIndexWithSnippets(book *epub.Book, outputDir string, snippets map[string]string) (string, error) {
	return GenerateIndexWithSnippetsDepth(book, outputDir, snippets, 0)
}

// GenerateIndexWithSnippetsDepth writes index.html. When book.TOC is populated
// (authored NCX/nav, PDF outline, or the heading-scan fallback) it renders a
// multi-level collapsible TOC limited to `depth` levels (0 = unlimited).
// Otherwise it falls back to the flat, one-entry-per-spine-page list.
func GenerateIndexWithSnippetsDepth(book *epub.Book, outputDir string, snippets map[string]string, depth int) (string, error) {
	indexPath := filepath.Join(outputDir, "index.html")
	WriteFavicon(outputDir)

	// Collect CSS files from manifest
	var cssLinks []string
	for _, item := range book.Manifest {
		if item.MediaType == "text/css" {
			href := item.Href
			if book.BasePath != "" && book.BasePath != "." {
				href = book.BasePath + "/" + href
			}
			cssLinks = append(cssLinks, fmt.Sprintf(`    <link rel="stylesheet" href="%s">`, html.EscapeString(epub.URLPath(href))))
		}
	}

	spineHrefs := book.SpineHrefs()

	// Build the <nav> body: a multi-level collapsible TOC when one is available,
	// otherwise the flat spine list (preserves behaviour for callers that do not
	// populate book.TOC).
	var navBody string
	var isPaged bool
	if len(book.TOC) > 0 {
		navBody = renderTOCTree(book.TOC, book.BasePath, depth)
		isPaged = isAllImagePages(book, outputDir, spineHrefs)
	} else {
		navBody, isPaged = renderFlatSpineTOC(book, outputDir, snippets, spineHrefs)
	}

	title := book.Title
	if title == "" {
		title = "EPUB Book"
	}

	var sb strings.Builder
	sb.WriteString("<!DOCTYPE html>\n")
	sb.WriteString("<html" + indexRootAttrs(book, outputDir, spineHrefs) + ">\n")
	sb.WriteString("<head>\n")
	sb.WriteString("  <meta charset=\"UTF-8\">\n")
	sb.WriteString("  <meta name=\"viewport\" content=\"width=device-width, initial-scale=1.0\">\n")
	fmt.Fprintf(&sb, "  <title>%s</title>\n", html.EscapeString(title))
	sb.WriteString("  " + faviconLink("")) // the TOC index sits at the output root
	if len(cssLinks) > 0 {
		sb.WriteString(strings.Join(cssLinks, "\n") + "\n")
	}
	sb.WriteString("  <style>\n")
	sb.WriteString("    body { font-family: Georgia, 'Times New Roman', serif; width: 95%; max-width: 1400px; margin: 2em auto; padding: 0 1em; }\n")
	// Every colour comes from the reading theme (readerCSS): a literal here holds on the light
	// theme only - the old literal link blue measured 1.4:1 on the dark theme and 1.59:1 on night,
	// under the 3:1 floor of ICON-RENDER rule 3. --dht-link reads at least 6.3:1 on all four.
	sb.WriteString("    h1 { border-bottom: 1px solid var(--dht-border); padding-bottom: 0.3em; }\n")
	sb.WriteString("    nav ul { list-style: none; padding-inline-start: 1.3em; }\n")
	sb.WriteString("    nav > ul { padding-inline-start: 0; }\n")
	sb.WriteString("    nav li { margin: 0.4em 0; }\n")
	sb.WriteString("    nav a { text-decoration: none; color: var(--dht-link); }\n")
	sb.WriteString("    nav a:hover { text-decoration: underline; }\n")
	sb.WriteString("    nav details { margin: 0.2em 0; }\n")
	sb.WriteString("    nav summary { cursor: pointer; padding: 0.2em 0; color: var(--dht-link); }\n")
	sb.WriteString("    nav summary a { display: inline; }\n")
	// The branch marker is nav.expand / nav.collapse, not the browser's own triangle, which
	// the vocabulary does not name (ICON-SET rule 1). Both are rtl: fixed and symmetric.
	sb.WriteString("    nav summary { list-style: none; }\n")
	sb.WriteString("    nav summary::-webkit-details-marker { display: none; }\n")
	sb.WriteString("    nav summary::before { content: \"\"; display: inline-block; width: 1.15em; height: 1.15em; vertical-align: -0.22em; margin-inline-end: 0.2em; background-color: currentColor; -webkit-mask: " +
		glyphMaskURL("nav.expand") + " center / contain no-repeat; mask: " + glyphMaskURL("nav.expand") + " center / contain no-repeat; }\n")
	sb.WriteString("    nav details[open] > summary::before { -webkit-mask-image: " + glyphMaskURL("nav.collapse") + "; mask-image: " + glyphMaskURL("nav.collapse") + "; }\n")
	// A mask is painted with the background colour, which forced colours replace; the system text colour keeps the marker visible.
	sb.WriteString("    @media (forced-colors: active) { nav summary::before { forced-color-adjust: none; background-color: CanvasText; } }\n")
	sb.WriteString("    .toc-label { font-weight: bold; margin-inline-end: 0.4em; }\n")
	sb.WriteString("    .toc-snippet { font-size: 0.9em; color: var(--dht-fg); font-style: italic; }\n")
	sb.WriteString("    .toc-section { color: var(--dht-fg); }\n")
	sb.WriteString("    .meta { color: var(--dht-muted); font-size: 0.9em; margin-bottom: 2em; }\n")
	sb.WriteString("    body > .dht-missing-pages { width: auto; margin: 0 0 1.2em; }\n")
	sb.WriteString("  </style>\n")
	sb.WriteString(readerCSS)
	sb.WriteString("</head>\n")
	sb.WriteString("<body>\n")
	fmt.Fprintf(&sb, "  <h1 dir=\"auto\">%s</h1>\n", html.EscapeString(title))
	var metaCount string
	switch {
	case isPaged || book.SplitFromChapters == 1:
		metaCount = i18n.S("Pages: %d", len(spineHrefs))
	case book.SplitFromChapters > 1:
		metaCount = i18n.S("Chapters: %d", book.SplitFromChapters) + " - " + i18n.S("Pages: %d", len(spineHrefs))
	default:
		metaCount = i18n.S("Chapters: %d", len(spineHrefs))
	}
	fmt.Fprintf(&sb, "  <p class=\"meta\"%s>%s</p>\n", chromeDirAttr(), html.EscapeString(metaCount))
	sb.WriteString(missingPagesNoticeHTML(book.SkippedPages))
	continueLabel := i18n.S("Continue reading")
	fmt.Fprintf(&sb, "  <div class=\"dht-toolbar dht-js-only\" lang=\"%s\"%s hidden><template>", i18n.Language(), chromeDirAttr())
	sb.WriteString(readerControlsHTML())
	fmt.Fprintf(&sb, `<a id="dht-continue" class="dht-continue" href="#">%s %s</a>`, glyphSVG("feature.continue-reading"), continueLabel)
	sb.WriteString("</template></div>\n")
	sb.WriteString(jsRevealScript + "\n")
	sb.WriteString("  <nav dir=\"auto\">\n")
	sb.WriteString(navBody)
	sb.WriteString("  </nav>\n")
	pageHrefs := make([]string, len(spineHrefs))
	for i, href := range spineHrefs {
		full := href
		if book.BasePath != "" && book.BasePath != "." {
			full = book.BasePath + "/" + href
		}
		pageHrefs[i] = epub.URLPath(full)
	}
	sb.WriteString(readerScript(readerKey(book), "", 0, len(spineHrefs)))
	sb.WriteString(searchScript(readerKey(book), "", "index.html"))
	sb.WriteString(bookmarksScript(bookmarkKey(book), "", "index.html", 0, len(spineHrefs), pageHrefs))
	sb.WriteString("</body>\n")
	sb.WriteString("</html>\n")

	if err := fsutil.WriteFile(indexPath, []byte(sb.String()), 0o644); err != nil {
		return "", fmt.Errorf("write index.html: %w", err)
	}

	return indexPath, nil
}

// indexRootAttrs returns the lang (and dir) attributes for the TOC page's <html>, taken
// from the first content page the way the single-page merge takes them (rootLangDir): the
// index lists the book's own headings, so it is in the book's language.
func indexRootAttrs(book *epub.Book, outputDir string, spineHrefs []string) string {
	lang, dir := book.Language, ""
	if len(spineHrefs) > 0 {
		lang, dir = pageRootLangDir(bookPath(outputDir, book.BasePath, spineHrefs[0]), book.Language)
	}
	return rootAttrs(lang, dir)
}

// pageRootLangDir is rootLangDir for a page on disk; a page that cannot be read declares
// nothing, so the book's language stands.
func pageRootLangDir(pagePath, bookLang string) (lang, dir string) {
	data, err := os.ReadFile(pagePath)
	if err != nil {
		return bookLang, ""
	}
	doc, err := gohtml.Parse(bytes.NewReader(data))
	if err != nil {
		return bookLang, ""
	}
	return rootLangDir(doc, bookLang)
}

// renderFlatSpineTOC renders the legacy one-entry-per-spine-page list, with a
// first-sentence snippet (translated when available) as each label. Returns the
// <ul>…</ul> block for insertion into <nav> and whether every entry is an image page.
func renderFlatSpineTOC(book *epub.Book, outputDir string, snippets map[string]string, spineHrefs []string) (string, bool) {
	var tocEntries []string
	allImage := len(spineHrefs) > 0
	for i, href := range spineHrefs {
		fullHref := href
		if book.BasePath != "" && book.BasePath != "." {
			fullHref = book.BasePath + "/" + href
		}
		fullHref = epub.URLPath(fullHref)
		label := chapterLabel(href, i+1)

		pagePath := bookPath(outputDir, book.BasePath, href)
		snippet := ""
		if isImagePageFile(pagePath) {
			label = pageLabel(i + 1)
		} else {
			allImage = false
			if snippets != nil {
				snippet = snippets[href]
			}
			if snippet == "" {
				snippet = extractSnippet(pagePath)
			}
		}

		if snippet != "" {
			tocEntries = append(tocEntries, fmt.Sprintf(
				`      <li><a href="%s"><span class="toc-label">%d.</span><span class="toc-snippet">%s</span></a></li>`,
				html.EscapeString(fullHref), i+1, html.EscapeString(snippet)))
		} else {
			tocEntries = append(tocEntries, fmt.Sprintf(
				`      <li><a href="%s"><span class="toc-label">%s</span></a></li>`,
				html.EscapeString(fullHref), html.EscapeString(label)))
		}
	}

	var sb strings.Builder
	sb.WriteString("    <ul>\n")
	if len(tocEntries) > 0 {
		sb.WriteString(strings.Join(tocEntries, "\n") + "\n")
	}
	sb.WriteString("    </ul>\n")
	return sb.String(), allImage
}

// isAllImagePages reports whether every spine page file is a comic or scanned image page.
func isAllImagePages(book *epub.Book, outputDir string, spineHrefs []string) bool {
	if len(spineHrefs) == 0 {
		return false
	}
	for _, href := range spineHrefs {
		if !isImagePageFile(bookPath(outputDir, book.BasePath, href)) {
			return false
		}
	}
	return true
}

// renderTOCTree renders a nested TOC as collapsible <details> sections (for
// entries with children) and plain links (for leaves), honouring depth
// (0 = unlimited). Returns the top-level <ul>…</ul> block.
func renderTOCTree(entries []epub.TOCEntry, basePath string, depth int) string {
	var sb strings.Builder
	renderTOCList(&sb, entries, basePath, depth, 1, 2)
	return sb.String()
}

func renderTOCList(sb *strings.Builder, entries []epub.TOCEntry, basePath string, depth, level, indent int) {
	pad := strings.Repeat("  ", indent)
	sb.WriteString(pad + "<ul>\n")
	for _, e := range entries {
		renderTOCEntry(sb, e, basePath, depth, level, indent+1)
	}
	sb.WriteString(pad + "</ul>\n")
}

func renderTOCEntry(sb *strings.Builder, e epub.TOCEntry, basePath string, depth, level, indent int) {
	pad := strings.Repeat("  ", indent)

	label := html.EscapeString(e.Title)
	if strings.TrimSpace(e.Title) == "" {
		label = "&#8230;" // ellipsis placeholder for an untitled grouping node
	}

	// An external entry is the author's own URL, so it is kept as written and never put
	// under the book's base folder; a scheme outside the allow-list leaves only the label.
	labelHTML := fmt.Sprintf(`<span class="toc-section">%s</span>`, label)
	if e.Href != "" {
		switch external, clickable := epub.ExternalHref(e.Href); {
		case !external:
			labelHTML = fmt.Sprintf(`<a href="%s">%s</a>`, html.EscapeString(prefixBase(basePath, e.Href)), label)
		case clickable:
			labelHTML = fmt.Sprintf(`<a href="%s">%s</a>`, html.EscapeString(strings.TrimSpace(e.Href)), label)
		}
	}

	showChildren := len(e.Children) > 0 && (depth <= 0 || level < depth)
	if showChildren {
		sb.WriteString(pad + "<li><details open><summary>" + labelHTML + "</summary>\n")
		renderTOCList(sb, e.Children, basePath, depth, level+1, indent+1)
		sb.WriteString(pad + "</details></li>\n")
	} else {
		sb.WriteString(pad + "<li>" + labelHTML + "</li>\n")
	}
}

// prefixBase joins the OPF base directory to a book-relative TOC href (a URL
// that may carry a #fragment), escaping the directory to match.
func prefixBase(basePath, href string) string {
	if basePath != "" && basePath != "." {
		return epub.URLPath(basePath) + "/" + href
	}
	return href
}

func bookPath(outputDir, basePath, href string) string {
	if basePath != "" && basePath != "." {
		return filepath.Join(outputDir, filepath.FromSlash(basePath), filepath.FromSlash(href))
	}
	return filepath.Join(outputDir, filepath.FromSlash(href))
}

// extractSnippet reads an HTML page and returns the first meaningful sentence
// (up to ~150 chars) from its visible text content. Returns "" on any error.
func extractSnippet(htmlPath string) string {
	data, err := os.ReadFile(htmlPath)
	if err != nil {
		return ""
	}
	doc, err := gohtml.Parse(bytes.NewReader(data))
	if err != nil {
		return ""
	}
	return ExtractSnippetFromDoc(doc)
}

// ExtractSnippetFromDoc returns the first meaningful visible-text snippet from a parsed HTML document.
func ExtractSnippetFromDoc(doc *gohtml.Node) string {
	// Collect visible text from <body>, skipping nav/script/style/structural elements.
	var buf strings.Builder
	var walk func(*gohtml.Node)
	walk = func(n *gohtml.Node) {
		if n.Type == gohtml.ElementNode {
			if isOCROverlayNode(n) || nodeHasClass(n, "dht-missing-pages") {
				return
			}
			switch n.Data {
			case "script", "style", "template", "head", "nav", "button":
				return // skip non-content nodes
			case "div", "header", "footer":
				// Skip our structural divs (page-header, pdf-page-header, dht-navbar, etc.)
				if nodeHasClass(n, "page-header") || nodeHasClass(n, "pdf-page-header") ||
					nodeHasClass(n, "dht-navbar") || nodeHasClass(n, "dht-toolbar") ||
					nodeHasClass(n, "dht-search-panel") || nodeHasClass(n, "dht-bookmarks-panel") ||
					nodeAttr(n, "id") == "dht-nav" || nodeAttr(n, "id") == "dht-zoom-sync" {
					return
				}
			}
		}
		if n.Type == gohtml.TextNode {
			t := strings.TrimSpace(n.Data)
			if t != "" {
				if buf.Len() > 0 {
					buf.WriteByte(' ')
				}
				buf.WriteString(t)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if buf.Len() > 300 {
				return // collected enough
			}
			walk(c)
		}
	}
	// Start from body if available.
	body := findBodyNode(doc)
	if body != nil {
		walk(body)
	} else {
		walk(doc)
	}

	text := strings.TrimSpace(buf.String())
	if text == "" {
		return ""
	}

	const maxLen = 250
	runes := []rune(text)

	// Find up to 2 sentence boundaries (., !, ?) within maxLen.
	limit := len(runes)
	if limit > maxLen {
		limit = maxLen
	}
	sentences := 0
	for i, r := range runes[:limit] {
		if r == '.' || r == '!' || r == '?' {
			sentences++
			if sentences == 2 {
				return strings.TrimRightFunc(string(runes[:i+1]), unicode.IsSpace)
			}
		}
	}
	// Fewer than 2 sentences found within limit — return what we have.
	if len(runes) > maxLen {
		return strings.TrimRightFunc(string(runes[:maxLen]), unicode.IsSpace) + ".."
	}
	return text
}

// findBodyNode walks the parse tree to find the <body> element.
func findBodyNode(n *gohtml.Node) *gohtml.Node {
	if n.Type == gohtml.ElementNode && n.Data == "body" {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if found := findBodyNode(c); found != nil {
			return found
		}
	}
	return nil
}

// nodeAttr returns the value of the named attribute on an element node, or "".
func nodeAttr(n *gohtml.Node, name string) string {
	for _, a := range n.Attr {
		if a.Key == name {
			return a.Val
		}
	}
	return ""
}

// nodeHasClass reports whether an element node has the given CSS class.
func nodeHasClass(n *gohtml.Node, class string) bool {
	for _, word := range strings.Fields(nodeAttr(n, "class")) {
		if word == class {
			return true
		}
	}
	return false
}

// GenerateSinglePageIndex creates an index.html that instantly redirects
// to the single content page. Used when the book fits on one page —
// no TOC or navigation bars are needed.
func GenerateSinglePageIndex(book *epub.Book, outputDir string) (string, error) {
	indexPath := filepath.Join(outputDir, "index.html")

	spineHrefs := book.SpineHrefs()
	if len(spineHrefs) == 0 {
		return "", fmt.Errorf("book has no spine entries")
	}

	target := spineHrefs[0]
	if book.BasePath != "" && book.BasePath != "." {
		target = book.BasePath + "/" + target
	}

	// This path skips the navbar injection, so the icon has to be put on the content page
	// directly. The redirect page below is replaced before it ever paints, so it needs no
	// icon of its own - the page the reader lands on does.
	WriteFavicon(outputDir)
	injectFavicon(filepath.Join(outputDir, filepath.FromSlash(target)), path.Dir(target))

	if err := fsutil.WriteFile(indexPath, []byte(redirectStubHTML(epub.URLPath(target), book.Title)), 0o644); err != nil {
		return "", fmt.Errorf("write single-page index: %w", err)
	}
	return indexPath, nil
}

// redirectStubHTML renders the root index.html redirect stub for an EPUB with a base folder:
// scripts keep the instant history-preserving location.replace, while script-free readers get a
// meta refresh and a plain body link (OCR-INVOCATION 1.3 Part 1 item A.1). Deliberately carries no
// legacySignatures tokens so inspectLegacy still follows redirectTarget.
func redirectStubHTML(target, title string) string {
	label := strings.TrimSpace(title)
	if label == "" {
		label = "Document"
	}
	escapedTarget := html.EscapeString(target)
	escapedLabel := html.EscapeString(label)
	return fmt.Sprintf(`<!DOCTYPE html>
<html>
<head>
  <meta charset="UTF-8">
  <title>%s</title>
  <script>location.replace(%s);</script>
  <meta http-equiv="refresh" content="0; url=%s">
</head>
<body>
  <p><a href="%s">%s</a></p>
</body>
</html>
`, escapedLabel, jsString(target), escapedTarget, escapedTarget, escapedLabel)
}

// isOCROverlayNode reports whether n is an OCR overlay container or plate element.
func isOCROverlayNode(n *gohtml.Node) bool {
	if n.Type != gohtml.ElementNode {
		return false
	}
	return nodeHasClass(n, "ocr-fig") || nodeHasClass(n, "ocr-box") ||
		nodeHasClass(n, "ocr-overlay") || nodeHasClass(n, "ocr-plate")
}

// isImagePageNode reports whether n marks a full-page comic or scanned PDF image page.
func isImagePageNode(n *gohtml.Node) bool {
	if n.Type != gohtml.ElementNode {
		return false
	}
	return nodeHasClass(n, "pdf-page-scan") || (n.Data == "section" && nodeHasClass(n, "dht-page"))
}

// isImagePageFile reports whether the HTML file at pagePath contains a comic or scanned image page wrapper.
func isImagePageFile(pagePath string) bool {
	data, err := os.ReadFile(pagePath)
	if err != nil {
		return false
	}
	doc, err := gohtml.Parse(bytes.NewReader(data))
	if err != nil {
		return false
	}
	body := findBodyNode(doc)
	if body == nil {
		body = doc
	}
	found := false
	var walk func(*gohtml.Node)
	walk = func(n *gohtml.Node) {
		if found {
			return
		}
		if isImagePageNode(n) {
			found = true
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(body)
	return found
}

// pageLabel returns the localized "Page N" label for an image-page TOC entry.
func pageLabel(index int) string {
	return strings.ReplaceAll(i18n.S("Page {1}"), "{1}", strconv.Itoa(index))
}

// chapterLabel creates a human-readable label for a spine entry.
func chapterLabel(href string, index int) string {
	base := filepath.Base(href)
	ext := filepath.Ext(base)
	name := strings.TrimSuffix(base, ext)

	// Clean up common naming patterns
	name = strings.ReplaceAll(name, "_", " ")
	name = strings.ReplaceAll(name, "-", " ")

	if name == "" {
		return fmt.Sprintf("Chapter %d", index)
	}
	return fmt.Sprintf("%d. %s", index, name)
}
