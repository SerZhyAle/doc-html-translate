package tests

// Licence guards for the bundled third-party material inside the executables and release archive.
// Bundled GPL Xpdf pdftotext and its MinGW runtime DLLs were removed in D2HTML-0430 after PDFium
// WebAssembly (with built-in OpenJPEG) replaced them.

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBundledXpdfAndMinGWRemoved(t *testing.T) {
	bundledDir := repoPath(t, "internal", "bundledtools")
	if _, err := os.Stat(bundledDir); !os.IsNotExist(err) {
		t.Fatalf("internal/bundledtools must not exist (stat err=%v)", err)
	}

	forbidden := map[string]bool{
		"pdftotext.exe":       true,
		"libstdc++-6.dll":     true,
		"libgcc_s_seh-1.dll":  true,
		"libwinpthread-1.dll": true,
	}
	skipDirs := map[string]bool{
		".git":         true,
		"temp":         true,
		"build":        true,
		"node_modules": true,
		"PLAN":         true,
	}

	root := repoPath(t)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if forbidden[strings.ToLower(d.Name())] {
			rel, _ := filepath.Rel(root, path)
			t.Errorf("removed Xpdf/MinGW binary still present in repository: %s", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	wf := readRepoFile(t, ".github", "workflows", "release.yml")
	for _, gone := range []string{"Verify the bundled pdftotext set", "internal/bundledtools"} {
		if strings.Contains(wf, gone) {
			t.Errorf(".github/workflows/release.yml still references %q", gone)
		}
	}
}

func TestBundledNoticesCoverPDFiumNotGPLXpdf(t *testing.T) {
	notices := readRepoFile(t, "THIRD-PARTY-NOTICES.txt")
	for _, want := range []string{
		"Material Icons",
		"PDFium",
		"OpenJPEG",
		"go-pdfium",
		"wazero",
		"Apache License",
		"Version 2.0, January 2004",
	} {
		if !strings.Contains(notices, want) {
			t.Errorf("THIRD-PARTY-NOTICES.txt lacks %q", want)
		}
	}
	for _, gone := range []string{
		"GNU GENERAL PUBLIC LICENSE",
		"GCC RUNTIME LIBRARY EXCEPTION",
		"pdftotext.exe",
		"libstdc++-6.dll",
		"libgcc_s_seh-1.dll",
		"libwinpthread-1.dll",
		"xpdf-4.00",
	} {
		if strings.Contains(notices, gone) {
			t.Errorf("THIRD-PARTY-NOTICES.txt still contains removed Xpdf/MinGW text %q", gone)
		}
	}
}

// The release workflow builds the portable executables and the zip winget installs: both
// carry embedded third-party notices, so the notices go into the zip and up as a release asset.
func TestReleaseWorkflowShipsTheNotices(t *testing.T) {
	wf := readRepoFile(t, ".github", "workflows", "release.yml")
	for _, want := range []string{"Copy-Item THIRD-PARTY-NOTICES.txt $stage/", "dist/THIRD-PARTY-NOTICES.txt"} {
		if !strings.Contains(wf, want) {
			t.Errorf(".github/workflows/release.yml lacks %q", want)
		}
	}
}
