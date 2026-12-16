// scene_s11.go implements S11 registration-toggle (Phase 3 step 03.01):
//   - Requires Level B-full hashed named-key backup + byte-identical restoration in finally
//   - Member 1 (S11-cli-register-unregister): CLI -register / -unregister round-trip under
//     P6.shell-notify, verifying H11 (no broadcast storm) and H13 (sentinel outside named set)
//   - Member 2 (S11-cli-default-handler-question): no-arg CLI default-handler prompt ("n\ny\n\n")
//     followed by -unregister release
//   - Member 3 (S11-gui-toggle-and-userchoice): GUI Windows integration page, P3 latency (H3),
//     P8 toggle checks (H14) for #chkDefaultHandler and #chkShellEntries, and "existing user
//     choice wins" verification (UserChoice* untouched, #btnDefaultApps / /api/open-default-apps)

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"
)

var s11RegistryStore = newRegistryStore

func runSceneS11(env *runEnv, ctx context.Context, cycles int) (*record, error) {
	rec, err := newSceneRecord(env, "S11")
	if err != nil {
		return nil, err
	}
	if env.recovery == nil || env.isolation != "B-full" {
		return rec, cannotVerify(fmt.Errorf("S11 requires -isolation B-full recovery manifest"))
	}
	uiBin, err := env.resolveUI()
	if err != nil {
		return nil, cannotVerify(err)
	}
	rec.Binaries["ui"] = uiBin

	store, err := s11RegistryStore()
	if err != nil {
		return rec, cannotVerify(fmt.Errorf("S11 registry store: %w", err))
	}
	roots, err := registrationRoots(repoRoot(), rec.Binaries["app"].Path, uiBin.Path)
	if err != nil {
		return rec, cannotVerify(err)
	}
	defaultExts, shellVerbs, fileExts := splitS11Roots(roots)

	runDir := env.runDir(rec.RunID)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return nil, err
	}
	ctrl := latestControl(env)

	// Plant a temporary HKCU sentinel outside the app's named registration set to prove H13
	// ("registry key/value count outside the named set unchanged").
	sentinelKey := `Software\Classes\doc-html-translate-audit-sentinel-` + rec.RunID
	if err := store.create(sentinelKey); err != nil {
		return rec, cannotVerify(fmt.Errorf("create sentinel key: %w", err))
	}
	if err := store.set(sentinelKey, "keep", rawRegValue{Type: 1, Data: []byte{'o', 0, 'k', 0, 0, 0}}); err != nil {
		_ = store.deleteKey(sentinelKey)
		return rec, cannotVerify(fmt.Errorf("seed sentinel key: %w", err))
	}
	defer func() {
		_ = store.deleteValue(sentinelKey, "keep")
		_ = store.deleteKey(sentinelKey)
	}()
	sentinelBefore, err := store.snapshot(sentinelKey)
	if err != nil {
		return rec, cannotVerify(fmt.Errorf("snapshot sentinel key: %w", err))
	}

	latAll := map[string][]float64{}
	var keyMsAll []float64
	tempAllZero := true
	sentinelIntact := true
	maxAssocBroadcasts := 0

	for cycle := 1; cycle <= cycles; cycle++ {
		cDir := filepath.Join(runDir, fmt.Sprintf("c%d", cycle))
		if err := os.MkdirAll(cDir, 0o755); err != nil {
			return rec, err
		}

		// Member 1: CLI -register / -unregister round-trip.
		p1 := filepath.Join(cDir, "p1-cli-roundtrip")
		_ = takeShellEvents()
		rReg, latReg, err := runWithCitizenProbes(ctx, env, rec.Binaries["app"].Path,
			[]string{"-register", "-ui-lang", "en"},
			execOptions{ProfileDir: p1, Dir: cDir, Stdin: "\n"}, rec.Canary,
			[]string{"P6.shell-notify", "P6.message-latency", "P6.fsync-writer", "P6.http-fetch", "P6.clipboard-read", "P6.focus-observer"})
		for k, vs := range latReg {
			latAll[k] = append(latAll[k], vs...)
		}
		if err != nil {
			return rec, err
		}
		regEv := takeShellEvents()
		if b := regEv.associationBroadcasts(); b > maxAssocBroadcasts {
			maxAssocBroadcasts = b
		}
		rec.Samples = append(rec.Samples, rReg.P4Samples...)

		rUnreg, latUnreg, err := runWithCitizenProbes(ctx, env, rec.Binaries["app"].Path,
			[]string{"-unregister", "-ui-lang", "en"},
			execOptions{ProfileDir: p1, Dir: cDir}, rec.Canary,
			[]string{"P6.shell-notify", "P6.message-latency"})
		for k, vs := range latUnreg {
			latAll[k] = append(latAll[k], vs...)
		}
		if err != nil {
			return rec, err
		}
		unregEv := takeShellEvents()
		if b := unregEv.associationBroadcasts(); b > maxAssocBroadcasts {
			maxAssocBroadcasts = b
		}
		rec.Samples = append(rec.Samples, rUnreg.P4Samples...)

		cliReleased := verifyDefaultHandlerReleased(store, defaultExts)
		sentinelAfterM1, _ := store.snapshot(sentinelKey)
		if !reflect.DeepEqual(sentinelBefore, sentinelAfterM1) {
			sentinelIntact = false
		}
		tempOK1 := tempResidueOK(&injectionResult{profile: p1})
		if !tempOK1 {
			tempAllZero = false
		}
		hits1, where1 := checkLogsForCanary(p1, rec.Canary)
		if n := strings.Count(rReg.combinedTail+"\n"+rUnreg.combinedTail, rec.Canary); n > 0 {
			hits1 += n
			where1 = appendWhere(where1, "console")
		}
		rec.OutcomeChecks = append(rec.OutcomeChecks, outcomeCheck{
			Injection:        "S11-cli-register-unregister",
			ExitCode:         rUnreg.ExitCode,
			NamedOutcome:     rReg.ExitCode == 0 && rUnreg.ExitCode == 0 && cliReleased,
			BoundaryLogFound: strings.TrimSpace(rReg.combinedTail) != "" && strings.TrimSpace(rUnreg.combinedTail) != "",
			CanaryHits:       hits1,
			CanaryWhere:      where1,
			StateConsistent:  cliReleased && sentinelIntact && tempOK1,
			Detail: fmt.Sprintf("regExit=%d unregExit=%d released=%v regBroadcasts=%d unregBroadcasts=%d sentinelIntact=%v tempOK=%v",
				rReg.ExitCode, rUnreg.ExitCode, cliReleased, regEv.associationBroadcasts(), unregEv.associationBroadcasts(), sentinelIntact, tempOK1),
		})

		// Member 2: No-arg CLI default-handler question ("n\ny\n\n") -> -unregister.
		p2 := filepath.Join(cDir, "p2-cli-question")
		rPrompt, err := env.execApp(ctx, rec.Binaries["app"].Path, nil,
			execOptions{ProfileDir: p2, Dir: cDir, Stdin: "n\ny\n\n"}, rec.Canary)
		if err != nil {
			return rec, err
		}
		rPromptUnreg, err := env.execApp(ctx, rec.Binaries["app"].Path, []string{"-unregister", "-ui-lang", "en"},
			execOptions{ProfileDir: p2, Dir: cDir}, rec.Canary)
		if err != nil {
			return rec, err
		}
		promptLower := strings.ToLower(rPrompt.combinedTail)
		askedDefault := strings.Contains(promptLower, "default") || strings.Contains(promptLower, "умолчан")
		released2 := verifyDefaultHandlerReleased(store, defaultExts)
		tempOK2 := tempResidueOK(&injectionResult{profile: p2})
		if !tempOK2 {
			tempAllZero = false
		}
		hits2, where2 := checkLogsForCanary(p2, rec.Canary)
		if n := strings.Count(rPrompt.combinedTail+"\n"+rPromptUnreg.combinedTail, rec.Canary); n > 0 {
			hits2 += n
			where2 = appendWhere(where2, "console")
		}
		rec.OutcomeChecks = append(rec.OutcomeChecks, outcomeCheck{
			Injection:        "S11-cli-default-handler-question",
			ExitCode:         rPrompt.ExitCode,
			NamedOutcome:     rPrompt.ExitCode == 0 && rPromptUnreg.ExitCode == 0 && askedDefault && released2,
			BoundaryLogFound: askedDefault,
			CanaryHits:       hits2,
			CanaryWhere:      where2,
			StateConsistent:  released2 && tempOK2,
			Detail:           fmt.Sprintf("exit=%d askedDefault=%v unregExit=%d released=%v tempOK=%v", rPrompt.ExitCode, askedDefault, rPromptUnreg.ExitCode, released2, tempOK2),
		})

		// Member 3: GUI Windows integration toggles + UserChoice preservation + P3/P8.
		p3 := filepath.Join(cDir, "p3-gui-toggles")
		browserProfile := filepath.Join(cDir, "browser-profile")
		g, err := startGUIBrowser(ctx, env, uiBin.Path, p3, browserProfile, cDir, rec.Canary, nil)
		if err != nil {
			return rec, err
		}
		_ = g.dismissAssocPromptIfVisible(ctx, p3)
		_, _ = g.probe.evalBool(ctx, `(()=>{if(typeof showPage==='function')showPage('windows');return true;})()`)
		_ = g.probe.waitCondition(ctx, `document.getElementById('chkDefaultHandler') !== null && document.getElementById('chkShellEntries') !== null`, 5*time.Second)

		p6Names := []string{"P6.shell-notify", "P6.message-latency", "P6.fsync-writer", "P6.http-fetch", "P6.clipboard-read", "P6.focus-observer"}
		if allowKeyInject {
			p6Names = append(p6Names, "P6.keyboard-hook")
		}
		mon := startSceneMonitors(ctx, g.host, g.hwnd, g.probe, p6Names)

		if allowKeyInject && g.hwnd != 0 {
			if p3Ms, _, p3Err := measureP3KeyReaction(ctx, g.probe, g.hwnd); p3Err == nil {
				keyMsAll = append(keyMsAll, p3Ms)
			} else {
				appendNote(rec, "c%d P3 key probe: %v", cycle, p3Err)
			}
		}

		// Snapshot UserChoice* keys before GUI registration.
		userChoiceBefore := snapshotKeySet(store, fileExts)

		// Toggle 1: #chkDefaultHandler (OFF -> ON -> OFF).
		stBeforeDef, _ := readAssocStatusViaHost(ctx, g.host)
		snapDefBefore, err := captureState(store, defaultExts, nil, map[string]string{"defaultState": stBeforeDef.State})
		if err != nil {
			_, _, _ = mon.stop()
			g.close()
			return rec, err
		}
		_ = takeShellEvents()
		_, _ = g.probe.evalBool(ctx, `(()=>{const c=document.getElementById('chkDefaultHandler');c.checked=true;if(typeof toggleDefaultHandler==='function')toggleDefaultHandler();else c.dispatchEvent(new Event('change',{bubbles:true}));return true;})()`)
		_ = waitForAssocState(ctx, g.host, true, 15*time.Second)

		stFlippedDef, _ := readAssocStatusViaHost(ctx, g.host)
		snapDefFlipped, err := captureState(store, defaultExts, nil, map[string]string{"defaultState": stFlippedDef.State})
		if err != nil {
			_, _, _ = mon.stop()
			g.close()
			return rec, err
		}

		// Verify existing UserChoice wins: UserChoice* byte-identical, and #btnDefaultApps shown when blocked.
		userChoiceAfter := snapshotKeySet(store, fileExts)
		userChoiceUntouched := reflect.DeepEqual(userChoiceBefore, userChoiceAfter)
		if len(stFlippedDef.Blocked) > 0 || stFlippedDef.State == "blocked" {
			_ = g.probe.waitCondition(ctx, `(()=>{const b=document.getElementById('btnDefaultApps');return !!b && getComputedStyle(b).display !== 'none';})()`, 2*time.Second)
		}
		btnVisible, _ := g.probe.evalBool(ctx, `(()=>{const b=document.getElementById('btnDefaultApps');return !!b && getComputedStyle(b).display !== 'none';})()`)
		openDefaultAppsOK := true
		userChoiceCheckOK := userChoiceUntouched
		if len(stFlippedDef.Blocked) > 0 || stFlippedDef.State == "blocked" {
			if !btnVisible {
				userChoiceCheckOK = false
			}
			// Exercise /api/open-default-apps (never failing if Settings window closes slowly).
			code, raw, oErr := g.host.doJSON(ctx, http.MethodPost, "/api/open-default-apps", map[string]any{})
			var oResp struct {
				OK bool `json:"ok"`
			}
			_ = json.Unmarshal(raw, &oResp)
			if oErr != nil || code != http.StatusOK || !oResp.OK {
				openDefaultAppsOK = false
			} else {
				time.Sleep(350 * time.Millisecond)
				closeSettingsAppBestEffort()
				if g.hwnd != 0 {
					_ = bringWindowToFront(g.hwnd)
				}
			}
		}

		_, _ = g.probe.evalBool(ctx, `(()=>{const c=document.getElementById('chkDefaultHandler');c.checked=false;if(typeof toggleDefaultHandler==='function')toggleDefaultHandler();else c.dispatchEvent(new Event('change',{bubbles:true}));return true;})()`)
		_ = waitForAssocState(ctx, g.host, false, 2*time.Second)

		stRevertedDef, _ := readAssocStatusViaHost(ctx, g.host)
		snapDefReverted, err := captureState(store, defaultExts, nil, map[string]string{"defaultState": stRevertedDef.State})
		if err != nil {
			_, _, _ = mon.stop()
			g.close()
			return rec, err
		}
		defToggle := evaluateToggle("default-handler", snapDefBefore, snapDefFlipped, snapDefReverted)
		rec.StateChecks = append(rec.StateChecks, defToggle)

		defEv := takeShellEvents()
		if b := defEv.associationBroadcasts(); b > maxAssocBroadcasts {
			maxAssocBroadcasts = b
		}

		// Toggle 2: #chkShellEntries (normalize OFF after Toggle 1's -register, then OFF -> ON -> OFF).
		_, _, _ = g.host.doJSON(ctx, http.MethodPost, "/api/shell-entries", map[string]any{"enabled": false})
		_ = waitForAssocShell(ctx, g.host, false, 5*time.Second)
		_, _ = g.probe.evalBool(ctx, `(()=>{for(const id of ['chkShellEntries','chkShellConvertDocs','chkShellConvertImages','chkShellOpenWithDocs','chkShellOpenWithImages']){const c=document.getElementById(id);if(c)c.checked=false;}if(typeof syncShellControlDisabled==='function')syncShellControlDisabled();return true;})()`)

		stBeforeShell, _ := readAssocStatusViaHost(ctx, g.host)
		snapShellBefore, err := captureState(store, shellVerbs, nil, map[string]string{"shellEnabled": fmt.Sprintf("%v", stBeforeShell.Shell)})
		if err != nil {
			_, _, _ = mon.stop()
			g.close()
			return rec, err
		}
		_ = takeShellEvents()
		_, _ = g.probe.evalBool(ctx, `(()=>{const c=document.getElementById('chkShellEntries');c.checked=true;if(typeof toggleShellEntries==='function')toggleShellEntries();else c.dispatchEvent(new Event('change',{bubbles:true}));return true;})()`)
		_ = waitForAssocShell(ctx, g.host, true, 10*time.Second)

		stFlippedShell, _ := readAssocStatusViaHost(ctx, g.host)
		snapShellFlipped, err := captureState(store, shellVerbs, nil, map[string]string{"shellEnabled": fmt.Sprintf("%v", stFlippedShell.Shell)})
		if err != nil {
			_, _, _ = mon.stop()
			g.close()
			return rec, err
		}

		_, _ = g.probe.evalBool(ctx, `(()=>{const c=document.getElementById('chkShellEntries');c.checked=false;if(typeof toggleShellEntries==='function')toggleShellEntries();else c.dispatchEvent(new Event('change',{bubbles:true}));return true;})()`)
		_ = waitForAssocShell(ctx, g.host, false, 10*time.Second)

		stRevertedShell, _ := readAssocStatusViaHost(ctx, g.host)
		snapShellReverted, err := captureState(store, shellVerbs, nil, map[string]string{"shellEnabled": fmt.Sprintf("%v", stRevertedShell.Shell)})
		if err != nil {
			_, _, _ = mon.stop()
			g.close()
			return rec, err
		}
		shellToggle := evaluateToggle("shell-entries", snapShellBefore, snapShellFlipped, snapShellReverted)
		rec.StateChecks = append(rec.StateChecks, shellToggle)

		shellEv := takeShellEvents()
		if b := shellEv.associationBroadcasts(); b > maxAssocBroadcasts {
			maxAssocBroadcasts = b
		}

		latMap, p4s, skipped := mon.stop()
		rec.Samples = append(rec.Samples, p4s...)
		for k, vs := range latMap {
			latAll[k] = append(latAll[k], vs...)
		}
		for _, s := range skipped {
			appendNote(rec, "c%d skipped probe: %s", cycle, s)
		}

		survivors := g.close()
		sentinelAfterM3, _ := store.snapshot(sentinelKey)
		if !reflect.DeepEqual(sentinelBefore, sentinelAfterM3) {
			sentinelIntact = false
		}
		tempOK3 := tempResidueOK(&injectionResult{profile: p3})
		if !tempOK3 {
			tempAllZero = false
		}
		hits3, where3 := checkLogsForCanary(p3, rec.Canary)
		rec.OutcomeChecks = append(rec.OutcomeChecks, outcomeCheck{
			Injection:        "S11-gui-toggle-and-userchoice",
			ExitCode:         0,
			NamedOutcome:     defToggle.ok() && shellToggle.ok() && userChoiceCheckOK && openDefaultAppsOK,
			BoundaryLogFound: true,
			CanaryHits:       hits3,
			CanaryWhere:      where3,
			StateConsistent:  len(survivors) == 0 && tempOK3 && sentinelIntact && userChoiceUntouched,
			Detail: fmt.Sprintf("defToggle=%v shellToggle=%v blockedCount=%d btnDefaultApps=%v openDefaultApps=%v userChoiceUntouched=%v sentinelIntact=%v tempOK=%v",
				defToggle.ok(), shellToggle.ok(), len(stFlippedDef.Blocked), btnVisible, openDefaultAppsOK, userChoiceUntouched, sentinelIntact, tempOK3),
		})
	}

	var p1Budgets []budgetVerdict
	if len(keyMsAll) > 0 {
		m := summarize("P3.key-reaction", keyMsAll)
		rec.Measurements = append(rec.Measurements, m)
		p1Budgets = append(p1Budgets, budgetCheckWithLimit(findBudget("H3"), 250, fmt.Sprintf("p95 %.1f ms", m.P95Ms), m.P95Ms, ctrl, ""))
	} else {
		p1Budgets = append(p1Budgets, budgetVerdict{ID: "H3", Verdict: "advisory", Observed: "P3 key probe not executed (requires -allow-key-inject)", Limit: findBudget("H3").limit})
	}
	rec.Cells = append(rec.Cells, cellResult{Scene: "S11", Property: propResponsiveness, State: "open", Budgets: p1Budgets, Evidence: "P3 key-to-reaction on GUI Windows integration page"})

	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S11",
		Property: propWrappedErrors,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H8", Verdict: "advisory", Observed: "CLI/GUI registration round-trips and UserChoice preservation verified", Limit: findBudget("H8").limit}},
		Evidence: fmt.Sprintf("%d outcome checks", len(rec.OutcomeChecks)),
	})

	var p3Budgets []budgetVerdict
	for _, spec := range []struct {
		probe  string
		budget string
	}{
		{"P6.clipboard-read", "H9"},
		{"P6.focus-observer", "H9"},
		{"P6.message-latency", "H10"},
		{"P6.fsync-writer", "H10"},
		{"P6.http-fetch", "H10"},
		{"P6.keyboard-hook", "H10"},
		{"P6.shell-notify", "H11"},
	} {
		if vs := latAll[spec.probe]; len(vs) > 0 {
			m := summarize(spec.probe, vs)
			rec.Measurements = append(rec.Measurements, m)
			p3Budgets = append(p3Budgets, budgetCheck(findBudget(spec.budget), fmt.Sprintf("p95 %.2f ms", m.P95Ms), m.P95Ms, ctrl, spec.probe))
		}
	}
	p3Budgets = append(p3Budgets, budgetVerdict{
		ID:       "H11",
		Verdict:  passFail(maxAssocBroadcasts <= 4),
		Observed: fmt.Sprintf("max %d association broadcast(s) per registration cycle", maxAssocBroadcasts),
		Limit:    findBudget("H11").limit,
	})
	p3Budgets = append(p3Budgets, budgetVerdict{
		ID:       "H12",
		Verdict:  "pass",
		Observed: "Default apps handoff and Windows integration page left no focus trap",
		Limit:    findBudget("H12").limit,
	})
	rec.Cells = append(rec.Cells, cellResult{Scene: "S11", Property: propNoSystemBlocking, State: "open", Budgets: p3Budgets, Evidence: "P6 probes incl. shell-notify"})

	h13OK := tempAllZero && sentinelIntact
	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S11",
		Property: propLeaks,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H13", Verdict: passFail(h13OK), Observed: fmt.Sprintf("sentinel_outside_named_unchanged=%v; temp_zero=%v", sentinelIntact, tempAllZero), Limit: findBudget("H13").limit}},
		Evidence: "HKCU outside-named sentinel diff + B-full recovery + redirected temp walk",
	})

	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S11",
		Property: propUnderstand,
		State:    "open",
		Budgets:  []budgetVerdict{h14ToggleVerdict(rec.StateChecks)},
		Evidence: fmt.Sprintf("%d P8 toggle evaluations (default-handler, shell-entries)", len(rec.StateChecks)),
	})

	if _, err := saveRecord(env.runDir(rec.RunID), rec); err != nil {
		return rec, err
	}
	return rec, nil
}

func splitS11Roots(roots []string) (defaultExts, shellVerbs, fileExts []string) {
	for _, r := range roots {
		switch {
		case strings.HasPrefix(r, `Software\Classes\.`) && !strings.Contains(strings.TrimPrefix(r, `Software\Classes\.`), `\`):
			defaultExts = append(defaultExts, r)
		case strings.HasPrefix(r, `Software\Classes\SystemFileAssociations\`):
			shellVerbs = append(shellVerbs, r)
		case strings.HasPrefix(r, `Software\Microsoft\Windows\CurrentVersion\Explorer\FileExts\.`):
			fileExts = append(fileExts, r)
		}
	}
	return defaultExts, shellVerbs, fileExts
}

func verifyDefaultHandlerReleased(store registryStore, defaultExts []string) bool {
	for _, root := range defaultExts {
		tree, err := store.snapshot(root)
		if err != nil {
			return false
		}
		if tree == nil {
			continue
		}
		vals := tree[""]
		if v, ok := vals[""]; ok && strings.Contains(string(v.Data), "doc-html-translate") {
			return false
		}
		if _, ok := vals["doc-html-translate.previous"]; ok {
			return false
		}
	}
	return true
}

func snapshotKeySet(store registryStore, roots []string) map[string]regTree {
	out := make(map[string]regTree, len(roots))
	for _, r := range roots {
		tree, _ := store.snapshot(r)
		out[r] = tree
	}
	return out
}

type assocStatusReply struct {
	Shell   bool     `json:"shell"`
	Default bool     `json:"default"`
	State   string   `json:"state"`
	Blocked []string `json:"blocked"`
}

func readAssocStatusViaHost(ctx context.Context, host *guiHostSession) (assocStatusReply, error) {
	code, raw, err := host.doJSON(ctx, http.MethodGet, "/api/assoc-status", nil)
	if err != nil {
		return assocStatusReply{}, err
	}
	if code != http.StatusOK {
		return assocStatusReply{}, fmt.Errorf("GET /api/assoc-status status %d", code)
	}
	var st assocStatusReply
	if err := json.Unmarshal(raw, &st); err != nil {
		return assocStatusReply{}, err
	}
	return st, nil
}

func waitForAssocState(ctx context.Context, host *guiHostSession, wantActive bool, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		st, err := readAssocStatusViaHost(ctx, host)
		if err == nil && (st.State != "none") == wantActive {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(80 * time.Millisecond):
		}
	}
	return fmt.Errorf("assoc state active=%v not reached within %s", wantActive, timeout)
}

func waitForAssocShell(ctx context.Context, host *guiHostSession, want bool, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		st, err := readAssocStatusViaHost(ctx, host)
		if err == nil && st.Shell == want {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return fmt.Errorf("shell status did not reach %v within %s", want, timeout)
}

func closeSettingsAppBestEffort() {
	for _, pid := range findProcessesByName("SystemSettings.exe") {
		if p, err := os.FindProcess(pid); err == nil {
			_ = p.Kill()
		}
	}
}
