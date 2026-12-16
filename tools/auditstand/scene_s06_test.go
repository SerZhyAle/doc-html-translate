package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func setupS06TestEnv(t *testing.T, mode string) *runEnv {
	t.Helper()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("AUDITSTAND_STUB_CLI", "1")
	t.Setenv("AUDITSTAND_STUB_UI", "1")
	if mode != "" {
		t.Setenv("AUDITSTAND_STUB_MODE", mode)
	}
	root := t.TempDir()
	env := &runEnv{
		artifactsDir: filepath.Join(root, "artifacts"),
		fixturesDir:  filepath.Join(root, "fixtures"),
		appPath:      bin,
		uiPath:       bin,
		isolation:    "B-env",
		sceneRunID:   "RUN-S06-TEST",
	}
	if err := os.MkdirAll(env.fixturesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"comic-small.cbz", "comic.cbt", "comic-500.cbz"} {
		if err := os.WriteFile(filepath.Join(env.fixturesDir, f), []byte("stub"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return env
}

func TestWriteStoredRAR4HeaderAndCRC(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "test.cbr")
	payload := map[string][]byte{
		"page0001.png": []byte("PNG-PAGE-1-DATA"),
		"page0002.png": []byte("PNG-PAGE-2-DATA"),
	}
	if err := writeStoredRAR4(dst, payload); err != nil {
		t.Fatalf("writeStoredRAR4: %v", err)
	}
	raw, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(raw, []byte{'R', 'a', 'r', '!', 0x1a, 0x07, 0x00}) {
		t.Fatalf("missing RAR4 magic")
	}
	// Verify MAIN_HEAD CRC16 at offset 7..20.
	mainHdr := raw[7:20]
	wantMainCRC := uint16(crc32.ChecksumIEEE(mainHdr[2:]))
	if got := binary.LittleEndian.Uint16(mainHdr[0:2]); got != wantMainCRC {
		t.Fatalf("MAIN_HEAD crc = 0x%04x, want 0x%04x", got, wantMainCRC)
	}
	// Verify first FILE_HEAD CRC16 & FILE_CRC.
	fh := raw[20:]
	if fh[2] != 0x74 {
		t.Fatalf("first file head type = 0x%02x, want 0x74", fh[2])
	}
	fhSize := int(binary.LittleEndian.Uint16(fh[5:7]))
	wantFHCRC := uint16(crc32.ChecksumIEEE(fh[2:fhSize]))
	if got := binary.LittleEndian.Uint16(fh[0:2]); got != wantFHCRC {
		t.Fatalf("FILE_HEAD crc = 0x%04x, want 0x%04x", got, wantFHCRC)
	}
	if z := s06Find7Zip(); z != "" {
		out, err := exec.Command(z, "t", "-y", dst).CombinedOutput()
		if err != nil {
			t.Fatalf("7z t failed: %v\n%s", err, out)
		}
	}
}

func TestS06PassesAgainstStubCLIAndUI(t *testing.T) {
	env := setupS06TestEnv(t, "")
	orig7z, origCB7, origCBR := s06Find7Zip, s06BuildCB7, s06BuildCBR
	s06Find7Zip = func() string { return "7z.exe" }
	s06BuildCB7 = func(_, _, dst string) error { return os.WriteFile(dst, []byte("stub7z"), 0o644) }
	s06BuildCBR = func(_, dst string) error { return os.WriteFile(dst, []byte("stubrar"), 0o644) }
	t.Cleanup(func() {
		s06Find7Zip, s06BuildCB7, s06BuildCBR = orig7z, origCB7, origCBR
	})

	rec, err := runSceneS06(env, context.Background(), 1)
	if err != nil {
		t.Fatalf("runSceneS06: %v", err)
	}
	if len(rec.OutcomeChecks) != 5 {
		t.Fatalf("want 5 outcome checks, got %d", len(rec.OutcomeChecks))
	}
	for i, oc := range rec.OutcomeChecks {
		if !oc.NamedOutcome || !oc.BoundaryLogFound || oc.CanaryHits != 0 {
			t.Fatalf("S06 positive check %d failed: %+v", i, oc)
		}
		if i < 4 && !oc.StateConsistent {
			t.Fatalf("S06 format check %d inconsistent: %+v", i, oc)
		}
	}
	slopeOC := rec.OutcomeChecks[4]
	if !strings.Contains(slopeOC.Detail, "slopeOK=true") || !strings.Contains(slopeOC.Detail, "tempOK=true") || !strings.Contains(slopeOC.Detail, "survivors=0") {
		t.Fatalf("S06 slope check unexpected detail: %+v", slopeOC)
	}
	if len(rec.Cells) != 5 {
		t.Fatalf("want 5 matrix cells for S06, got %d", len(rec.Cells))
	}
}

func TestS06RefusesWithout7ZipAndCatchesTempLeakAndSlopeLeak(t *testing.T) {
	envMissing := setupS06TestEnv(t, "")
	orig7z := s06Find7Zip
	s06Find7Zip = func() string { return "" }
	t.Cleanup(func() { s06Find7Zip = orig7z })
	if _, err := runSceneS06(envMissing, context.Background(), 1); err == nil {
		t.Fatal("expected S06 to refuse when 7-Zip is absent")
	}

	env := setupS06TestEnv(t, "s06-leak-temp")
	origCB7, origCBR, origMin := s06BuildCB7, s06BuildCBR, s06MinSlopeCycles
	s06Find7Zip = func() string { return "7z.exe" }
	s06BuildCB7 = func(_, _, dst string) error { return os.WriteFile(dst, []byte("stub7z"), 0o644) }
	s06BuildCBR = func(_, dst string) error { return os.WriteFile(dst, []byte("stubrar"), 0o644) }
	s06MinSlopeCycles = 2
	t.Cleanup(func() {
		s06Find7Zip, s06BuildCB7, s06BuildCBR, s06MinSlopeCycles = orig7z, origCB7, origCBR, origMin
	})

	rec, err := runSceneS06(env, context.Background(), 1)
	if err != nil {
		t.Fatalf("runSceneS06 negative: %v", err)
	}
	if rec.OutcomeChecks[2].StateConsistent {
		t.Fatalf("expected S06 negative to catch temp residue on CB7, got %+v", rec.OutcomeChecks[2])
	}

	// Verify synthetic leaking slope triggers isLeak().
	leaking := make([]float64, 35)
	for i := range leaking {
		leaking[i] = float64(i) * 1024
	}
	if res := olsSlope(leaking); !res.isLeak() {
		t.Fatalf("expected monotonic growth to satisfy isLeak(), got %+v", res)
	}
}
