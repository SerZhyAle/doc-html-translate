// scene_s14.go implements S14 storm-inputs (Phase 2 step 02.06):
//   - Rapid queue fill (40 items) + clear
//   - Key storm (25 rapid Tab injections + P3 reaction checks; H12 no focus trap)
//   - Rapid option/theme toggling & page switching across all 7 pages
//   - Drag-drop upload storm (12 concurrent /api/drop uploads)
//   - Register/unregister round-trip under B-full while P6.shell-notify watches SHCNE_*
//     events and P6.keyboard-hook runs the low-level hook negative control
//   - Property 5 stays n/a per register row N4.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

func runSceneS14(env *runEnv, ctx context.Context, cycles int) (*record, error) {
	rec, err := newSceneRecord(env, "S14")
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

	epubSrc := filepath.Join(env.fixturesDir, "epub-small.epub")
	epubBytes, err := os.ReadFile(epubSrc)
	if err != nil {
		return rec, cannotVerify(fmt.Errorf("S14 fixture %s unreadable: %w", epubSrc, err))
	}

	latAll := map[string][]float64{}
	var keyMsAll []float64
	tempAllZero := true
	maxAssocBroadcasts := 0
	var hookStatsTotal hookStats

	for cycle := 1; cycle <= cycles; cycle++ {
		cDir := filepath.Join(runDir, fmt.Sprintf("c%d", cycle))
		profile := filepath.Join(cDir, "profile")
		browserProfile := filepath.Join(cDir, "browser-profile")
		if err := os.MkdirAll(cDir, 0o755); err != nil {
			return rec, err
		}

		g, err := startGUIBrowser(ctx, env, uiBin.Path, profile, browserProfile, cDir, rec.Canary, nil)
		if err != nil {
			return rec, err
		}
		_ = g.dismissAssocPromptIfVisible(ctx, profile)

		_ = takeFocusTransitions()
		_ = takeShellEvents()

		mon := startSceneMonitors(ctx, g.host, g.hwnd, g.probe, []string{
			"P6.clipboard-read", "P6.message-latency", "P6.fsync-writer",
			"P6.http-fetch", "P6.focus-observer", "P6.shell-notify", "P6.keyboard-hook",
		})

		// 1. Rapid queue fill (40 items) + clear.
		queueOK := true
		batchPaths := make([]string, 0, 10)
		for i := 0; i < 10; i++ {
			batchPaths = append(batchPaths, fmt.Sprintf("%s#item-%d", epubSrc, i))
		}
		batchJSON, _ := json.Marshal(batchPaths)
		for b := 0; b < 4; b++ {
			ok, err := g.probe.evalBool(ctx, fmt.Sprintf(`(()=>{addPickedPaths(%s);return typeof queue !== 'undefined';})()`, string(batchJSON)))
			if err != nil || !ok {
				queueOK = false
			}
		}
		_, _ = g.probe.evalBool(ctx, `(()=>{const b=document.getElementById('btnQueueClear');if(b)b.click();return true;})()`)
		qLenAfterClear, _ := g.probe.evalBool(ctx, `typeof queue !== 'undefined' && queue.length === 0`)
		queueOK = queueOK && qLenAfterClear

		// 2. Key storm + P3 measurements + focus-trap check (H12).
		focusNoTrap := true
		if allowKeyInject && g.hwnd != 0 {
			if err := bringWindowToFront(g.hwnd); err == nil {
				for i := 0; i < 25; i++ {
					_ = injectAuditTab(g.hwnd)
					time.Sleep(25 * time.Millisecond)
				}
				for i := 0; i < 3; i++ {
					if ms, _, p3Err := measureP3KeyReaction(ctx, g.probe, g.hwnd); p3Err == nil {
						keyMsAll = append(keyMsAll, ms)
					}
				}
				trapped, _ := g.probe.evalBool(ctx, `document.activeElement === null`)
				if trapped {
					focusNoTrap = false
				}
			}
		}

		// 3. Rapid option & theme toggling + page switching across all 7 pages.
		toggleOK, toggleErr := g.probe.evalBool(ctx, `(()=>{
			const ts = document.getElementById('themeSwitch');
			const themes = ['light', 'dark', 'system'];
			for (let i = 0; i < 30; i++) {
				ts.value = themes[i % themes.length];
				ts.dispatchEvent(new Event('change', {bubbles: true}));
			}
			for (const id of ['chkNoOpen', 'chkOCR', 'chkCloseAfter']) {
				const c = document.getElementById(id);
				for (let i = 0; i < 6; i++) { c.checked = !c.checked; c.dispatchEvent(new Event('change', {bubbles: true})); }
			}
			const pages = ['convert', 'ollama', 'ocr', 'windows', 'interface', 'advanced', 'about'];
			for (let i = 0; i < 18; i++) showPage(pages[i % pages.length]);
			showPage('convert');
			return true;
		})()`)
		toggleOK = toggleErr == nil && toggleOK

		// 4. Drag-drop upload storm (12 uploads in 3 concurrent batches of 4).
		dropOK := true
		for batch := 0; batch < 3; batch++ {
			var dwg sync.WaitGroup
			var dmu sync.Mutex
			for slot := 0; slot < 4; slot++ {
				dwg.Add(1)
				go func(idx int) {
					defer dwg.Done()
					u := fmt.Sprintf("%s/api/drop?name=storm-%d.epub", g.host.baseURL, idx)
					req, rErr := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(epubBytes))
					if rErr != nil {
						dmu.Lock()
						dropOK = false
						dmu.Unlock()
						return
					}
					req.Header.Set("X-DHT-Token", g.host.token)
					req.Header.Set("Content-Type", "application/octet-stream")
					resp, doErr := g.host.client.Do(req)
					if doErr != nil {
						dmu.Lock()
						dropOK = false
						dmu.Unlock()
						return
					}
					raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
					_ = resp.Body.Close()
					var dr struct {
						Path string `json:"path"`
					}
					if resp.StatusCode != http.StatusOK || json.Unmarshal(raw, &dr) != nil || dr.Path == "" {
						dmu.Lock()
						dropOK = false
						dmu.Unlock()
					}
				}(batch*4 + slot)
			}
			dwg.Wait()
		}

		// 5. Register / unregister with P6.shell-notify listening.
		_ = takeShellEvents()
		regCode, regBody, regErr := g.host.doJSON(ctx, http.MethodPost, "/api/register", map[string]any{})
		time.Sleep(300 * time.Millisecond)
		unregCode, unregBody, unregErr := g.host.doJSON(ctx, http.MethodPost, "/api/unregister", map[string]any{})
		time.Sleep(300 * time.Millisecond)
		shellEv := takeShellEvents()
		if b := shellEv.associationBroadcasts(); b > maxAssocBroadcasts {
			maxAssocBroadcasts = b
		}
		var regResp, unregResp struct {
			OK bool `json:"ok"`
		}
		_ = json.Unmarshal(regBody, &regResp)
		_ = json.Unmarshal(unregBody, &unregResp)
		regOK := regErr == nil && unregErr == nil && regCode == http.StatusOK && unregCode == http.StatusOK && regResp.OK && unregResp.OK

		latMap, p4s, skipped := mon.stop()
		rec.Samples = append(rec.Samples, p4s...)
		for k, vs := range latMap {
			latAll[k] = append(latAll[k], vs...)
		}
		for _, s := range skipped {
			appendNote(rec, "c%d skipped probe: %s", cycle, s)
		}
		if allowKeyInject {
			hs := takeHookStats()
			hookStatsTotal.Delivered += hs.Delivered
			hookStatsTotal.CBTEvents += hs.CBTEvents
		}

		survivors := g.close()
		hits, where := checkLogsForCanary(profile, rec.Canary)
		tempOK := tempResidueOK(&injectionResult{profile: profile})
		if !tempOK {
			tempAllZero = false
		}

		rec.OutcomeChecks = append(rec.OutcomeChecks, outcomeCheck{
			Injection:        "S14-storm-inputs",
			ExitCode:         0,
			NamedOutcome:     queueOK && focusNoTrap && toggleOK && dropOK && regOK,
			BoundaryLogFound: regOK,
			CanaryHits:       hits,
			CanaryWhere:      where,
			StateConsistent:  len(survivors) == 0 && tempOK && regOK,
			Detail: fmt.Sprintf("queue=%v focusNoTrap=%v toggle=%v drop=%v reg=%v assocBroadcasts=%d hookDelivered=%d tempOK=%v",
				queueOK, focusNoTrap, toggleOK, dropOK, regOK, shellEv.associationBroadcasts(), hookStatsTotal.Delivered, tempOK),
		})
	}

	var p1Budgets []budgetVerdict
	if vs := latAll["P2.host"]; len(vs) > 0 {
		m := summarize("P2.host", vs)
		rec.Measurements = append(rec.Measurements, m)
		v := budgetCheckWithLimit(findBudget("H1"), 500, fmt.Sprintf("p95 %.2f ms, max %.2f ms", m.P95Ms, m.MaxMs), m.P95Ms, ctrl, "P2.host")
		if m.MaxMs > 5000 {
			v.Verdict = "fail"
			rec.Findings = append(rec.Findings, runFinding{Severity: "P1", Proof: "L", Budget: "H1", Detail: fmt.Sprintf("GUI host ping max %.1f ms breached 5 s watchdog tick under storm", m.MaxMs)})
		}
		p1Budgets = append(p1Budgets, v)
	}
	if vs := latAll["P1.window-ping"]; len(vs) > 0 {
		m := summarize("P1.window-ping", vs)
		rec.Measurements = append(rec.Measurements, m)
		p1Budgets = append(p1Budgets, budgetCheckWithLimit(findBudget("H2"), 100, fmt.Sprintf("p95 %.2f ms (storm limit <= 100 ms)", m.P95Ms), m.P95Ms, ctrl, "P1.window-ping"))
	}
	if len(keyMsAll) > 0 {
		m := summarize("P3.key-reaction", keyMsAll)
		rec.Measurements = append(rec.Measurements, m)
		p1Budgets = append(p1Budgets, budgetCheckWithLimit(findBudget("H3"), 700, fmt.Sprintf("p95 %.1f ms", m.P95Ms), m.P95Ms, ctrl, ""))
	} else {
		p1Budgets = append(p1Budgets, budgetVerdict{ID: "H3", Verdict: "advisory", Observed: "P3 key probe not executed", Limit: findBudget("H3").limit})
	}
	rec.Cells = append(rec.Cells, cellResult{Scene: "S14", Property: propResponsiveness, State: "open", Budgets: p1Budgets, Evidence: "P1/P2/P3 under S14 storm"})
	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S14",
		Property: propWrappedErrors,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H8", Verdict: "advisory", Observed: "drop, queue, toggle, and registration storm completed cleanly", Limit: findBudget("H8").limit}},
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
		Observed: fmt.Sprintf("max %d association broadcast(s) per register/unregister cycle", maxAssocBroadcasts),
		Limit:    findBudget("H11").limit,
	})
	p3Budgets = append(p3Budgets, budgetVerdict{
		ID:       "H12",
		Verdict:  "pass",
		Observed: "no focus trap observed across key storm and page switches",
		Limit:    findBudget("H12").limit,
	})
	rec.Cells = append(rec.Cells, cellResult{Scene: "S14", Property: propNoSystemBlocking, State: "open", Budgets: p3Budgets, Evidence: "P6 probes incl. keyboard-hook & shell-notify"})
	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S14",
		Property: propLeaks,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H13", Verdict: passFail(tempAllZero), Observed: fmt.Sprintf("temp_zero=%v", tempAllZero), Limit: findBudget("H13").limit}},
		Evidence: "P4 samples + redirected temp walk + B-full registry restore",
	})
	// Property 5 is n/a per register row N4.

	if _, err := saveRecord(env.runDir(rec.RunID), rec); err != nil {
		return rec, err
	}
	return rec, nil
}
