package app

import (
	"os"
	"path/filepath"
	"strings"
)

const (
	legacyCacheDirName    = "doc-html-translate"
	legacyPdftotextPrefix = "pdftotext-"
)

// CleanupStalePdftotext removes unpacked Xpdf/pdftotext cache folders left behind
// under %LOCALAPPDATA%\doc-html-translate\pdftotext-* by versions prior to built-in
// PDFium (D2HTML-0448). It only inspects that single app directory, skips symlinks and
// reparse points, and ignores all errors so startup never fails.
func CleanupStalePdftotext() {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		return
	}
	cleanupStalePdftotextIn(filepath.Join(base, legacyCacheDirName))
}

func cleanupStalePdftotextIn(appDir string) {
	info, err := os.Lstat(appDir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return
	}
	entries, err := os.ReadDir(appDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, legacyPdftotextPrefix) {
			continue
		}
		target := filepath.Join(appDir, name)
		fi, err := os.Lstat(target)
		if err != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
			continue
		}
		_ = os.RemoveAll(target)
	}
}
