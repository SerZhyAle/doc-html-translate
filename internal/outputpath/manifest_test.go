package outputpath

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"doc-html-translate/internal/fsutil"
)

func TestManifestClearOwnedKeepsUserFilesAndPrunesEmptyDirs(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, LockName), "1\n")
	write(t, filepath.Join(dir, MarkerName), `{"tool":"doc-html-translate"}`)
	write(t, filepath.Join(dir, "index.html"), "<html>generated</html>")
	write(t, filepath.Join(dir, "page_001.html"), "<html>p1</html>")
	write(t, filepath.Join(dir, "images", "pic.png"), "png")
	write(t, filepath.Join(dir, "OEBPS", "ch1.xhtml"), "ch1")
	write(t, filepath.Join(dir, "OEBPS", "user-note.txt"), "keep inside shared dir")
	write(t, filepath.Join(dir, "my notes.txt"), "keep root")
	write(t, filepath.Join(dir, "saved", "page.html"), "keep subdir")
	if err := os.Mkdir(filepath.Join(dir, "empty-user-dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := WriteManifest(dir, []string{"index.html", "page_001.html", "images/pic.png", "OEBPS/ch1.xhtml", "page_001.html", "../escape.txt"}); err != nil {
		t.Fatal(err)
	}

	m, ok, err := ReadManifest(dir)
	if err != nil || !ok {
		t.Fatalf("ReadManifest: ok=%v err=%v", ok, err)
	}
	want := []string{"OEBPS/ch1.xhtml", "images/pic.png", "index.html", "page_001.html"}
	if !reflect.DeepEqual(m.Files, want) {
		t.Fatalf("manifest files = %v, want %v", m.Files, want)
	}

	kept, hadManifest, err := ClearOwned(dir, LockName)
	if err != nil || !hadManifest || kept != 3 {
		t.Fatalf("ClearOwned: kept=%d hadManifest=%v err=%v", kept, hadManifest, err)
	}
	for _, gone := range []string{"index.html", "page_001.html", "images/pic.png", "images", "OEBPS/ch1.xhtml"} {
		if _, err := os.Stat(filepath.Join(dir, gone)); !os.IsNotExist(err) {
			t.Errorf("%s should be gone (err=%v)", gone, err)
		}
	}
	for _, stay := range []string{LockName, MarkerName, ManifestName, "my notes.txt", "saved/page.html", "OEBPS/user-note.txt", "empty-user-dir"} {
		if _, err := os.Stat(filepath.Join(dir, stay)); err != nil {
			t.Errorf("%s should survive: %v", stay, err)
		}
	}
}

func TestManifestClearOwnedWithoutValidManifestDeletesNothing(t *testing.T) {
	for _, tc := range []struct {
		name     string
		manifest string
	}{
		{"absent", ""},
		{"corrupt", "{bad json"},
		{"newer_schema", `{"schemaVersion":99,"files":["index.html"]}`},
		{"missing_files_field", `{"schemaVersion":1}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, filepath.Join(dir, "index.html"), "old")
			write(t, filepath.Join(dir, "my notes.txt"), "mine")
			if tc.manifest != "" {
				write(t, filepath.Join(dir, ManifestName), tc.manifest)
			}
			kept, hadManifest, err := ClearOwned(dir, LockName)
			if err != nil || hadManifest || kept != 2 {
				t.Fatalf("ClearOwned = (%d, %v, %v), want (2, false, nil)", kept, hadManifest, err)
			}
			for _, p := range []string{"index.html", "my notes.txt"} {
				if _, err := os.Stat(filepath.Join(dir, p)); err != nil {
					t.Errorf("%s deleted without valid manifest: %v", p, err)
				}
			}
		})
	}
}

func TestManifestClearOwnedIgnoresTraversalEntries(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(root, "outside.txt")
	write(t, outside, "precious")
	dir := filepath.Join(root, "out")
	write(t, filepath.Join(dir, "index.html"), "old")
	write(t, filepath.Join(dir, ManifestName), `{"schemaVersion":1,"files":["../outside.txt","/abs.txt","C:/abs.txt","index.html"]}`)

	if _, hadManifest, err := ClearOwned(dir); err != nil || !hadManifest {
		t.Fatalf("ClearOwned: hadManifest=%v err=%v", hadManifest, err)
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("outside file removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "index.html")); !os.IsNotExist(err) {
		t.Fatalf("owned index.html not removed: %v", err)
	}
}

func TestManifestDetectsAtomicReplaceWithSameSizeAndModTime(t *testing.T) {
	dir := t.TempDir()
	index := filepath.Join(dir, "index.html")
	user := filepath.Join(dir, "my notes.txt")
	write(t, index, "AAAA")
	write(t, user, "mine")
	fi, err := os.Stat(index)
	if err != nil {
		t.Fatal(err)
	}
	origMod := fi.ModTime()

	snap, err := CaptureSnapshot(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := fsutil.WriteFile(index, []byte("BBBB"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(index, origMod, origMod); err != nil {
		t.Fatal(err)
	}
	if err := WriteManifestDiff(dir, snap); err != nil {
		t.Fatal(err)
	}
	m, ok, err := ReadManifest(dir)
	if err != nil || !ok {
		t.Fatalf("ReadManifest: ok=%v err=%v", ok, err)
	}
	if !reflect.DeepEqual(m.Files, []string{"index.html"}) {
		t.Fatalf("manifest files = %v, want [index.html]", m.Files)
	}
}

func TestManifestRemoveOwnedAndExtraFiles(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, MarkerName), `{"tool":"doc-html-translate"}`)
	write(t, filepath.Join(dir, LockName), "1\n")
	write(t, filepath.Join(dir, "index.html"), "gen")
	write(t, filepath.Join(dir, "my notes.txt"), "keep")
	write(t, filepath.Join(dir, "saved", "page.html"), "keep")
	if err := WriteManifest(dir, []string{"index.html"}); err != nil {
		t.Fatal(err)
	}

	extra, known, err := ExtraFiles(dir)
	if err != nil || !known || extra != 2 {
		t.Fatalf("ExtraFiles = (%d, %v, %v), want (2, true, nil)", extra, known, err)
	}
	if err := RemoveOwned(dir); err != nil {
		t.Fatalf("RemoveOwned: %v", err)
	}
	for _, gone := range []string{"index.html", MarkerName, ManifestName, LockName} {
		if _, err := os.Stat(filepath.Join(dir, gone)); !os.IsNotExist(err) {
			t.Errorf("%s should be removed (err=%v)", gone, err)
		}
	}
	for _, stay := range []string{"my notes.txt", "saved/page.html"} {
		if _, err := os.Stat(filepath.Join(dir, stay)); err != nil {
			t.Errorf("%s should survive: %v", stay, err)
		}
	}
}

func TestManifestClearNewKeepsPreExistingFilesAndDirs(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "my notes.txt"), "keep")
	if err := os.Mkdir(filepath.Join(dir, "saved"), 0o755); err != nil {
		t.Fatal(err)
	}
	snap, err := CaptureSnapshot(dir)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, LockName), "1\n")
	write(t, filepath.Join(dir, MarkerName), "{}")
	write(t, filepath.Join(dir, ManifestName), "{}")
	write(t, filepath.Join(dir, "tmp", "partial.html"), "bad")

	if err := ClearNew(dir, snap, LockName); err != nil {
		t.Fatalf("ClearNew: %v", err)
	}
	for _, gone := range []string{MarkerName, ManifestName, "tmp/partial.html", "tmp"} {
		if _, err := os.Stat(filepath.Join(dir, gone)); !os.IsNotExist(err) {
			t.Errorf("%s should be removed (err=%v)", gone, err)
		}
	}
	for _, stay := range []string{LockName, "my notes.txt", "saved"} {
		if _, err := os.Stat(filepath.Join(dir, stay)); err != nil {
			t.Errorf("%s should survive: %v", stay, err)
		}
	}
}
