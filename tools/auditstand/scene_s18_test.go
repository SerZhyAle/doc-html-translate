package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func setupS18TestEnv(t *testing.T, mode string) *runEnv {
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
		sceneRunID:   "RUN-S18-TEST",
	}
	if err := os.MkdirAll(env.fixturesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(env.fixturesDir, "epub-small.epub"), []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}
	return env
}

func TestS18PassesAgainstStubCLIAndUI(t *testing.T) {
	env := setupS18TestEnv(t, "")
	rec, err := runSceneS18(env, context.Background(), 1)
	if err != nil {
		t.Fatalf("runSceneS18: %v", err)
	}
	if len(rec.OutcomeChecks) != 2 {
		t.Fatalf("want 2 outcome checks, got %d", len(rec.OutcomeChecks))
	}
	for _, oc := range rec.OutcomeChecks {
		if !oc.NamedOutcome || !oc.BoundaryLogFound || !oc.StateConsistent || oc.CanaryHits != 0 {
			t.Fatalf("S18 positive check failed: %+v", oc)
		}
	}
	if len(rec.Cells) != 5 {
		t.Fatalf("want 5 matrix cells for S18, got %d", len(rec.Cells))
	}
}

func TestS18CatchesCanaryLeakAndMissingTrim(t *testing.T) {
	envLeak := setupS18TestEnv(t, "s18-leak-canary")
	recLeak, err := runSceneS18(envLeak, context.Background(), 1)
	if err != nil {
		t.Fatalf("runSceneS18 leak: %v", err)
	}
	if recLeak.OutcomeChecks[0].CanaryHits == 0 || recLeak.OutcomeChecks[0].NamedOutcome {
		t.Fatalf("expected S18 negative to catch canary leak in archive, got %+v", recLeak.OutcomeChecks[0])
	}

	envNoTrim := setupS18TestEnv(t, "s18-no-trim")
	recNoTrim, err := runSceneS18(envNoTrim, context.Background(), 1)
	if err != nil {
		t.Fatalf("runSceneS18 no-trim: %v", err)
	}
	if recNoTrim.OutcomeChecks[0].StateConsistent {
		t.Fatalf("expected S18 negative to catch untrimmed log store, got %+v", recNoTrim.OutcomeChecks[0])
	}
}
