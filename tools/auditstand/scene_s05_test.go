package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func setupS05TestEnv(t *testing.T, mode string) *runEnv {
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
		sceneRunID:   "RUN-S05-TEST",
	}
	if err := os.MkdirAll(env.fixturesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"pdf-scan.pdf", "img-photo.png", "epub-ocr-halfimage.epub"} {
		if err := os.WriteFile(filepath.Join(env.fixturesDir, f), []byte("stub"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return env
}

func TestS05PassesAgainstStubCLIAndUI(t *testing.T) {
	env := setupS05TestEnv(t, "")
	origTess := s05LocateTesseract
	s05LocateTesseract = func() string { return "tesseract.exe" }
	t.Cleanup(func() { s05LocateTesseract = origTess })

	rec, err := runSceneS05(env, context.Background(), 1)
	if err != nil {
		t.Fatalf("runSceneS05: %v", err)
	}
	if len(rec.OutcomeChecks) != 5 {
		t.Fatalf("want 5 outcome checks, got %d", len(rec.OutcomeChecks))
	}
	for _, oc := range rec.OutcomeChecks {
		if !oc.NamedOutcome || !oc.BoundaryLogFound || !oc.StateConsistent || oc.CanaryHits != 0 {
			t.Fatalf("S05 positive check failed: %+v", oc)
		}
	}
	if len(rec.Cells) != 5 {
		t.Fatalf("want 5 matrix cells for S05, got %d", len(rec.Cells))
	}
}

func TestS05RefusesWhenTesseractAbsent(t *testing.T) {
	env := setupS05TestEnv(t, "")
	origTess := s05LocateTesseract
	s05LocateTesseract = func() string { return "" }
	t.Cleanup(func() { s05LocateTesseract = origTess })

	if _, err := runSceneS05(env, context.Background(), 1); err == nil {
		t.Fatal("expected S05 to refuse with cannotVerify when Tesseract is absent")
	}
}

func TestS05CatchesDownloadTmpResidueAndMidBookAbort(t *testing.T) {
	env := setupS05TestEnv(t, "s05-download-leaves-tmp")
	origTess := s05LocateTesseract
	s05LocateTesseract = func() string { return "tesseract.exe" }
	t.Cleanup(func() { s05LocateTesseract = origTess })

	rec, err := runSceneS05(env, context.Background(), 1)
	if err != nil {
		t.Fatalf("runSceneS05: %v", err)
	}
	if rec.OutcomeChecks[0].StateConsistent {
		t.Fatalf("expected S05 negative to catch tessdata .tmp residue, got %+v", rec.OutcomeChecks[0])
	}

	envAbort := setupS05TestEnv(t, "ocr-aborts")
	recAbort, err := runSceneS05(envAbort, context.Background(), 1)
	if err != nil {
		t.Fatalf("runSceneS05 abort: %v", err)
	}
	if recAbort.OutcomeChecks[3].NamedOutcome {
		t.Fatalf("expected S05 negative to catch mid-book OCR abort, got %+v", recAbort.OutcomeChecks[3])
	}
}
