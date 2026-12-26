package limits

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCheckTextMemory(t *testing.T) {
	// 60 MB text under a 200 MB commit limit (~185 MB free) must be refused before allocation.
	restore := SetAvailableMemoryProbeForTest(func() (uint64, bool) {
		return 185 << 20, true
	})
	defer restore()

	err := CheckTextMemory(60 << 20)
	if !errors.Is(err, ErrNotEnoughMemory) {
		t.Fatalf("60 MB with 185 MB free: got %v, want ErrNotEnoughMemory", err)
	}
	if !strings.Contains(strings.ToLower(err.Error()), "not enough memory") {
		t.Errorf("error message %q does not state 'not enough memory'", err.Error())
	}

	// Small file under the same 185 MB headroom must be allowed.
	if err := CheckTextMemory(10 << 20); err != nil {
		t.Errorf("10 MB with 185 MB free: unexpected error %v", err)
	}

	// 99 MB text on a machine with 1.8 GB free (like x86 2 GB address space) must be allowed.
	SetAvailableMemoryProbeForTest(func() (uint64, bool) {
		return 1800 << 20, true
	})
	if err := CheckTextMemory(99 << 20); err != nil {
		t.Errorf("99 MB with 1.8 GB free: unexpected error %v", err)
	}

	// Unknown memory (probe unavailable) must fail open, not refuse.
	SetAvailableMemoryProbeForTest(func() (uint64, bool) {
		return 0, false
	})
	if err := CheckTextMemory(60 << 20); err != nil {
		t.Errorf("unknown memory: unexpected error %v", err)
	}
}

func TestReadTextInputRefusesLowMemory(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sample.txt")
	if err := os.WriteFile(path, []byte("hello world\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Available memory below the 32 MB headroom refuses before reading.
	restore := SetAvailableMemoryProbeForTest(func() (uint64, bool) {
		return 8 << 20, true
	})
	defer restore()

	_, err := ReadTextInput(path)
	if !errors.Is(err, ErrNotEnoughMemory) {
		t.Fatalf("ReadTextInput with 8 MB free: got %v, want ErrNotEnoughMemory", err)
	}
}

func TestAvailableMemoryOSWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows-only OS memory probe")
	}
	avail, ok := availableMemoryOS()
	if !ok || avail == 0 {
		t.Fatalf("availableMemoryOS() = (%d, %v), want positive bytes on Windows", avail, ok)
	}
}
