package pipeline

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"doc-html-translate/internal/config"
	"doc-html-translate/internal/limits"
)

// A whole-file text conversion refused for low memory must exit with ExitIOError (2),
// report a plain "not enough memory" message without double-wrapped extractor prefixes,
// and clean up the output directory so no stale marker or lock remains.
func TestTextNotEnoughMemory(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "large.txt")
	if err := os.WriteFile(src, []byte("Paragraph one.\n\nParagraph two.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	outBase := filepath.Join(dir, "out")

	restore := limits.SetAvailableMemoryProbeForTest(func() (uint64, bool) {
		return 8 << 20, true
	})
	defer restore()

	code, err := NewRunner(config.Config{
		InputFile:    src,
		OutputFolder: outBase,
		NoOpen:       true,
	}).Run()
	if code != ExitIOError {
		t.Fatalf("exit code = %d, want %d (err=%v)", code, ExitIOError, err)
	}
	if !errors.Is(err, limits.ErrNotEnoughMemory) {
		t.Fatalf("err = %v, want limits.ErrNotEnoughMemory", err)
	}
	if strings.Contains(err.Error(), "extract txt:") || strings.Contains(err.Error(), "open txt:") {
		t.Errorf("error message leaked internal wrapper prefix: %q", err.Error())
	}
	if !strings.Contains(strings.ToLower(err.Error()), "not enough memory") {
		t.Errorf("error message %q missing plain 'not enough memory' text", err.Error())
	}

	outDir := filepath.Join(outBase, "large")
	if _, statErr := os.Stat(outDir); !os.IsNotExist(statErr) {
		t.Errorf("output directory %s was left behind after memory refusal (statErr=%v)", outDir, statErr)
	}
}
