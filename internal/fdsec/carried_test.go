package fdsec

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// standIns makes this test binary the carried FileDO and a copy of it the installed one.
func standIns(t *testing.T) (carriedExe, installedExe string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	installedExe = filepath.Join(t.TempDir(), "filedo.exe")
	if err := os.WriteFile(installedExe, body, 0o755); err != nil {
		t.Fatal(err)
	}
	oldCarried, oldLook := carriedPath, lookPath
	carriedPath = func() (string, bool) { return self, true }
	lookPath = func(string) (string, error) { return installedExe, nil }
	t.Cleanup(func() { carriedPath, lookPath = oldCarried, oldLook })
	return self, installedExe
}

func TestLocateOrder(t *testing.T) {
	carriedExe, installedExe := standIns(t)
	t.Setenv(OverrideEnv, installedExe)
	if p, err := Locate(); err != nil || p != installedExe {
		t.Errorf("the override must win: %q, %v", p, err)
	}
	t.Setenv(OverrideEnv, "")
	if p, err := Locate(); err != nil || p != carriedExe {
		t.Errorf("the carried copy must come before an installed one: %q, %v", p, err)
	}
	carriedPath = func() (string, bool) { return "", false }
	if p, err := Locate(); err != nil || p != installedExe {
		t.Errorf("without a carried copy the installed one is used: %q, %v", p, err)
	}
}

// The fake answers "unsupported" when it gets the carried copy's state folder, and opens the
// container otherwise: the installed FileDO must get the same call, password included.
func TestUnwrapRetriesInstalledOnUnsupported(t *testing.T) {
	container, _ := fixture(t, "carried-unsupported", "")
	standIns(t)
	t.Setenv(OverrideEnv, "")
	t.Setenv("FILEDO_STATE_DIR", "")
	p, err := Unwrap(context.Background(), container, &seqAsker{secrets: []string{"pw"}}, convertible)
	if err != nil {
		t.Fatal(err)
	}
	p.Remove()
}
