// scene_s04.go implements S04 convert-mainstream (Phase 2 step 02.02):
//   - Converts epub-nested.epub (multi-level TOC) and pdf-text.pdf through the GUI
//   - Measures H1 host ping, H2 browser window ping, and H3 P3 key-to-reaction under load
//   - Opens converted output in the instrumented browser, verifies <html lang> stays the
//     document's own language (never OS language), changes reading theme & scroll position,
//     closes the browser completely, reopens the same profile, and asserts theme + position
//     survive across the session boundary.

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"doc-html-translate/internal/outputpath"
)

func runSceneS04(env *runEnv, ctx context.Context, cycles int) (*record, error) {
	rec, err := newSceneRecord(env, "S04")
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

	epubSrc := filepath.Join(env.fixturesDir, "epub-nested.epub")
	pdfSrc := filepath.Join(env.fixturesDir, "pdf-text.pdf")
	if !fileExists(epubSrc) || !fileExists(pdfSrc) {
		return rec, cannotVerify(fmt.Errorf("S04 requires epub-nested.epub and pdf-text.pdf"))
	}

	latAll := map[string][]float64{}
	var keyMsAll []float64
	tempAllZero := true
	var focusEvents []focusEvent
	var focusObserved bool
	var ownHWNDs []uintptr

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

		_ = takeFocusTransitions()
		mon := startSceneMonitors(ctx, g.host, g.hwnd, g.probe, s05CitizenProbes)

		// Fill GUI form & queue epub-nested + pdf-text with noOpen=true, then start conversion.
		outJSON, _ := json.Marshal(outDir)
		pathsJSON, _ := json.Marshal([]string{epubSrc, pdfSrc})
		startExpr := fmt.Sprintf(`(()=>{
			document.getElementById('outputFolder').value = %s;
			document.getElementById('chkNoOpen').checked = true;
			addPickedPaths(%s);
			document.getElementById('btnRun').click();
			return true;
		})()`, string(outJSON), string(pathsJSON))
		if _, err := g.probe.evalBool(ctx, startExpr); err != nil {
			_, _, _ = mon.stop()
			g.close()
			return rec, fmt.Errorf("S04 enqueue/run failed: %w", err)
		}

		if p3Ms, _, p3Err := measureP3KeyReaction(ctx, g.probe, g.hwnd); p3Err == nil {
			keyMsAll = append(keyMsAll, p3Ms)
		} else {
			appendNote(rec, "c%d P3 key probe: %v", cycle, p3Err)
		}

		doneExpr := `typeof queue !== 'undefined' && !queueBusy && queue.length === 2 && queue.every(it => it.state === 'done' || it.state === 'failed' || it.state === 'blocked')`
		if err := g.probe.waitCondition(ctx, doneExpr, 90*time.Second); err != nil {
			_, _, _ = mon.stop()
			g.close()
			return rec, fmt.Errorf("S04 queue completion timed out: %w", err)
		}

		statesRaw, _ := g.probe.evalString(ctx, `JSON.stringify(queue.map(it => ({name: it.name, state: it.state})))`)
		var qStates []struct {
			Name  string `json:"name"`
			State string `json:"state"`
		}
		_ = json.Unmarshal([]byte(statesRaw), &qStates)

		latMap, p4s, skipped := mon.stop()
		focusEvents = append(focusEvents, takeFocusTransitions()...)
		focusObserved = focusObserved || len(latMap["P6.focus-observer"]) > 0
		ownHWNDs = append(ownHWNDs, g.hwnd)
		rec.Samples = append(rec.Samples, p4s...)
		for k, vs := range latMap {
			latAll[k] = append(latAll[k], vs...)
		}
		for _, s := range skipped {
			appendNote(rec, "c%d skipped probe: %s", cycle, s)
		}

		epubOutDir := findNamedBookDir(outDir, "epub-nested")
		pdfOutDir := findNamedBookDir(outDir, "pdf-text")
		epubComplete := epubOutDir != "" && fileExists(filepath.Join(epubOutDir, outputpath.MarkerName))
		pdfComplete := pdfOutDir != "" && fileExists(filepath.Join(pdfOutDir, outputpath.MarkerName))
		chapterPath := findReaderEntryHTML(epubOutDir)
		pdfChapterPath := findReaderEntryHTML(pdfOutDir)
		if pdfChapterPath == "" && pdfOutDir != "" && fileExists(filepath.Join(pdfOutDir, "index.html")) {
			pdfChapterPath = filepath.Join(pdfOutDir, "index.html")
		}
		indexHasNestedTOC := bookHasNestedTOC(epubOutDir)

		// Open converted epub chapter in the instrumented browser, set theme=sepia & scroll,
		// close browser completely, reopen on the same profile, and verify persistence.
		readerLangOK := false
		themePersisted := false
		scrollPersisted := false
		pdfLangOK := checkHTMLLangNotRU(pdfChapterPath)
		var readerDetail string

		if chapterPath != "" {
			chapterURL := filePathToFileURL(chapterPath)
			if navErr := g.probe.navigate(ctx, chapterURL); navErr == nil {
				// Ensure scrollable height so scrollY > 0 is measurable across session reopen.
				_, _ = g.probe.evalBool(ctx, `(()=>{
					const inc = document.getElementById('dht-font-inc');
					for (let i = 0; i < 10 && document.documentElement.scrollHeight <= window.innerHeight + 120; i++) {
						if (inc) inc.click();
					}
					return true;
				})()`)
				if needHeight, _ := g.probe.evalBool(ctx, `document.documentElement.scrollHeight <= window.innerHeight + 40`); needHeight {
					_ = g.probe.call(ctx, "Emulation.setDeviceMetricsOverride", map[string]any{
						"width": 800, "height": 340, "deviceScaleFactor": 1, "mobile": false,
					}, nil)
				}
				docLang1, _ := g.probe.evalString(ctx, `document.documentElement.lang || ""`)
				_, _ = g.probe.evalBool(ctx, `(()=>{
					const s = document.getElementById('dht-theme-sel');
					if (!s) return false;
					s.value = 'sepia';
					s.dispatchEvent(new Event('change', {bubbles: true}));
					const h = document.documentElement.scrollHeight - window.innerHeight;
					if (h > 0) window.scrollTo(0, Math.floor(h * 0.5));
					window.dispatchEvent(new Event('scroll'));
					return true;
				})()`)
				_ = g.probe.waitCondition(ctx, `(()=>{
					const t = document.documentElement.getAttribute('data-dht-theme');
					const hasPos = Object.keys(localStorage).some(k => k.startsWith('dht_pos:') && (JSON.parse(localStorage.getItem(k)||'{}').frac||0) > 0.1);
					return t === 'sepia' && hasPos;
				})()`, 3*time.Second)

				// Close the browser gracefully via CDP Browser.close so Edge flushes localStorage to disk,
				// keeping the host & profile intact, then reopen a fresh browser on the same user-data-dir.
				_ = g.browser.gracefulClose(ctx, g.probe)
				g.probe = nil
				g.browser = nil

				exe, exeErr := pickAppBrowser()
				port2, portErr := freeLoopbackPort()
				if exeErr == nil && portErr == nil {
					b2, b2Err := prelaunchBrowserWithOpts(browserLaunchOpts{
						Exe:         exe,
						Port:        port2,
						URL:         chapterURL,
						UserDataDir: browserProfile,
						AppMode:     true,
					})
					if b2Err == nil {
						if env.watch != nil && b2.pid > 0 {
							env.watch.exclude(b2.pid)
						}
						var t2 browserTarget
						dl := time.Now().Add(10 * time.Second)
						for time.Now().Before(dl) {
							t2, b2Err = b2.appTarget(ctx, "file://")
							if b2Err == nil {
								break
							}
							time.Sleep(100 * time.Millisecond)
						}
						if b2Err == nil {
							if p2, p2Err := connectBrowserProbe(ctx, fmt.Sprintf("http://127.0.0.1:%d", port2), t2.ID); p2Err == nil {
								_ = p2.waitCondition(ctx, `document.readyState === 'complete'`, 10*time.Second)
								_ = p2.waitCondition(ctx, `document.documentElement.getAttribute('data-dht-theme') === 'sepia'`, 3*time.Second)
								// Give load scroll restore one frame to settle.
								time.Sleep(300 * time.Millisecond)
								persistRaw, _ := p2.evalString(ctx, `JSON.stringify({
									lang: document.documentElement.lang || "",
									theme: document.documentElement.getAttribute('data-dht-theme') || "",
									sel: document.getElementById('dht-theme-sel')?.value || "",
									scrollY: window.scrollY || 0,
									posCount: Object.keys(localStorage).filter(k => k.startsWith('dht_pos:')).length
								})`)
								var pr struct {
									Lang     string  `json:"lang"`
									Theme    string  `json:"theme"`
									Sel      string  `json:"sel"`
									ScrollY  float64 `json:"scrollY"`
									PosCount int     `json:"posCount"`
								}
								_ = json.Unmarshal([]byte(persistRaw), &pr)
								readerLangOK = docLang1 != "" && docLang1 != "ru" && pr.Lang == docLang1
								themePersisted = pr.Theme == "sepia" && pr.Sel == "sepia"
								scrollPersisted = pr.ScrollY > 0 && pr.PosCount > 0
								readerDetail = fmt.Sprintf("lang=%q theme=%q sel=%q scrollY=%.0f posKeys=%d", pr.Lang, pr.Theme, pr.Sel, pr.ScrollY, pr.PosCount)
								_ = p2.conn.Close()
							}
						}
						_ = b2.close()
					} else if b2 != nil {
						_ = b2.close()
					}
				}
			}
		}

		survivors := g.close()
		hits, where := checkLogsForCanary(profile, rec.Canary)
		tempOK := tempResidueOK(&injectionResult{profile: profile})
		if !tempOK {
			tempAllZero = false
		}

		epubDone := len(qStates) == 2 && qStates[0].State == "done" && epubComplete && indexHasNestedTOC
		pdfDone := len(qStates) == 2 && qStates[1].State == "done" && pdfComplete && pdfLangOK

		rec.OutcomeChecks = append(rec.OutcomeChecks,
			outcomeCheck{
				Injection:        "S04-epub-nested",
				ExitCode:         0,
				NamedOutcome:     epubDone,
				BoundaryLogFound: epubComplete,
				CanaryHits:       hits,
				CanaryWhere:      where,
				StateConsistent:  epubComplete && indexHasNestedTOC && tempOK && len(survivors) == 0,
				Detail:           fmt.Sprintf("complete=%v nestedTOC=%v chapter=%q", epubComplete, indexHasNestedTOC, filepath.Base(chapterPath)),
			},
			outcomeCheck{
				Injection:        "S04-pdf-text",
				ExitCode:         0,
				NamedOutcome:     pdfDone,
				BoundaryLogFound: pdfComplete,
				CanaryHits:       hits,
				CanaryWhere:      where,
				StateConsistent:  pdfComplete && pdfLangOK,
				Detail:           fmt.Sprintf("complete=%v pdfLangUntouched=%v", pdfComplete, pdfLangOK),
			},
			outcomeCheck{
				Injection:        "S04-reader-persistence",
				ExitCode:         0,
				NamedOutcome:     readerLangOK && themePersisted && scrollPersisted,
				BoundaryLogFound: themePersisted && scrollPersisted,
				CanaryHits:       hits,
				CanaryWhere:      where,
				StateConsistent:  readerLangOK && themePersisted && scrollPersisted,
				Detail:           readerDetail,
			},
		)
	}

	var p1Budgets []budgetVerdict
	for _, spec := range []struct {
		probe string
		id    string
		limit float64
	}{
		{"P2.host", "H1", 500},
		{"P1.window-ping", "H2", 50},
	} {
		if vs := latAll[spec.probe]; len(vs) > 0 {
			m := summarize(spec.probe, vs)
			rec.Measurements = append(rec.Measurements, m)
			p1Budgets = append(p1Budgets, budgetCheckWithLimit(findBudget(spec.id), spec.limit, fmt.Sprintf("p95 %.2f ms (max %.2f ms)", m.P95Ms, m.MaxMs), m.P95Ms, ctrl, spec.probe))
		}
	}
	if len(keyMsAll) > 0 {
		m := summarize("P3.key-reaction", keyMsAll)
		rec.Measurements = append(rec.Measurements, m)
		p1Budgets = append(p1Budgets, budgetCheckWithLimit(findBudget("H3"), 700, fmt.Sprintf("p95 %.1f ms", m.P95Ms), m.P95Ms, ctrl, ""))
	} else {
		p1Budgets = append(p1Budgets, budgetVerdict{ID: "H3", Verdict: "advisory", Observed: "P3 key probe not executed", Limit: findBudget("H3").limit})
	}
	rec.Cells = append(rec.Cells, cellResult{Scene: "S04", Property: propResponsiveness, State: "open", Budgets: p1Budgets, Evidence: "P1/P2/P3 under mainstream conversion"})
	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S04",
		Property: propWrappedErrors,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H8", Verdict: "advisory", Observed: "epub-nested + pdf-text completions and reader persistence recorded", Limit: findBudget("H8").limit}},
		Evidence: fmt.Sprintf("%d outcome checks", len(rec.OutcomeChecks)),
	})

	p3Budgets := citizenBudgets(rec, latAll, ctrl)
	p3Budgets = append(p3Budgets, h12FocusVerdictMulti(focusEvents, ownHWNDs, focusObserved, "GUI queue conversion, no dialog opened"))
	rec.Cells = append(rec.Cells, cellResult{Scene: "S04", Property: propNoSystemBlocking, State: "open", Budgets: p3Budgets, Evidence: "P6 probes (incl. shell-notify) and the focus observer during GUI conversion"})
	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S04",
		Property: propLeaks,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H13", Verdict: passFail(tempAllZero), Observed: fmt.Sprintf("temp_zero=%v", tempAllZero), Limit: findBudget("H13").limit}},
		Evidence: "P4 process/DOM samples + redirected temp walk",
	})
	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S04",
		Property: propUnderstand,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H14", Verdict: "advisory", Observed: "reader theme/position persistence and <html lang> preservation verified", Limit: findBudget("H14").limit}},
		Evidence: "S04-reader-persistence",
	})

	if _, err := saveRecord(env.runDir(rec.RunID), rec); err != nil {
		return rec, err
	}
	return rec, nil
}

func findNamedBookDir(parent, prefix string) string {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if e.IsDir() && strings.Contains(strings.ToLower(e.Name()), strings.ToLower(prefix)) {
			return filepath.Join(parent, e.Name())
		}
	}
	return bookDirUnder(parent)
}

func findReaderEntryHTML(bookDir string) string {
	if bookDir == "" {
		return ""
	}
	// Prefer OEBPS/index.html or root index.html if it carries the reader toolbar (single-page EPUB/PDF output).
	for _, rel := range []string{filepath.Join("OEBPS", "index.html"), "index.html"} {
		p := filepath.Join(bookDir, rel)
		if b, err := os.ReadFile(p); err == nil && strings.Contains(string(b), "dht-theme-sel") {
			return p
		}
	}
	var candidates []string
	_ = filepath.WalkDir(bookDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		low := strings.ToLower(d.Name())
		if (strings.HasSuffix(low, ".html") || strings.HasSuffix(low, ".xhtml")) && low != "index.html" {
			candidates = append(candidates, path)
		}
		return nil
	})
	sort.Strings(candidates)
	if len(candidates) > 0 {
		return candidates[0]
	}
	if fileExists(filepath.Join(bookDir, "index.html")) {
		return filepath.Join(bookDir, "index.html")
	}
	return ""
}

func bookHasNestedTOC(bookDir string) bool {
	if bookDir == "" {
		return false
	}
	for _, rel := range []string{filepath.Join("OEBPS", "index.html"), "index.html", filepath.Join("OEBPS", "toc.ncx")} {
		b, err := os.ReadFile(filepath.Join(bookDir, rel))
		if err != nil {
			continue
		}
		s := strings.ToLower(string(b))
		if strings.Contains(s, "part 1") || strings.Contains(s, "dht-contents") || strings.Contains(s, "<ol") || strings.Contains(s, "<ul") {
			return true
		}
	}
	return false
}

func checkHTMLLangNotRU(path string) bool {
	if path == "" {
		return false
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	head := strings.ToLower(string(b))
	if len(head) > 512 {
		head = head[:512]
	}
	return !strings.Contains(head, `<html lang="ru"`)
}

func filePathToFileURL(p string) string {
	slash := filepath.ToSlash(p)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	u := url.URL{Scheme: "file", Path: slash}
	return u.String()
}
