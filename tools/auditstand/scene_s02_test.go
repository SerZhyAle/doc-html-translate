package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func setupS02TestEnv(t *testing.T, mode string) *runEnv {
	t.Helper()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("AUDITSTAND_STUB_CLI", "1")
	if mode != "" {
		t.Setenv("AUDITSTAND_STUB_MODE", mode)
	}
	root := t.TempDir()
	env := &runEnv{
		artifactsDir: filepath.Join(root, "artifacts"),
		fixturesDir:  filepath.Join(root, "fixtures"),
		appPath:      bin,
		isolation:    "B-full",
		sceneRunID:   "RUN-S02-TEST",
	}
	if err := os.MkdirAll(env.fixturesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(env.fixturesDir, "epub-small.epub"), []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}
	return env
}

func TestS02PassesAgainstStubCLI(t *testing.T) {
	env := setupS02TestEnv(t, "")
	origSnap := s02CaptureRegSnap
	s02CaptureRegSnap = func(string, string, string) (*stateSnapshot, error) {
		return &stateSnapshot{Registry: map[string]regTree{"Software\\Test": nil}}, nil
	}
	t.Cleanup(func() { s02CaptureRegSnap = origSnap })

	rec, err := runSceneS02(env, context.Background(), 1)
	if err != nil {
		t.Fatalf("runSceneS02: %v", err)
	}
	if len(rec.OutcomeChecks) != 2 {
		t.Fatalf("want 2 outcome checks, got %d", len(rec.OutcomeChecks))
	}
	for _, oc := range rec.OutcomeChecks {
		if !oc.NamedOutcome || !oc.BoundaryLogFound || !oc.StateConsistent || oc.CanaryHits != 0 {
			t.Fatalf("S02 positive check failed: %+v", oc)
		}
	}
	if len(rec.Cells) != 5 {
		t.Fatalf("want 5 matrix cells for S02, got %d", len(rec.Cells))
	}
}

func TestS02CatchesMissingSplashAndCanaryLeak(t *testing.T) {
	env := setupS02TestEnv(t, "s02-splash-fail")
	origSnap := s02CaptureRegSnap
	s02CaptureRegSnap = func(string, string, string) (*stateSnapshot, error) {
		return &stateSnapshot{Registry: map[string]regTree{"Software\\Test": nil}}, nil
	}
	t.Cleanup(func() { s02CaptureRegSnap = origSnap })

	rec, err := runSceneS02(env, context.Background(), 1)
	if err != nil {
		t.Fatalf("runSceneS02: %v", err)
	}
	oc := rec.OutcomeChecks[0]
	if oc.NamedOutcome || oc.BoundaryLogFound || oc.CanaryHits == 0 || oc.StateConsistent {
		t.Fatalf("expected S02 negative to catch missing splash, canary leak, and non-zero exit, got %+v", oc)
	}
}
