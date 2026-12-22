package carried

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// fakeEnv makes a copy of this test binary behave as the carried filedo.exe.
const fakeEnv = "DOCHT_FAKE_CARRIED"

func TestMain(m *testing.M) {
	if mode := os.Getenv(fakeEnv); mode != "" {
		a := os.Args[1:]
		if len(a) != 5 || a[0] != "delete" || a[2] != "--yes" || a[3] != "--json" || a[4] != "nohist" || os.Getenv(StateEnv) == "" {
			os.Exit(10)
		}
		switch mode {
		case "ok":
			if os.RemoveAll(a[1]) != nil {
				os.Exit(12)
			}
			os.Exit(0)
		case "liar": // success without doing it
			os.Exit(0)
		}
		os.Exit(12)
	}
	os.Exit(m.Run())
}

// pretend places the program in a temp folder holding the named files.
func pretend(t *testing.T, files ...string) string {
	t.Helper()
	dir := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(dir, f), body, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	old := executable
	executable = func() (string, error) { return filepath.Join(dir, "app.exe"), nil }
	t.Cleanup(func() { executable = old })
	return dir
}

func TestPathNeedsTheMarker(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("the carried copy is Windows only")
	}
	pretend(t, ExeName)
	if p, ok := Path(); ok {
		t.Fatalf("a filedo.exe without the marker was taken for the carried copy: %s", p)
	}
	pretend(t, ExeName, MarkerName)
	if _, ok := Path(); !ok {
		t.Fatal("the carried copy was not found")
	}
}

func TestRecycle(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("the carried copy is Windows only")
	}
	pretend(t)
	if err := Recycle(context.Background(), t.TempDir()); !errors.Is(err, ErrNoCopy) {
		t.Fatalf("without a copy: %v", err)
	}
	pretend(t, ExeName, MarkerName)
	for mode, wantErr := range map[string]bool{"ok": false, "liar": true, "fail": true} {
		t.Setenv(fakeEnv, mode)
		target := filepath.Join(t.TempDir(), "book")
		if err := os.Mkdir(target, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := Recycle(context.Background(), target); (err != nil) != wantErr {
			t.Errorf("%s: %v", mode, err)
		}
	}
}
