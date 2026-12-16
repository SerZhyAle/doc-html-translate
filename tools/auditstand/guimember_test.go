package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func guiMemberTestRecord(t *testing.T, mode, scene, fixture string) (*runEnv, *record, string, string) {
	t.Helper()
	_, env := setupStubGUIBrowser(t, mode)
	env.sceneRunID = "RUN-GM-" + scene
	src := filepath.Join(env.fixturesDir, fixture)
	if err := os.WriteFile(src, []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec, err := newSceneRecord(env, sceneID(scene))
	if err != nil {
		t.Fatal(err)
	}
	runDir := env.runDir(rec.RunID)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	return env, rec, src, runDir
}

func TestGUIMemberS08CostQuestionWritesEveryWindowCell(t *testing.T) {
	env, rec, src, runDir := guiMemberTestRecord(t, "gm-cost", "S08", "epub-small.epub")
	if err := runS08GUIHalf(env, context.Background(), rec, src, runDir); err != nil {
		t.Fatalf("runS08GUIHalf: %v", err)
	}
	var oc *outcomeCheck
	for i := range rec.OutcomeChecks {
		if rec.OutcomeChecks[i].Injection == "S08-gui-cost-question" {
			oc = &rec.OutcomeChecks[i]
		}
	}
	if oc == nil {
		t.Fatalf("no GUI cost-question outcome (notes: %v)", rec.Notes)
	}
	if !oc.NamedOutcome || !oc.BoundaryLogFound || !oc.MessageInLocale || oc.CanaryHits != 0 {
		t.Fatalf("cost question outcome: %+v", *oc)
	}
	for prop, ids := range map[int][]string{propResponsiveness: {"H1", "H2", "H3"}, propNoSystemBlocking: {"H9", "H10"}, propLeaks: {"H13"}, propUnderstand: {"H14"}} {
		for _, id := range ids {
			if _, ok := cellBudget(rec, "S08", prop, id); !ok {
				t.Errorf("S08 property %d lacks %s", prop, id)
			}
		}
	}
	if v, _ := cellBudget(rec, "S08", propUnderstand, "H14"); v.Verdict != "pass" {
		t.Errorf("H14 = %+v, want pass", v)
	}
}

func TestGUIFailureHalfS16AnnouncesAndCloses(t *testing.T) {
	env, rec, src, runDir := guiMemberTestRecord(t, "gm-fail", "S16", "comic-corrupt.cbz")
	gui := runGUIFailureHalf(env, context.Background(), rec, "S16", "corrupt-archive", src, "uk", runDir)
	if gui == nil {
		t.Fatalf("GUI half did not run (notes: %v)", rec.Notes)
	}
	if !gui.announced || !gui.closed {
		t.Fatalf("announced=%v closed=%v; checks %+v", gui.announced, gui.closed, rec.OutcomeChecks)
	}
	appendS16LeakAndUnderstandCells(rec, runDir, gui, true)
	for _, id := range []string{"H13", "H14"} {
		prop := propLeaks
		if id == "H14" {
			prop = propUnderstand
		}
		if v, ok := cellBudget(rec, "S16", prop, id); !ok || v.Verdict != "pass" {
			t.Errorf("S16 %s = %+v (present %v)", id, v, ok)
		}
	}
	if _, ok := cellBudget(rec, "S16", propResponsiveness, "H1"); !ok {
		t.Error("S16 property 1 lacks H1")
	}
}

func TestGUIFailureHalfWrongLanguageIsCaught(t *testing.T) {
	env, rec, src, runDir := guiMemberTestRecord(t, "gm-fail", "S15", "tiff-over-cap.tif")
	// The stub words the failure in Ukrainian; a Hindi window must not count it as in locale.
	gui := runGUIFailureHalf(env, context.Background(), rec, "S15", "tiff-over-cap", src, "hi", runDir)
	if gui == nil || gui.announced {
		t.Fatalf("a failure dialog outside the window language must not count as announced: %+v", gui)
	}
}

func TestGUIMemberSetupAndKeyProbeRunBeforeStart(t *testing.T) {
	env, rec, src, runDir := guiMemberTestRecord(t, "gm-cost", "S08", "epub-small.epub")
	origAllow := allowKeyInject
	allowKeyInject = true
	t.Cleanup(func() { allowKeyInject = origAllow })

	uiBin, err := env.resolveUI()
	if err != nil {
		t.Fatalf("resolveUI: %v", err)
	}
	gm, err := runGUIMember(context.Background(), env, rec, uiBin.Path, filepath.Join(runDir, "c1"), guiMemberOpts{
		name: "cost-question", input: src, lang: "ru", engine: "google",
	})
	if err != nil {
		t.Fatalf("runGUIMember: %v", err)
	}
	if len(gm.dialogs) == 0 || !gm.dialogs[0].FocusSafe {
		t.Fatalf("dialog focus must stay safe when P3 probe runs before start: %+v", gm.dialogs)
	}
}

func TestGUIDialogOpenExprSupportsNativeAndUIKit(t *testing.T) {
	if !strings.Contains(guiDialogOpenExpr, "typeof d.open === 'boolean'") {
		t.Fatalf("guiDialogOpenExpr must check native boolean d.open: %s", guiDialogOpenExpr)
	}
	if !strings.Contains(guiDialogOpenExpr, "hasAttribute('data-open')") {
		t.Fatalf("guiDialogOpenExpr must check sza-dialog data-open attribute: %s", guiDialogOpenExpr)
	}
}
