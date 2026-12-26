//go:build windows

package browser

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

// shellExecute is indirected so a test can see exactly what reaches the shell
// without opening a browser window.
var shellExecute = windows.ShellExecute

// PathLen returns the length of a local Windows path in UTF-16 code units (what Win32
// MAX_PATH measures), after resolving relative paths and stripping any extended-length
// \\?\ prefix. URIs (http:, https:, mailto:, ms-settings:, ..) return 0.
func PathLen(target string) int {
	t := strings.TrimSpace(target)
	if t == "" || isURI(t) {
		return 0
	}
	t = stripExtendedPrefix(t)
	if !filepath.IsAbs(t) {
		if abs, err := filepath.Abs(t); err == nil {
			t = stripExtendedPrefix(abs)
		}
	}
	t = filepath.Clean(t)
	return len(utf16.Encode([]rune(t)))
}

// PathTooLong reports whether target is a local filesystem path longer than MaxPath
// UTF-16 code units on Windows, which Chrome and Edge fail to open (ERR_FILE_NOT_FOUND).
func PathTooLong(target string) bool {
	return PathLen(target) > MaxPath
}

func isURI(s string) bool {
	colon := strings.IndexByte(s, ':')
	if colon < 2 {
		return false
	}
	for i := 0; i < colon; i++ {
		c := s[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isRest := isAlpha || (c >= '0' && c <= '9') || c == '+' || c == '-' || c == '.'
		if i == 0 && !isAlpha {
			return false
		}
		if i > 0 && !isRest {
			return false
		}
	}
	return true
}

func stripExtendedPrefix(p string) string {
	if len(p) >= 8 && strings.EqualFold(p[:8], `\\?\UNC\`) {
		return `\\` + p[8:]
	}
	if strings.HasPrefix(p, `\\?\`) {
		return p[4:]
	}
	return p
}

// Open opens the given file or URL with its default handler.
//
// The target goes to ShellExecute as data, never through cmd.exe: a book named
// "a&calc&b.epub" or "50%.epub" used to be parsed as a command line by
// `cmd /c start`, which ran whatever followed the "&" and failed to open "Q&A".
// ShellExecute starts no helper process, so nothing is left to wait on or
// release. It is available to MSIX full-trust apps, so the Store build is covered.
func Open(target string) error {
	target = normalizeTarget(target)
	if PathTooLong(target) {
		return fmt.Errorf("open browser: %w", ErrPathTooLong)
	}
	file, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return fmt.Errorf("open browser: %w", err)
	}
	verb, _ := windows.UTF16PtrFromString("open")
	if err := shellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL); err != nil {
		return fmt.Errorf("open browser: %w", err)
	}
	return nil
}

// normalizeTarget enforces opening index.html when the target points to a
// legacy XHTML chapter file. It lives on the Windows side because Open is its only caller.
func normalizeTarget(target string) string {
	t := strings.TrimSpace(target)
	if t == "" {
		return target
	}

	// URLs should be opened as-is.
	if isURI(t) {
		return target
	}

	ext := strings.ToLower(filepath.Ext(t))
	if ext != ".xhtml" && ext != ".xhtm" {
		return target
	}

	abs := t
	if !filepath.IsAbs(abs) {
		if p, err := filepath.Abs(abs); err == nil {
			abs = p
		}
	}

	for dir := filepath.Dir(abs); ; {
		idx := filepath.Join(dir, "index.html")
		if st, err := os.Stat(idx); err == nil && !st.IsDir() {
			return idx
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}

	return target
}
