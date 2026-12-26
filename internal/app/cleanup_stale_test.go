package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCleanupStalePdftotext(t *testing.T) {
	t.Run("removes only pdftotext-* directories", func(t *testing.T) {
		appDir := filepath.Join(t.TempDir(), legacyCacheDirName)
		stale1 := filepath.Join(appDir, "pdftotext-abc123")
		stale2 := filepath.Join(appDir, "pdftotext-def456")
		keepDir := filepath.Join(appDir, "tessdata")
		keepFile := filepath.Join(appDir, "pdftotext-note.txt")

		for _, dir := range []string{stale1, stale2, keepDir} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(stale1, "pdftotext.exe"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(keepFile, []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}

		cleanupStalePdftotextIn(appDir)

		for _, gone := range []string{stale1, stale2} {
			if _, err := os.Stat(gone); !os.IsNotExist(err) {
				t.Errorf("expected %s to be removed, got err=%v", gone, err)
			}
		}
		for _, kept := range []string{keepDir, keepFile} {
			if _, err := os.Stat(kept); err != nil {
				t.Errorf("expected %s to remain, got err=%v", kept, err)
			}
		}
	})

	t.Run("missing directory is ignored", func(t *testing.T) {
		cleanupStalePdftotextIn(filepath.Join(t.TempDir(), "does-not-exist"))
	})

	t.Run("env helper uses LOCALAPPDATA", func(t *testing.T) {
		local := t.TempDir()
		stale := filepath.Join(local, legacyCacheDirName, "pdftotext-old")
		if err := os.MkdirAll(stale, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("LOCALAPPDATA", local)
		CleanupStalePdftotext()
		if _, err := os.Stat(stale); !os.IsNotExist(err) {
			t.Errorf("expected %s to be removed, got err=%v", stale, err)
		}
	})
}
