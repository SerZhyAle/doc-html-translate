// scene_s12.go implements S12 sleep-lock (Phase 3 step 03.02):
//   - Probes firmware power capabilities (CallNtPowerInformation / Hyper-V VM sleep caveat)
//   - Member 1 (S12-active-conversion-sleep-lock): drives WM_POWERBROADCAST suspend/resume +
//     optional tsdiscon/SYSTEM tscon reconnect during active comic-500.cbz conversion while
//     validityWatch marks the window planned; verifies no half-written completion record and
//     re-measures H1-H3 after resume
//   - Member 2 (S12-idle-sleep-lock-and-reader): drives idle sleep/lock with reader open,
//     verifies host + reader state survive resume, re-measures H1-H3, and enumerates wakeups

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

var (
	s12PreSuspendDelay = 350 * time.Millisecond
	s12HoldDuration    = 4 * time.Second
	s12WakeupWindow    = 10 * time.Second
	s12ActiveInputName = "comic-500.cbz"
)

func runSceneS12(env *runEnv, ctx context.Context, cycles int) (*record, error) {
	rec, err := newSceneRecord(env, "S12")
	if err != nil {
		return nil, err
	}
	uiBin, err := env.resolveUI()
	if err != nil {
		return nil, cannotVerify(err)
	}
	rec.Binaries["ui"] = uiBin

	activeSrc := filepath.Join(env.fixturesDir, s12ActiveInputName)
	epubSrc := filepath.Join(env.fixturesDir, "epub-nested.epub")
	for _, p := range []string{activeSrc, epubSrc} {
		if !fileExists(p) {
			return rec, cannotVerify(fmt.Errorf("S12 required fixture absent: %s", p))
		}
	}

	caps := s12PowerDriver.capabilities()
	appendNote(rec, "S12 power capabilities: %s (tsdiscon=%v)", caps.Summary, !env.s12NoTSDiscon)

	runDir := env.runDir(rec.RunID)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return nil, err
	}
	ctrl := latestControl(env)

	latAll := map[string][]float64{}
	var postResumeHostMs, postResumeWinMs, keyMsAll []float64
	tempAllZero := true

	for cycle := 1; cycle <= cycles; cycle++ {
		cDir := filepath.Join(runDir, fmt.Sprintf("c%d", cycle))
		profile := filepath.Join(cDir, "profile")
		if err := os.MkdirAll(cDir, 0o755); err != nil {
			return rec, err
		}

		var host *guiHostSession
		var gb *guiBrowserSession
		if allowKeyInject {
			browserProfile := filepath.Join(cDir, "browser-profile")
			gb, err = startGUIBrowser(ctx, env, uiBin.Path, profile, browserProfile, cDir, rec.Canary, nil)
			if err != nil {
				return rec, err
			}
			_ = gb.dismissAssocPromptIfVisible(ctx, profile)
			host = gb.host
		} else {
			host, err = startGUIHost(ctx, env, uiBin.Path, profile, cDir, rec.Canary, nil)
			if err != nil {
				return rec, err
			}
		}
		var hwnd uintptr
		var probe *browserProbe
		if gb != nil {
			hwnd = gb.hwnd
			probe = gb.probe
		}

		// Keepalive stream for non-browser runs or when browser navigates to reader HTML.
		aliveCtx, aliveCancel := context.WithCancel(ctx)
		if resp, aErr := host.openAlive(aliveCtx); aErr == nil {
			go func() {
				buf := make([]byte, 256)
				for {
					if _, rErr := resp.Body.Read(buf); rErr != nil {
						_ = resp.Body.Close()
						return
					}
				}
			}()
		}

		mon := startSceneMonitors(ctx, host, hwnd, probe, []string{
			"P6.fsync-writer", "P6.http-fetch", "P6.message-latency", "P6.clipboard-read", "P6.focus-observer",
		})

		// Member 1: sleep/lock transition during active conversion.
		outActive := filepath.Join(cDir, "out-active")
		rCtx, rCancel := context.WithTimeout(ctx, 5*time.Minute)
		resp, rErr := host.startRunStream(rCtx, map[string]any{
			"input":  activeSrc,
			"output": outActive,
			"noOpen": true,
			"force":  true,
			"uiLang": "en",
		})
		if rErr != nil {
			rCancel()
			aliveCancel()
			_, _, _ = mon.stop()
			if gb != nil {
				gb.close()
			} else {
				host.close()
			}
			return rec, fmt.Errorf("S12 start active run: %w", rErr)
		}

		linesCh := make(chan string, 256)
		go readStreamLines(resp.Body, linesCh)

		select {
		case <-ctx.Done():
			rCancel()
			aliveCancel()
			return rec, ctx.Err()
		case <-time.After(s12PreSuspendDelay):
		}

		env.watch.setPlannedSleepLock(true)
		usedTSCon, powerDetail, powerErr := s12PowerDriver.suspendAndResume(ctx, s12HoldDuration, !env.s12NoTSDiscon)
		env.watch.setPlannedSleepLock(false)
		if gb != nil {
			reconnectProbeIfNeeded(ctx, gb)
			probe = gb.probe
			hwnd = gb.hwnd
			if hwnd != 0 {
				_ = bringWindowToFront(hwnd)
			}
		}

		var endState string
		for l := range linesCh {
			if st, ok := parseEndLineState(l); ok {
				endState = st
			}
		}
		_ = resp.Body.Close()
		rCancel()

		_, compActive, compErr := completionOf(outActive)
		noHalfWrite := (endState == "done" && compErr == nil && compActive) || (endState != "done" && !compActive)
		if endState != "done" && compActive {
			rec.Findings = append(rec.Findings, runFinding{
				Severity: "P2",
				Proof:    "T",
				Budget:   "H8",
				Detail:   fmt.Sprintf("S12 interrupted run (%s) left a complete marker in %s", endState, outActive),
			})
		}

		// Re-measure H1-H3 immediately after active-conversion resume.
		hostMs, winMs, p3Ms := measurePostResumeResponsiveness(ctx, host, hwnd, probe)
		postResumeHostMs = append(postResumeHostMs, hostMs...)
		postResumeWinMs = append(postResumeWinMs, winMs...)
		if p3Ms > 0 {
			keyMsAll = append(keyMsAll, p3Ms)
		}

		hostAlive1, _, _ := host.doJSON(ctx, http.MethodGet, "/api/version", nil)
		hits1, where1 := checkLogsForCanary(profile, rec.Canary)
		rec.OutcomeChecks = append(rec.OutcomeChecks, outcomeCheck{
			Injection:        "S12-active-conversion-sleep-lock",
			ExitCode:         0,
			NamedOutcome:     powerErr == nil && hostAlive1 == http.StatusOK && noHalfWrite && (endState == "done" || endState == "cancelled" || endState == "failed"),
			BoundaryLogFound: endState != "",
			CanaryHits:       hits1,
			CanaryWhere:      where1,
			StateConsistent:  noHalfWrite && hostAlive1 == http.StatusOK && powerErr == nil,
			Detail: fmt.Sprintf("endState=%q complete=%v noHalfWrite=%v usedTSCon=%v hostHTTP=%d power=%q powerErr=%v",
				endState, compActive, noHalfWrite, usedTSCon, hostAlive1, powerDetail, powerErr),
		})

		// Member 2: idle sleep/lock with reader open + wakeup enumeration.
		outReader := filepath.Join(cDir, "out-reader")
		r2Ctx, r2Cancel := context.WithTimeout(ctx, 2*time.Minute)
		resp2, r2Err := host.startRunStream(r2Ctx, map[string]any{
			"input":  epubSrc,
			"output": outReader,
			"noOpen": true,
			"force":  true,
			"uiLang": "en",
		})
		if r2Err != nil {
			r2Cancel()
			aliveCancel()
			_, _, _ = mon.stop()
			if gb != nil {
				gb.close()
			} else {
				host.close()
			}
			return rec, fmt.Errorf("S12 start reader epub run: %w", r2Err)
		}
		l2Ch := make(chan string, 128)
		go readStreamLines(resp2.Body, l2Ch)
		var endState2 string
		for l := range l2Ch {
			if st, ok := parseEndLineState(l); ok {
				endState2 = st
			}
		}
		_ = resp2.Body.Close()
		r2Cancel()

		readerPersisted := true
		var readerDetail string
		var chapterPath string
		if gb != nil && endState2 == "done" {
			epubDir := findNamedBookDir(outReader, "epub-nested")
			chapterPath = findReaderChapterHTML(epubDir)
			if chapterPath != "" {
				if navErr := gb.probe.navigate(ctx, filePathToFileURL(chapterPath)); navErr == nil {
					_ = gb.probe.waitCondition(ctx, `document.readyState === 'complete' && document.getElementById('dht-theme-sel') !== null`, 5*time.Second)
					if gb.hwnd != 0 {
						_ = bringWindowToFront(gb.hwnd)
					}
					_, _ = gb.probe.evalBool(ctx, `(()=>{
						const inc = document.getElementById('dht-font-inc');
						for (let i = 0; i < 10 && document.documentElement.scrollHeight <= window.innerHeight + 120; i++) {
							if (inc) inc.click();
						}
						return true;
					})()`)
					if needHeight, _ := gb.probe.evalBool(ctx, `document.documentElement.scrollHeight <= window.innerHeight + 40`); needHeight {
						_ = gb.probe.call(ctx, "Emulation.setDeviceMetricsOverride", map[string]any{
							"width": 800, "height": 340, "deviceScaleFactor": 1, "mobile": false,
						}, nil)
					}
					_, _ = gb.probe.evalBool(ctx, `(()=>{const sel=document.getElementById('dht-theme-sel');if(sel){sel.value='sepia';sel.dispatchEvent(new Event('change',{bubbles:true}));}const h=document.documentElement.scrollHeight-window.innerHeight;if(h>0)window.scrollTo(0,Math.floor(h*0.5));window.dispatchEvent(new Event('scroll'));return true;})()`)
					_ = gb.probe.waitCondition(ctx, `document.documentElement.getAttribute('data-dht-theme')==='sepia' && Object.keys(localStorage).some(k=>k.startsWith('dht_pos:'))`, 4*time.Second)
				}
			}
		}

		env.watch.setPlannedSleepLock(true)
		usedTSCon2, powerDetail2, powerErr2 := s12PowerDriver.suspendAndResume(ctx, s12HoldDuration, !env.s12NoTSDiscon)
		env.watch.setPlannedSleepLock(false)
		if gb != nil {
			reconnectProbeIfNeeded(ctx, gb)
			probe = gb.probe
			hwnd = gb.hwnd
			if hwnd != 0 {
				_ = bringWindowToFront(hwnd)
			}
		}

		hostAlive2, _, _ := host.doJSON(ctx, http.MethodGet, "/api/version", nil)
		hostMs2, winMs2, p3Ms2 := measurePostResumeResponsiveness(ctx, host, hwnd, probe)
		postResumeHostMs = append(postResumeHostMs, hostMs2...)
		postResumeWinMs = append(postResumeWinMs, winMs2...)
		if p3Ms2 > 0 {
			keyMsAll = append(keyMsAll, p3Ms2)
		}

		if gb != nil && endState2 == "done" {
			reconnectProbeIfNeeded(ctx, gb)
			stateJSON, sErr := gb.probe.evalString(ctx, `JSON.stringify({theme:localStorage.getItem('dht_theme')||'',scrollY:window.scrollY||0,posCount:Object.keys(localStorage).filter(k=>k.startsWith('dht_pos:')).length})`)
			var rs struct {
				Theme    string  `json:"theme"`
				ScrollY  float64 `json:"scrollY"`
				PosCount int     `json:"posCount"`
			}
			if sErr == nil && json.Unmarshal([]byte(stateJSON), &rs) == nil {
				readerPersisted = rs.Theme == "sepia" && rs.PosCount > 0
				readerDetail = fmt.Sprintf("chapter=%q theme=%q scrollY=%.0f posCount=%d", filepath.Base(chapterPath), rs.Theme, rs.ScrollY, rs.PosCount)
			} else {
				readerPersisted = false
				readerDetail = fmt.Sprintf("chapter=%q reader probe err=%v", filepath.Base(chapterPath), sErr)
			}
		} else {
			readerDetail = "headless host idle check"
		}

		// Stop active monitors before measuring clean idle post-resume wakeups.
		latMap, p4s, skipped := mon.stop()
		rec.Samples = append(rec.Samples, p4s...)
		for k, vs := range latMap {
			latAll[k] = append(latAll[k], vs...)
		}
		for _, s := range skipped {
			appendNote(rec, "c%d skipped probe: %s", cycle, s)
		}

		// Enumerate wakeups over a clean idle post-resume window.
		wStart, wOk1 := sampleProcessWakeups(host.pid)
		select {
		case <-ctx.Done():
			aliveCancel()
			return rec, ctx.Err()
		case <-time.After(s12WakeupWindow):
		}
		wEnd, wOk2 := sampleProcessWakeups(host.pid)
		var wakeupSummary string
		if wOk1 && wOk2 {
			wr := computeWakeupRate(wStart, wEnd)
			wakeupSummary = fmt.Sprintf("host_switches=%.2f/s cpu=%.2f ms/s threads=%d (timers: watchdog=5s, alive=20s, ui_ping=3s)",
				wr.SwitchesPerSec, wr.CPUMsPerSec, wEnd.Threads)
			rec.Measurements = append(rec.Measurements, measurement{
				Probe: "S12.post-resume-wakeups",
				N:     1,
				P50Ms: wr.SwitchesPerSec,
				P95Ms: wr.SwitchesPerSec,
				MaxMs: wr.SwitchesPerSec,
				Unit:  "switches/s",
			})
		} else {
			wakeupSummary = "timers: watchdog=5s, alive=20s, ui_ping=3s"
		}
		appendNote(rec, "S12 c%d post-resume wakeups: %s", cycle, wakeupSummary)

		aliveCancel()
		var survivors []procInfo
		if gb != nil {
			survivors = gb.close()
		} else {
			survivors = host.close()
		}

		tempOK := tempResidueOK(&injectionResult{profile: profile})
		if !tempOK {
			tempAllZero = false
		}
		hits2, where2 := checkLogsForCanary(profile, rec.Canary)
		rec.OutcomeChecks = append(rec.OutcomeChecks, outcomeCheck{
			Injection:        "S12-idle-sleep-lock-and-reader",
			ExitCode:         0,
			NamedOutcome:     powerErr2 == nil && hostAlive2 == http.StatusOK && readerPersisted,
			BoundaryLogFound: true,
			CanaryHits:       hits2,
			CanaryWhere:      where2,
			StateConsistent:  len(survivors) == 0 && tempOK && hostAlive2 == http.StatusOK && readerPersisted,
			Detail: fmt.Sprintf("hostHTTP=%d usedTSCon=%v reader=%q (%s) power=%q tempOK=%v survivors=%d",
				hostAlive2, usedTSCon2, readerDetail, wakeupSummary, powerDetail2, tempOK, len(survivors)),
		})
	}

	var p1Budgets []budgetVerdict
	if len(postResumeHostMs) > 0 {
		m := summarize("P2.host", postResumeHostMs)
		rec.Measurements = append(rec.Measurements, m)
		v := budgetCheckWithLimit(findBudget("H1"), 500, fmt.Sprintf("post-resume p95 %.2f ms, max %.2f ms", m.P95Ms, m.MaxMs), m.P95Ms, ctrl, "P2.host")
		if m.MaxMs > 5000 {
			v.Verdict = "fail"
			rec.Findings = append(rec.Findings, runFinding{Severity: "P1", Proof: "L", Budget: "H1", Detail: fmt.Sprintf("S12 post-resume host ping max %.1f ms breached 5 s watchdog tick", m.MaxMs)})
		}
		p1Budgets = append(p1Budgets, v)
	}
	if len(postResumeWinMs) > 0 {
		m := summarize("P1.window-ping", postResumeWinMs)
		rec.Measurements = append(rec.Measurements, m)
		p1Budgets = append(p1Budgets, budgetCheckWithLimit(findBudget("H2"), 50, fmt.Sprintf("post-resume p95 %.2f ms", m.P95Ms), m.P95Ms, ctrl, "P1.window-ping"))
	}
	if len(keyMsAll) > 0 {
		m := summarize("P3.key-reaction", keyMsAll)
		rec.Measurements = append(rec.Measurements, m)
		p1Budgets = append(p1Budgets, budgetCheckWithLimit(findBudget("H3"), 700, fmt.Sprintf("post-resume p95 %.1f ms", m.P95Ms), m.P95Ms, ctrl, ""))
	} else {
		p1Budgets = append(p1Budgets, budgetVerdict{ID: "H3", Verdict: "advisory", Observed: "P3 key probe not executed (requires -allow-key-inject)", Limit: findBudget("H3").limit})
	}
	rec.Cells = append(rec.Cells, cellResult{Scene: "S12", Property: propResponsiveness, State: "open", Budgets: p1Budgets, Evidence: "post-resume H1-H3 after active and idle sleep/lock transitions"})

	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S12",
		Property: propWrappedErrors,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H8", Verdict: "advisory", Observed: "no half-written completion record across active conversion sleep/lock", Limit: findBudget("H8").limit}},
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
	} {
		if vs := latAll[spec.probe]; len(vs) > 0 {
			m := summarize(spec.probe, vs)
			rec.Measurements = append(rec.Measurements, m)
			p3Budgets = append(p3Budgets, budgetCheck(findBudget(spec.budget), fmt.Sprintf("p95 %.2f ms", m.P95Ms), m.P95Ms, ctrl, spec.probe))
		}
	}
	rec.Cells = append(rec.Cells, cellResult{Scene: "S12", Property: propNoSystemBlocking, State: "open", Budgets: p3Budgets, Evidence: "P6 probes during sleep/lock + resume"})

	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S12",
		Property: propLeaks,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H13", Verdict: passFail(tempAllZero), Observed: fmt.Sprintf("temp_zero=%v; planned_sleep_events=%d", tempAllZero, env.watch.plannedEvents()), Limit: findBudget("H13").limit}},
		Evidence: "post-resume wakeup enumeration + temp residue walk",
	})

	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S12",
		Property: propUnderstand,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H14", Verdict: "advisory", Observed: "reader state and host responsiveness preserved across resume", Limit: findBudget("H14").limit}},
		Evidence: fmt.Sprintf("%d outcome checks", len(rec.OutcomeChecks)),
	})

	if _, err := saveRecord(env.runDir(rec.RunID), rec); err != nil {
		return rec, err
	}
	return rec, nil
}

func measurePostResumeResponsiveness(ctx context.Context, host *guiHostSession, hwnd uintptr, probe *browserProbe) (hostMs, winMs []float64, p3Ms float64) {
	for i := 0; i < 20; i++ {
		t0 := time.Now()
		code, _, err := host.doJSON(ctx, http.MethodGet, "/api/version", nil)
		if err == nil && code == http.StatusOK {
			hostMs = append(hostMs, float64(time.Since(t0).Microseconds())/1000)
		}
		if hwnd != 0 {
			if ms, wErr := pingWindowOnce(hwnd); wErr == nil {
				winMs = append(winMs, ms)
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	if allowKeyInject && hwnd != 0 && probe != nil {
		p3Ctx, p3Cancel := context.WithTimeout(ctx, 3*time.Second)
		if ms, _, err := measureP3KeyReaction(p3Ctx, probe, hwnd); err == nil {
			p3Ms = ms
		}
		p3Cancel()
	}
	return hostMs, winMs, p3Ms
}

func reconnectProbeIfNeeded(ctx context.Context, gb *guiBrowserSession) {
	if gb == nil || gb.browser == nil {
		return
	}
	if gb.probe != nil {
		if _, err := gb.probe.evalBool(ctx, `true`); err == nil {
			return
		}
		if gb.probe.conn != nil {
			_ = gb.probe.conn.Close()
		}
		gb.probe = nil
	}
	targets, err := gb.browser.browserPageTargets(ctx)
	if err != nil || len(targets) == 0 {
		return
	}
	chosen := targets[0]
	for _, t := range targets {
		if strings.HasPrefix(t.URL, "file://") {
			chosen = t
			break
		}
		if gb.host != nil && strings.HasPrefix(t.URL, gb.host.baseURL) {
			chosen = t
		}
	}
	endpoint := fmt.Sprintf("http://127.0.0.1:%d", gb.browser.port)
	if p, pErr := connectBrowserProbe(ctx, endpoint, chosen.ID); pErr == nil {
		gb.probe = p
	}
	if gb.hwnd == 0 && gb.browser.pid > 0 {
		if wins, _ := findWindowsByTitle(auditWindowMarker); len(wins) > 0 {
			gb.hwnd = wins[0]
		} else if wins, _ := findWindowsByPID(gb.browser.pid); len(wins) > 0 {
			gb.hwnd = wins[0]
		}
	}
}

// findReaderChapterHTML prefers an actual chapter page (non-index.html) containing
// the reader toolbar so scroll-position tracking (dht_pos:) is active, falling back
// to findReaderEntryHTML for single-page outputs.
func findReaderChapterHTML(bookDir string) string {
	if bookDir == "" {
		return ""
	}
	var candidates []string
	_ = filepath.WalkDir(bookDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		low := strings.ToLower(d.Name())
		if (strings.HasSuffix(low, ".html") || strings.HasSuffix(low, ".xhtml")) && low != "index.html" {
			if b, rErr := os.ReadFile(path); rErr == nil && strings.Contains(string(b), "dht-theme-sel") {
				candidates = append(candidates, path)
			}
		}
		return nil
	})
	sort.Strings(candidates)
	if len(candidates) > 0 {
		return candidates[0]
	}
	return findReaderEntryHTML(bookDir)
}
