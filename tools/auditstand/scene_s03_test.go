package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func s03Run(t *testing.T, mode string) (map[string]outcomeCheck, *record) {
	t.Helper()
	t.Setenv("AUDITSTAND_STUB_CLI", "1")
	t.Setenv("AUDITSTAND_STUB_MODE", mode)
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	fixtures := filepath.Join(root, "fixtures")
	if err := os.MkdirAll(fixtures, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fixtures, "epub-small.epub"), []byte("not read by the stub"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := &runEnv{artifactsDir: filepath.Join(root, "artifacts"), fixturesDir: fixtures, appPath: bin, isolation: "B-env", sceneRunID: "RUN"}
	rec, err := runSceneS03(env, context.Background(), 1)
	if err != nil {
		t.Fatalf("scene: %v", err)
	}
	out := map[string]outcomeCheck{}
	for _, oc := range rec.OutcomeChecks {
		out[oc.Injection] = oc
	}
	if len(out) != 3 {
		t.Fatalf("outcome checks = %d, want 3 (notes: %s)", len(out), rec.Notes)
	}
	return out, rec
}

// -folder names the parent; the record is one level down. Before this was pinned the scene looked
// at <out>/ and would have reported "state inconsistent" for a healthy first conversion.
func TestS03ReuseAndForceAgainstACorrectCLI(t *testing.T) {
	checks, rec := s03Run(t, "")
	for name, oc := range checks {
		if !oc.NamedOutcome || !oc.BoundaryLogFound || !oc.StateConsistent {
			t.Errorf("%s: %+v", name, oc)
		}
	}
	// D2HTML-0264: every budget the S03 matrix row names has an entry, and a healthy run passes it.
	for prop, ids := range map[int][]string{propWrappedErrors: {"H8"}, propNoSystemBlocking: {"H9", "H10"}, propLeaks: {"H13"}, propUnderstand: {"H14"}} {
		for _, id := range ids {
			v, ok := cellBudget(rec, "S03", prop, id)
			if !ok {
				t.Errorf("property %d: no %s entry", prop, id)
				continue
			}
			if id != "H9" && id != "H10" && v.Verdict != "pass" {
				t.Errorf("property %d %s = %+v, want pass", prop, id, v)
			}
		}
	}
}

// cellBudget returns the first verdict for budget id in the record's (scene, prop) cells.
func cellBudget(rec *record, scene string, prop int, id string) (budgetVerdict, bool) {
	for _, c := range rec.Cells {
		if c.Scene != scene || c.Property != prop {
			continue
		}
		for _, b := range c.Budgets {
			if b.ID == id {
				return b, true
			}
		}
	}
	return budgetVerdict{}, false
}

func TestS03RebuildInsteadOfReuseIsCaught(t *testing.T) {
	checks, rec := s03Run(t, "no-reuse")
	if oc := checks["S03-reopen"]; oc.NamedOutcome || oc.BoundaryLogFound {
		t.Fatalf("a run that never reuses a finished output must fail the reopen check: %+v", oc)
	}
	if v, ok := cellBudget(rec, "S03", propUnderstand, "H14"); !ok || v.Verdict != "fail" {
		t.Fatalf("an unannounced reuse must fail H14: %+v (present %v)", v, ok)
	}
	if v, ok := cellBudget(rec, "S03", propWrappedErrors, "H8"); !ok || v.Verdict != "fail" {
		t.Fatalf("a failed reopen must fail H8: %+v (present %v)", v, ok)
	}
}
