package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func setupStubGUIBrowser(t *testing.T, mode string) (string, *runEnv) {
	t.Helper()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	origBrowser := auditBrowserOverride
	auditBrowserOverride = bin
	t.Cleanup(func() { auditBrowserOverride = origBrowser })

	t.Setenv("AUDITSTAND_STUB_CLI", "1")
	t.Setenv("AUDITSTAND_STUB_UI", "1")
	t.Setenv("AUDITSTAND_STUB_BROWSER", "1")
	t.Setenv("AUDITSTAND_STUB_BROWSER_SIMULATE_GUI", "1")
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
		sceneRunID:   "RUN-TEST",
	}
	if err := os.MkdirAll(env.fixturesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, env
}

func TestS01PassesAgainstStubGUIAndBrowser(t *testing.T) {
	_, env := setupStubGUIBrowser(t, "")
	env.sceneRunID = "RUN-S01-PASS"
	origSnap := s01CaptureRegSnap
	s01CaptureRegSnap = func(string, string, string) (*stateSnapshot, error) {
		return &stateSnapshot{Registry: map[string]regTree{"Software\\Test": nil}}, nil
	}
	t.Cleanup(func() { s01CaptureRegSnap = origSnap })

	rec, err := runSceneS01(env, context.Background(), 1)
	if err != nil {
		t.Fatalf("runSceneS01: %v", err)
	}
	if len(rec.OutcomeChecks) != 1 {
		t.Fatalf("want 1 outcome check, got %d", len(rec.OutcomeChecks))
	}
	oc := rec.OutcomeChecks[0]
	if !oc.NamedOutcome || !oc.BoundaryLogFound || !oc.StateConsistent || oc.CanaryHits != 0 {
		t.Fatalf("S01 positive failed: %+v", oc)
	}
	if len(rec.Cells) != 5 {
		t.Fatalf("want 5 matrix cells for S01, got %d", len(rec.Cells))
	}
}

func TestS01CatchesUnpersistedDeclineOrRegMutation(t *testing.T) {
	_, env := setupStubGUIBrowser(t, "s01-no-persist")
	env.sceneRunID = "RUN-S01-FAIL"
	origHide, origSettings := s01HideWait, s01SettingsWait
	s01HideWait, s01SettingsWait = 200*time.Millisecond, 200*time.Millisecond
	t.Cleanup(func() { s01HideWait, s01SettingsWait = origHide, origSettings })
	calls := 0
	origSnap := s01CaptureRegSnap
	s01CaptureRegSnap = func(string, string, string) (*stateSnapshot, error) {
		calls++
		if calls == 1 {
			return &stateSnapshot{Registry: map[string]regTree{"Software\\Test": nil}}, nil
		}
		return &stateSnapshot{Registry: map[string]regTree{"Software\\Test": {"": {"x": {Type: 1, Data: []byte("1")}}}}}, nil
	}
	t.Cleanup(func() { s01CaptureRegSnap = origSnap })

	rec, err := runSceneS01(env, context.Background(), 1)
	if err != nil {
		t.Fatalf("runSceneS01: %v", err)
	}
	oc := rec.OutcomeChecks[0]
	if oc.NamedOutcome || oc.StateConsistent {
		t.Fatalf("expected S01 negative to catch unpersisted decline and reg mutation, got %+v", oc)
	}
}
