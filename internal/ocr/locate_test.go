package ocr

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func isolateLocateEnv(t *testing.T, root string) {
	t.Helper()
	t.Setenv("DOCHT_TESSERACT", "")
	t.Setenv("ProgramW6432", "")
	t.Setenv("ProgramFiles", "")
	t.Setenv("ProgramFiles(x86)", "")
	t.Setenv("LOCALAPPDATA", "")

	savedExe := executablePath
	executablePath = func() (string, error) { return filepath.Join(root, "app", "doc-html-translate.exe"), nil }
	t.Cleanup(func() { executablePath = savedExe })

	savedLookPath := lookPath
	lookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	t.Cleanup(func() { lookPath = savedLookPath })
}

func touchFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLocateStandardWindowsDirsFallbackOrder(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows standard install directories are probed only on Windows")
	}
	root := t.TempDir()
	isolateLocateEnv(t, root)

	// Nothing installed anywhere -> ErrNoTesseract.
	if _, err := Locate(); !errors.Is(err, ErrNoTesseract) {
		t.Fatalf("Locate() = %v, want ErrNoTesseract", err)
	}

	// 4d: %LOCALAPPDATA%\Programs\Tesseract-OCR\tesseract.exe
	localApp := filepath.Join(root, "local")
	localBin := filepath.Join(localApp, "Programs", "Tesseract-OCR", "tesseract.exe")
	touchFile(t, localBin)
	t.Setenv("LOCALAPPDATA", localApp)
	if got, err := Locate(); err != nil || got != localBin {
		t.Fatalf("Locate() with LOCALAPPDATA = %q, %v; want %q", got, err, localBin)
	}

	// 4c: ProgramFiles(x86) beats LOCALAPPDATA.
	pf86 := filepath.Join(root, "pf86")
	pf86Bin := filepath.Join(pf86, "Tesseract-OCR", "tesseract.exe")
	touchFile(t, pf86Bin)
	t.Setenv("ProgramFiles(x86)", pf86)
	if got, err := Locate(); err != nil || got != pf86Bin {
		t.Fatalf("Locate() with ProgramFiles(x86) = %q, %v; want %q", got, err, pf86Bin)
	}

	// 4b: ProgramFiles beats ProgramFiles(x86).
	pf := filepath.Join(root, "pf")
	pfBin := filepath.Join(pf, "Tesseract-OCR", "tesseract.exe")
	touchFile(t, pfBin)
	t.Setenv("ProgramFiles", pf)
	if got, err := Locate(); err != nil || got != pfBin {
		t.Fatalf("Locate() with ProgramFiles = %q, %v; want %q", got, err, pfBin)
	}

	// 4a: ProgramW6432 beats ProgramFiles (covers 32-bit process finding 64-bit install).
	pf64 := filepath.Join(root, "pf64")
	pf64Bin := filepath.Join(pf64, "Tesseract-OCR", "tesseract.exe")
	touchFile(t, pf64Bin)
	t.Setenv("ProgramW6432", pf64)
	if got, err := Locate(); err != nil || got != pf64Bin {
		t.Fatalf("Locate() with ProgramW6432 = %q, %v; want %q", got, err, pf64Bin)
	}

	// 3: PATH beats all standard Windows directories.
	pathBin := filepath.Join(root, "path", "tesseract.exe")
	lookPath = func(string) (string, error) { return pathBin, nil }
	if got, err := Locate(); err != nil || got != pathBin {
		t.Fatalf("Locate() with PATH = %q, %v; want %q", got, err, pathBin)
	}

	// 2: Bundled <exe>/tesseract/tesseract.exe beats PATH.
	bundledBin := filepath.Join(root, "app", "tesseract", "tesseract.exe")
	touchFile(t, bundledBin)
	if got, err := Locate(); err != nil || got != bundledBin {
		t.Fatalf("Locate() with bundled = %q, %v; want %q", got, err, bundledBin)
	}

	// 1: DOCHT_TESSERACT beats bundled.
	envBin := filepath.Join(root, "custom", "tesseract.exe")
	touchFile(t, envBin)
	t.Setenv("DOCHT_TESSERACT", envBin)
	if got, err := Locate(); err != nil || got != envBin {
		t.Fatalf("Locate() with DOCHT_TESSERACT = %q, %v; want %q", got, err, envBin)
	}
}

func TestLocateSkipsDirectoryNamedTesseract(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows standard install directories are probed only on Windows")
	}
	root := t.TempDir()
	isolateLocateEnv(t, root)

	pf := filepath.Join(root, "pf")
	if err := os.MkdirAll(filepath.Join(pf, "Tesseract-OCR", "tesseract.exe"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ProgramFiles", pf)

	if _, err := Locate(); !errors.Is(err, ErrNoTesseract) {
		t.Fatalf("Locate() matched a directory, err = %v, want ErrNoTesseract", err)
	}
}
