// scene_gui_failure.go is the GUI half S15 and S16 gained in D2HTML-0264: one refused or failing
// input converted through the window while the window budgets (H1-H3) and the P6 citizens (H9,
// H10) are measured. The window must word the failure as a named cause in its own language, open
// the failure dialog with focus on its safe "Close" answer, close it on Enter and give focus back,
// leave no completion record and no temp residue. Without a UI binary the half is pending and the
// window cells stay open.

package main

import (
	"context"
	"fmt"
	"path/filepath"
)

// appendS16LeakAndUnderstandCells writes S16's property 4 and 5 cells once the full membership and
// the window half ran: no temp residue under any member's redirected profile (H13), and every
// failure announced - each member's named outcome with its boundary line, the window's failure
// dialog in the window's language with a safe focus that closes and returns (H14).
func appendS16LeakAndUnderstandCells(rec *record, runDir string, gui *guiFailureOutcome, membershipComplete bool) {
	if gui == nil || !membershipComplete {
		appendNote(rec, "S16 properties 4 and 5 stay open: the full membership and the window half must both run")
		return
	}
	residue := 0
	profiles, _ := filepath.Glob(filepath.Join(runDir, "c*", "profile*"))
	profiles = append(profiles, gui.res.profile)
	for _, p := range profiles {
		if files, _, err := tempResidue(filepath.Join(p, "Temp")); err == nil {
			residue += len(files)
		}
	}
	named := 0
	for _, oc := range rec.OutcomeChecks {
		if oc.NamedOutcome && oc.BoundaryLogFound {
			named++
		}
	}
	rec.Cells = append(rec.Cells,
		cellResult{
			Scene: "S16", Property: propLeaks, State: "open",
			Budgets: []budgetVerdict{{
				ID: "H13", Verdict: passFail(residue == 0 && gui.res.tempOK),
				Observed: fmt.Sprintf("temp residue %d file(s) across %d redirected profile(s)", residue, len(profiles)),
				Limit:    findBudget("H13").limit,
			}},
			Evidence: "redirected temp walk over every failure member and the window half",
		},
		cellResult{
			Scene: "S16", Property: propUnderstand, State: "open",
			Budgets: []budgetVerdict{{
				ID: "H14", Verdict: passFail(named == len(rec.OutcomeChecks) && gui.announced && gui.closed),
				Observed: fmt.Sprintf("%d/%d failures named with their line; window failure dialog announced in uk with safe focus=%v, closed and focus returned=%v",
					named, len(rec.OutcomeChecks), gui.announced, gui.closed),
				Limit: findBudget("H14").limit,
			}},
			Evidence: fmt.Sprintf("%d outcome checks incl. the window half", len(rec.OutcomeChecks)),
		},
	)
}

// guiFailureOutcome is the judged GUI failure member.
type guiFailureOutcome struct {
	res       *guiMemberResult
	announced bool // the failure dialog opened, in the window's language, focus on the safe answer
	closed    bool // it closed and focus came back to the window
}

// runGUIFailureHalf runs the member for scene and appends its outcome check and the property 1
// and 3 cells. It returns nil (and records a note) when the UI binary is absent or the member
// could not start.
func runGUIFailureHalf(env *runEnv, ctx context.Context, rec *record, scene, name, input, lang, runDir string) *guiFailureOutcome {
	uiBin, err := env.resolveUI()
	if err != nil {
		appendNote(rec, "GUI %s member pending: %v", name, err)
		return nil
	}
	rec.Binaries["ui"] = uiBin
	gm, err := runGUIMember(ctx, env, rec, uiBin.Path, filepath.Join(runDir, "c1"), guiMemberOpts{name: name, input: input, lang: lang})
	if err != nil {
		appendNote(rec, "GUI %s member could not run: %v", name, err)
		return nil
	}
	var fail *guiDialogFacts
	for i := range gm.dialogs {
		if gm.dialogs[i].Surface == "dlg-run-failed" {
			fail = &gm.dialogs[i]
		}
	}
	inLocale := fail != nil && (scriptOf(lang) == nil || lineInScript(fail.Text, "", lang))
	o := &guiFailureOutcome{
		res:       gm,
		announced: fail != nil && fail.FocusSafe && inLocale && gm.end.StageCls == "fail",
		closed:    fail != nil && fail.Closed && fail.FocusReturned && (fail.ByKeyboard || !allowKeyInject),
	}
	_, complete, _ := completionOf(gm.out)
	rec.OutcomeChecks = append(rec.OutcomeChecks, outcomeCheck{
		Injection:        scene + "-gui-" + name,
		NamedOutcome:     fail != nil && gm.endErr == nil,
		BoundaryLogFound: gm.end.StageKey == "runFailedTitle",
		CanaryHits:       gm.canaryHits,
		CanaryWhere:      gm.canaryWhere,
		LocaleChecked:    scriptOf(lang) != nil,
		MessageInLocale:  inLocale,
		StateConsistent:  !complete && gm.tempOK && gm.survivors == 0 && o.closed,
		Detail: fmt.Sprintf("failure dialog=%v focusSafe=%v (%s) hasFocus=%v closed=%v focusReturned=%v (%s) byKeyboard=%v inLocale(%s)=%v; stage=%q (%s); completion record=%v; temp clean=%v survivors=%d; end err=%v",
			fail != nil, fail != nil && fail.FocusSafe, dialogActive(fail, false), fail != nil && fail.HasFocus, fail != nil && fail.Closed, fail != nil && fail.FocusReturned, dialogActive(fail, true), fail != nil && fail.ByKeyboard,
			lang, inLocale, gm.end.StageKey, gm.end.StageCls, complete, gm.tempOK, gm.survivors, gm.endErr),
	})
	guiMemberCells(rec, scene, []*guiMemberResult{gm}, latestControl(env), "GUI "+name+" through the window")
	return o
}
