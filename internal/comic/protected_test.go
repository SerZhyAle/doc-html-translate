package comic

import (
	"archive/zip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"doc-html-translate/internal/epub"
)

func TestPasswordCBZIsRefused(t *testing.T) {
	src := filepath.Join(t.TempDir(), "c.cbz")
	f, err := os.Create(src)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	if _, err := w.CreateHeader(&zip.FileHeader{Name: "001.png", Flags: 1}); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(w.Close(), f.Close()); err != nil {
		t.Fatal(err)
	}
	if _, err := Extract(context.Background(), src, t.TempDir()); !errors.Is(err, epub.ErrProtected) {
		t.Fatalf("err = %v, want ErrProtected", err)
	}
}
