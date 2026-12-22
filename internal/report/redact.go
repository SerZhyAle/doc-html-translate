package report

import (
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const (
	appDirPlaceholder = "<appdir>"
	pathPlaceholder   = "<path>"
)

// safeGeneratedLeaf matches app-generated filenames that are safe to keep after <path> so
// failure logs stay readable without exposing user-authored names.
var safeGeneratedLeaf = regexp.MustCompile(`^(?:page-\d+\.html|img-\d+\.[a-z0-9]+|run-\d{8}-\d{6}-(?:gui)?\d+\.log)$`)

// appDir returns the running executable's directory so portable installs collapse to <appdir>.
// A variable so tests can set it deterministically.
var appDir = func() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Dir(exe)
}

// redaction is one rule. The list is ordered and open: a future secret or personal-data field
// is one more entry here and is inherited by every report, rather than a new pass somewhere.
type redaction struct {
	re   *regexp.Regexp
	with string
}

// redactions are the rules that do not depend on the machine.
// Follows DIAGNOSTIC-REPORT 0.12 (rules 3, 7, 8 C) using the contract marker [REDACTED].
var redactions = []redaction{
	// 1. Google API key shapes (recognisable with or without label).
	{
		re:   regexp.MustCompile(`AIza[A-Za-z0-9_\-]{35,}`),
		with: "[REDACTED]",
	},
	// 2. Xtream-style credential-in-path: /live|movie|series/<user>/<pass>/<id>.
	{
		re:   regexp.MustCompile(`(?i)(/(?:live|movie|series)/)[^/\s\[\]]+/[^/\s\[\]]+(/[^/\s]+)`),
		with: "${1}[REDACTED]/[REDACTED]${2}",
	},
	// 3. URL userinfo (including passwords with /, ?, # before @host).
	{
		re:   regexp.MustCompile(`(?i)(https?://)[^/\s@:]+:[^@\s]+@`),
		with: "${1}[REDACTED]:[REDACTED]@",
	},
	{
		re:   regexp.MustCompile(`(?i)(https?://)[^/\s@]+@`),
		with: "${1}[REDACTED]@",
	},
	// 4. Secret query parameters (signed CDN signatures, tokens, keys, passwords), supporting &amp;.
	{
		re:   regexp.MustCompile(`(?i)((?:[?&]|&amp;)(?:X-Amz-Signature|X-Amz-Credential|X-Amz-Security-Token|wmsAuthSign|hdnts|hdnea|Policy|Key-Pair-Id|api_key|apiKey|client_secret|clientSecret|refresh_token|refreshToken|access_token|accessToken|auth_token|authToken|googleKey|google_key|token|password|pass|accessPin|pin|secret|auth|sig|signature|key)=)([^&\s"'#\[\]]+)`),
		with: "${1}[REDACTED]",
	},
	// 5. JSON structured fields: string values under secret keys.
	{
		re:   regexp.MustCompile(`(?i)("(?:accessPin|pin|password|pass|token|accessToken|refreshToken|authToken|access_token|refresh_token|auth_token|secret|clientSecret|client_secret|apiKey|api_key|googleKey|google_key|auth|authorization|signature|sig|X-Amz-Signature|X-Amz-Credential|X-Amz-Security-Token|wmsAuthSign|hdnts|hdnea|Policy|Key-Pair-Id)"\s*:\s*)"(?:[^"\\[\]]|\\.)*"`),
		with: `${1}"[REDACTED]"`,
	},
	// 6. JSON structured fields: numeric/primitive values under secret keys.
	{
		re:   regexp.MustCompile(`(?i)("(?:accessPin|pin|password|pass|token|secret|key)"\s*:\s*)\d+`),
		with: `${1}"[REDACTED]"`,
	},
	// 7. Connection string / semicolon-separated key-value pairs.
	{
		re:   regexp.MustCompile(`(?i)((?:^|[;\s])(?:password|pass|userpass|secret|token|auth|accesspin|api_key|apikey)\s*=\s*)([^;\s"'\[\]]+)(;|\s|$)`),
		with: "${1}[REDACTED]${3}",
	},
	// 8. Bearer tokens.
	{
		re:   regexp.MustCompile(`(?i)(Bearer\s+)[A-Za-z0-9_\-\.]{8,}`),
		with: "${1}[REDACTED]",
	},
	// 9. Generic key=value or key: value pairs (short and long secrets).
	{
		re:   regexp.MustCompile(`(?i)((?:key|token|secret|password|accesspin|pin|apikey|api_key|client_secret)["']?\s*[=:]\s*["']?)([^"'\s,;{}\[\]]+)`),
		with: "${1}[REDACTED]",
	},
	// 10. Free-text password labels (e.g. "Password hunter2") run in redactFreeTextSecrets
	// below so the product's own "Opening FileDO secret file " status prefix is preserved.
}

// pathRedactions hide where the user lives and where a portable copy sits without hiding what
// they converted. They are built per call because the locations come from the environment,
// which a test moves.
//
// Locations are sorted longest-first: %LOCALAPPDATA% sits inside %USERPROFILE%, and a portable
// <appdir> may sit inside either, so the most specific prefix must match first.
func pathRedactions() []redaction {
	type rootRule struct{ dir, with string }
	candidates := []rootRule{
		{os.Getenv("LOCALAPPDATA"), "%LOCALAPPDATA%"},
		{userHome(), "%USERPROFILE%"},
		{appDir(), appDirPlaceholder},
	}
	filtered := make([]rootRule, 0, len(candidates))
	for _, c := range candidates {
		dir := strings.TrimRight(c.dir, `\/`)
		if dir == "" || isRootPath(dir) {
			continue
		}
		filtered = append(filtered, rootRule{dir: dir, with: c.with})
	}
	sort.SliceStable(filtered, func(i, j int) bool { return len(filtered[i].dir) > len(filtered[j].dir) })

	var rules []redaction
	for _, r := range filtered {
		dir := r.dir
		// Settings JSON doubles Windows separators; logs and settings can also carry
		// slash paths and percent-escaped file URLs.
		slash := strings.ReplaceAll(dir, `\`, `/`)
		urlPath := slash
		if !strings.HasPrefix(urlPath, "/") {
			urlPath = "/" + urlPath // file:///C:/Users/... on Windows
		}
		variants := []string{
			(&url.URL{Scheme: "file", Path: urlPath}).String(),
			strings.ReplaceAll(dir, `\`, `\\`),
			slash,
			dir,
		}
		seen := make(map[string]bool, len(variants))
		for _, variant := range variants {
			if seen[variant] {
				continue
			}
			seen[variant] = true
			rules = append(rules, redaction{
				re:   regexp.MustCompile(`(?i)` + regexp.QuoteMeta(variant) + `([\\/"';,\s)\]}:>]|$)`),
				with: r.with + "${1}",
			})
		}
	}
	return rules
}

func isRootPath(dir string) bool {
	if len(dir) == 2 && isASCIIAlpha(dir[0]) && dir[1] == ':' {
		return true
	}
	return filepath.Dir(dir) == dir
}

func userHome() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return home
}

var freeTextSecretRule = regexp.MustCompile(`(?i)((?:password|pass|secret)\s+)(["']?[^"'\s,;{}\[\]]+["']?)`)

// redactFreeTextSecrets applies rule 10 while leaving the product's own "Opening FileDO secret file "
// status prefix (internal/pipeline/container.go) intact.
func redactFreeTextSecrets(s string) string {
	matches := freeTextSecretRule.FindAllStringSubmatchIndex(s, -1)
	if len(matches) == 0 {
		return s
	}
	var b strings.Builder
	last := 0
	for _, m := range matches {
		if s[m[2]:m[3]] == "secret " && s[m[4]:m[5]] == "file" && strings.HasSuffix(s[:m[0]], "Opening FileDO ") {
			continue
		}
		b.WriteString(s[last:m[4]])
		b.WriteString("[REDACTED]")
		last = m[5]
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// Redact removes from s everything that must not reach the author: credentials outright, the
// user's own folder layout reduced to safe variables/markers, and the names and titles of their
// documents (DIAGNOSTIC-REPORT 8 B). Known-prefix collapse and credential rules run first, then
// document names/titles, and finally generic collapse of any remaining non-profile absolute
// paths so neither user folder layouts nor unredacted document folders survive.
func Redact(s string) string {
	for _, r := range pathRedactions() {
		s = r.re.ReplaceAllString(s, r.with)
	}
	for _, r := range redactions {
		s = r.re.ReplaceAllString(s, r.with)
	}
	s = redactFreeTextSecrets(s)
	s = hideDocumentNames(s)
	return redactAbsolutePaths(s)
}

// RedactBytes is Redact for file content.
func RedactBytes(b []byte) []byte {
	return []byte(Redact(string(b)))
}

// redactAbsolutePaths collapses remaining non-profile Windows drive, UNC, and file:// paths to
// <path> (preserving only <document>[.<ext>] or allowlisted tool/app basenames). Linear-time
// scanning avoids regex backtracking and respects JSON escaping and balanced parentheses.
func redactAbsolutePaths(s string) string {
	var b strings.Builder
	last := 0
	for i := 0; i < len(s); {
		rootEnd, sep, isFileURL, ok := matchAbsPathStart(s, i)
		if !ok {
			i++
			continue
		}
		end, leaf := scanAbsPath(s, i, rootEnd, sep, isFileURL)
		b.WriteString(s[last:i])
		if safePathLeaf(leaf) {
			b.WriteString(pathPlaceholder)
			b.WriteString(sep)
			b.WriteString(leaf)
		} else {
			b.WriteString(pathPlaceholder)
		}
		last = end
		i = end
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

func matchAbsPathStart(s string, i int) (rootEnd int, sep string, isFileURL bool, ok bool) {
	if i > 0 && isASCIIWord(s[i-1]) {
		return 0, "", false, false
	}
	// file:// URLs: file:///C:/... or file://server/...
	if i+7 < len(s) && strings.EqualFold(s[i:i+7], "file://") {
		rest := i + 7
		if rest+3 < len(s) && s[rest] == '/' && isASCIIAlpha(s[rest+1]) && s[rest+2] == ':' && s[rest+3] == '/' {
			return rest + 4, "/", true, true
		}
		if rest < len(s) && isHostChar(s[rest]) {
			j := rest
			for j < len(s) && isHostChar(s[j]) {
				j++
			}
			if j < len(s) && s[j] == '/' {
				return j + 1, "/", true, true
			}
		}
		return 0, "", false, false
	}
	// Windows drive paths: C:\\, C:\, C:/
	if i+2 < len(s) && isASCIIAlpha(s[i]) && s[i+1] == ':' {
		if i+3 < len(s) && s[i+2] == '\\' && s[i+3] == '\\' {
			return i + 4, `\\`, false, true
		}
		if s[i+2] == '\\' {
			return i + 3, `\`, false, true
		}
		if s[i+2] == '/' && (i+3 >= len(s) || s[i+3] != '/') {
			return i + 3, "/", false, true
		}
		return 0, "", false, false
	}
	// Windows UNC paths: \\\\server\\ (JSON) or \\server\ (native).
	if i > 0 && (s[i-1] == '\\' || s[i-1] == ':') {
		return 0, "", false, false
	}
	if i+4 < len(s) && s[i:i+4] == `\\\\` && isHostChar(s[i+4]) {
		j := i + 4
		for j < len(s) && isHostChar(s[j]) {
			j++
		}
		if j+1 < len(s) && s[j] == '\\' && s[j+1] == '\\' {
			return j + 2, `\\`, false, true
		}
		return 0, "", false, false
	}
	if i+2 < len(s) && s[i] == '\\' && s[i+1] == '\\' && isHostChar(s[i+2]) {
		j := i + 2
		for j < len(s) && isHostChar(s[j]) {
			j++
		}
		if j < len(s) && s[j] == '\\' && (j+1 >= len(s) || s[j+1] != '\\') {
			return j + 1, `\`, false, true
		}
	}
	return 0, "", false, false
}

func scanAbsPath(s string, start, rootEnd int, sep string, isFileURL bool) (end int, leaf string) {
	if isFileURL {
		lastSepEnd := rootEnd
		j := rootEnd
		for j < len(s) {
			if strings.HasPrefix(s[j:], documentPlaceholder) {
				j += len(documentPlaceholder)
				continue
			}
			c := s[j]
			if c == '/' {
				lastSepEnd = j + 1
				j++
				continue
			}
			if isURLStop(c) {
				break
			}
			j++
		}
		for j > lastSepEnd && s[j-1] == '.' {
			j--
		}
		return j, s[lastSepEnd:j]
	}

	// Quoted paths (JSON strings or Go %q values) extend to the matching closing quote.
	if start > 0 && (s[start-1] == '"' || s[start-1] == '\'') {
		quote := s[start-1]
		lastSepEnd := rootEnd
		j := rootEnd
		for j < len(s) && s[j] != '\r' && s[j] != '\n' {
			if sep == `\\` && s[j] == '\\' && j+1 < len(s) {
				if s[j+1] == '\\' {
					lastSepEnd = j + 2
				}
				j += 2
				continue
			}
			if s[j] == quote {
				break
			}
			if sep != `\\` && s[j] == sep[0] {
				lastSepEnd = j + 1
			}
			j++
		}
		return j, s[lastSepEnd:j]
	}

	// Unquoted path: consume all directory segments ending in sep (allowing spaces and balanced
	// parentheses inside folder names such as "Program Files (x86)"), then consume the final leaf.
	dirEnd := rootEnd
	parenDepth := 0
	for {
		j := dirEnd
		segParen := parenDepth
		foundSep := false
		for j < len(s) {
			if sep == `\\` {
				if j+1 < len(s) && s[j] == '\\' && s[j+1] == '\\' {
					dirEnd = j + 2
					parenDepth = segParen
					foundSep = true
					break
				}
			} else if s[j] == sep[0] {
				if sep == `\` && j+1 < len(s) && s[j+1] == '\\' {
					break
				}
				dirEnd = j + 1
				parenDepth = segParen
				foundSep = true
				break
			}
			if strings.HasPrefix(s[j:], documentPlaceholder) {
				j += len(documentPlaceholder)
				continue
			}
			if strings.HasPrefix(s[j:], " - ") || strings.HasPrefix(s[j:], " -> ") {
				break
			}
			c := s[j]
			if isDirHardStop(c) {
				break
			}
			if c == '(' {
				segParen++
			} else if c == ')' {
				if segParen == 0 {
					break
				}
				segParen--
			}
			j++
		}
		if !foundSep {
			break
		}
	}

	// Final component after the last separator.
	if strings.HasPrefix(s[dirEnd:], documentPlaceholder) {
		j := dirEnd + len(documentPlaceholder)
		if j < len(s) && s[j] == '.' {
			extStart := j + 1
			k := extStart
			for k < len(s) && isExtChar(s[k]) {
				k++
			}
			if k > extStart {
				j = k
			}
		}
		return j, s[dirEnd:j]
	}

	j := dirEnd
	leafParen := parenDepth
	for j < len(s) {
		c := s[j]
		if c == ' ' || c == '\t' || c == '\\' || c == '/' || isDirHardStop(c) {
			break
		}
		if c == '(' {
			leafParen++
		} else if c == ')' {
			if leafParen == 0 {
				break
			}
			leafParen--
		}
		j++
	}
	for j > dirEnd && s[j-1] == '.' {
		j--
	}
	return j, s[dirEnd:j]
}

func safePathLeaf(leaf string) bool {
	if leaf == "" {
		return false
	}
	if leaf == documentPlaceholder {
		return true
	}
	if strings.HasPrefix(leaf, documentPlaceholder+".") && len(leaf) > len(documentPlaceholder)+1 {
		return true
	}
	low := strings.ToLower(leaf)
	switch low {
	case "tesseract.exe", "tesseract",
		"pdftotext.exe", "pdftotext",
		"ebook-convert.exe", "ebook-convert",
		"7z.exe", "7z",
		"ffmpeg.exe", "ffmpeg",
		"magick.exe", "magick",
		"filedo.exe", "filedo",
		"index.html", "toc.html", "tessdata", "search-index.js", "style.css":
		return true
	}
	return safeGeneratedLeaf.MatchString(low)
}

func isASCIIAlpha(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isASCIIWord(c byte) bool {
	return isASCIIAlpha(c) || (c >= '0' && c <= '9') || c == '_'
}

func isHostChar(c byte) bool {
	return isASCIIAlpha(c) || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-'
}

func isExtChar(c byte) bool {
	return isASCIIAlpha(c) || (c >= '0' && c <= '9') || c == '_' || c == '-'
}

func isURLStop(c byte) bool {
	switch c {
	case ' ', '\t', '\r', '\n', '"', '\'', ')', ']', '}', ',', ';', '<', '>':
		return true
	}
	return false
}

func isDirHardStop(c byte) bool {
	switch c {
	case '\r', '\n', '"', '\'', ';', ',', '|', '*', '?', '<', '>', ':', '{', '}', '[', ']':
		return true
	}
	return false
}
