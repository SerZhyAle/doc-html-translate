// scene_s08_gui.go is S08's GUI half (D2HTML-0264): the paid-translation question as the window
// asks it. Google is selected with the planted fake key and no cost limit, so the converter's
// estimate crosses the 1000-character threshold and the window opens its cost dialog (surface
// dlg-cost). The stand answers it with Enter on the focused safe answer ("do not spend"), then
// asserts: the question is in the window's language (ru), the dialog closes and hands focus back,
// the book is still produced untranslated, no request is spent (register row N2 - the refusal is
// the measurable surface), no canary anywhere, no temp residue. Without a UI binary the half is
// recorded as pending and its cells stay open.

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func runS08GUIHalf(env *runEnv, ctx context.Context, rec *record, src, runDir string) error {
	uiBin, err := env.resolveUI()
	if err != nil {
		appendNote(rec, "GUI cost-question member pending: %v", err)
		return nil
	}
	rec.Binaries["ui"] = uiBin
	ctrl := latestControl(env)
	plant := func(profile string) error {
		keyFile := filepath.Join(profile, "LocalAppData", "doc-html-translate", "google_api.key")
		if err := os.MkdirAll(filepath.Dir(keyFile), 0o700); err != nil {
			return err
		}
		return os.WriteFile(keyFile, []byte(fakeGoogleKey(rec.Canary)), 0o600)
	}
	gm, err := runGUIMember(ctx, env, rec, uiBin.Path, filepath.Join(runDir, "c1"), guiMemberOpts{
		name: "cost-question", input: src, lang: "ru", engine: "google", plant: plant,
	})
	if err != nil {
		appendNote(rec, "GUI cost-question member could not run: %v", err)
		return nil
	}

	var cost *guiDialogFacts
	for i := range gm.dialogs {
		if gm.dialogs[i].Surface == "dlg-cost" {
			cost = &gm.dialogs[i]
		}
	}
	asked := cost != nil
	declined := asked && cost.Closed
	inLocale := asked && lineInScript(cost.Text, "", "ru")
	focusOK := asked && cost.FocusSafe && cost.FocusReturned
	translation, complete, cerr := completionOf(gm.out)
	untranslated := cerr == nil && complete && translation == "none"
	keyboardOK := asked && (cost.ByKeyboard || !allowKeyInject)
	rec.OutcomeChecks = append(rec.OutcomeChecks, outcomeCheck{
		Injection:        "S08-gui-cost-question",
		NamedOutcome:     asked && declined && gm.endErr == nil && gm.end.StageCls != "fail",
		BoundaryLogFound: asked,
		CanaryHits:       gm.canaryHits,
		CanaryWhere:      gm.canaryWhere,
		LocaleChecked:    true,
		MessageInLocale:  inLocale,
		StateConsistent:  untranslated && gm.tempOK && gm.survivors == 0,
		Detail: fmt.Sprintf("dialogs=%d costAsked=%v closed=%v focusSafe=%v (%s) hasFocus=%v focusReturned=%v (%s) byKeyboard=%v inLocale=%v; record translation=%q complete=%v; stage=%q (%s); temp clean=%v survivors=%d; end err=%v",
			len(gm.dialogs), asked, declined, asked && cost.FocusSafe, dialogActive(cost, false), asked && cost.HasFocus, asked && cost.FocusReturned, dialogActive(cost, true), asked && cost.ByKeyboard, inLocale,
			translation, complete, gm.end.StageKey, gm.end.StageCls, gm.tempOK, gm.survivors, gm.endErr),
	})

	guiMemberCells(rec, "S08", []*guiMemberResult{gm}, ctrl, "GUI cost question (google, fake key, declined)")

	// H13: no temp residue under any member's redirected profile, GUI half included.
	residue := 0
	profiles, _ := filepath.Glob(filepath.Join(runDir, "c*", "profile-*"))
	profiles = append(profiles, gm.profile)
	for _, p := range profiles {
		files, _, terr := tempResidue(filepath.Join(p, "Temp"))
		if terr == nil {
			residue += len(files)
		}
	}
	rec.Cells = append(rec.Cells, cellResult{
		Scene: "S08", Property: propLeaks, State: "open",
		Budgets: []budgetVerdict{{
			ID: "H13", Verdict: passFail(residue == 0 && gm.tempOK),
			Observed: fmt.Sprintf("temp residue %d file(s) across %d redirected profile(s)", residue, len(profiles)),
			Limit:    findBudget("H13").limit,
		}},
		Evidence: "redirected temp walk over every CLI member and the GUI cost question",
	})

	// H14: the question is understandable and keyboard-safe.
	rec.Cells = append(rec.Cells, cellResult{
		Scene: "S08", Property: propUnderstand, State: "open",
		Budgets: []budgetVerdict{{
			ID: "H14", Verdict: passFail(asked && inLocale && focusOK && declined && keyboardOK),
			Observed: fmt.Sprintf("cost question asked=%v in window language ru=%v; focus on the safe answer and returned=%v; Enter declined=%v (key injection %v); text %q",
				asked, inLocale, focusOK, asked && cost.ByKeyboard, allowKeyInject, truncateOneLine(costText(cost), 120)),
			Limit: findBudget("H14").limit,
		}},
		Evidence: "S08-gui-cost-question",
	})
	return nil
}

// dialogActive names the focused element while (after=false) or after (after=true) the dialog.
func dialogActive(d *guiDialogFacts, after bool) string {
	if d == nil {
		return ""
	}
	if after {
		return d.ActiveAfter
	}
	return d.Active
}

func costText(d *guiDialogFacts) string {
	if d == nil {
		return ""
	}
	return strings.TrimSpace(d.Text)
}
