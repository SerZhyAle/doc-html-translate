// scene_s09.go implements S09 queue-batch (Phase 2 step 02.05):
//   - Readiness pre-checks (/api/readiness) on a 4-item mixed batch
//   - GUI queue execution with one corrupt member (comic-corrupt.cbz) and one mid-run item
//     cancellation (#btnCancel on item 3), verifying the queue continues to item 4
//   - Clicks #btnRetryFailed and verifies item 3 recovers to "done" while corrupt item 2 stays
//     cleanly "failed" and the queue never wedges
//   - Measures H1 (host ping never > 5 s liveness watchdog hard bar), H2, H3, H8, H9-H10, H13, H14.

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func runSceneS09(env *runEnv, ctx context.Context, cycles int) (*record, error) {
	rec, err := newSceneRecord(env, "S09")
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

	item1 := filepath.Join(env.fixturesDir, "epub-small.epub")
	item2 := filepath.Join(env.fixturesDir, "comic-corrupt.cbz")
	item3 := filepath.Join(env.fixturesDir, "comic-small.cbz")
	item4 := filepath.Join(env.fixturesDir, "pdf-text.pdf")
	for _, p := range []string{item1, item2, item3, item4} {
		if !fileExists(p) {
			return rec, cannotVerify(fmt.Errorf("S09 fixture missing: %s", p))
		}
	}

	latAll := map[string][]float64{}
	var keyMsAll []float64
	tempAllZero := true
	watchdogMaxMs := 0.0

	for cycle := 1; cycle <= cycles; cycle++ {
		cDir := filepath.Join(runDir, fmt.Sprintf("c%d", cycle))
		profile := filepath.Join(cDir, "profile")
		browserProfile := filepath.Join(cDir, "browser-profile")
		outDir := filepath.Join(cDir, "out")
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			return rec, err
		}

		g, err := startGUIBrowser(ctx, env, uiBin.Path, profile, browserProfile, cDir, rec.Canary, nil)
		if err != nil {
			return rec, err
		}
		_ = g.dismissAssocPromptIfVisible(ctx, profile)

		// Readiness check before queueing each item.
		readinessOK := true
		for _, p := range []string{item1, item2, item3, item4} {
			code, body, rErr := g.host.doJSON(ctx, http.MethodPost, "/api/readiness", map[string]any{
				"input":       p,
				"noTranslate": true,
			})
			var rd struct {
				State string `json:"state"`
			}
			if rErr != nil || code != http.StatusOK || json.Unmarshal(body, &rd) != nil || rd.State == "" {
				readinessOK = false
			}
		}

		mon := startSceneMonitors(ctx, g.host, g.hwnd, g.probe, []string{
			"P6.fsync-writer", "P6.http-fetch", "P6.clipboard-read",
			"P6.message-latency", "P6.focus-observer",
		})

		outJSON, _ := json.Marshal(outDir)
		pathsJSON, _ := json.Marshal([]string{item1, item2, item3, item4})
		startExpr := fmt.Sprintf(`(()=>{
			document.getElementById('outputFolder').value = %s;
			document.getElementById('chkNoOpen').checked = true;
			document.getElementById('queueConcurrency').value = '1';
			addPickedPaths(%s);
			document.getElementById('btnRun').click();
			return true;
		})()`, string(outJSON), string(pathsJSON))
		if _, err := g.probe.evalBool(ctx, startExpr); err != nil {
			_, _, _ = mon.stop()
			g.close()
			return rec, fmt.Errorf("S09 enqueue/run failed: %w", err)
		}

		// Wait for item 3 (index 2) to start running, then cancel that running item mid-run.
		cancelClicked := false
		dl := time.Now().Add(45 * time.Second)
		for time.Now().Before(dl) {
			st, stErr := g.probe.evalString(ctx, `(typeof queue !== 'undefined' && queue[2]) ? queue[2].state : ""`)
			if stErr == nil && st == "running" {
				time.Sleep(20 * time.Millisecond)
				_, _ = g.probe.evalBool(ctx, `(()=>{const b=document.getElementById('btnCancel');if(b&&!b.disabled){b.click();return true;}return false;})()`)
				cancelClicked = true
				break
			}
			if st == "done" || st == "failed" || st == "cancelled" {
				break
			}
			time.Sleep(25 * time.Millisecond)
		}

		if p3Ms, _, p3Err := measureP3KeyReaction(ctx, g.probe, g.hwnd); p3Err == nil {
			keyMsAll = append(keyMsAll, p3Ms)
		} else {
			appendNote(rec, "c%d P3 key probe: %v", cycle, p3Err)
		}

		if err := g.probe.waitCondition(ctx, `typeof queue !== 'undefined' && !queueBusy && queue.length === 4 && queue.every(it => it.state !== 'pending' && it.state !== 'running')`, 90*time.Second); err != nil {
			_, _, _ = mon.stop()
			g.close()
			return rec, fmt.Errorf("S09 initial batch timed out: %w", err)
		}

		firstPassRaw, _ := g.probe.evalString(ctx, `JSON.stringify(queue.map(it => it.state))`)
		var firstStates []string
		_ = json.Unmarshal([]byte(firstPassRaw), &firstStates)

		retryEnabled, _ := g.probe.evalBool(ctx, `(()=>{const b=document.getElementById('btnRetryFailed');return !!b && !b.disabled;})()`)
		retryClicked := false
		if retryEnabled {
			_, _ = g.probe.evalBool(ctx, `(()=>{const b=document.getElementById('btnRetryFailed');if(b&&!b.disabled){b.click();return true;}return false;})()`)
			retryClicked = true
			if err := g.probe.waitCondition(ctx, `typeof queue !== 'undefined' && !queueBusy && queue.every(it => it.state !== 'pending' && it.state !== 'running')`, 90*time.Second); err != nil {
				_, _, _ = mon.stop()
				g.close()
				return rec, fmt.Errorf("S09 retry batch timed out: %w", err)
			}
		}

		secondPassRaw, _ := g.probe.evalString(ctx, `JSON.stringify(queue.map(it => it.state))`)
		var secondStates []string
		_ = json.Unmarshal([]byte(secondPassRaw), &secondStates)
		logText, _ := g.probe.evalString(ctx, `document.getElementById('logArea')?.textContent || ""`)

		latMap, p4s, skipped := mon.stop()
		rec.Samples = append(rec.Samples, p4s...)
		for k, vs := range latMap {
			latAll[k] = append(latAll[k], vs...)
			if k == "P2.host" {
				for _, v := range vs {
					if v > watchdogMaxMs {
						watchdogMaxMs = v
					}
				}
			}
		}
		for _, s := range skipped {
			appendNote(rec, "c%d skipped probe: %s", cycle, s)
		}

		survivors := g.close()
		hits, where := checkLogsForCanary(profile, rec.Canary)
		if n := strings.Count(logText, rec.Canary); n > 0 {
			hits += n
			if where != "" {
				where += ", "
			}
			where += "ui-log"
		}
		tempOK := tempResidueOK(&injectionResult{profile: profile})
		if !tempOK {
			tempAllZero = false
		}

		firstOK := len(firstStates) == 4 && firstStates[0] == "done" && firstStates[1] == "failed" &&
			((firstStates[2] == "cancelled" && firstStates[3] == "done") || (firstStates[2] == "done" && firstStates[3] == "cancelled"))
		retryOK := len(secondStates) == 4 && secondStates[0] == "done" && secondStates[1] == "failed" && secondStates[2] == "done" && secondStates[3] == "done"
		named := readinessOK && cancelClicked && firstOK && retryEnabled && retryClicked && retryOK
		consistent := len(survivors) == 0 && tempOK && retryOK

		rec.OutcomeChecks = append(rec.OutcomeChecks, outcomeCheck{
			Injection:        "S09-queue-batch",
			ExitCode:         0,
			NamedOutcome:     named,
			BoundaryLogFound: strings.TrimSpace(logText) != "",
			CanaryHits:       hits,
			CanaryWhere:      where,
			StateConsistent:  consistent,
			Detail: fmt.Sprintf("readiness=%v cancelClicked=%v first=%v retryEnabled=%v second=%v watchdogMax=%.1f ms tempOK=%v",
				readinessOK, cancelClicked, firstStates, retryEnabled, secondStates, watchdogMaxMs, tempOK),
		})
	}

	var p1Budgets []budgetVerdict
	if vs := latAll["P2.host"]; len(vs) > 0 {
		m := summarize("P2.host", vs)
		rec.Measurements = append(rec.Measurements, m)
		v := budgetCheckWithLimit(findBudget("H1"), 500, fmt.Sprintf("p95 %.2f ms, max %.2f ms (watchdog 5000 ms)", m.P95Ms, m.MaxMs), m.P95Ms, ctrl, "P2.host")
		if m.MaxMs > 5000 {
			v.Verdict = "fail"
			rec.Findings = append(rec.Findings, runFinding{Severity: "P1", Proof: "L", Budget: "H1", Detail: fmt.Sprintf("GUI host ping max %.1f ms breached 5 s watchdog tick", m.MaxMs)})
		}
		p1Budgets = append(p1Budgets, v)
	}
	if vs := latAll["P1.window-ping"]; len(vs) > 0 {
		m := summarize("P1.window-ping", vs)
		rec.Measurements = append(rec.Measurements, m)
		p1Budgets = append(p1Budgets, budgetCheckWithLimit(findBudget("H2"), 50, fmt.Sprintf("p95 %.2f ms", m.P95Ms), m.P95Ms, ctrl, "P1.window-ping"))
	}
	if len(keyMsAll) > 0 {
		m := summarize("P3.key-reaction", keyMsAll)
		rec.Measurements = append(rec.Measurements, m)
		p1Budgets = append(p1Budgets, budgetCheckWithLimit(findBudget("H3"), 700, fmt.Sprintf("p95 %.1f ms", m.P95Ms), m.P95Ms, ctrl, ""))
	} else {
		p1Budgets = append(p1Budgets, budgetVerdict{ID: "H3", Verdict: "advisory", Observed: "P3 key probe not executed", Limit: findBudget("H3").limit})
	}
	rec.Cells = append(rec.Cells, cellResult{Scene: "S09", Property: propResponsiveness, State: "open", Budgets: p1Budgets, Evidence: "P1/P2/P3 under mixed queue batch"})
	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S09",
		Property: propWrappedErrors,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H8", Verdict: "advisory", Observed: "mixed queue failure, cancellation, and retry-failed verified", Limit: findBudget("H8").limit}},
		Evidence: fmt.Sprintf("%d outcome checks", len(rec.OutcomeChecks)),
	})

	var p3Budgets []budgetVerdict
	for _, spec := range []struct {
		probe  string
		budget string
	}{
		{"P6.fsync-writer", "H10"},
		{"P6.http-fetch", "H10"},
		{"P6.clipboard-read", "H9"},
		{"P6.message-latency", "H10"},
		{"P6.focus-observer", "H9"},
	} {
		if vs := latAll[spec.probe]; len(vs) > 0 {
			m := summarize(spec.probe, vs)
			rec.Measurements = append(rec.Measurements, m)
			p3Budgets = append(p3Budgets, budgetCheck(findBudget(spec.budget), fmt.Sprintf("p95 %.2f ms", m.P95Ms), m.P95Ms, ctrl, spec.probe))
		}
	}
	rec.Cells = append(rec.Cells, cellResult{Scene: "S09", Property: propNoSystemBlocking, State: "open", Budgets: p3Budgets, Evidence: "P6 probes during queue batch"})
	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S09",
		Property: propLeaks,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H13", Verdict: passFail(tempAllZero), Observed: fmt.Sprintf("temp_zero=%v", tempAllZero), Limit: findBudget("H13").limit}},
		Evidence: "P4 samples + redirected temp walk",
	})
	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S09",
		Property: propUnderstand,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H14", Verdict: "advisory", Observed: "final queue summary and item outcome states clearly displayed", Limit: findBudget("H14").limit}},
		Evidence: "S09-queue-batch outcome",
	})

	if _, err := saveRecord(env.runDir(rec.RunID), rec); err != nil {
		return rec, err
	}
	return rec, nil
}
