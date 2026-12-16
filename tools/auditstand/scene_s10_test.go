package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestDescendantProcsAndWaitTreeExit(t *testing.T) {
	// Spawn a short-lived child process that exits cleanly and verify waitTreeExit finishes fast.
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("AUDITSTAND_STUB_CLI", "1")
	t.Setenv("AUDITSTAND_STUB_MODE", "s10-exit0")
	cmd := exec.Command(bin, "book.cbz", "-noopen", "-folder", t.TempDir())
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	_ = cmd.Wait()
	elapsed, surv := waitTreeExit(pid, nil, 2*time.Second)
	if len(surv) != 0 {
		t.Fatalf("expected 0 survivors after Wait, got %+v", surv)
	}
	if elapsed > time.Second {
		t.Fatalf("waitTreeExit on exited pid took %v", elapsed)
	}
}

func TestS10PassesAgainstStubUIAndCLI(t *testing.T) {
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	origFix := s10LoadFixtureOverride
	s10LoadFixtureOverride = "comic-small.cbz"
	t.Cleanup(func() { s10LoadFixtureOverride = origFix })

	origInt := s10Interrupt
	s10Interrupt = sendInterrupt
	t.Cleanup(func() { s10Interrupt = origInt })

	origWarmup := s10CancelWarmup
	s10CancelWarmup = 150 * time.Millisecond
	t.Cleanup(func() { s10CancelWarmup = origWarmup })

	t.Setenv("AUDITSTAND_STUB_CLI", "1")
	t.Setenv("AUDITSTAND_STUB_UI", "1")
	t.Setenv("AUDITSTAND_STUB_MODE", "s10-load")

	root := t.TempDir()
	env := &runEnv{
		artifactsDir: filepath.Join(root, "artifacts"),
		fixturesDir:  filepath.Join(root, "fixtures"),
		appPath:      bin,
		uiPath:       bin,
		isolation:    "B-env",
		sceneRunID:   "RUN-S10",
	}
	if err := os.MkdirAll(env.fixturesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(env.fixturesDir, "comic-small.cbz"), []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}

	rec, err := runSceneS10(env, context.Background(), 1)
	if err != nil {
		t.Fatalf("runSceneS10: %v", err)
	}
	if len(rec.OutcomeChecks) != 3 {
		t.Fatalf("want 3 outcome checks (gui-cancel, gui-window-close, cli-ctrlc), got %d", len(rec.OutcomeChecks))
	}
	for _, oc := range rec.OutcomeChecks {
		if !oc.NamedOutcome || !oc.BoundaryLogFound || !oc.StateConsistent || oc.CanaryHits != 0 {
			t.Fatalf("S10 check failed: %+v", oc)
		}
	}
	if len(rec.Findings) != 0 {
		t.Fatalf("expected 0 survivor findings, got %+v", rec.Findings)
	}
}

func TestS10CatchesCLIFailingToInterrupt(t *testing.T) {
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	origFix := s10LoadFixtureOverride
	s10LoadFixtureOverride = "comic-small.cbz"
	t.Cleanup(func() { s10LoadFixtureOverride = origFix })

	t.Setenv("AUDITSTAND_STUB_CLI", "1")
	t.Setenv("AUDITSTAND_STUB_UI", "1")
	t.Setenv("AUDITSTAND_STUB_MODE", "s10-exit0")

	root := t.TempDir()
	env := &runEnv{
		artifactsDir: filepath.Join(root, "artifacts"),
		fixturesDir:  filepath.Join(root, "fixtures"),
		appPath:      bin,
		uiPath:       bin,
		isolation:    "B-env",
		sceneRunID:   "RUN-S10-FAIL",
	}
	if err := os.MkdirAll(env.fixturesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(env.fixturesDir, "comic-small.cbz"), []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}
	appBin, err := env.resolveApp()
	if err != nil {
		t.Fatal(err)
	}
	rec := &record{RunID: "RUN-S10-FAIL", Canary: "dht-audit-canary-s10", Binaries: map[string]binaryID{"app": appBin}}
	_, _, _, _, err = runS10CLICtrlC(env, context.Background(), rec, filepath.Join(env.fixturesDir, "comic-small.cbz"), filepath.Join(root, "c1"))
	if err == nil {
		t.Fatalf("expected error when CLI exits 0 before interrupt could be sent")
	}
}
