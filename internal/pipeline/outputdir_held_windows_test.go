//go:build windows

package pipeline

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"doc-html-translate/internal/outputpath"
)

func TestClaimOutputDirRefusesHeldFileAndKeepsResult(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "doc.txt")
	dir := filepath.Join(root, "doc")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	files := []string{"index.html", "page_001.html", "page_002.html"}
	for _, name := range append([]string{source}, files...) {
		if !filepath.IsAbs(name) {
			name = filepath.Join(dir, name)
		}
		if err := os.WriteFile(name, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := outputpath.WriteMarker(dir, source); err != nil {
		t.Fatal(err)
	}
	if err := outputpath.WriteManifest(dir, files); err != nil {
		t.Fatal(err)
	}
	marker, err := os.ReadFile(filepath.Join(dir, outputpath.MarkerName))
	if err != nil {
		t.Fatal(err)
	}

	// os.Open shares no delete access, like a viewer holding the page.
	held, err := os.Open(filepath.Join(dir, "page_002.html"))
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()

	target := outputpath.Target{Dir: dir, State: outputpath.StateOwned, Preferred: dir}
	_, err = claimOutputDir(target, source)
	var he *outputpath.HeldError
	if !errors.As(err, &he) {
		t.Fatalf("got %v, want HeldError", err)
	}
	for _, name := range files {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("%s lost: %v", name, err)
		}
	}
	after, err := os.ReadFile(filepath.Join(dir, outputpath.MarkerName))
	if err != nil || string(after) != string(marker) {
		t.Fatalf("ownership record changed: %v", err)
	}
	if st := outputpath.Inspect(dir, source); st != outputpath.StateOwned {
		t.Fatalf("state %v", st)
	}

	held.Close()
	claim, err := claimOutputDir(target, source)
	if err != nil {
		t.Fatalf("rebuild after release: %v", err)
	}
	claim.release()
}
