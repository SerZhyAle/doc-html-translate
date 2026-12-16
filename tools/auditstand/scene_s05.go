// scene_s05.go implements S05 convert-scan-ocr (Phase 2 step 02.03 OCR half):
//   - Requires real Tesseract (refuses with exit 2 if absent)
//   - Fresh Level-B profile per cycle so %LOCALAPPDATA%\doc-html-translate\tessdata starts empty:
//     1) S05-tessdata-download: `-ocr-download fra` over live network, verifying pack install + zero .tmp residue
//     2) S05-pdf-scan-ocr: `pdf-scan.pdf -ocr -ocr-lang eng` with plate check
//     3) S05-img-photo-ocr: `img-photo.png -ocr -ocr-lang eng+fra` (bundled eng + downloaded fra staging)
//     4) S05-ocr-best-effort-midbook: `epub-ocr-halfimage.epub -ocr` (best-effort mid-book failure never aborts)
//     5) S05-gui-ocr-load: GUI conversion of `pdf-scan.pdf` with OCR enabled, measuring H1/H2/H3 + H10 probes.

package main

import (
	"context"
	"doc-html-translate/internal/ocr"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var s05LocateTesseract = locateS05Tesseract

func locateS05Tesseract() string {
	if p, err := ocr.Locate(); err == nil && p != "" {
		return p
	}
	for _, cand := range []string{
		`C:\Program Files\Tesseract-OCR\tesseract.exe`,
		`C:\Program Files (x86)\Tesseract-OCR\tesseract.exe`,
	} {
		if fileExists(cand) {
			return cand
		}
	}
	return ""
}

func runSceneS05(env *runEnv, ctx context.Context, cycles int) (*record, error) {
	rec, err := newSceneRecord(env, "S05")
	if err != nil {
		return nil, err
	}
	tessBin := s05LocateTesseract()
	if tessBin == "" {
		return rec, cannotVerify(fmt.Errorf("tesseract not found on PATH or standard install path; install Tesseract before running S05"))
	}
	var tessEnv []string
	if _, lerr := ocr.Locate(); lerr != nil {
		tessEnv = []string{"DOCHT_TESSERACT=" + tessBin}
	}

	var uiBin binaryID
	if ui, uerr := env.resolveUI(); uerr == nil {
		uiBin = ui
		rec.Binaries["ui"] = uiBin
	}

	pdfScan := filepath.Join(env.fixturesDir, "pdf-scan.pdf")
	imgPhoto := filepath.Join(env.fixturesDir, "img-photo.png")
	epubHalf := filepath.Join(env.fixturesDir, "epub-ocr-halfimage.epub")
	for _, p := range []string{pdfScan, imgPhoto, epubHalf} {
		if !fileExists(p) {
			return rec, cannotVerify(fmt.Errorf("S05 required fixture absent: %s", p))
		}
	}

	runDir := env.runDir(rec.RunID)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return nil, err
	}
	ctrl := latestControl(env)

	latAll := map[string][]float64{}
	var keyMsAll []float64
	tempAllZero := true

	for cycle := 1; cycle <= cycles; cycle++ {
		cDir := filepath.Join(runDir, fmt.Sprintf("c%d", cycle))
		profile := filepath.Join(cDir, "profile")
		if err := os.MkdirAll(cDir, 0o755); err != nil {
			return rec, err
		}

		// 1. On-demand tessdata download (`fra`) into a fresh profile while citizen probes run.
		dlCtx, dlCancel := context.WithTimeout(ctx, 90*time.Second)
		rDL, cDL, err := runWithCitizenProbes(dlCtx, env, rec.Binaries["app"].Path,
			[]string{"-ocr-download", "fra", "-ui-lang", "en"},
			execOptions{ProfileDir: profile, Dir: cDir, ExtraEnv: tessEnv}, rec.Canary,
			s05CitizenProbes)
		dlCancel()
		for k, vs := range cDL {
			latAll[k] = append(latAll[k], vs...)
		}
		if err != nil {
			return rec, err
		}
		tessDir := filepath.Join(profile, "LocalAppData", "doc-html-translate", "tessdata")
		fraPath := filepath.Join(tessDir, "fra.traineddata")
		fraInfo, fraErr := os.Stat(fraPath)
		fraPresent := fraErr == nil && fraInfo.Size() > 0
		tessLeftover := listTempSuffixFiles(tessDir, ".tmp")
		tempDL := tempResidueOK(&injectionResult{profile: profile}) && len(tessLeftover) == 0
		if !tempDL {
			tempAllZero = false
		}
		hitsDL, whereDL := checkLogsForCanary(profile, rec.Canary)
		if n := strings.Count(rDL.combinedTail, rec.Canary); n > 0 {
			hitsDL += n
			whereDL = appendWhere(whereDL, "console")
		}
		dlBoundary := strings.Contains(rDL.combinedTail, "Installed into") && fraPresent
		rec.OutcomeChecks = append(rec.OutcomeChecks, outcomeCheck{
			Injection:        "S05-tessdata-download",
			ExitCode:         rDL.ExitCode,
			NamedOutcome:     rDL.ExitCode == 0 && fraPresent,
			BoundaryLogFound: dlBoundary,
			CanaryHits:       hitsDL,
			CanaryWhere:      whereDL,
			StateConsistent:  fraPresent && tempDL && rDL.ExitCode == 0,
			Detail: fmt.Sprintf("exit=%d wall=%.0f ms fraPresent=%v tessTmp=%d tempOK=%v",
				rDL.ExitCode, rDL.WallMs, fraPresent, len(tessLeftover), tempDL),
		})
		rec.Samples = append(rec.Samples, rDL.P4Samples...)

		// 2. Scanned PDF with -ocr -ocr-lang eng.
		outPDF := filepath.Join(cDir, "out-pdf-scan")
		pdfCtx, pdfCancel := context.WithTimeout(ctx, 90*time.Second)
		rPDF, cPDF, err := runWithCitizenProbes(pdfCtx, env, rec.Binaries["app"].Path,
			[]string{pdfScan, "-noopen", "-ui-lang", "en", "-ocr", "-ocr-lang", "eng", "-folder", outPDF},
			execOptions{ProfileDir: profile, Dir: cDir, ExtraEnv: tessEnv}, rec.Canary,
			s05CitizenProbes)
		pdfCancel()
		for k, vs := range cPDF {
			latAll[k] = append(latAll[k], vs...)
		}
		if err != nil {
			return rec, err
		}
		_, pdfComplete, pdfCErr := completionOf(outPDF)
		pdfPlates := countOCRPlates(outPDF)
		tempPDF := tempResidueOK(&injectionResult{profile: profile})
		if !tempPDF {
			tempAllZero = false
		}
		pdfLogOK := strings.Contains(rPDF.combinedTail, "OCR overlay") && strings.Contains(rPDF.combinedTail, "Done.")
		if lp, lerr := findRunLog(profile); lerr == nil {
			pdfLogOK = pdfLogOK && fileContainsAny(lp, []string{"OCR overlay"}) && fileContainsAny(lp, []string{"Done."})
		} else {
			pdfLogOK = false
		}
		hitsPDF, wherePDF := checkLogsForCanary(profile, rec.Canary)
		if n := strings.Count(rPDF.combinedTail, rec.Canary); n > 0 {
			hitsPDF += n
			wherePDF = appendWhere(wherePDF, "console")
		}
		rec.OutcomeChecks = append(rec.OutcomeChecks, outcomeCheck{
			Injection:        "S05-pdf-scan-ocr",
			ExitCode:         rPDF.ExitCode,
			NamedOutcome:     rPDF.ExitCode == 0 && pdfComplete && pdfPlates > 0,
			BoundaryLogFound: pdfLogOK,
			CanaryHits:       hitsPDF,
			CanaryWhere:      wherePDF,
			StateConsistent:  pdfCErr == nil && pdfComplete && tempPDF && rPDF.ExitCode == 0,
			Detail: fmt.Sprintf("exit=%d wall=%.0f ms complete=%v plates=%d tempOK=%v",
				rPDF.ExitCode, rPDF.WallMs, pdfComplete, pdfPlates, tempPDF),
		})
		rec.Samples = append(rec.Samples, rPDF.P4Samples...)

		// 3. Standalone image with forced OCR and union lang eng+fra.
		outImg := filepath.Join(cDir, "out-img-photo")
		imgCtx, imgCancel := context.WithTimeout(ctx, 90*time.Second)
		rImg, cImg, err := runWithCitizenProbes(imgCtx, env, rec.Binaries["app"].Path,
			[]string{imgPhoto, "-noopen", "-ui-lang", "en", "-ocr", "-ocr-lang", "eng+fra", "-folder", outImg},
			execOptions{ProfileDir: profile, Dir: cDir, ExtraEnv: tessEnv}, rec.Canary,
			s05CitizenProbes)
		imgCancel()
		for k, vs := range cImg {
			latAll[k] = append(latAll[k], vs...)
		}
		if err != nil {
			return rec, err
		}
		_, imgComplete, imgCErr := completionOf(outImg)
		imgPlates := countOCRPlates(outImg)
		tempImg := tempResidueOK(&injectionResult{profile: profile})
		if !tempImg {
			tempAllZero = false
		}
		imgLogOK := strings.Contains(rImg.combinedTail, "OCR overlay") && strings.Contains(rImg.combinedTail, "Done.")
		if lp, lerr := findRunLog(profile); lerr == nil {
			imgLogOK = imgLogOK && fileContainsAny(lp, []string{"OCR overlay"}) && fileContainsAny(lp, []string{"Done."})
		} else {
			imgLogOK = false
		}
		hitsImg, whereImg := checkLogsForCanary(profile, rec.Canary)
		if n := strings.Count(rImg.combinedTail, rec.Canary); n > 0 {
			hitsImg += n
			whereImg = appendWhere(whereImg, "console")
		}
		rec.OutcomeChecks = append(rec.OutcomeChecks, outcomeCheck{
			Injection:        "S05-img-photo-ocr",
			ExitCode:         rImg.ExitCode,
			NamedOutcome:     rImg.ExitCode == 0 && imgComplete,
			BoundaryLogFound: imgLogOK,
			CanaryHits:       hitsImg,
			CanaryWhere:      whereImg,
			StateConsistent:  imgCErr == nil && imgComplete && tempImg && rImg.ExitCode == 0,
			Detail: fmt.Sprintf("exit=%d wall=%.0f ms complete=%v plates=%d tempOK=%v",
				rImg.ExitCode, rImg.WallMs, imgComplete, imgPlates, tempImg),
		})
		rec.Samples = append(rec.Samples, rImg.P4Samples...)

		// 4. Best-effort OCR mid-book failure: one broken image must never abort the book.
		outHalf := filepath.Join(cDir, "out-halfimage")
		halfCtx, halfCancel := context.WithTimeout(ctx, 90*time.Second)
		rHalf, err := env.execApp(halfCtx, rec.Binaries["app"].Path,
			[]string{epubHalf, "-noopen", "-ui-lang", "en", "-ocr", "-folder", outHalf},
			execOptions{ProfileDir: profile, Dir: cDir, ExtraEnv: tessEnv}, rec.Canary)
		halfCancel()
		if err != nil {
			return rec, err
		}
		_, halfComplete, halfCErr := completionOf(outHalf)
		tempHalf := tempResidueOK(&injectionResult{profile: profile})
		if !tempHalf {
			tempAllZero = false
		}
		mHalf := overlaidRe.FindStringSubmatch(rHalf.combinedTail)
		bestEffortOK := mHalf != nil && mHalf[1] != "0" && mHalf[2] == "1" && strings.Contains(rHalf.combinedTail, "OCR failed on page2.png")
		hitsHalf, whereHalf := checkLogsForCanary(profile, rec.Canary)
		rec.OutcomeChecks = append(rec.OutcomeChecks, outcomeCheck{
			Injection:        "S05-ocr-best-effort-midbook",
			ExitCode:         rHalf.ExitCode,
			NamedOutcome:     rHalf.ExitCode == 0 && halfComplete && bestEffortOK,
			BoundaryLogFound: bestEffortOK && strings.Contains(rHalf.combinedTail, "Done."),
			CanaryHits:       hitsHalf,
			CanaryWhere:      whereHalf,
			StateConsistent:  halfCErr == nil && halfComplete && tempHalf && rHalf.ExitCode == 0,
			Detail: fmt.Sprintf("exit=%d wall=%.0f ms complete=%v bestEffort=%v tempOK=%v",
				rHalf.ExitCode, rHalf.WallMs, halfComplete, bestEffortOK, tempHalf),
		})
		rec.Samples = append(rec.Samples, rHalf.P4Samples...)

		// 5. GUI OCR load (P1/P2/P3/H10): instrumented browser when -allow-key-inject, else headless GUI host.
		if uiBin.Path != "" {
			guiOut := filepath.Join(cDir, "out-gui-ocr")
			guiProfile := filepath.Join(cDir, "profile-gui")
			if allowKeyInject {
				browserProfile := filepath.Join(cDir, "browser-profile")
				g, gErr := startGUIBrowser(ctx, env, uiBin.Path, guiProfile, browserProfile, cDir, rec.Canary, tessEnv)
				if gErr != nil {
					return rec, gErr
				}
				_ = g.dismissAssocPromptIfVisible(ctx, guiProfile)
				mon := startSceneMonitors(ctx, g.host, g.hwnd, g.probe, s05CitizenProbes)
				outJSON, _ := json.Marshal(guiOut)
				pathsJSON, _ := json.Marshal([]string{pdfScan})
				startExpr := fmt.Sprintf(`(()=>{
					document.getElementById('outputFolder').value = %s;
					document.getElementById('chkNoOpen').checked = true;
					document.getElementById('chkOCR').checked = true;
					addPickedPaths(%s);
					document.getElementById('btnRun').click();
					return true;
				})()`, string(outJSON), string(pathsJSON))
				if _, eErr := g.probe.evalBool(ctx, startExpr); eErr != nil {
					_, _, _ = mon.stop()
					g.close()
					return rec, fmt.Errorf("S05 GUI enqueue/run failed: %w", eErr)
				}
				if p3Ms, _, p3Err := measureP3KeyReaction(ctx, g.probe, g.hwnd); p3Err == nil {
					keyMsAll = append(keyMsAll, p3Ms)
				} else {
					appendNote(rec, "c%d P3 key probe: %v", cycle, p3Err)
				}
				_ = g.probe.waitCondition(ctx, `(typeof runInFlight !== 'undefined' && runInFlight) || ((document.getElementById('logArea')?.textContent || '').trim().length > 0)`, 3*time.Second)
				waitErr := g.probe.waitCondition(ctx, `typeof runInFlight !== 'undefined' && !runInFlight && !queueBusy && (document.getElementById('logArea')?.textContent || '').trim().length > 0`, 90*time.Second)
				logLen, _ := g.probe.evalString(ctx, `String((document.getElementById('logArea')?.textContent || '').trim().length)`)
				latMap, p4s, skipped := mon.stop()
				rec.Samples = append(rec.Samples, p4s...)
				for k, vs := range latMap {
					latAll[k] = append(latAll[k], vs...)
				}
				for _, s := range skipped {
					appendNote(rec, "c%d skipped probe: %s", cycle, s)
				}
				survivors := g.close()
				_, guiComplete, guiCErr := completionOf(guiOut)
				tempGUI := tempResidueOK(&injectionResult{profile: guiProfile})
				if !tempGUI {
					tempAllZero = false
				}
				hitsGUI, whereGUI := checkLogsForCanary(guiProfile, rec.Canary)
				rec.OutcomeChecks = append(rec.OutcomeChecks, outcomeCheck{
					Injection:        "S05-gui-ocr-load",
					ExitCode:         0,
					NamedOutcome:     waitErr == nil && guiComplete,
					BoundaryLogFound: waitErr == nil && guiComplete,
					CanaryHits:       hitsGUI,
					CanaryWhere:      whereGUI,
					StateConsistent:  guiCErr == nil && guiComplete && tempGUI && len(survivors) == 0,
					Detail:           fmt.Sprintf("waitErr=%v logLen=%s complete=%v tempOK=%v survivors=%d", waitErr, logLen, guiComplete, tempGUI, len(survivors)),
				})
			} else {
				host, hErr := startGUIHost(ctx, env, uiBin.Path, guiProfile, cDir, rec.Canary, tessEnv)
				if hErr != nil {
					return rec, hErr
				}
				mon := startSceneMonitors(ctx, host, 0, nil, s05CitizenProbes)
				resp, rErr := host.startRunStream(ctx, map[string]any{
					"input":  pdfScan,
					"output": guiOut,
					"noOpen": true,
					"ocr":    true,
					"uiLang": "en",
				})
				var endState string
				if rErr == nil {
					ch := make(chan string, 128)
					go readStreamLines(resp.Body, ch)
					for l := range ch {
						if st, ok := parseEndLineState(l); ok {
							endState = st
						}
					}
					_ = resp.Body.Close()
				}
				latMap, p4s, _ := mon.stop()
				rec.Samples = append(rec.Samples, p4s...)
				for k, vs := range latMap {
					latAll[k] = append(latAll[k], vs...)
				}
				survivors := host.close()
				_, guiComplete, guiCErr := completionOf(guiOut)
				tempGUI := tempResidueOK(&injectionResult{profile: guiProfile})
				if !tempGUI {
					tempAllZero = false
				}
				hitsGUI, whereGUI := checkLogsForCanary(guiProfile, rec.Canary)
				rec.OutcomeChecks = append(rec.OutcomeChecks, outcomeCheck{
					Injection:        "S05-gui-ocr-load",
					ExitCode:         0,
					NamedOutcome:     rErr == nil && endState == "done" && guiComplete,
					BoundaryLogFound: endState == "done",
					CanaryHits:       hitsGUI,
					CanaryWhere:      whereGUI,
					StateConsistent:  guiCErr == nil && guiComplete && tempGUI && len(survivors) == 0,
					Detail:           fmt.Sprintf("endState=%q complete=%v tempOK=%v survivors=%d", endState, guiComplete, tempGUI, len(survivors)),
				})
			}
		}
	}

	var p1Budgets []budgetVerdict
	if vs := latAll["P2.host"]; len(vs) > 0 {
		m := summarize("P2.host", vs)
		rec.Measurements = append(rec.Measurements, m)
		v := budgetCheckWithLimit(findBudget("H1"), 500, fmt.Sprintf("p95 %.2f ms, max %.2f ms", m.P95Ms, m.MaxMs), m.P95Ms, ctrl, "P2.host")
		if m.MaxMs > 5000 {
			v.Verdict = "fail"
			rec.Findings = append(rec.Findings, runFinding{Severity: "P1", Proof: "L", Budget: "H1", Detail: fmt.Sprintf("GUI host ping max %.1f ms breached 5 s watchdog tick under OCR load", m.MaxMs)})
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
		p1Budgets = append(p1Budgets, budgetVerdict{ID: "H3", Verdict: "advisory", Observed: "P3 key probe not executed (requires -allow-key-inject)", Limit: findBudget("H3").limit})
	}
	rec.Cells = append(rec.Cells, cellResult{Scene: "S05", Property: propResponsiveness, State: "open", Budgets: p1Budgets, Evidence: "P1/P2/P3 under OCR load"})

	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S05",
		Property: propWrappedErrors,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H8", Verdict: "advisory", Observed: "tessdata download, pdf-scan OCR, img-photo OCR, and mid-book best-effort failure checked", Limit: findBudget("H8").limit}},
		Evidence: fmt.Sprintf("%d outcome checks", len(rec.OutcomeChecks)),
	})

	p3Budgets := citizenBudgets(rec, latAll, ctrl)

	rec.Cells = append(rec.Cells, cellResult{Scene: "S05", Property: propNoSystemBlocking, State: "open", Budgets: p3Budgets, Evidence: "P6 probes during tessdata download and OCR"})

	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S05",
		Property: propLeaks,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H13", Verdict: passFail(tempAllZero), Observed: fmt.Sprintf("temp_and_tessdata_tmp_zero=%v", tempAllZero), Limit: findBudget("H13").limit}},
		Evidence: "redirected Temp + tessdata .tmp sweep",
	})

	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S05",
		Property: propUnderstand,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H14", Verdict: "advisory", Observed: "OCR overlay output plates and mid-book warning wording verified", Limit: findBudget("H14").limit}},
		Evidence: fmt.Sprintf("%d outcome checks", len(rec.OutcomeChecks)),
	})

	if _, err := saveRecord(env.runDir(rec.RunID), rec); err != nil {
		return rec, err
	}
	return rec, nil
}

func runWithCitizenProbes(ctx context.Context, env *runEnv, bin string, args []string, opts execOptions, canary string, probeNames []string) (*execResult, map[string][]float64, error) {
	lat := map[string][]float64{}
	var mu sync.Mutex
	var errs []string
	pCtx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	for _, name := range probeNames {
		p, ok := probeByName(name)
		if !ok {
			continue
		}
		if avail, _ := p.available(); !avail {
			continue
		}
		wg.Add(1)
		go func(name string, fn func(context.Context, time.Duration, func(float64)) error) {
			defer wg.Done()
			if perr := fn(pCtx, 0, func(ms float64) {
				mu.Lock()
				lat[name] = append(lat[name], ms)
				mu.Unlock()
			}); perr != nil {
				mu.Lock()
				errs = append(errs, name+": "+perr.Error())
				mu.Unlock()
			}
		}(name, p.run)
	}
	res, err := env.execApp(ctx, bin, args, opts, canary)
	cancel()
	wg.Wait()
	if len(errs) > 0 && err == nil {
		err = cannotVerify(fmt.Errorf("citizen probe failed: %s", strings.Join(errs, "; ")))
	}
	return res, lat, err
}

func countOCRPlates(outDir string) int {
	count := 0
	for _, f := range listFiles(outDir) {
		low := strings.ToLower(f)
		if !strings.HasSuffix(low, ".html") && !strings.HasSuffix(low, ".xhtml") {
			continue
		}
		if b, err := os.ReadFile(f); err == nil {
			count += strings.Count(string(b), "data-ocr-mode")
		}
	}
	return count
}

func listTempSuffixFiles(dir, suffix string) []string {
	var out []string
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), suffix) {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out
}

func appendWhere(existing, extra string) string {
	if existing == "" {
		return extra
	}
	return existing + ", " + extra
}
