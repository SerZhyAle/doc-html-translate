// scene_s02.go implements S02 first-start-cli (Phase 2 step 02.01 CLI half):
//   - Fresh Level-B profile (`-isolation B-full`)
//   - Zero-arg CLI invocation (`doc-html-translate.exe` with no args) enters the registration
//     splash and ask-first prompts; feeding "n\nn\n" declines both prompts cleanly
//   - Verifies H4 (wall <= 2000 ms), H5 (first output <= 1500 ms), H8 (named outcome, splash +
//     decline markers, zero canary hits, zero temp residue), H13 (HKCU registry untouched)
//   - Then runs one typical conversion (`epub-small.epub`) overlapped with N1-applicable citizen
//     probes (`cliCitizenProbes`: the foreign clipboard/focus latency of H9 plus disk, network and
//     message; hooks and broadcast stay n/a per register row N1).

package main

import (
	"context"
	"doc-html-translate/internal/outputpath"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var s02CaptureRegSnap regSnapFn = captureS01RegSnapshot

func runSceneS02(env *runEnv, ctx context.Context, cycles int) (*record, error) {
	rec, err := newSceneRecord(env, "S02")
	if err != nil {
		return nil, err
	}
	runDir := env.runDir(rec.RunID)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return nil, err
	}
	ctrl := latestControl(env)

	epubSrc := filepath.Join(env.fixturesDir, "epub-small.epub")
	if !fileExists(epubSrc) {
		return rec, cannotVerify(fmt.Errorf("S02 requires epub-small.epub; run -Fixtures first"))
	}

	var firstOutputMsAll []float64
	var splashWallMsAll []float64
	citizenMs := map[string][]float64{}
	regUntouchedAll := true
	tempAllZero := true

	for cycle := 1; cycle <= cycles; cycle++ {
		cDir := filepath.Join(runDir, fmt.Sprintf("c%d", cycle))
		profile := filepath.Join(cDir, "profile")
		outDir := filepath.Join(cDir, "out")
		if err := os.MkdirAll(cDir, 0o755); err != nil {
			return rec, err
		}

		regBefore, rerr := s02CaptureRegSnap(repoRoot(), rec.Binaries["app"].Path, env.uiPath)
		if rerr != nil {
			return rec, cannotVerify(fmt.Errorf("S02 pre-snapshot: %w", rerr))
		}

		// Member 1: zero-arg CLI registration splash + ask-first prompts, declined via "n\nn\n".
		r1, err := env.execApp(ctx, rec.Binaries["app"].Path, nil,
			execOptions{ProfileDir: profile, Dir: cDir, Stdin: "n\nn\n"}, rec.Canary)
		if err != nil {
			return rec, err
		}
		firstOutputMsAll = append(firstOutputMsAll, r1.FirstOutputMs)
		splashWallMsAll = append(splashWallMsAll, r1.WallMs)

		regAfter, rerr2 := s02CaptureRegSnap(repoRoot(), rec.Binaries["app"].Path, env.uiPath)
		regUntouched := rerr2 == nil && diffState(regBefore, regAfter).empty()
		if !regUntouched {
			regUntouchedAll = false
		}

		hasSplash := strings.Contains(r1.combinedTail, "DOC-HTML-TRANSLATE") &&
			strings.Contains(r1.combinedTail, strings.Repeat("=", 20))
		hasPrompts := strings.Contains(r1.combinedTail, "[y/N]") &&
			strings.Contains(r1.combinedTail, "-register-openwith")

		temp1 := tempResidueOK(&injectionResult{profile: profile})
		if !temp1 {
			tempAllZero = false
		}
		scan1 := append(listFiles(filepath.Join(profile, "LocalAppData", "doc-html-translate", "logs")), listFiles(cDir)...)
		hits1, where1 := countCanary(scan1, rec.Canary)
		if n := strings.Count(r1.combinedTail, rec.Canary); n > 0 {
			hits1 += n
			where1 = append(where1, "console")
		}

		rec.OutcomeChecks = append(rec.OutcomeChecks, outcomeCheck{
			Injection:        "S02-first-start-splash",
			ExitCode:         r1.ExitCode,
			NamedOutcome:     r1.ExitCode == 0 && hasSplash && hasPrompts,
			BoundaryLogFound: hasSplash && hasPrompts,
			CanaryHits:       hits1,
			CanaryWhere:      strings.Join(where1, ", "),
			StateConsistent:  regUntouched && temp1 && r1.ExitCode == 0,
			Detail: fmt.Sprintf("exit=%d firstOutput=%.1f ms wall=%.1f ms splash=%v prompts=%v regUntouched=%v tempOK=%v",
				r1.ExitCode, r1.FirstOutputMs, r1.WallMs, hasSplash, hasPrompts, regUntouched, temp1),
		})
		rec.Samples = append(rec.Samples, r1.P4Samples...)

		// Member 2: typical conversion in the same fresh Level-B profile overlapped with N1 probes.
		var citizenMu sync.Mutex
		var citizenErrs []string
		cCtx, cCancel := context.WithCancel(ctx)
		var cwg sync.WaitGroup
		for _, name := range cliCitizenProbes {
			p, ok := probeByName(name)
			if !ok {
				continue
			}
			if avail, _ := p.available(); !avail {
				continue
			}
			cwg.Add(1)
			go func(name string, fn func(context.Context, time.Duration, func(float64)) error) {
				defer cwg.Done()
				if perr := fn(cCtx, 0, func(ms float64) {
					citizenMu.Lock()
					citizenMs[name] = append(citizenMs[name], ms)
					citizenMu.Unlock()
				}); perr != nil {
					citizenMu.Lock()
					citizenErrs = append(citizenErrs, name+": "+perr.Error())
					citizenMu.Unlock()
				}
			}(name, p.run)
		}

		r2, err := env.execApp(ctx, rec.Binaries["app"].Path,
			[]string{epubSrc, "-noopen", "-ui-lang", "en", "-folder", outDir},
			execOptions{ProfileDir: profile, Dir: cDir}, rec.Canary)
		cCancel()
		cwg.Wait()
		if len(citizenErrs) > 0 {
			return rec, cannotVerify(fmt.Errorf("S02 citizen probe failed: %s", strings.Join(citizenErrs, "; ")))
		}
		if err != nil {
			return rec, err
		}
		firstOutputMsAll = append(firstOutputMsAll, r2.FirstOutputMs)

		bookDir := bookDirUnder(outDir)
		markerOK := bookDir != "" && fileExists(filepath.Join(bookDir, outputpath.MarkerName))
		_, complete, cerr := completionOf(outDir)
		temp2 := tempResidueOK(&injectionResult{profile: profile})
		if !temp2 {
			tempAllZero = false
		}

		logBoundary := strings.Contains(r2.combinedTail, "Done.")
		if lp, lerr := findRunLog(profile); lerr == nil {
			logBoundary = logBoundary && fileContainsAny(lp, []string{"Done."})
		} else {
			logBoundary = false
		}
		scan2 := listFiles(filepath.Join(profile, "LocalAppData", "doc-html-translate", "logs"))
		hits2, where2 := countCanary(scan2, rec.Canary)
		if n := strings.Count(r2.combinedTail, rec.Canary); n > 0 {
			hits2 += n
			where2 = append(where2, "console")
		}

		rec.OutcomeChecks = append(rec.OutcomeChecks, outcomeCheck{
			Injection:        "S02-typical-conversion",
			ExitCode:         r2.ExitCode,
			NamedOutcome:     r2.ExitCode == 0 && markerOK && complete,
			BoundaryLogFound: logBoundary,
			CanaryHits:       hits2,
			CanaryWhere:      strings.Join(where2, ", "),
			StateConsistent:  cerr == nil && complete && temp2 && r2.ExitCode == 0,
			Detail: fmt.Sprintf("exit=%d firstOutput=%.1f ms wall=%.1f ms complete=%v tempOK=%v",
				r2.ExitCode, r2.FirstOutputMs, r2.WallMs, complete, temp2),
		})
		rec.Samples = append(rec.Samples, r2.P4Samples...)
	}

	var p1Budgets []budgetVerdict
	if len(splashWallMsAll) > 0 {
		m := summarize("S02.splash-wall", splashWallMsAll)
		rec.Measurements = append(rec.Measurements, m)
		p1Budgets = append(p1Budgets, budgetCheckWithLimit(findBudget("H4"), 2000, fmt.Sprintf("p95 %.1f ms (limit <= 2000 ms)", m.P95Ms), m.P95Ms, ctrl, ""))
	}
	if len(firstOutputMsAll) > 0 {
		m := summarize("S02.first-output", firstOutputMsAll)
		rec.Measurements = append(rec.Measurements, m)
		p1Budgets = append(p1Budgets, budgetCheckWithLimit(findBudget("H5"), 1500, fmt.Sprintf("p95 %.1f ms (CLI bar <= 1500 ms)", m.P95Ms), m.P95Ms, ctrl, ""))
	}
	rec.Cells = append(rec.Cells, cellResult{Scene: "S02", Property: propResponsiveness, State: "open", Budgets: p1Budgets, Evidence: "zero-arg CLI splash + typical conversion first output"})

	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S02",
		Property: propWrappedErrors,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H8", Verdict: "advisory", Observed: "zero-arg decline + typical conversion outcomes recorded", Limit: findBudget("H8").limit}},
		Evidence: fmt.Sprintf("%d outcome checks", len(rec.OutcomeChecks)),
	})

	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S02",
		Property: propNoSystemBlocking,
		State:    "open",
		Budgets:  citizenBudgets(rec, citizenMs, ctrl),
		Evidence: "citizen probes (foreign clipboard/focus latency, disk, network, message); hooks/broadcast n/a per N1",
	})

	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S02",
		Property: propLeaks,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H13", Verdict: passFail(regUntouchedAll && tempAllZero), Observed: fmt.Sprintf("registry_untouched=%v temp_zero=%v", regUntouchedAll, tempAllZero), Limit: findBudget("H13").limit}},
		Evidence: "HKCU pre/post snapshot + redirected temp walk",
	})

	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S02",
		Property: propUnderstand,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H14", Verdict: "advisory", Observed: "zero-arg splash and decline message (-register-openwith) verified", Limit: findBudget("H14").limit}},
		Evidence: "S02-first-start-splash",
	})
	appendNote(rec, "N1: hooks/clipboard/broadcast sub-probes n/a for S02 CLI conversion path")

	if _, err := saveRecord(env.runDir(rec.RunID), rec); err != nil {
		return rec, err
	}
	return rec, nil
}
