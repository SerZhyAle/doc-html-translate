// Package md handles Markdown file conversion to HTML pages.
// Uses github.com/yuin/goldmark for Markdown → HTML rendering.
package md

import (
	"bytes"
	"fmt"
	"html"
	"path/filepath"
	"strings"

	"doc-html-translate/internal/assets"
	"doc-html-translate/internal/epub"
	"doc-html-translate/internal/fsutil"
	"doc-html-translate/internal/limits"
	"doc-html-translate/internal/logging"

	"github.com/yuin/goldmark"
	gohtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Extract reads a Markdown file, converts it to HTML, generates per-page HTML
// files in outputDir, and returns an *epub.Book adapter for pipeline compatibility.
// Local images the Markdown references are copied into outputDir so they still display.
func Extract(mdPath, outputDir string) (*epub.Book, error) {
	data, err := limits.ReadTextInput(mdPath)
	if err != nil {
		return nil, fmt.Errorf("open markdown: %w", err)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, fmt.Errorf("no content found: %s", mdPath)
	}

	// Render full Markdown to HTML
	var htmlBuf bytes.Buffer
	if err := goldmark.Convert(data, &htmlBuf); err != nil {
		return nil, fmt.Errorf("render markdown: %w", err)
	}

	title := fileTitle(mdPath)
	copier, err := assets.NewCopier(filepath.Dir(mdPath), outputDir)
	if err != nil {
		return nil, err
	}
	body, err := copyImages(htmlBuf.String(), copier)
	if err != nil {
		return nil, fmt.Errorf("render markdown: %w", err)
	}

	book := &epub.Book{
		Title:    title,
		BasePath: "",
	}

	// Split by <h1> or <h2> tags for pagination
	sections := splitBySections(body)
	if len(sections) == 0 {
		sections = []string{body}
	}

	totalPages := len(sections)
	for i, section := range sections {
		pageNum := i + 1
		href := fmt.Sprintf("page_%03d.html", pageNum)
		id := fmt.Sprintf("page_%03d", pageNum)

		section, err = applyBlockDir(section)
		if err != nil {
			return nil, fmt.Errorf("render markdown page %d: %w", pageNum, err)
		}
		pageHTML := wrapPageHTML(title, pageNum, totalPages, section)
		if err := fsutil.WriteFile(filepath.Join(outputDir, href), []byte(pageHTML), 0o644); err != nil {
			return nil, fmt.Errorf("write page %d: %w", pageNum, err)
		}

		book.Manifest = append(book.Manifest, epub.ManifestItem{
			ID: id, Href: href, MediaType: "text/html",
		})
		book.Spine = append(book.Spine, epub.SpineItem{IDRef: id})
	}

	logging.Printf("  Title: %s\n", title)
	logging.Printf("  Sections: %d\n", totalPages)
	if n := copier.Files(); n > 0 {
		logging.Printf("  Images: %d\n", n)
	}

	return book, nil
}

// copyImages copies the local images the rendered HTML references into the output and
// points each reference at its copy.
func copyImages(rendered string, copier *assets.Copier) (string, error) {
	if !strings.Contains(rendered, "<img") {
		return rendered, nil // nothing to copy: keep goldmark's output byte for byte
	}
	ctx := &gohtml.Node{Type: gohtml.ElementNode, Data: "body", DataAtom: atom.Body}
	nodes, err := gohtml.ParseFragment(strings.NewReader(rendered), ctx)
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	for _, n := range nodes {
		ctx.AppendChild(n)
	}
	copier.RewriteHTML(ctx)
	for n := ctx.FirstChild; n != nil; n = n.NextSibling {
		if err := gohtml.Render(&sb, n); err != nil {
			return "", err
		}
	}
	return sb.String(), nil
}

// voidElements never have an end tag, so their start tag opens no nesting level.
var voidElements = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true, "img": true,
	"input": true, "link": true, "meta": true, "param": true, "source": true, "track": true, "wbr": true,
}

// splitBySections splits HTML content at its top-level <h1> or <h2> boundaries.
// Each section includes everything from one heading to the next.
// Content before the first heading becomes the first section. A heading inside a
// blockquote or a list item belongs to that block: cutting there split the block
// across two pages with unbalanced markup, and the extension's md.js splits at
// top-level headings only (docs/PARITY.md, Markdown sections).
func splitBySections(body string) []string {
	var sections []string
	var indices []int
	z := gohtml.NewTokenizer(strings.NewReader(body))
	depth, offset := 0, 0
	for {
		tt := z.Next()
		if tt == gohtml.ErrorToken {
			break
		}
		switch tt {
		case gohtml.StartTagToken:
			name, _ := z.TagName()
			if depth == 0 && (string(name) == "h1" || string(name) == "h2") {
				indices = append(indices, offset)
			}
			if !voidElements[string(name)] {
				depth++
			}
		case gohtml.EndTagToken:
			if depth > 0 {
				depth--
			}
		}
		offset += len(z.Raw())
	}

	if len(indices) == 0 {
		return []string{body}
	}

	// Content before first heading
	if indices[0] > 0 {
		pre := strings.TrimSpace(body[:indices[0]])
		if pre != "" {
			sections = append(sections, pre)
		}
	}

	for i, idx := range indices {
		end := len(body)
		if i+1 < len(indices) {
			end = indices[i+1]
		}
		sections = append(sections, body[idx:end])
	}

	return sections
}

// wrapPageHTML wraps rendered Markdown HTML into a full HTML page.
func wrapPageHTML(title string, pageNum, totalPages int, content string) string {
	var sb strings.Builder
	// Markdown declares no language, so the page declares none rather than a guessed one:
	// a wrong <html lang> can stop Chrome offering "Translate page", while no declaration
	// lets it detect the language from the text.
	sb.WriteString("<!DOCTYPE html>\n<html>\n<head>\n")
	sb.WriteString("  <meta charset=\"UTF-8\">\n")
	sb.WriteString("  <meta name=\"viewport\" content=\"width=device-width, initial-scale=1.0\">\n")
	fmt.Fprintf(&sb, "  <title>%s — Page %d</title>\n", html.EscapeString(title), pageNum)
	sb.WriteString("  <style>\n")
	sb.WriteString("    body { font-family: -apple-system, 'Segoe UI', Helvetica, Arial, sans-serif; width: 95%; max-width: 1400px; margin: 2em auto; padding: 0 1em; line-height: 1.6; }\n")
	sb.WriteString("    pre { background: #f6f8fa; padding: 1em; overflow-x: auto; border-radius: 6px; direction: ltr; text-align: left; }\n")
	sb.WriteString("    code { background: #f0f0f0; padding: 0.2em 0.4em; border-radius: 3px; font-size: 0.9em; unicode-bidi: isolate; }\n")
	sb.WriteString("    pre code { background: none; padding: 0; unicode-bidi: normal; }\n")
	sb.WriteString("    blockquote { border-inline-start: 4px solid #ddd; margin: 1em 0; padding: 0.5em 1em; color: #555; }\n")
	sb.WriteString("    table { border-collapse: collapse; width: 100%; }\n")
	sb.WriteString("    th, td { border: 1px solid #ddd; padding: 0.5em; text-align: start; }\n")
	sb.WriteString("    img { max-width: 100%; }\n")
	sb.WriteString("  </style>\n</head>\n<body>\n")
	// Page number is shown in the injected navbar (top-right); no body header needed.
	sb.WriteString(content)
	sb.WriteString("\n</body>\n</html>\n")
	return sb.String()
}

// blockDirTags are block-level elements produced by Markdown rendering that take dir="auto"
// so right-to-left prose aligns and orders punctuation correctly without setting dir on <html>.
var blockDirTags = map[string]bool{
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"p": true, "ul": true, "ol": true, "li": true,
	"blockquote": true, "table": true, "th": true, "td": true,
}

// applyBlockDir sets dir="auto" on Markdown block elements that do not already declare a
// direction, and dir="ltr" on <pre> blocks so code stays left-to-right even inside RTL prose.
func applyBlockDir(rendered string) (string, error) {
	ctx := &gohtml.Node{Type: gohtml.ElementNode, Data: "body", DataAtom: atom.Body}
	nodes, err := gohtml.ParseFragment(strings.NewReader(rendered), ctx)
	if err != nil {
		return "", err
	}
	for _, n := range nodes {
		ctx.AppendChild(n)
	}
	var walk func(*gohtml.Node)
	walk = func(n *gohtml.Node) {
		if n.Type == gohtml.ElementNode {
			if n.Data == "pre" {
				if !hasAttr(n, "dir") {
					n.Attr = append(n.Attr, gohtml.Attribute{Key: "dir", Val: "ltr"})
				}
				return
			}
			if blockDirTags[n.Data] && !hasAttr(n, "dir") {
				n.Attr = append(n.Attr, gohtml.Attribute{Key: "dir", Val: "auto"})
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	for n := ctx.FirstChild; n != nil; n = n.NextSibling {
		walk(n)
	}
	var sb strings.Builder
	for n := ctx.FirstChild; n != nil; n = n.NextSibling {
		if err := gohtml.Render(&sb, n); err != nil {
			return "", err
		}
	}
	return sb.String(), nil
}

func hasAttr(n *gohtml.Node, key string) bool {
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == key {
			return true
		}
	}
	return false
}

func fileTitle(path string) string {
	base := filepath.Base(path)
	return strings.TrimSuffix(base, filepath.Ext(base))
}
