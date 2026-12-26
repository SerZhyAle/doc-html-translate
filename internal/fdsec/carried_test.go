package fdsec

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"doc-html-translate/internal/fdsec/fdsectest"
	"doc-html-translate/internal/filedoengine"
)

func copyTestExe(t *testing.T, dst string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, body, 0o755); err != nil {
		t.Fatal(err)
	}
	return dst
}

// standIns sets up a flat carried FileDO (with filedo.carried) in appDir and a
// shared FileDO on PATH.
func standIns(t *testing.T) (carriedExe, installedExe string) {
	t.Helper()
	filedoengine.ResetCache()
	tmp := t.TempDir()
	appDir := filepath.Join(tmp, "app")
	sharedDir := filepath.Join(tmp, "shared")
	carriedExe = copyTestExe(t, filepath.Join(appDir, "filedo.exe"))
	if err := os.WriteFile(filepath.Join(appDir, "filedo.carried"), []byte("carried"), 0o644); err != nil {
		t.Fatal(err)
	}
	installedExe = copyTestExe(t, filepath.Join(sharedDir, "filedo.exe"))

	restoreExe := filedoengine.SetExecutableForTest(func() (string, error) {
		return filepath.Join(appDir, "app.exe"), nil
	})
	t.Cleanup(restoreExe)
	restoreShared := filedoengine.SetSharedLookupForTest(installedExe)
	t.Cleanup(restoreShared)
	t.Setenv(filedoengine.DisableEnv, "")
	t.Setenv(filedoengine.ExeOverrideEnv, "")
	t.Setenv(OverrideEnv, "")
	t.Setenv("PATH", sharedDir)
	t.Setenv("ProgramFiles", filepath.Join(tmp, "no-pf"))
	t.Setenv("LOCALAPPDATA", tmp)
	t.Setenv(fdsectest.CLIVersionEnv, "1.2")
	t.Setenv(fdsectest.CarriedCLIVersionEnv, "1.3")
	return carriedExe, installedExe
}

func TestLocateOrder(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("hybrid engineclient discovery is Windows only")
	}
	carriedExe, installedExe := standIns(t)

	// E2: Newer carried (1.3) wins over older shared (1.2).
	if p, err := Locate(); err != nil || p != carriedExe {
		t.Errorf("newer carried (1.3) must win over shared (1.2): %q, %v", p, err)
	}

	// E2: Equal version tie prefers shared (1.2 >= 1.2).
	t.Setenv(fdsectest.CarriedCLIVersionEnv, "1.2")
	filedoengine.ResetCache()
	if p, err := Locate(); err != nil || p != installedExe {
		t.Errorf("shared must win version tie: %q, %v", p, err)
	}

	// E2: Legacy DOCHT_FILEDO override wins over shared and carried.
	t.Setenv(OverrideEnv, carriedExe)
	if p, err := Locate(); err != nil || p != carriedExe {
		t.Errorf("legacy DOCHT_FILEDO override must win: %q, %v", p, err)
	}

	// E2: DOCHT_FILEDO_EXE wins over legacy DOCHT_FILEDO.
	t.Setenv(filedoengine.ExeOverrideEnv, installedExe)
	if p, err := Locate(); err != nil || p != installedExe {
		t.Errorf("DOCHT_FILEDO_EXE must win over legacy DOCHT_FILEDO: %q, %v", p, err)
	}

	// E14: DOCHT_FILEDO_DISABLE=1 disables discovery completely.
	t.Setenv(filedoengine.DisableEnv, "1")
	if _, err := Locate(); classOf(t, err) != NotFound {
		t.Errorf("DOCHT_FILEDO_DISABLE=1 must return NotFound, got %v", err)
	}
}

func TestFdsecDisableSwitch(t *testing.T) {
	t.Setenv(filedoengine.DisableEnv, "1")
	t.Setenv(OverrideEnv, os.Args[0])
	if _, err := Locate(); classOf(t, err) != NotFound {
		t.Fatalf("expected NotFound when disabled, got %v", err)
	}
	if Available() {
		t.Fatal("Available() must be false when DOCHT_FILEDO_DISABLE=1")
	}
}

// The fake answers "unsupported" when it has a sibling filedo.carried marker,
// and requires FILEDO_STATE_DIR on BOTH carried and shared calls (E4, rule 6).
func TestUnwrapRetriesInstalledOnUnsupported(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("hybrid carried/shared retry is Windows only")
	}
	container, _ := fixture(t, "carried-unsupported", "")
	standIns(t)
	t.Setenv("FILEDO_STATE_DIR", "")
	p, err := Unwrap(context.Background(), container, &seqAsker{secrets: []string{"pw"}}, convertible)
	if err != nil {
		t.Fatal(err)
	}
	p.Remove()
}
