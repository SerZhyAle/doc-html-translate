package report

import (
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// DIAGNOSTIC-REPORT 8 B keeps user-authored names out of every file of the bundle, and a document
// file name or title is one. The reader of a report is told the format and the failure, never which
// book it was; the user can name the book in the message if it matters.
const (
	documentPlaceholder = "<document>"
	titlePlaceholder    = "<document title>"
)

// documentExts are the formats a user converts, spelled the way a path ends. Image and HTML
// outputs are left out on purpose: `images/img-012.png` and `index.html` are the app's own names
// and the author needs them to read a failure.
const documentExts = `epub|pdf|mobi|azw3|azw|fb2|rtf|txt|md|markdown|docx|doc|odt|cbz|cbr|cb7|cbt|fd-sec`

var (
	// A path is a drive, UNC, %VARIABLE%, or <appdir>/<path> root followed by optional folders; its last component is a
	// document file name when it ends in one of documentExts. Folders may hold spaces, so the
	// folder part is lazy: the first folder prefix that leaves a component ending in a document
	// extension is taken, and the scan resumes behind it for a second path on the same line.
	// '<' and '>' are not filename characters, so a replaced name is not matched again, while folder segments may already hold <document>.
	pathedDocument = regexp.MustCompile(`(?i)((?:[A-Za-z]:[\\/]|\\\\|(?:%[A-Za-z]+%|<appdir>|<path>)[\\/])(?:(?:<document>|[^\r\n"<>|*?])*?[\\/])??)[^\\/\r\n"<>|*?]+?(\.(?:` + documentExts + `))\b`)
	// Every format's extractor logs `  Title: <title>` through the timestamped logger (`[HH:MM:SS]   Title: <title>`);
	// the title is the book's, not the app's. Match optional run-log or GUI-log timestamps and preserve CRLF endings.
	titleLine = regexp.MustCompile(`(?m)^((?:\[\d{2}:\d{2}:\d{2}\][ \t]+|\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})[ \t]+)?[ \t]*Title:[ \t])[^\r\n]*`)
	// Protected spans that hiddenNames.re must never rewrite: redaction/path placeholders,
	// JSON object keys, and key=value / key: value field names.
	placeholderSpan = regexp.MustCompile(`\[REDACTED\]|<document(?: title)?>|<appdir>|<path>|%USERPROFILE%|%LOCALAPPDATA%`)
	jsonKeySpan     = regexp.MustCompile(`(?m)(?:^|[\n\r{,\[])[ \t]*("(?:[^"\\]|\\.)*")[ \t]*:`)
	kvEqKeySpan     = regexp.MustCompile(`(?m)(?:^|[ \t?&;(\[{,])(["']?[A-Za-z0-9_.-]+["']?)[ \t]*=`)
	kvColonKeySpan  = regexp.MustCompile(`(?m)(?:^[ \t]*(?:\[\d{2}:\d{2}:\d{2}\][ \t]+|\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})[ \t]+)?|[;,({\[]\s*)(["']?[A-Za-z0-9_.-]+["']?)[ \t]*:`)
)

// hiddenNames is the set of names this process knows belong to the document it is converting:
// the names a path-shaped rule cannot see (a bare file name in a message, the output folder named
// after the book).
var hiddenNames struct {
	sync.Mutex
	names []string
	re    *regexp.Regexp
}

// HideDocument registers the name of the document at path, without its extension, so every later
// Redact replaces it with a placeholder and the extension (the format) stays readable. The run
// calls it for the input file before the first line that names it.
func HideDocument(path string) {
	base := baseName(path)
	hide(strings.TrimSuffix(base, filepath.Ext(base)))
}

// HideFolder is HideDocument for a folder, whose whole name is kept as the name: the output
// folder is named after the book, and a name like "Vol 1.2" has no extension to strip.
func HideFolder(path string) {
	hide(baseName(path))
}

func baseName(path string) string {
	base := filepath.Base(strings.TrimRight(path, `\/`))
	if base == "." || base == string(filepath.Separator) {
		return ""
	}
	return base
}

// hide registers name and its percent-encoded form. A name under three characters is not
// registered: it would be a word of the log, not a name.
func hide(name string) {
	if len([]rune(name)) < 3 {
		return
	}
	hiddenNames.Lock()
	defer hiddenNames.Unlock()
	for _, form := range []string{name, url.PathEscape(name)} {
		if !containsString(hiddenNames.names, form) {
			hiddenNames.names = append(hiddenNames.names, form)
		}
	}
	// The longest name goes first: the file name must be replaced whole, or its stem would be
	// replaced inside it and leave the extension behind.
	sort.Slice(hiddenNames.names, func(i, j int) bool { return len(hiddenNames.names[i]) > len(hiddenNames.names[j]) })
	quoted := make([]string, len(hiddenNames.names))
	for i, n := range hiddenNames.names {
		quoted[i] = regexp.QuoteMeta(n)
	}
	hiddenNames.re = regexp.MustCompile(`(?i)` + strings.Join(quoted, "|"))
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// hideDocumentNames replaces document names and titles in s with placeholders.
// Titles run first so a registered name such as "title" cannot mask a Title line; bare-name
// matching skips redaction placeholders and JSON/KV field keys, and pathedDocument catches any
// remaining paths (including files inside folders already replaced with <document>).
func hideDocumentNames(s string) string {
	s = titleLine.ReplaceAllString(s, "${1}"+titlePlaceholder)
	hiddenNames.Lock()
	re := hiddenNames.re
	hiddenNames.Unlock()
	if re != nil {
		s = replaceHiddenNames(s, re)
	}
	return pathedDocument.ReplaceAllString(s, "${1}"+documentPlaceholder+"${2}")
}

func replaceHiddenNames(s string, re *regexp.Regexp) string {
	matches := re.FindAllStringIndex(s, -1)
	if len(matches) == 0 {
		return s
	}
	protected := protectedSpans(s)
	var b strings.Builder
	last := 0
	for _, m := range matches {
		if overlapsAny(m[0], m[1], protected) {
			continue
		}
		b.WriteString(s[last:m[0]])
		b.WriteString(documentPlaceholder)
		last = m[1]
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

func protectedSpans(s string) [][2]int {
	var spans [][2]int
	for _, m := range placeholderSpan.FindAllStringIndex(s, -1) {
		spans = append(spans, [2]int{m[0], m[1]})
	}
	for _, re := range []*regexp.Regexp{jsonKeySpan, kvEqKeySpan, kvColonKeySpan} {
		for _, m := range re.FindAllStringSubmatchIndex(s, -1) {
			if len(m) >= 4 && m[2] >= 0 {
				spans = append(spans, [2]int{m[2], m[3]})
			}
		}
	}
	return spans
}

func overlapsAny(start, end int, spans [][2]int) bool {
	for _, sp := range spans {
		if start < sp[1] && end > sp[0] {
			return true
		}
	}
	return false
}
