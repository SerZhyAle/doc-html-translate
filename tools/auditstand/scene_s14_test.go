package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestS14PassesAgainstStubGUIAndBrowser(t *testing.T) {
	_, env := setupStubGUIBrowser(t, "")
	env.sceneRunID = "RUN-S14-PASS"
	if err := os.WriteFile(filepath.Join(env.fixturesDir, "epub-small.epub"), []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}

	rec, err := runSceneS14(env, context.Background(), 1)
	if err != nil {
		t.Fatalf("runSceneS14: %v", err)
	}
	if len(rec.OutcomeChecks) != 1 {
		t.Fatalf("want 1 outcome check, got %d", len(rec.OutcomeChecks))
	}
	oc := rec.OutcomeChecks[0]
	if !oc.NamedOutcome || !oc.StateConsistent || oc.CanaryHits != 0 {
		t.Fatalf("S14 positive check failed: %+v", oc)
	}
	if len(rec.Cells) != 4 {
		t.Fatalf("want 4 matrix cells for S14 (property 5 is n/a per N4), got %d", len(rec.Cells))
	}
}

func TestS14CatchesFailedDropOrRegistration(t *testing.T) {
	_, env := setupStubGUIBrowser(t, "s14-drop-fails")
	env.sceneRunID = "RUN-S14-FAIL"
	if err := os.WriteFile(filepath.Join(env.fixturesDir, "epub-small.epub"), []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}

	rec, err := runSceneS14(env, context.Background(), 1)
	if err != nil {
		t.Fatalf("runSceneS14: %v", err)
	}
	oc := rec.OutcomeChecks[0]
	if oc.NamedOutcome {
		t.Fatalf("expected S14 negative to catch /api/drop failure, got %+v", oc)
	}
}
