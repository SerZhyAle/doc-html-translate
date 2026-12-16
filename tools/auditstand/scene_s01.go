// scene_s01.go implements S01 first-start-gui (Phase 2 step 02.01 GUI half):
//   - Fresh Level-B profile GUI launch + instrumented browser
//   - Verifies OS language detection (/api/env vs DOM) and one-time integration prompt (#assocPrompt)
//   - Measures H5 start-to-usable (<= 3000 ms) and P3 H3 key-to-reaction (<= 250 ms idle)
//   - Exercises the H8 decline path ("No, thanks"): zero HKCU mutations, zero SHCNE_ASSOCCHANGED
//     broadcasts, and prompt remains hidden on a second launch over the same profile.

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

type regSnapFn func(root string, appBin, uiBin string) (*stateSnapshot, error)

var (
	s01CaptureRegSnap regSnapFn = captureS01RegSnapshot
	s01HideWait                 = 5 * time.Second
	s01SettingsWait             = 3 * time.Second
)

func captureS01RegSnapshot(root, appBin, uiBin string) (*stateSnapshot, error) {
	roots, err := registrationRoots(root, appBin, uiBin)
	if err != nil {
		return nil, err
	}
	store, err := newRegistryStore()
	if err != nil {
		return nil, err
	}
	return captureState(store, roots, nil, nil)
}

func runSceneS01(env *runEnv, ctx context.Context, cycles int) (*record, error) {
	rec, err := newSceneRecord(env, "S01")
	if err != nil {
		return nil, err
	}
	uiBin, err := env.resolveUI()
	if err != nil {
		return nil, cannotVerify(err)
	}
	rec.Binaries["ui"] = uiBin

	runDir := env.runDir(rec.RunID)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return nil, err
	}
	ctrl := latestControl(env)

	var startMsAll, keyMsAll []float64
	citizenMs := map[string][]float64{}
	var regUntouchedAll = true
	var tempAllZero = true
	var broadcastsTotal int
	var focusEvents []focusEvent
	var ownHWNDs []uintptr
	focusObserved := false
	promptClosedAll := true

	for cycle := 1; cycle <= cycles; cycle++ {
		cDir := filepath.Join(runDir, fmt.Sprintf("c%d", cycle))
		profile := filepath.Join(cDir, "profile")
		browserProfile := filepath.Join(cDir, "browser-profile")
		if err := os.MkdirAll(cDir, 0o755); err != nil {
			return rec, err
		}

		regBefore, rerr := s01CaptureRegSnap(repoRoot(), rec.Binaries["app"].Path, uiBin.Path)
		if rerr != nil {
			return rec, cannotVerify(fmt.Errorf("S01 pre-snapshot: %w", rerr))
		}

		g, err := startGUIBrowser(ctx, env, uiBin.Path, profile, browserProfile, cDir, rec.Canary, nil)
		if err != nil {
			return rec, err
		}
		startMsAll = append(startMsAll, g.startToUsableMs)
		rec.Measurements = append(rec.Measurements, summarize("S01.start-to-usable", []float64{g.startToUsableMs}))

		// Verify /api/env language & #assocPrompt initial state on a fresh profile.
		_, envBody, envErr := g.host.doJSON(ctx, http.MethodGet, "/api/env", nil)
		var envInfo struct {
			Lang string `json:"lang"`
			CLI  bool   `json:"cli"`
		}
		if envErr == nil {
			_ = json.Unmarshal(envBody, &envInfo)
		}

		var domState struct {
			DocLang      string  `json:"docLang"`
			CurrentLang  string  `json:"currentLang"`
			UserLang     *string `json:"userLang"`
			AssocVisible bool    `json:"assocVisible"`
			AssocText    string  `json:"assocText"`
		}
		_ = g.probe.waitCondition(ctx, `(typeof statusReady === 'undefined') || (envReady && statusReady && settingsLoaded)`, 3*time.Second)
		stateRaw, stateErr := g.probe.evalString(ctx, `JSON.stringify({
			docLang: document.documentElement.lang || "",
			currentLang: typeof currentLang === "string" ? currentLang : "",
			userLang: typeof userLang === "string" ? userLang : null,
			assocVisible: (()=>{const e=document.getElementById("assocPrompt");return !!e && getComputedStyle(e).display !== "none";})(),
			assocText: (document.getElementById("assocPromptText")?.textContent || "").trim()
		})`)
		if stateErr == nil {
			_ = json.Unmarshal([]byte(stateRaw), &domState)
		}

		// P3 key-to-reaction on idle GUI window.
		if p3Ms, _, p3Err := measureP3KeyReaction(ctx, g.probe, g.hwnd); p3Err == nil {
			keyMsAll = append(keyMsAll, p3Ms)
		} else {
			appendNote(rec, "c%d P3 key probe: %v", cycle, p3Err)
		}

		// Start P1/P2/P4/P6 monitors around the decline interaction.
		_ = takeShellEvents()
		_ = takeFocusTransitions()
		mon := startSceneMonitors(ctx, g.host, g.hwnd, g.probe, []string{
			"P6.clipboard-read", "P6.focus-observer", "P6.fsync-writer",
			"P6.http-fetch", "P6.message-latency", "P6.shell-notify",
		})

		// Decline integration prompt ("No, thanks").
		_, clickErr := g.probe.evalBool(ctx, `(()=>{const b=document.getElementById('assocPromptNo');if(!b)return false;b.click();return true;})()`)
		hideErr := g.probe.waitCondition(ctx, `(()=>{const e=document.getElementById('assocPrompt');return !e || getComputedStyle(e).display==='none';})()`, s01HideWait)
		settingsSaved := waitForSettingsFile(profile, s01SettingsWait)

		time.Sleep(150 * time.Millisecond)
		latMap, p4s, skipped := mon.stop()
		focusEvents = append(focusEvents, takeFocusTransitions()...)
		focusObserved = focusObserved || len(latMap["P6.focus-observer"]) > 0
		ownHWNDs = append(ownHWNDs, g.hwnd)
		promptClosedAll = promptClosedAll && clickErr == nil && hideErr == nil
		rec.Samples = append(rec.Samples, p4s...)
		for k, vs := range latMap {
			citizenMs[k] = append(citizenMs[k], vs...)
		}
		for _, s := range skipped {
			appendNote(rec, "c%d skipped probe: %s", cycle, s)
		}
		shellEv := takeShellEvents()
		broadcastsTotal += shellEv.associationBroadcasts()

		regAfter, rerr2 := s01CaptureRegSnap(repoRoot(), rec.Binaries["app"].Path, uiBin.Path)
		regUntouched := rerr2 == nil && diffState(regBefore, regAfter).empty()
		if !regUntouched {
			regUntouchedAll = false
		}

		assocPromptedPersisted := false
		if b, rErr := os.ReadFile(filepath.Join(profile, "LocalAppData", "doc-html-translate", "ui-settings.json")); rErr == nil {
			var s map[string]any
			if json.Unmarshal(b, &s) == nil {
				if v, ok := s["assocPrompted"].(bool); ok && v {
					assocPromptedPersisted = true
				}
			}
		}

		survivors := g.close()

		// Second launch on the same profile: the one-time question must stay hidden.
		secondHidden := false
		g2, err2 := startGUIBrowser(ctx, env, uiBin.Path, profile, browserProfile, cDir, rec.Canary, nil)
		if err2 == nil {
			vis2, vErr := g2.probe.evalBool(ctx, `(()=>{const e=document.getElementById('assocPrompt');return !!e && getComputedStyle(e).display!=='none';})()`)
			secondHidden = vErr == nil && !vis2
			surv2 := g2.close()
			survivors = append(survivors, surv2...)
		}

		hits, where := checkLogsForCanary(profile, rec.Canary)
		tempOK := tempResidueOK(&injectionResult{profile: profile})
		if !tempOK {
			tempAllZero = false
		}

		langMatched := envErr == nil && stateErr == nil && envInfo.Lang != "" && domState.DocLang == envInfo.Lang && domState.UserLang == nil
		declineOK := clickErr == nil && hideErr == nil && domState.AssocVisible && len(domState.AssocText) > 0 &&
			settingsSaved && assocPromptedPersisted && regUntouched && shellEv.associationBroadcasts() == 0 && secondHidden && len(survivors) == 0

		rec.OutcomeChecks = append(rec.OutcomeChecks, outcomeCheck{
			Injection:        "S01-first-start-decline",
			ExitCode:         0,
			NamedOutcome:     langMatched && declineOK,
			BoundaryLogFound: settingsSaved && assocPromptedPersisted,
			CanaryHits:       hits,
			CanaryWhere:      where,
			StateConsistent:  regUntouched && tempOK && secondHidden && len(survivors) == 0,
			Detail: fmt.Sprintf("start=%.0f ms, envLang=%q, docLang=%q, assocVisible=%v, saved=%v, persisted=%v, regUntouched=%v, broadcasts=%d, secondHidden=%v, tempOK=%v",
				g.startToUsableMs, envInfo.Lang, domState.DocLang, domState.AssocVisible, settingsSaved, assocPromptedPersisted, regUntouched, shellEv.associationBroadcasts(), secondHidden, tempOK),
		})
	}

	var p1Budgets []budgetVerdict
	if len(startMsAll) > 0 {
		m := summarize("S01.start-to-usable", startMsAll)
		p1Budgets = append(p1Budgets, budgetCheckWithLimit(findBudget("H5"), 3000, fmt.Sprintf("p95 %.0f ms (warm GUI bar <= 3000 ms)", m.P95Ms), m.P95Ms, ctrl, ""))
	}
	if len(keyMsAll) > 0 {
		m := summarize("P3.key-reaction", keyMsAll)
		rec.Measurements = append(rec.Measurements, m)
		p1Budgets = append(p1Budgets, budgetCheckWithLimit(findBudget("H3"), 250, fmt.Sprintf("p95 %.1f ms (idle bar <= 250 ms)", m.P95Ms), m.P95Ms, ctrl, ""))
	} else {
		p1Budgets = append(p1Budgets, budgetVerdict{ID: "H3", Verdict: "advisory", Observed: "P3 key probe not executed (requires -allow-key-inject + foreground HWND)", Limit: findBudget("H3").limit})
	}
	rec.Cells = append(rec.Cells, cellResult{Scene: "S01", Property: propResponsiveness, State: "open", Budgets: p1Budgets, Evidence: "GUI launch + P3 key reaction"})
	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S01",
		Property: propWrappedErrors,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H8", Verdict: "advisory", Observed: "first-start decline path and OS language check recorded", Limit: findBudget("H8").limit}},
		Evidence: fmt.Sprintf("%d outcome checks", len(rec.OutcomeChecks)),
	})

	var p3Budgets []budgetVerdict
	for _, spec := range []struct {
		probe  string
		budget string
	}{
		{"P6.clipboard-read", "H9"},
		{"P6.focus-observer", "H9"},
		{"P6.fsync-writer", "H10"},
		{"P6.http-fetch", "H10"},
		{"P6.message-latency", "H10"},
		{"P6.shell-notify", "H11"},
	} {
		if vs := citizenMs[spec.probe]; len(vs) > 0 {
			m := summarize(spec.probe, vs)
			rec.Measurements = append(rec.Measurements, m)
			p3Budgets = append(p3Budgets, budgetCheck(findBudget(spec.budget), fmt.Sprintf("p95 %.2f ms", m.P95Ms), m.P95Ms, ctrl, spec.probe))
		}
	}
	p3Budgets = append(p3Budgets, budgetVerdict{
		ID:       "H11",
		Verdict:  passFail(broadcastsTotal == 0),
		Observed: fmt.Sprintf("%d association broadcast(s) on decline", broadcastsTotal),
		Limit:    findBudget("H11").limit,
	})
	h12 := h12FocusVerdictMulti(focusEvents, ownHWNDs, focusObserved, "one-time integration question declined")
	if h12.Verdict == "pass" && !promptClosedAll {
		h12.Verdict = "fail"
	}
	h12.Observed += fmt.Sprintf("; question closed on decline: %v", promptClosedAll)
	p3Budgets = append(p3Budgets, h12)
	rec.Cells = append(rec.Cells, cellResult{Scene: "S01", Property: propNoSystemBlocking, State: "open", Budgets: p3Budgets, Evidence: "P6 probes + shell-notify + focus observer on decline"})

	h13Verdict := passFail(regUntouchedAll && tempAllZero)
	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S01",
		Property: propLeaks,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H13", Verdict: h13Verdict, Observed: fmt.Sprintf("registry_untouched=%v temp_zero=%v", regUntouchedAll, tempAllZero), Limit: findBudget("H13").limit}},
		Evidence: "HKCU pre/post snapshot + redirected temp walk",
	})
	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S01",
		Property: propUnderstand,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H14", Verdict: "advisory", Observed: "OS language applied to chrome, one-time integration question shown once and persisted", Limit: findBudget("H14").limit}},
		Evidence: "DOM lang + assocPrompt persistence across relaunch",
	})

	if _, err := saveRecord(env.runDir(rec.RunID), rec); err != nil {
		return rec, err
	}
	return rec, nil
}
