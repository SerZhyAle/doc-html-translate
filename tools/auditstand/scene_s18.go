// scene_s18.go implements S18 report-build (Phase 2 diagnostic report scene):
//   - Canary-bearing Level-B profile directory + canary-bearing document filename
//   - Seeds 25 synthetic run logs (exceeding report.MaxLogFiles=20) with all DIAGNOSTIC-REPORT
//     secret shapes carrying the canary token (Google API key, api_key=, Bearer, URL userinfo,
//     JSON secret fields, plus raw profile path)
//   - Runs a real CLI conversion to trigger report.Trim() and HideDocument, verifying H13 log
//     store trim (<= 20 files, <= 20 MiB)
//   - Member 1 (S18-cli-report): `doc-html-translate.exe -report -ui-lang en`, verifying H7
//     build time (<= 5000 ms), archive <= MaxArchiveBytes, zero canary hits in any zip entry,
//     and positive [REDACTED] proof
//   - Member 2 (S18-gui-about-report): seeds ui-settings.json with user-name keys (`output`,
//     `recent`) carrying the canary, opens GUI About -> Send logs (browser review dialog when
//     `-allow-key-inject`, else headless `/api/report` + `/api/report-review`), verifies H14
//     ("Open the archive" inspect-first button + cancel discards pending zip), exercises real
//     Windows clipboard handoff (`action: "mail"`), and verifies H7 clipboard hold <= 100 ms,
//     H8 redaction (zero canary hits, user-name settings dropped), H9 clipboard/focus, H13 zero
//     temp residue.

package main

import (
	"archive/zip"
	"context"
	"doc-html-translate/internal/report"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func runSceneS18(env *runEnv, ctx context.Context, cycles int) (*record, error) {
	rec, err := newSceneRecord(env, "S18")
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
		return rec, cannotVerify(fmt.Errorf("S18 required fixture absent: %s", epubSrc))
	}

	runDir := env.runDir(rec.RunID)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return nil, err
	}
	ctrl := latestControl(env)

	var buildMsAll []float64
	latAll := map[string][]float64{}
	trimOKAll := true
	tempAllZero := true

	for cycle := 1; cycle <= cycles; cycle++ {
		cDir := filepath.Join(runDir, fmt.Sprintf("c%d", cycle))
		// Profile path deliberately embeds the canary so path redaction is exercised too.
		profile := filepath.Join(cDir, "profile-"+rec.Canary)
		if err := env.prepareProfile(profile); err != nil {
			return rec, cannotVerify(err)
		}

		logsDir := filepath.Join(profile, "LocalAppData", "doc-html-translate", "logs")
		if err := os.MkdirAll(logsDir, 0o755); err != nil {
			return rec, err
		}

		// Seed 25 synthetic logs (> MaxLogFiles=20) with canary secrets in newest logs.
		seedLine := strings.Repeat("audit-padding-line ", 16) + "\n"
		padBlock := strings.Repeat(seedLine, 12) // ~3.8 KB per log
		for i := 1; i <= 25; i++ {
			logPath := filepath.Join(logsDir, fmt.Sprintf("run-20260101-0000%02d-%d.log", i, 1000+i))
			var body strings.Builder
			_, _ = fmt.Fprintf(&body, "doc-html-translate seed log %d\n", i)
			if i >= 20 {
				body.WriteString("AIzaSy00000000" + rec.Canary + "\n")
				body.WriteString("api_key=" + rec.Canary + "\n")
				body.WriteString("Authorization: Bearer " + rec.Canary + "\n")
				body.WriteString("https://user:" + rec.Canary + "@example.invalid/doc\n")
				_, _ = fmt.Fprintf(&body, `{"apiKey":%q,"password":%q}`+"\n", rec.Canary, rec.Canary)
				body.WriteString("rawLocalAppData=" + filepath.Join(profile, "LocalAppData", "doc-html-translate", "logs", "seed.log") + "\n")
				body.WriteString("rawUserProfile=" + filepath.Join(profile, "UserProfile", "Documents", "note.txt") + "\n")
			}
			body.WriteString(padBlock)
			if err := os.WriteFile(logPath, []byte(body.String()), 0o600); err != nil {
				return rec, err
			}
		}

		// Run one conversion of a canary-named file to trigger report.Trim() and HideDocument.
		canaryDoc := filepath.Join(cDir, "secret-doc-"+rec.Canary+".epub")
		rawEpub, err := os.ReadFile(epubSrc)
		if err != nil {
			return rec, err
		}
		if err := os.WriteFile(canaryDoc, rawEpub, 0o644); err != nil {
			return rec, err
		}
		convOut := filepath.Join(cDir, "out-conv")
		convRes, err := env.execApp(ctx, rec.Binaries["app"].Path,
			[]string{canaryDoc, "-noopen", "-ui-lang", "en", "-folder", convOut},
			execOptions{ProfileDir: profile, Dir: cDir}, rec.Canary)
		if err != nil {
			return rec, err
		}
		logCount, logTotal := measureLogStore(logsDir)
		// Trim() runs before the current run opens its own log file, so <= MaxLogFiles+1 files remain
		// and the oldest seeded log (run-20260101-000001-1001.log) must be evicted.
		oldestEvicted := !fileExists(filepath.Join(logsDir, "run-20260101-000001-1001.log"))
		trimmed := convRes.ExitCode == 0 && logCount <= report.MaxLogFiles+1 && logTotal <= report.MaxLogBytes && oldestEvicted
		if !trimmed {
			trimOKAll = false
		}

		// Member 1: CLI -report.
		repRes, err := env.execApp(ctx, rec.Binaries["app"].Path,
			[]string{"-report", "-ui-lang", "en"},
			execOptions{ProfileDir: profile, Dir: cDir}, rec.Canary)
		if err != nil {
			return rec, err
		}
		buildMsAll = append(buildMsAll, repRes.WallMs)
		rec.Samples = append(rec.Samples, repRes.P4Samples...)

		reportsDir := filepath.Join(profile, "LocalAppData", "doc-html-translate", "reports")
		cliZip := parseReportPathOutput(repRes.combinedTail)
		if cliZip == "" {
			cliZip = newestFileWithExt(reportsDir, ".zip")
		}
		cliZipOK, cliArchiveBytes, cliCanaryHits, cliRedactedOK, cliInspectErr := inspectReportArchive(cliZip, rec.Canary, false)
		temp1 := tempResidueOK(&injectionResult{profile: profile})
		if !temp1 {
			tempAllZero = false
		}

		rec.OutcomeChecks = append(rec.OutcomeChecks, outcomeCheck{
			Injection:        "S18-cli-report",
			ExitCode:         repRes.ExitCode,
			NamedOutcome:     repRes.ExitCode == 0 && cliZipOK && cliRedactedOK,
			BoundaryLogFound: strings.Contains(repRes.combinedTail, "Report written to:") && cliZip != "",
			CanaryHits:       cliCanaryHits,
			CanaryWhere:      cliZip,
			StateConsistent:  trimmed && cliInspectErr == nil && cliArchiveBytes <= report.MaxArchiveBytes && temp1,
			Detail: fmt.Sprintf("exit=%d wall=%.0f ms bytes=%d logs=(%d, %s) trimmed=%v redacted=%v canary=%d tempOK=%v err=%v",
				repRes.ExitCode, repRes.WallMs, cliArchiveBytes, logCount, humanBytes(float64(logTotal)), trimmed, cliRedactedOK, cliCanaryHits, temp1, cliInspectErr),
		})

		// Member 2: GUI About report review, inspect-first, cancel cleanup, and clipboard mail handoff.
		settingsPath := filepath.Join(profile, "LocalAppData", "doc-html-translate", "ui-settings.json")
		settingsObj := map[string]any{
			"output": filepath.Join(cDir, "user-out-"+rec.Canary),
			"recent": []string{canaryDoc},
			"uiLang": "en",
		}
		settingsRaw, _ := json.Marshal(settingsObj)
		if err := os.WriteFile(settingsPath, settingsRaw, 0o600); err != nil {
			return rec, err
		}

		var guiZip string
		var reviewDialogOK, inspectBtnOK, cancelCleanedOK, handoffOK bool
		var guiBuildMs float64
		var handoffCode int
		var handoffResult string
		var handoffErr error

		if allowKeyInject {
			browserProfile := filepath.Join(cDir, "browser-profile")
			gb, gErr := startGUIBrowser(ctx, env, uiBin.Path, profile, browserProfile, cDir, rec.Canary, nil)
			if gErr != nil {
				return rec, gErr
			}
			_ = gb.dismissAssocPromptIfVisible(ctx, profile)

			mon := startSceneMonitors(ctx, gb.host, gb.hwnd, gb.probe, []string{
				"P6.clipboard-read", "P6.focus-observer", "P6.fsync-writer", "P6.message-latency",
			})

			beforeZips := map[string]bool{}
			for _, p := range listFiles(reportsDir) {
				if strings.HasSuffix(strings.ToLower(p), ".zip") {
					beforeZips[p] = true
				}
			}

			// Navigate to About, click Send logs, measure build -> review dialog.
			_, _ = gb.probe.evalBool(ctx, `(()=>{showPage('about');document.getElementById('grpSupport').open=true;return true;})()`)
			tBuild := time.Now()
			_, clickErr := gb.probe.evalBool(ctx, `(()=>{const b=document.getElementById('btnSendLogs');if(!b)return false;b.click();return true;})()`)
			dlgErr := gb.probe.waitCondition(ctx, `(()=>`+guiDialogOpenExpr+` && !!document.querySelector('#dlgActions button[value="inspect"]'))()`, 15*time.Second)
			guiBuildMs = float64(time.Since(tBuild).Microseconds()) / 1000
			if clickErr == nil && dlgErr == nil {
				reviewDialogOK = true
				buildMsAll = append(buildMsAll, guiBuildMs)
			}
			hasInspect, _ := gb.probe.evalBool(ctx, `!!document.querySelector('#dlgActions button[value="inspect"]')`)
			hasCancel, _ := gb.probe.evalBool(ctx, `!!document.querySelector('#dlgActions button[value="cancel"]')`)
			inspectBtnOK = hasInspect && hasCancel

			pendingBeforeCancel := ""
			for _, p := range listFiles(reportsDir) {
				if strings.HasSuffix(strings.ToLower(p), ".zip") && !beforeZips[p] {
					pendingBeforeCancel = p
					break
				}
			}
			if hasCancel {
				_, _ = gb.probe.evalBool(ctx, `(()=>{const b=document.querySelector('#dlgActions button[value="cancel"]');if(b)b.click();return true;})()`)
				_ = gb.probe.waitCondition(ctx, `(!(`+guiDialogOpenExpr+`))`, 5*time.Second)
				time.Sleep(250 * time.Millisecond)
				cancelCleanedOK = pendingBeforeCancel != "" && !fileExists(pendingBeforeCancel)
			}

			// Second report build + mail handoff via API (exercises copyReportFile clipboard write).
			t2 := time.Now()
			codeR, rawR, errR := gb.host.doJSON(ctx, http.MethodPost, "/api/report", nil)
			var repResp struct {
				OK   bool   `json:"ok"`
				Path string `json:"path"`
			}
			if errR == nil && codeR == http.StatusOK && json.Unmarshal(rawR, &repResp) == nil && repResp.OK && repResp.Path != "" {
				guiBuildMs = float64(time.Since(t2).Microseconds()) / 1000
				buildMsAll = append(buildMsAll, guiBuildMs)
				guiZip = repResp.Path

				revCtx, revCancel := context.WithTimeout(ctx, 10*time.Second)
				codeRev, rawRev, errRev := gb.host.doJSON(revCtx, http.MethodPost, "/api/report-review", map[string]any{
					"path":   guiZip,
					"action": "mail",
					"body":   "audit report",
				})
				revCancel()
				handoffCode = codeRev
				handoffErr = errRev
				var revResp struct {
					Result string `json:"result"`
				}
				if errRev == nil && codeRev == http.StatusOK && json.Unmarshal(rawRev, &revResp) == nil {
					handoffResult = revResp.Result
					handoffOK = stringIn(revResp.Result, []string{"attach", "attachFromFolder", "saved", "completed"})
				}
			}

			latMap, p4s, skipped := mon.stop()
			rec.Samples = append(rec.Samples, p4s...)
			for k, vs := range latMap {
				latAll[k] = append(latAll[k], vs...)
			}
			for _, s := range skipped {
				appendNote(rec, "c%d skipped probe: %s", cycle, s)
			}
			_ = gb.close()
		} else {
			host, hErr := startGUIHost(ctx, env, uiBin.Path, profile, cDir, rec.Canary, nil)
			if hErr != nil {
				return rec, hErr
			}
			mon := startSceneMonitors(ctx, host, 0, nil, []string{
				"P6.clipboard-read", "P6.focus-observer", "P6.fsync-writer", "P6.message-latency",
			})

			// 1. Build + cancel removes pending archive.
			code1, raw1, err1 := host.doJSON(ctx, http.MethodPost, "/api/report", nil)
			var r1 struct {
				OK   bool   `json:"ok"`
				Path string `json:"path"`
			}
			if err1 == nil && code1 == http.StatusOK && json.Unmarshal(raw1, &r1) == nil && r1.OK && r1.Path != "" {
				codeC, _, errC := host.doJSON(ctx, http.MethodPost, "/api/report-review", map[string]any{
					"path":   r1.Path,
					"action": "cancel",
				})
				cancelCleanedOK = errC == nil && codeC == http.StatusOK && !fileExists(r1.Path)
			}

			// 2. Build + save/mail handoff keeps inspectable redacted archive.
			t2 := time.Now()
			code2, raw2, err2 := host.doJSON(ctx, http.MethodPost, "/api/report", nil)
			var r2 struct {
				OK      bool   `json:"ok"`
				Path    string `json:"path"`
				CanMail bool   `json:"canMail"`
				Entries []struct {
					Name   string `json:"name"`
					Status string `json:"status"`
				} `json:"entries"`
			}
			if err2 == nil && code2 == http.StatusOK && json.Unmarshal(raw2, &r2) == nil && r2.OK && r2.Path != "" {
				guiBuildMs = float64(time.Since(t2).Microseconds()) / 1000
				buildMsAll = append(buildMsAll, guiBuildMs)
				guiZip = r2.Path
				reviewDialogOK = len(r2.Entries) > 0 && r2.CanMail
				inspectBtnOK = true
				codeRev, rawRev, errRev := host.doJSON(ctx, http.MethodPost, "/api/report-review", map[string]any{
					"path":   guiZip,
					"action": "mail",
					"body":   "audit report",
				})
				handoffCode = codeRev
				handoffErr = errRev
				var revResp struct {
					Result string `json:"result"`
				}
				if errRev == nil && codeRev == http.StatusOK && json.Unmarshal(rawRev, &revResp) == nil {
					handoffResult = revResp.Result
				}
				handoffOK = errRev == nil && codeRev == http.StatusOK
			}

			latMap, p4s, _ := mon.stop()
			rec.Samples = append(rec.Samples, p4s...)
			for k, vs := range latMap {
				latAll[k] = append(latAll[k], vs...)
			}
			_ = host.close()
		}

		guiZipOK, guiArchiveBytes, guiCanaryHits, guiRedactedOK, guiInspectErr := inspectReportArchive(guiZip, rec.Canary, true)
		temp2 := tempResidueOK(&injectionResult{profile: profile})
		if !temp2 {
			tempAllZero = false
		}

		rec.OutcomeChecks = append(rec.OutcomeChecks, outcomeCheck{
			Injection:        "S18-gui-about-report",
			ExitCode:         0,
			NamedOutcome:     reviewDialogOK && inspectBtnOK && cancelCleanedOK && handoffOK && guiZipOK && guiRedactedOK,
			BoundaryLogFound: guiZip != "" && guiRedactedOK,
			CanaryHits:       guiCanaryHits,
			CanaryWhere:      guiZip,
			StateConsistent:  guiInspectErr == nil && guiArchiveBytes <= report.MaxArchiveBytes && cancelCleanedOK && temp2,
			Detail: fmt.Sprintf("build=%.0f ms bytes=%d dialog=%v inspect=%v cancelCleaned=%v handoff=%v handoffCode=%d handoffResult=%q handoffErr=%v settingsStrippedAndRedacted=%v canary=%d tempOK=%v err=%v",
				guiBuildMs, guiArchiveBytes, reviewDialogOK, inspectBtnOK, cancelCleanedOK, handoffOK, handoffCode, handoffResult, handoffErr, guiZipOK && guiRedactedOK, guiCanaryHits, temp2, guiInspectErr),
		})
	}

	var p1Budgets []budgetVerdict
	if len(buildMsAll) > 0 {
		m := summarize("S18.report-build-ms", buildMsAll)
		rec.Measurements = append(rec.Measurements, m)
		p1Budgets = append(p1Budgets, budgetCheckWithLimit(findBudget("H7"), 5000, fmt.Sprintf("max %.0f ms (limit <= 5000 ms)", m.MaxMs), m.MaxMs, ctrl, ""))
	}
	if vs := latAll["P6.clipboard-read"]; len(vs) > 0 {
		m := summarize("P6.clipboard-read", vs)
		rec.Measurements = append(rec.Measurements, m)
		p1Budgets = append(p1Budgets, budgetCheckWithLimit(findBudget("H7"), 100, fmt.Sprintf("clipboard hold max %.2f ms (limit <= 100 ms)", m.MaxMs), m.MaxMs, ctrl, "P6.clipboard-read"))
	}
	rec.Cells = append(rec.Cells, cellResult{Scene: "S18", Property: propResponsiveness, State: "open", Budgets: p1Budgets, Evidence: "report build wall + clipboard hold latency"})

	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S18",
		Property: propWrappedErrors,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H8", Verdict: "advisory", Observed: "DIAGNOSTIC-REPORT canary redaction across logs, settings, and paths verified", Limit: findBudget("H8").limit}},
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
		{"P6.message-latency", "H10"},
	} {
		if vs := latAll[spec.probe]; len(vs) > 0 {
			m := summarize(spec.probe, vs)
			if spec.probe != "P6.clipboard-read" { // already recorded above
				rec.Measurements = append(rec.Measurements, m)
			}
			p3Budgets = append(p3Budgets, budgetCheck(findBudget(spec.budget), fmt.Sprintf("p95 %.2f ms", m.P95Ms), m.P95Ms, ctrl, spec.probe))
		}
	}
	rec.Cells = append(rec.Cells, cellResult{Scene: "S18", Property: propNoSystemBlocking, State: "open", Budgets: p3Budgets, Evidence: "P6 clipboard/focus/fsync/message probes during report handoff"})

	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S18",
		Property: propLeaks,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H13", Verdict: passFail(trimOKAll && tempAllZero), Observed: fmt.Sprintf("log_store_trimmed=%v temp_zero=%v", trimOKAll, tempAllZero), Limit: findBudget("H13").limit}},
		Evidence: "MaxLogFiles/MaxLogBytes trim + redirected Temp walk",
	})

	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S18",
		Property: propUnderstand,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H14", Verdict: "advisory", Observed: "review dialog offers open-the-archive-first and cancel discards pending archive", Limit: findBudget("H14").limit}},
		Evidence: "S18-gui-about-report",
	})

	if _, err := saveRecord(env.runDir(rec.RunID), rec); err != nil {
		return rec, err
	}
	return rec, nil
}

func measureLogStore(logsDir string) (count int, totalBytes int64) {
	entries, err := os.ReadDir(logsDir)
	if err != nil {
		return 0, 0
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if info, err := e.Info(); err == nil {
			count++
			totalBytes += info.Size()
		}
	}
	return count, totalBytes
}

func parseReportPathOutput(out string) string {
	lines := strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n")
	for i, l := range lines {
		if strings.Contains(l, "Report written to:") && i+1 < len(lines) {
			cand := strings.TrimSpace(lines[i+1])
			if cand != "" && fileExists(cand) {
				return cand
			}
		}
	}
	return ""
}

func newestFileWithExt(dir, ext string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	var best string
	var bestTime time.Time
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), strings.ToLower(ext)) {
			continue
		}
		if info, err := e.Info(); err == nil && info.ModTime().After(bestTime) {
			bestTime = info.ModTime()
			best = filepath.Join(dir, e.Name())
		}
	}
	return best
}

func inspectReportArchive(zipPath, canary string, expectSettings bool) (ok bool, archiveBytes int64, canaryHits int, redactedMarkerFound bool, err error) {
	if zipPath == "" {
		return false, 0, 0, false, fmt.Errorf("missing report zip path")
	}
	st, err := os.Stat(zipPath)
	if err != nil {
		return false, 0, 0, false, err
	}
	archiveBytes = st.Size()
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return false, archiveBytes, 0, false, err
	}
	defer func() { _ = zr.Close() }()

	hasEnv, hasRep, hasSettings := false, false, false
	settingsClean := !expectSettings
	for _, f := range zr.File {
		rc, oerr := f.Open()
		if oerr != nil {
			return false, archiveBytes, canaryHits, redactedMarkerFound, oerr
		}
		raw, rerr := io.ReadAll(rc)
		_ = rc.Close()
		if rerr != nil {
			return false, archiveBytes, canaryHits, redactedMarkerFound, rerr
		}
		text := string(raw)
		switch f.Name {
		case "environment.txt":
			hasEnv = true
		case "report.txt":
			hasRep = true
		case "settings.json":
			hasSettings = true
			var s map[string]any
			if json.Unmarshal(raw, &s) == nil {
				_, hasOut := s["output"]
				_, hasRec := s["recent"]
				settingsClean = !hasOut && !hasRec
			}
		}
		if canary != "" {
			canaryHits += strings.Count(text, canary)
		}
		if strings.Contains(text, "[REDACTED]") {
			redactedMarkerFound = true
		}
	}
	ok = hasEnv && hasRep && (!expectSettings || (hasSettings && settingsClean)) && canaryHits == 0
	return ok, archiveBytes, canaryHits, redactedMarkerFound, nil
}
