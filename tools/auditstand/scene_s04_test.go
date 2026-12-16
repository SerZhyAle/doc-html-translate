package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestS04PassesAgainstStubGUIAndBrowser(t *testing.T) {
	_, env := setupStubGUIBrowser(t, "")
	env.sceneRunID = "RUN-S04-PASS"
	for _, f := range []string{"epub-nested.epub", "pdf-text.pdf"} {
		if err := os.WriteFile(filepath.Join(env.fixturesDir, f), []byte("stub"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	rec, err := runSceneS04(env, context.Background(), 1)
	if err != nil {
		t.Fatalf("runSceneS04: %v", err)
	}
	if len(rec.OutcomeChecks) != 3 {
		t.Fatalf("want 3 outcome checks, got %d", len(rec.OutcomeChecks))
	}
	for _, oc := range rec.OutcomeChecks {
		if !oc.NamedOutcome || !oc.StateConsistent || oc.CanaryHits != 0 {
			t.Fatalf("S04 positive check failed: %+v", oc)
		}
	}
	if len(rec.Cells) != 5 {
		t.Fatalf("want 5 matrix cells for S04, got %d", len(rec.Cells))
	}
}

func TestS04CatchesOverwrittenLangAndLostTheme(t *testing.T) {
	_, env := setupStubGUIBrowser(t, "s04-overwrite-lang-ru")
	env.sceneRunID = "RUN-S04-FAIL"
	for _, f := range []string{"epub-nested.epub", "pdf-text.pdf"} {
		if err := os.WriteFile(filepath.Join(env.fixturesDir, f), []byte("stub"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	rec, err := runSceneS04(env, context.Background(), 1)
	if err != nil {
		t.Fatalf("runSceneS04: %v", err)
	}
	if rec.OutcomeChecks[1].NamedOutcome || rec.OutcomeChecks[2].NamedOutcome {
		t.Fatalf("expected S04 negative to reject lang='ru' overwrite on pdf and reader, got %+v", rec.OutcomeChecks)
	}
}
