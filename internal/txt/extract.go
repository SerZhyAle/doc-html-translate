// Package txt handles plain text file conversion to HTML pages.
// Paragraphs are detected by blank lines. Long files are split into pages.
package txt

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"html"
	"path/filepath"
	"strings"

	"golang.org/x/text/encoding/unicode"

	"doc-html-translate/internal/epub"
	"doc-html-translate/internal/fsutil"
	"doc-html-translate/internal/limits"
	"doc-html-translate/internal/logging"
	"doc-html-translate/internal/textutil"
)

// Byte-order marks, in the order they must be tested. UTF-8's is three bytes and cannot be
// confused with the others; the two UTF-16 marks are each other's reverse, which is the whole
// point of them.
var (
	bomUTF8    = []byte{0xEF, 0xBB, 0xBF}
	bomUTF16LE = []byte{0xFF, 0xFE}
	bomUTF16BE = []byte{0xFE, 0xFF}
)

// decodeText turns a text file's raw bytes into a string, honouring the encoding those bytes
// declare instead of assuming every byte is a character.
//
// Reading the bytes as-is is what turned a Notepad "Unicode" save into mojibake: UTF-16 text
// is two bytes per character, so a Cyrillic file came out as its low bytes
// ("Это обычное" -> "-B> >1KG=>5"). ASCII-in-UTF-16 survived only by accident - it is exactly
// "every character followed by a NUL", and the single-page merge strips control characters on
// its way past - which is why the same file read correctly, or as spaced-out letters, or as
// mojibake, depending on the alphabet and on -multipage. The decode belongs here; the merge's
// NUL-stripping is a coincidence, not a fix.
//
// The ladder, identical in both editions (docs/PARITY.md): a BOM is authoritative; then
// BOM-less UTF-16 by its NUL pattern; then UTF-8, tolerating a little damage (acceptAsUTF8);
// then a Cyrillic legacy code page by detection; then windows-1252 as the Western fallback.
// The result is always valid UTF-8, and damage shows as U+FFFD rather than vanishing.
func decodeText(raw []byte) string {
	switch {
	case bytes.HasPrefix(raw, bomUTF8):
		// Left in place, the mark showed up as an invisible character opening the first
		// paragraph.
		return textutil.DecodeUTF8(raw[len(bomUTF8):])
	case bytes.HasPrefix(raw, bomUTF16LE):
		return decodeUTF16(raw[len(bomUTF16LE):], unicode.LittleEndian)
	case bytes.HasPrefix(raw, bomUTF16BE):
		return decodeUTF16(raw[len(bomUTF16BE):], unicode.BigEndian)
	}
	if order, ok := sniffUTF16(raw); ok {
		if order == binary.BigEndian {
			return decodeUTF16(raw, unicode.BigEndian)
		}
		return decodeUTF16(raw, unicode.LittleEndian)
	}
	if acceptAsUTF8(raw) {
		return textutil.DecodeUTF8(raw)
	}
	return decodeLegacy(raw)
}

// decodeUTF16 decodes BOM-less UTF-16; a lone surrogate or an odd trailing byte becomes U+FFFD.
func decodeUTF16(raw []byte, order unicode.Endianness) string {
	out, err := unicode.UTF16(order, unicode.IgnoreBOM).NewDecoder().Bytes(raw)
	if err != nil {
		return textutil.DecodeUTF8(raw)
	}
	return string(out)
}

// decodeLegacy handles bytes that carry no BOM and are not UTF-8. A pre-Unicode Cyrillic code
// page (Windows-1251, KOI8-R, CP866, ISO-8859-5) is used only when the decode is confidently
// Russian; anything else is read as windows-1252, the Western default, because writing the raw
// bytes into a page that declares UTF-8 turned every accented letter into garbage. The chosen
// encoding is logged, so a reader whose decades-old .txt suddenly reads correctly can see why.
func decodeLegacy(raw []byte) string {
	text, encName, ok := detectLegacy(raw)
	if !ok {
		western, found := textutil.LookupCodec(westernLabel)
		if !found {
			return textutil.DecodeUTF8(raw)
		}
		text, encName = western.Decode(raw), western.Name()
	}
	logging.Printf("  Decoded from %s\n", encName)
	return text
}

// paragraphsPerPage controls how many paragraphs go into one HTML page.
const paragraphsPerPage = 30

// Extract reads a plain text file, generates per-page HTML files in outputDir,
// and returns an *epub.Book adapter for pipeline compatibility.
func Extract(txtPath, outputDir string) (*epub.Book, error) {
	raw, err := limits.ReadTextInput(txtPath)
	if err != nil {
		return nil, fmt.Errorf("open txt: %w", err)
	}

	paragraphs := parseParagraphs(raw)
	if len(paragraphs) == 0 {
		return nil, fmt.Errorf("no text content found: %s", txtPath)
	}

	title := txtTitle(txtPath)
	book := &epub.Book{
		Title:    title,
		BasePath: "",
	}

	totalPages := (len(paragraphs) + paragraphsPerPage - 1) / paragraphsPerPage
	for pageIdx := 0; pageIdx < totalPages; pageIdx++ {
		start := pageIdx * paragraphsPerPage
		end := start + paragraphsPerPage
		if end > len(paragraphs) {
			end = len(paragraphs)
		}

		pageNum := pageIdx + 1
		href := fmt.Sprintf("page_%03d.html", pageNum)
		id := fmt.Sprintf("page_%03d", pageNum)

		pageHTML := buildPageHTML(title, pageNum, totalPages, paragraphs[start:end])
		if err := fsutil.WriteFile(filepath.Join(outputDir, href), []byte(pageHTML), 0o644); err != nil {
			return nil, fmt.Errorf("write page %d: %w", pageNum, err)
		}

		book.Manifest = append(book.Manifest, epub.ManifestItem{
			ID:        id,
			Href:      href,
			MediaType: "text/html",
		})
		book.Spine = append(book.Spine, epub.SpineItem{IDRef: id})
	}

	logging.Printf("  Title: %s\n", title)
	logging.Printf("  Paragraphs: %d \u2192 Pages: %d\n", len(paragraphs), totalPages)

	return book, nil
}

// parseParagraphs splits a document's bytes into paragraphs.
// Strategy:
//   - Normalize line endings to \n (handles \r\n and \r).
//   - If the text contains blank lines, use them as paragraph separators
//     (consecutive non-blank lines are joined with a space).
//   - If there are NO blank lines (typical for Linux single-\n files),
//     treat each non-empty line as its own paragraph.
func parseParagraphs(raw []byte) []string {
	normalized := textutil.NormalizeLineSeparators(decodeText(raw))

	if strings.Contains(normalized, "\n\n") {
		return parseByBlankLines(normalized)
	}
	return parseByLines(normalized)
}

// scanLines invokes fn for each '\n'-delimited line in s without allocating a []string slice
// for every line in the file.
func scanLines(s string, fn func(line string)) {
	for {
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			fn(s)
			return
		}
		fn(s[:i])
		s = s[i+1:]
	}
}

// parseByBlankLines groups consecutive non-blank lines into paragraphs,
// splitting on blank lines.
func parseByBlankLines(text string) []string {
	var paragraphs []string
	var current strings.Builder
	scanLines(text, func(line string) {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			if current.Len() > 0 {
				paragraphs = append(paragraphs, current.String())
				current.Reset()
			}
			return
		}
		if current.Len() > 0 {
			current.WriteByte(' ')
		}
		current.WriteString(trimmed)
	})
	if current.Len() > 0 {
		paragraphs = append(paragraphs, current.String())
	}
	return paragraphs
}

// parseByLines treats each non-empty line as its own paragraph.
// Used for files with single-\n line separators (no blank lines).
func parseByLines(text string) []string {
	var paragraphs []string
	scanLines(text, func(line string) {
		if t := strings.TrimSpace(line); t != "" {
			paragraphs = append(paragraphs, t)
		}
	})
	return paragraphs
}

// buildPageHTML generates an HTML page from a slice of paragraphs.
func buildPageHTML(title string, pageNum, totalPages int, paragraphs []string) string {
	var sb strings.Builder
	// No lang: the source declares none, and a guessed one can stop Chrome offering
	// "Translate page"; without it Chrome detects the language itself.
	sb.WriteString("<!DOCTYPE html>\n<html>\n<head>\n")
	sb.WriteString("  <meta charset=\"UTF-8\">\n")
	sb.WriteString("  <meta name=\"viewport\" content=\"width=device-width, initial-scale=1.0\">\n")
	fmt.Fprintf(&sb, "  <title>%s — Page %d</title>\n", html.EscapeString(title), pageNum)
	sb.WriteString("  <style>\n")
	sb.WriteString("    body { font-family: Georgia, 'Times New Roman', serif; width: 95%; max-width: 1400px; margin: 2em auto; padding: 0 1em; line-height: 1.6; }\n")
	sb.WriteString("    p { margin: 0.8em 0; text-indent: 1.5em; }\n")
	sb.WriteString("  </style>\n</head>\n<body>\n")
	// Page number is shown in the injected navbar (top-right); no body header needed.
	for _, para := range paragraphs {
		fmt.Fprintf(&sb, "  <p>%s</p>\n", html.EscapeString(para))
	}
	sb.WriteString("</body>\n</html>\n")
	return sb.String()
}

// txtTitle extracts a human-readable title from the file path (filename without extension).
func txtTitle(txtPath string) string {
	base := filepath.Base(txtPath)
	return strings.TrimSuffix(base, filepath.Ext(base))
}
