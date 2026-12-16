package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestS09PassesAgainstStubGUIAndBrowser(t *testing.T) {
	_, env := setupStubGUIBrowser(t, "s09-slow")
	env.sceneRunID = "RUN-S09-PASS"
	for _, f := range []string{"epub-small.epub", "comic-corrupt.cbz", "comic-small.cbz", "pdf-text.pdf"} {
		if err := os.WriteFile(filepath.Join(env.fixturesDir, f), []byte("stub"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	rec, err := runSceneS09(env, context.Background(), 1)
	if err != nil {
		t.Fatalf("runSceneS09: %v", err)
	}
	if len(rec.OutcomeChecks) != 1 {
		t.Fatalf("want 1 outcome check, got %d", len(rec.OutcomeChecks))
	}
	oc := rec.OutcomeChecks[0]
	if !oc.NamedOutcome || !oc.StateConsistent || oc.CanaryHits != 0 {
		t.Fatalf("S09 positive check failed: %+v", oc)
	}
	if len(rec.Cells) != 5 {
		t.Fatalf("want 5 matrix cells for S09, got %d", len(rec.Cells))
	}
}

func TestS09CatchesCorruptMarkedDoneOrWedgedRetry(t *testing.T) {
	_, env := setupStubGUIBrowser(t, "s09-corrupt-passes")
	env.sceneRunID = "RUN-S09-FAIL"
	for _, f := range []string{"epub-small.epub", "comic-corrupt.cbz", "comic-small.cbz", "pdf-text.pdf"} {
		if err := os.WriteFile(filepath.Join(env.fixturesDir, f), []byte("stub"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	rec, err := runSceneS09(env, context.Background(), 1)
	if err != nil {
		t.Fatalf("runSceneS09: %v", err)
	}
	oc := rec.OutcomeChecks[0]
	if oc.NamedOutcome {
		t.Fatalf("expected S09 negative to catch corrupt item marked done, got %+v", oc)
	}
}
