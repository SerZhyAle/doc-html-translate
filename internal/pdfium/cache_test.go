package pdfium

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func newAndCloseRuntime(t *testing.T) {
	t.Helper()
	rt, err := NewRuntime(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestDamagedEngineCacheIsReplaced(t *testing.T) {
	if !fastEngineSupported {
		t.Skip("no engine cache on this architecture")
	}
	useCacheAt(t, t.TempDir())
	newAndCloseRuntime(t)
	files := engineFiles(engineCacheDir())
	if len(files) != 1 || !sealMatches(files[0].path) {
		t.Fatalf("after the first run: %d sealed engine files, want 1", len(files))
	}
	info, err := os.Stat(files[0].path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(files[0].path, []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	newAndCloseRuntime(t)
	again, err := os.Stat(files[0].path)
	if err != nil {
		t.Fatal(err)
	}
	if again.Size() != info.Size() || !sealMatches(files[0].path) {
		t.Fatalf("damaged file not replaced: size %d, want %d", again.Size(), info.Size())
	}
}

func TestUnwritableEngineCacheDoesNotFail(t *testing.T) {
	notAFolder := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(notAFolder, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	useCacheAt(t, notAFolder)
	newAndCloseRuntime(t)
}

func TestElevatedProcessGetsNoEngineCache(t *testing.T) {
	useCacheAt(t, t.TempDir())
	processElevated = func() bool { return true }
	if dir := engineCacheDir(); dir != "" {
		t.Fatalf("engineCacheDir = %q for an elevated process", dir)
	}
	if cache, _ := openEngineCache(); cache != nil {
		t.Fatal("an elevated process got a cache")
	}
}

func TestEngineCacheKeepsTheNewestFiles(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "wazero-test")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for i := range maxEngineFiles + 2 {
		path := filepath.Join(sub, strconv.Itoa(i))
		if err := os.WriteFile(path, []byte{byte(i)}, 0o600); err != nil {
			t.Fatal(err)
		}
		when := now.Add(time.Duration(i-10) * time.Minute)
		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}
	}
	sealEngineCache(dir)
	for i := range maxEngineFiles + 2 {
		path := filepath.Join(sub, strconv.Itoa(i))
		_, err := os.Stat(path)
		if kept, want := err == nil, i >= 2; kept != want {
			t.Fatalf("file %d kept = %v, want %v", i, kept, want)
		}
		if i >= 2 && !sealMatches(path) {
			t.Fatalf("file %d has no checksum", i)
		}
	}
}
