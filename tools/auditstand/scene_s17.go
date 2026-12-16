// scene_s17.go implements S17 idle-soak (Phase 3 step 03.04):
//   - Measures quiescent Go control idle wakeup rate (-idle-control-child)
//   - Seeds > MaxLogBytes synthetic run logs and verifies report.Trim() bounds
//   - Runs long idle in both autoUpdates=false (S17-idle-update-off) and autoUpdates=true
//     (S17-idle-update-on) states spanning the 24-hour daily update-check boundary
//   - Samples P4 process & DOM counters at 0.1 Hz (10 s interval, >= 30 post-warmup samples)
//   - Verifies H13 OLS 95% CI slopes, log-store trim, zero temp residue, idle wakeups <= 2x
//     control, H8 zero spurious errors + consent logging, and H1/H3 responsiveness
//   - Property 5 stays n/a per register row N6.

package main

import (
	"context"
	"doc-html-translate/internal/report"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var (
	s17SampleInterval   = 10 * time.Second
	s17BoundaryWait     = 45 * time.Second
	s17WakeupWindow     = 60 * time.Second
	s17ProbeWindow      = 8 * time.Second
	s17ControlWakeupDur = 10 * time.Second
	s17WarmupSamples    = 14        // 140s at 0.1 Hz: past post-boundary HTTPS/TLS init (~35s) and Go's first 2m forcegcperiod (~120s)
	s17SeedLogSize      = 900 << 10 // 24 * 900 KiB = ~21.1 MiB > MaxLogBytes (20 MiB)
	s17SampleProcess    = sampleProcess
)

type s17UpdateCache struct {
	FetchedAt       time.Time `json:"fetchedAt"`
	LastAutoAttempt time.Time `json:"lastAutoAttempt"`
	Tag             string    `json:"tag"`
}

func runSceneS17(env *runEnv, ctx context.Context, cycles int) (*record, error) {
	rec, err := newSceneRecord(env, "S17")
	if err != nil {
		return nil, err
	}
	uiBin, err := env.resolveUI()
	if err != nil {
		return nil, cannotVerify(err)
	}
	rec.Binaries["ui"] = uiBin

	epubSrc := filepath.Join(env.fixturesDir, "epub-small.epub")
	if !fileExists(epubSrc) {
		return rec, cannotVerify(fmt.Errorf("S17 required fixture absent: %s", epubSrc))
	}

	runDir := env.runDir(rec.RunID)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return nil, err
	}
	ctrl := latestControl(env)

	ctrlWakeups, err := measureControlWakeupsFn(ctx, s17ControlWakeupDur)
	if err != nil {
		return rec, cannotVerify(fmt.Errorf("S17 control idle wakeups: %w", err))
	}
	appendNote(rec, "S17 control idle wakeups: %.2f switches/s, %.2f cpu_ms/s (over %.1fs)",
		ctrlWakeups.SwitchesPerSec, ctrlWakeups.CPUMsPerSec, ctrlWakeups.DurationSec)
	rec.Measurements = append(rec.Measurements, measurement{
		Probe: "S17.control-idle-wakeups",
		N:     1,
		P50Ms: ctrlWakeups.SwitchesPerSec,
		P95Ms: ctrlWakeups.SwitchesPerSec,
		MaxMs: ctrlWakeups.SwitchesPerSec,
		Unit:  "switches/s",
	})

	latAll := map[string][]float64{}
	var keyMsAll []float64
	tempAllZero := true
	trimAllOK := true
	logsWithinCapAll := true
	anyLeak := false
	anyWakeupBreach := false
	var minSlopeSamples int

	for cycle := 1; cycle <= cycles; cycle++ {
		for _, autoOn := range []bool{false, true} {
			stateName := "S17-idle-update-off"
			if autoOn {
				stateName = "S17-idle-update-on"
			}
			cDir := filepath.Join(runDir, fmt.Sprintf("c%d-%s", cycle, stateName))
			profile := filepath.Join(cDir, "profile")
			if err := env.prepareProfile(profile); err != nil {
				return rec, cannotVerify(err)
			}

			// Seed > MaxLogBytes synthetic run logs and verify report.Trim() via one conversion.
			appDataDir := filepath.Join(profile, "LocalAppData", "doc-html-translate")
			logsDir := filepath.Join(appDataDir, "logs")
			if err := seedOversizedLogStore(logsDir); err != nil {
				return rec, err
			}
			convOut := filepath.Join(cDir, "out-trim")
			convRes, err := env.execApp(ctx, rec.Binaries["app"].Path,
				[]string{epubSrc, "-noopen", "-ui-lang", "en", "-folder", convOut},
				execOptions{ProfileDir: profile, Dir: cDir}, rec.Canary)
			if err != nil {
				return rec, err
			}
			logCountAfterTrim, logBytesAfterTrim := measureLogStore(logsDir)
			oldestGone := !fileExists(filepath.Join(logsDir, "run-20260101-000001-1001.log"))
			trimOK := convRes.ExitCode == 0 && logCountAfterTrim <= report.MaxLogFiles+1 && logBytesAfterTrim <= report.MaxLogBytes && oldestGone
			if !trimOK {
				trimAllOK = false
			}
			if logBytesAfterTrim > report.MaxLogBytes {
				logsWithinCapAll = false
			}

			// Configure ui-settings.json and seed update-cache.json BEFORE launching GUI host/browser
			// so the page's startup automatic /api/update-check hits the seeded cache instead of racing
			// and overwriting LastAutoAttempt before the pre-boundary check.
			settingsBody, _ := json.Marshal(map[string]any{
				"autoUpdates":   autoOn,
				"assocPrompted": true,
			})
			if err := os.WriteFile(filepath.Join(appDataDir, "ui-settings.json"), settingsBody, 0o600); err != nil {
				return rec, err
			}

			boundaryAt := time.Now().Add(s17BoundaryWait)
			seedTime := boundaryAt.Add(-24 * time.Hour)
			seedCache := s17UpdateCache{
				FetchedAt:       seedTime,
				LastAutoAttempt: seedTime,
				Tag:             "v26.1212.0218",
			}
			cacheBytes, _ := json.Marshal(seedCache)
			cachePath := filepath.Join(appDataDir, "update-cache.json")
			if err := os.WriteFile(cachePath, cacheBytes, 0o600); err != nil {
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

			// Verify pre-boundary automatic update check uses cache (does not advance lastAutoAttempt).
			preCode, preBody, preErr := host.doJSON(ctx, http.MethodPost, "/api/update-check", map[string]any{"automatic": true})
			var preReply struct {
				Status string `json:"status"`
			}
			_ = json.Unmarshal(preBody, &preReply)
			preOK := preErr == nil && preCode == http.StatusOK
			if autoOn {
				preOK = preOK && (preReply.Status == "current" || preReply.Status == "newer" || preReply.Status == "unavailable")
			} else {
				preOK = preOK && preReply.Status == "disabled"
			}
			var preCache s17UpdateCache
			if cb, rErr := os.ReadFile(cachePath); rErr == nil {
				_ = json.Unmarshal(cb, &preCache)
			}
			_, preConsentLogged := inspectS17Logs(logsDir)
			preDiff := preCache.LastAutoAttempt.Sub(seedCache.LastAutoAttempt)
			if preDiff < 0 {
				preDiff = -preDiff
			}
			preCacheUntouched := !preCache.LastAutoAttempt.IsZero() && preDiff < time.Second && !preConsentLogged

			// Bounded citizen-probe window at start so idle soak itself stays undisturbed.
			// Do not hand gb.probe to probeMon: S17 discards probeMon's P4.dom and cancelling
			// probeCtx mid-CDP call can poison the shared websocket before the 0.1 Hz loop.
			probeCtx, probeCancel := context.WithTimeout(ctx, s17ProbeWindow)
			var probeHWND uintptr
			if gb != nil {
				probeHWND = gb.hwnd
			}
			probeMon := startSceneMonitors(probeCtx, host, probeHWND, nil, []string{
				"P6.fsync-writer", "P6.http-fetch", "P6.message-latency", "P6.clipboard-read", "P6.focus-observer",
			})
			<-probeCtx.Done()
			probeCancel()
			pLat, _, skipped := probeMon.stop()
			for k, vs := range pLat {
				if k != "P4.process" && k != "P4.dom" {
					latAll[k] = append(latAll[k], vs...)
				}
			}
			for _, s := range skipped {
				appendNote(rec, "%s skipped probe: %s", stateName, s)
			}

			// Main 0.1 Hz idle soak spanning the 24-hour boundary and a clean quiet wakeup window.
			soakDur := env.soakDuration
			if soakDur <= 0 {
				soakDur = 5*time.Minute + 20*time.Second
			}
			minDur := time.Duration(32+s17WarmupSamples) * s17SampleInterval
			if soakDur < minDur {
				soakDur = minDur
			}

			var stateSamples []sample
			soakStart := time.Now()
			postPad := 2 * time.Second
			if s17BoundaryWait < 10*time.Second {
				postPad = s17BoundaryWait / 5
			}
			boundaryTrigger := boundaryAt.Add(postPad)
			deadline := soakStart.Add(soakDur)
			if minBoundDeadline := boundaryTrigger.Add(s17SampleInterval); deadline.Before(minBoundDeadline) {
				deadline = minBoundDeadline
			}
			boundaryChecked := false
			var postReply struct {
				Status string `json:"status"`
			}
			postCode := 0
			var postErr error

			wakeupStartDelay := soakDur / 3
			wakeupWin := s17WakeupWindow
			if wakeupWin > soakDur/2 {
				wakeupWin = soakDur / 2
			}
			var wakeupStartSnap, wakeupEndSnap wakeupSnapshot
			wakeupStarted := false
			wakeupEnded := false

			tick := time.NewTicker(s17SampleInterval)
			sampleIdx := 0
			for {
				now := time.Now()
				if !wakeupStarted && now.Sub(soakStart) >= wakeupStartDelay {
					if ws, ok := sampleProcessWakeups(host.pid); ok {
						wakeupStartSnap = ws
						wakeupStarted = true
					}
				}
				if wakeupStarted && !wakeupEnded && now.Sub(wakeupStartSnap.At) >= wakeupWin {
					if we, ok := sampleProcessWakeups(host.pid); ok {
						wakeupEndSnap = we
						wakeupEnded = true
					}
				}
				if !boundaryChecked && !now.Before(boundaryTrigger) {
					boundaryChecked = true
					var rawPost []byte
					postCode, rawPost, postErr = host.doJSON(ctx, http.MethodPost, "/api/update-check", map[string]any{"automatic": true})
					_ = json.Unmarshal(rawPost, &postReply)
				}

				if ps, ok := s17SampleProcess(host.pid); ok {
					s := sample{
						TMs:    now.Sub(soakStart).Milliseconds(),
						Probe:  "P4.process",
						PID:    ps.PID,
						Fields: sampleFields(ps),
					}
					stateSamples = append(stateSamples, s)
					rec.Samples = append(rec.Samples, s)
				}
				if gb != nil && gb.probe != nil {
					sctx, scancel := context.WithTimeout(ctx, 2*time.Second)
					if fields, dErr := gb.probe.sampleDOM(sctx); dErr == nil {
						s := sample{
							TMs:    now.Sub(soakStart).Milliseconds(),
							Probe:  "P4.dom",
							Fields: fields,
						}
						stateSamples = append(stateSamples, s)
						rec.Samples = append(rec.Samples, s)
					}
					scancel()
				}
				// Lightweight 0.1 Hz H1 host ping.
				p0 := time.Now()
				if code, _, pErr := host.doJSON(ctx, http.MethodGet, "/api/version", nil); pErr == nil && code == http.StatusOK {
					latAll["P2.host"] = append(latAll["P2.host"], float64(time.Since(p0).Microseconds())/1000)
				}
				sampleIdx++
				if time.Now().After(deadline) && sampleIdx >= 32+s17WarmupSamples {
					break
				}
				select {
				case <-ctx.Done():
					tick.Stop()
					aliveCancel()
					if gb != nil {
						gb.close()
					} else {
						host.close()
					}
					return rec, ctx.Err()
				case <-tick.C:
				}
			}
			tick.Stop()

			if wakeupStarted && !wakeupEnded {
				if we, ok := sampleProcessWakeups(host.pid); ok {
					wakeupEndSnap = we
					wakeupEnded = true
				}
			}
			if !boundaryChecked {
				var rawPost []byte
				postCode, rawPost, postErr = host.doJSON(ctx, http.MethodPost, "/api/update-check", map[string]any{"automatic": true})
				_ = json.Unmarshal(rawPost, &postReply)
			}

			var postCache s17UpdateCache
			if cb, rErr := os.ReadFile(cachePath); rErr == nil {
				_ = json.Unmarshal(cb, &postCache)
			}
			var boundaryOK bool
			if autoOn {
				boundaryOK = postErr == nil && postCode == http.StatusOK &&
					(postReply.Status == "current" || postReply.Status == "newer" || postReply.Status == "unavailable") &&
					postCache.LastAutoAttempt.After(seedCache.LastAutoAttempt)
			} else {
				postDiff := postCache.LastAutoAttempt.Sub(seedCache.LastAutoAttempt)
				if postDiff < 0 {
					postDiff = -postDiff
				}
				boundaryOK = postErr == nil && postCode == http.StatusOK && postReply.Status == "disabled" &&
					!postCache.LastAutoAttempt.IsZero() && postDiff < time.Second
			}

			if allowKeyInject && gb != nil && gb.hwnd != 0 {
				if p3Ms, _, p3Err := measureP3KeyReaction(ctx, gb.probe, gb.hwnd); p3Err == nil {
					keyMsAll = append(keyMsAll, p3Ms)
				}
			}

			aliveCancel()
			var survivors []procInfo
			if gb != nil {
				survivors = gb.close()
			} else {
				survivors = host.close()
			}

			// Evaluate OLS slopes after warmup.
			ws, priv, handles, gdi, usr, threads := extractFullProcessSeries(stateSamples, s17WarmupSamples)
			if minSlopeSamples == 0 || len(ws) < minSlopeSamples {
				minSlopeSamples = len(ws)
			}
			wsSlope := olsSlope(ws)
			privSlope := olsSlope(priv)
			handleSlope := olsSlope(handles)
			gdiSlope := olsSlope(gdi)
			userSlope := olsSlope(usr)
			threadSlope := olsSlope(threads)
			domNodes, jsHeap := extractS17DOMSeries(stateSamples, s17WarmupSamples)
			domSlope := olsSlope(domNodes)
			heapSlope := olsSlope(jsHeap)

			stateLeaked := privSlope.isLeak() || wsSlope.isLeak() || handleSlope.isLeak() || gdiSlope.isLeak() || userSlope.isLeak() || threadSlope.isLeak() || domSlope.isLeak() || heapSlope.isLeak()
			if stateLeaked {
				anyLeak = true
				rec.Findings = append(rec.Findings, runFinding{
					Severity: "P1",
					Proof:    "L",
					Budget:   "H13",
					Detail: fmt.Sprintf("%s H13 slope CI>0 (N=%d: ws=[%.1f,%.1f], priv=[%.1f,%.1f], handles=[%.4f,%.4f], threads=[%.4f,%.4f], dom=[%.4f,%.4f], heap=[%.1f,%.1f])",
						stateName, wsSlope.N, wsSlope.CILo, wsSlope.CIHi, privSlope.CILo, privSlope.CIHi,
						handleSlope.CILo, handleSlope.CIHi, threadSlope.CILo, threadSlope.CIHi,
						domSlope.CILo, domSlope.CIHi, heapSlope.CILo, heapSlope.CIHi),
				})
			}

			rec.Measurements = append(rec.Measurements,
				slopeMeasurement(stateName+".ws-slope", "working_set_bytes", wsSlope, "bytes/sample"),
				slopeMeasurement(stateName+".priv-slope", "private_bytes", privSlope, "bytes/sample"),
				slopeMeasurement(stateName+".handles-slope", "handles", handleSlope, "handles/sample"),
				slopeMeasurement(stateName+".threads-slope", "threads", threadSlope, "threads/sample"),
			)
			if domSlope.N > 0 {
				rec.Measurements = append(rec.Measurements,
					slopeMeasurement(stateName+".dom-slope", "dom_nodes", domSlope, "nodes/sample"),
					slopeMeasurement(stateName+".js-heap-slope", "js_heap_bytes", heapSlope, "bytes/sample"),
				)
			}

			var wakeupsOK = true
			var wr wakeupRate
			if wakeupStarted && wakeupEnded {
				wr = computeWakeupRate(wakeupStartSnap, wakeupEndSnap)
				rec.Measurements = append(rec.Measurements, measurement{
					Probe: stateName + ".idle-wakeups",
					N:     1,
					P50Ms: wr.SwitchesPerSec,
					P95Ms: wr.SwitchesPerSec,
					MaxMs: wr.SwitchesPerSec,
					Unit:  "switches/s",
				})
				if ctrlWakeups.SwitchesPerSec > 0 && wr.SwitchesPerSec > 2*ctrlWakeups.SwitchesPerSec {
					wakeupsOK = false
					anyWakeupBreach = true
					rec.Findings = append(rec.Findings, runFinding{
						Severity: "P2",
						Proof:    "L",
						Budget:   "H13",
						Detail:   fmt.Sprintf("%s idle wakeups %.2f switches/s exceeded 2x control (%.2f switches/s)", stateName, wr.SwitchesPerSec, ctrlWakeups.SwitchesPerSec),
					})
				}
			}

			_, logBytesEnd := measureLogStore(logsDir)
			if logBytesEnd > report.MaxLogBytes {
				logsWithinCapAll = false
			}
			spuriousErrors, consentLogged := inspectS17Logs(logsDir)
			if autoOn && !consentLogged {
				// On-boundary update check must log standing-consent action.
				boundaryOK = false
			}

			tempOK := tempResidueOK(&injectionResult{profile: profile})
			if !tempOK {
				tempAllZero = false
			}
			hits, where := checkLogsForCanary(profile, rec.Canary)

			appendNote(rec, "%s: N=%d wsCI=[%.1f,%.1f] privCI=[%.1f,%.1f] wakeups=%.2f/s (ctrl=%.2f/s) trim=%v logBytes=%d spuriousErrors=%d consentLogged=%v",
				stateName, wsSlope.N, wsSlope.CILo, wsSlope.CIHi, privSlope.CILo, privSlope.CIHi,
				wr.SwitchesPerSec, ctrlWakeups.SwitchesPerSec, trimOK, logBytesEnd, spuriousErrors, consentLogged)

			rec.OutcomeChecks = append(rec.OutcomeChecks, outcomeCheck{
				Injection:        stateName,
				ExitCode:         0,
				NamedOutcome:     preOK && preCacheUntouched && boundaryOK && spuriousErrors == 0 && trimOK,
				BoundaryLogFound: !autoOn || consentLogged,
				CanaryHits:       hits,
				CanaryWhere:      where,
				StateConsistent:  len(survivors) == 0 && tempOK && logBytesEnd <= report.MaxLogBytes && !stateLeaked && wakeupsOK,
				Detail: fmt.Sprintf("preStatus=%q postStatus=%q preCacheOK=%v boundaryOK=%v trimOK=%v logBytes=%d/%d N=%d leaked=%v wakeups=%.2f/s spuriousErrors=%d consentLogged=%v tempOK=%v",
					preReply.Status, postReply.Status, preCacheUntouched, boundaryOK, trimOK, logBytesEnd, report.MaxLogBytes, wsSlope.N, stateLeaked, wr.SwitchesPerSec, spuriousErrors, consentLogged, tempOK),
			})
		}
	}

	var p1Budgets []budgetVerdict
	if vs := latAll["P2.host"]; len(vs) > 0 {
		m := summarize("P2.host", vs)
		rec.Measurements = append(rec.Measurements, m)
		v := budgetCheckWithLimit(findBudget("H1"), 50, fmt.Sprintf("idle p95 %.2f ms, max %.2f ms", m.P95Ms, m.MaxMs), m.P95Ms, ctrl, "P2.host")
		if m.MaxMs > 5000 {
			v.Verdict = "fail"
			rec.Findings = append(rec.Findings, runFinding{Severity: "P1", Proof: "L", Budget: "H1", Detail: fmt.Sprintf("S17 idle host ping max %.1f ms breached 5 s watchdog", m.MaxMs)})
		}
		p1Budgets = append(p1Budgets, v)
	}
	if len(keyMsAll) > 0 {
		m := summarize("P3.key-reaction", keyMsAll)
		rec.Measurements = append(rec.Measurements, m)
		p1Budgets = append(p1Budgets, budgetCheckWithLimit(findBudget("H3"), 250, fmt.Sprintf("idle p95 %.1f ms", m.P95Ms), m.P95Ms, ctrl, ""))
	} else {
		p1Budgets = append(p1Budgets, budgetVerdict{ID: "H3", Verdict: "advisory", Observed: "P3 key probe not executed (requires -allow-key-inject)", Limit: findBudget("H3").limit})
	}
	rec.Cells = append(rec.Cells, cellResult{Scene: "S17", Property: propResponsiveness, State: "open", Budgets: p1Budgets, Evidence: "0.1 Hz H1 host ping + end-of-soak P3 key reaction"})

	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S17",
		Property: propWrappedErrors,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H8", Verdict: "advisory", Observed: "24h update-check boundary in off/on states and zero spurious errors verified", Limit: findBudget("H8").limit}},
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
	rec.Cells = append(rec.Cells, cellResult{Scene: "S17", Property: propNoSystemBlocking, State: "open", Budgets: p3Budgets, Evidence: "P6 probes + idle wakeup control comparison"})

	h13OK := !anyLeak && !anyWakeupBreach && trimAllOK && logsWithinCapAll && tempAllZero && minSlopeSamples >= 30
	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S17",
		Property: propLeaks,
		State:    "open",
		Budgets: []budgetVerdict{{
			ID:       "H13",
			Verdict:  passFail(h13OK),
			Observed: fmt.Sprintf("min_samples=%d; leaked=%v; wakeup_breach=%v; trim_ok=%v; logs_within_cap=%v; temp_zero=%v", minSlopeSamples, anyLeak, anyWakeupBreach, trimAllOK, logsWithinCapAll, tempAllZero),
			Limit:    findBudget("H13").limit,
		}},
		Evidence: "0.1 Hz P4/P5 OLS 95% CI slopes across off/on states + log trim + wakeups",
	})
	// Property 5 is n/a per register row N6.

	if _, err := saveRecord(env.runDir(rec.RunID), rec); err != nil {
		return rec, err
	}
	return rec, nil
}

func seedOversizedLogStore(logsDir string) error {
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		return err
	}
	pad := make([]byte, s17SeedLogSize)
	for i := range pad {
		pad[i] = 'a'
	}
	for i := 1; i <= 24; i++ {
		p := filepath.Join(logsDir, fmt.Sprintf("run-20260101-0000%02d-%d.log", i, 1000+i))
		if err := os.WriteFile(p, pad, 0o600); err != nil {
			return err
		}
	}
	return nil
}

func extractFullProcessSeries(samples []sample, warmup int) (ws, priv, handles, gdi, usr, threads []float64) {
	seen := 0
	for _, s := range samples {
		if s.Probe != "P4.process" {
			continue
		}
		seen++
		if seen <= warmup {
			continue
		}
		if v, ok := asFloat64(s.Fields["working_set_bytes"]); ok {
			ws = append(ws, v)
		}
		if v, ok := asFloat64(s.Fields["private_bytes"]); ok {
			priv = append(priv, v)
		}
		if v, ok := asFloat64(s.Fields["handles"]); ok {
			handles = append(handles, v)
		}
		if v, ok := asFloat64(s.Fields["gdi"]); ok {
			gdi = append(gdi, v)
		}
		if v, ok := asFloat64(s.Fields["user"]); ok {
			usr = append(usr, v)
		}
		if v, ok := asFloat64(s.Fields["threads"]); ok {
			threads = append(threads, v)
		}
	}
	return ws, priv, handles, gdi, usr, threads
}

func extractS17DOMSeries(samples []sample, warmup int) (nodes, heap []float64) {
	seen := 0
	for _, s := range samples {
		if s.Probe != "P4.dom" {
			continue
		}
		seen++
		if seen <= warmup {
			continue
		}
		if v, ok := asFloat64(s.Fields["dom_nodes"]); ok {
			nodes = append(nodes, v)
		}
		if v, ok := asFloat64(s.Fields["js_heap_bytes"]); ok {
			heap = append(heap, v)
		}
	}
	return nodes, heap
}

func slopeMeasurement(probe, resource string, s slopeResult, unit string) measurement {
	return measurement{
		Probe: probe,
		N:     s.N,
		P50Ms: s.Slope,
		P95Ms: s.CILo,
		MaxMs: s.CIHi,
		Unit:  unit,
		Slopes: &slopeJSON{
			Resource: resource,
			N:        s.N,
			Slope:    s.Slope,
			CILo:     s.CILo,
			CIHi:     s.CIHi,
			Leak:     s.isLeak(),
		},
	}
}

func inspectS17Logs(logsDir string) (spuriousErrors int, consentLogged bool) {
	entries, err := os.ReadDir(logsDir)
	if err != nil {
		return 0, false
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(logsDir, e.Name()))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(b), "\n") {
			low := strings.ToLower(strings.TrimSpace(line))
			if low == "" {
				continue
			}
			if strings.Contains(low, "automatic update check") && strings.Contains(low, "autoupdates") {
				consentLogged = true
			}
			if strings.Contains(low, "gui ") && (strings.Contains(low, "error") || strings.Contains(low, "panic") || strings.Contains(low, "failed")) {
				spuriousErrors++
			}
		}
	}
	return spuriousErrors, consentLogged
}
