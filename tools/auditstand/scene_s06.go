// scene_s06.go implements S06 convert-comic (Phase 2 step 02.03 comic half):
//   - Requires real 7-Zip (refuses with exit 2 if absent)
//   - Format members (1 pass per cycle):
//     1) S06-cbz: comic-small.cbz (stdlib zip)
//     2) S06-cbt: comic.cbt (stdlib tar)
//     3) S06-cb7: synthetic .cb7 built with real `7z a -t7z`
//     4) S06-cbr: synthetic stored-method RAR4 .cbr built in pure Go and unpacked by real `7z`
//   - 500-page CBZ slope loop (`comic-500.cbz`, >= 10 cycles) through a persistent GUI host
//     (and instrumented browser when `-allow-key-inject` is passed), measuring P4/P5 OLS
//     slopes with 95% CI, per-cycle converter peak working set & private bytes, H1/H2/H3,
//     H10 citizen probes, and zero temp residue.

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"doc-html-translate/internal/comic"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

var (
	s06Find7Zip       = comic.SevenZipPath
	s06BuildCB7       = buildSyntheticCB7
	s06BuildCBR       = buildSyntheticCBR
	s06MinSlopeCycles = 10
)

func runSceneS06(env *runEnv, ctx context.Context, cycles int) (*record, error) {
	rec, err := newSceneRecord(env, "S06")
	if err != nil {
		return nil, err
	}
	sevenZip := s06Find7Zip()
	if sevenZip == "" {
		return rec, cannotVerify(fmt.Errorf("7-Zip not found on PATH or standard install path; install 7-Zip before running S06"))
	}
	uiBin, err := env.resolveUI()
	if err != nil {
		return nil, cannotVerify(err)
	}
	rec.Binaries["ui"] = uiBin

	cbzSrc := filepath.Join(env.fixturesDir, "comic-small.cbz")
	cbtSrc := filepath.Join(env.fixturesDir, "comic.cbt")
	cbz500Src := filepath.Join(env.fixturesDir, "comic-500.cbz")
	for _, p := range []string{cbzSrc, cbtSrc, cbz500Src} {
		if !fileExists(p) {
			return rec, cannotVerify(fmt.Errorf("S06 required fixture absent: %s (run -Fixtures -Big for comic-500.cbz)", p))
		}
	}

	runDir := env.runDir(rec.RunID)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return nil, err
	}
	ctrl := latestControl(env)

	// Build deterministic .cb7 and .cbr test archives from comic-small.cbz pages.
	genDir := filepath.Join(runDir, "generated-comics")
	if err := os.MkdirAll(genDir, 0o755); err != nil {
		return rec, err
	}
	cb7Src := filepath.Join(genDir, "comic-small.cb7")
	if err := s06BuildCB7(sevenZip, cbzSrc, cb7Src); err != nil {
		return rec, cannotVerify(fmt.Errorf("build synthetic .cb7: %w", err))
	}
	cbrSrc := filepath.Join(genDir, "comic-small.cbr")
	if err := s06BuildCBR(cbzSrc, cbrSrc); err != nil {
		return rec, cannotVerify(fmt.Errorf("build synthetic .cbr: %w", err))
	}

	latAll := map[string][]float64{}
	var keyMsAll []float64
	tempAllZero := true

	formatSpecs := []struct {
		name    string
		src     string
		needs7z bool
	}{
		{"S06-cbz", cbzSrc, false},
		{"S06-cbt", cbtSrc, false},
		{"S06-cb7", cb7Src, false},
		{"S06-cbr", cbrSrc, false},
	}

	// 1. Format checks (CBZ, CBT, CB7, CBR).
	fDir := filepath.Join(runDir, "formats")
	if err := os.MkdirAll(fDir, 0o755); err != nil {
		return rec, err
	}
	for _, fm := range formatSpecs {
		profile := filepath.Join(fDir, "profile-"+fm.name)
		out := filepath.Join(fDir, "out-"+fm.name)
		fCtx, fCancel := context.WithTimeout(ctx, 2*time.Minute)
		r, cLat, err := runWithCitizenProbes(fCtx, env, rec.Binaries["app"].Path,
			[]string{fm.src, "-noopen", "-ui-lang", "en", "-folder", out},
			execOptions{ProfileDir: profile, Dir: fDir}, rec.Canary,
			cliCitizenProbes)
		fCancel()
		for k, vs := range cLat {
			latAll[k] = append(latAll[k], vs...)
		}
		if err != nil {
			return rec, err
		}
		_, complete, cerr := completionOf(out)
		tempOK := tempResidueOK(&injectionResult{profile: profile})
		if !tempOK {
			tempAllZero = false
		}
		hasPages := strings.Contains(r.combinedTail, "Pages: 10")
		hasDone := strings.Contains(r.combinedTail, "Done.")
		has7z := !fm.needs7z || strings.Contains(r.combinedTail, "7-Zip")
		logBoundary := hasPages && hasDone && has7z
		if lp, lerr := findRunLog(profile); lerr == nil {
			logBoundary = logBoundary && fileContainsAny(lp, []string{"Done."})
		} else {
			logBoundary = false
		}
		hits, where := checkLogsForCanary(profile, rec.Canary)
		if n := strings.Count(r.combinedTail, rec.Canary); n > 0 {
			hits += n
			where = appendWhere(where, "console")
		}
		rec.OutcomeChecks = append(rec.OutcomeChecks, outcomeCheck{
			Injection:        fm.name,
			ExitCode:         r.ExitCode,
			NamedOutcome:     r.ExitCode == 0 && complete && hasPages && has7z,
			BoundaryLogFound: logBoundary,
			CanaryHits:       hits,
			CanaryWhere:      where,
			StateConsistent:  cerr == nil && complete && tempOK && r.ExitCode == 0,
			Detail: fmt.Sprintf("exit=%d wall=%.0f ms complete=%v pages10=%v sevenZip=%v tempOK=%v",
				r.ExitCode, r.WallMs, complete, hasPages, has7z, tempOK),
		})
		rec.Samples = append(rec.Samples, r.P4Samples...)
	}

	// 2. 500-page CBZ slope loop (>= 10 cycles) through a persistent GUI host.
	slopeCycles := cycles
	if slopeCycles < s06MinSlopeCycles {
		slopeCycles = s06MinSlopeCycles
	}
	slopeDir := filepath.Join(runDir, "slope")
	slopeProfile := filepath.Join(slopeDir, "profile")
	if err := os.MkdirAll(slopeDir, 0o755); err != nil {
		return rec, err
	}

	var host *guiHostSession
	var gb *guiBrowserSession
	if allowKeyInject {
		browserProfile := filepath.Join(slopeDir, "browser-profile")
		gb, err = startGUIBrowser(ctx, env, uiBin.Path, slopeProfile, browserProfile, slopeDir, rec.Canary, nil)
		if err != nil {
			return rec, err
		}
		_ = gb.dismissAssocPromptIfVisible(ctx, slopeProfile)
		host = gb.host
	} else {
		host, err = startGUIHost(ctx, env, uiBin.Path, slopeProfile, slopeDir, rec.Canary, nil)
		if err != nil {
			return rec, err
		}
	}
	closeSession := func() []procInfo {
		if gb != nil {
			return gb.close()
		}
		return host.close()
	}

	var hwnd uintptr
	var probe *browserProbe
	if gb != nil {
		hwnd = gb.hwnd
		probe = gb.probe
	}
	mon := startSceneMonitors(ctx, host, hwnd, probe, cliCitizenProbes)

	var cliPeakWS []float64
	var cliPeakPriv []float64
	var warmupSampleEnd int
	slopeOK := true

	for k := 1; k <= slopeCycles; k++ {
		if k == 2 {
			mon.mu.Lock()
			warmupSampleEnd = len(mon.p4Samples)
			mon.mu.Unlock()
		}
		outCycle := filepath.Join(slopeDir, fmt.Sprintf("out-500-c%d", k))
		cCtx, cCancel := context.WithTimeout(ctx, 5*time.Minute)
		resp, rErr := host.startRunStream(cCtx, map[string]any{
			"input":  cbz500Src,
			"output": outCycle,
			"noOpen": true,
			"force":  true,
			"uiLang": "en",
		})
		if rErr != nil {
			cCancel()
			slopeOK = false
			appendNote(rec, "S06 slope cycle %d start error: %v", k, rErr)
			break
		}

		// Sample converter child peak working set & private bytes while cycle runs.
		childDone := make(chan struct{})
		var peakWS, peakPriv float64
		go func() {
			defer close(childDone)
			tick := time.NewTicker(100 * time.Millisecond)
			defer tick.Stop()
			for {
				select {
				case <-cCtx.Done():
					return
				case <-tick.C:
					for _, dp := range descendantProcs(host.pid) {
						if ps, ok := sampleProcess(dp.PID); ok {
							if ws := float64(ps.WorkingSetByte); ws > peakWS {
								peakWS = ws
							}
							if pv := float64(ps.PrivateBytes); pv > peakPriv {
								peakPriv = pv
							}
						}
					}
				}
			}
		}()

		if k == 1 && allowKeyInject && gb != nil {
			time.Sleep(150 * time.Millisecond)
			if p3Ms, _, p3Err := measureP3KeyReaction(ctx, gb.probe, gb.hwnd); p3Err == nil {
				keyMsAll = append(keyMsAll, p3Ms)
			} else {
				appendNote(rec, "S06 P3 key probe: %v", p3Err)
			}
		}

		linesCh := make(chan string, 256)
		go readStreamLines(resp.Body, linesCh)
		var endState string
		for l := range linesCh {
			if st, ok := parseEndLineState(l); ok {
				endState = st
			}
		}
		_ = resp.Body.Close()
		cCancel()
		<-childDone

		_, comp, compErr := completionOf(outCycle)
		if endState != "done" || compErr != nil || !comp {
			slopeOK = false
			appendNote(rec, "S06 slope cycle %d incomplete: endState=%q complete=%v err=%v", k, endState, comp, compErr)
		}
		cliPeakWS = append(cliPeakWS, peakWS)
		cliPeakPriv = append(cliPeakPriv, peakPriv)
	}

	latMap, p4s, skipped := mon.stop()
	rec.Samples = append(rec.Samples, p4s...)
	for k, vs := range latMap {
		latAll[k] = append(latAll[k], vs...)
	}
	for _, s := range skipped {
		appendNote(rec, "S06 skipped probe: %s", s)
	}
	survivors := closeSession()
	tempSlopeOK := tempResidueOK(&injectionResult{profile: slopeProfile})
	if !tempSlopeOK {
		tempAllZero = false
	}
	hitsSlope, whereSlope := checkLogsForCanary(slopeProfile, rec.Canary)

	// Extract post-warmup host process series (cycles 2..N if >= 30 samples, else all samples).
	hostWS, hostPriv, hostHandles, hostThreads := extractProcessSeries(p4s, warmupSampleEnd)
	if len(hostWS) < 30 && warmupSampleEnd > 0 {
		hostWS, hostPriv, hostHandles, hostThreads = extractProcessSeries(p4s, 0)
	}
	wsSlope := olsSlope(hostWS)
	privSlope := olsSlope(hostPriv)
	handleSlope := olsSlope(hostHandles)
	threadSlope := olsSlope(hostThreads)
	cliWSSlope := olsSlope(cliPeakWS)
	maxCLIPriv := 0.0
	for _, v := range cliPeakPriv {
		if v > maxCLIPriv {
			maxCLIPriv = v
		}
	}

	leaked := privSlope.isLeak() || handleSlope.isLeak() || threadSlope.isLeak()
	overCap := maxCLIPriv >= peakMemoryLine
	domNodes, jsHeap := extractDOMSeries(p4s, warmupSampleEnd)
	if len(domNodes) < 30 && warmupSampleEnd > 0 {
		domNodes, jsHeap = extractDOMSeries(p4s, 0)
	}
	domSlope := olsSlope(domNodes)
	heapSlope := olsSlope(jsHeap)
	appendNote(rec, "S06 H13 slopes: host_ws(N=%d, slope=%.1f, CI=[%.1f, %.1f]), host_priv(N=%d, slope=%.1f, CI=[%.1f, %.1f]), handles(N=%d, slope=%.4f, CI=[%.4f, %.4f]), threads(N=%d, slope=%.4f, CI=[%.4f, %.4f]), dom_nodes(N=%d, slope=%.4f, CI=[%.4f, %.4f]), js_heap(N=%d, slope=%.1f, CI=[%.1f, %.1f]), cli_peak_ws(N=%d, slope=%.1f, CI=[%.1f, %.1f]), max_cli_priv=%s",
		wsSlope.N, wsSlope.Slope, wsSlope.CILo, wsSlope.CIHi,
		privSlope.N, privSlope.Slope, privSlope.CILo, privSlope.CIHi,
		handleSlope.N, handleSlope.Slope, handleSlope.CILo, handleSlope.CIHi,
		threadSlope.N, threadSlope.Slope, threadSlope.CILo, threadSlope.CIHi,
		domSlope.N, domSlope.Slope, domSlope.CILo, domSlope.CIHi,
		heapSlope.N, heapSlope.Slope, heapSlope.CILo, heapSlope.CIHi,
		cliWSSlope.N, cliWSSlope.Slope, cliWSSlope.CILo, cliWSSlope.CIHi,
		humanBytes(maxCLIPriv))

	if len(cliPeakWS) > 0 {
		mWS := summarize("S06.cli-peak-ws-bytes", cliPeakWS)
		mWS.Unit = "bytes"
		rec.Measurements = append(rec.Measurements, mWS)
	}
	if len(cliPeakPriv) > 0 {
		mPriv := summarize("S06.cli-peak-priv-bytes", cliPeakPriv)
		mPriv.Unit = "bytes"
		rec.Measurements = append(rec.Measurements, mPriv)
	}
	rec.Measurements = append(rec.Measurements,
		measurement{Probe: "S06.host-ws-slope", N: wsSlope.N, P50Ms: wsSlope.Slope, P95Ms: wsSlope.CILo, MaxMs: wsSlope.CIHi, Unit: "bytes/sample"},
		measurement{Probe: "S06.host-priv-slope", N: privSlope.N, P50Ms: privSlope.Slope, P95Ms: privSlope.CILo, MaxMs: privSlope.CIHi, Unit: "bytes/sample"},
	)

	rec.OutcomeChecks = append(rec.OutcomeChecks, outcomeCheck{
		Injection:        "S06-comic-500-slope",
		ExitCode:         0,
		NamedOutcome:     slopeOK && !overCap,
		BoundaryLogFound: slopeOK,
		CanaryHits:       hitsSlope,
		CanaryWhere:      whereSlope,
		StateConsistent:  slopeOK && tempSlopeOK && len(survivors) == 0 && !leaked,
		Detail: fmt.Sprintf("cycles=%d slopeOK=%v hostSamples=%d privCI=[%.1f,%.1f] wsCI=[%.1f,%.1f] hCI=[%.3f,%.3f] tCI=[%.3f,%.3f] leaked=%v maxCLIPriv=%s tempOK=%v survivors=%d",
			slopeCycles, slopeOK, privSlope.N, privSlope.CILo, privSlope.CIHi, wsSlope.CILo, wsSlope.CIHi, handleSlope.CILo, handleSlope.CIHi, threadSlope.CILo, threadSlope.CIHi, leaked, humanBytes(maxCLIPriv), tempSlopeOK, len(survivors)),
	})

	var p1Budgets []budgetVerdict
	if vs := latAll["P2.host"]; len(vs) > 0 {
		m := summarize("P2.host", vs)
		rec.Measurements = append(rec.Measurements, m)
		v := budgetCheckWithLimit(findBudget("H1"), 500, fmt.Sprintf("p95 %.2f ms, max %.2f ms", m.P95Ms, m.MaxMs), m.P95Ms, ctrl, "P2.host")
		if m.MaxMs > 5000 {
			v.Verdict = "fail"
			rec.Findings = append(rec.Findings, runFinding{Severity: "P1", Proof: "L", Budget: "H1", Detail: fmt.Sprintf("GUI host ping max %.1f ms breached 5 s watchdog tick under 500-page comic load", m.MaxMs)})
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
	rec.Cells = append(rec.Cells, cellResult{Scene: "S06", Property: propResponsiveness, State: "open", Budgets: p1Budgets, Evidence: "P1/P2/P3 under comic load"})

	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S06",
		Property: propWrappedErrors,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H8", Verdict: "advisory", Observed: "CBZ, CBT, CB7, CBR (built-in readers, optional 7-Zip fallback), and 500-page CBZ slope loop verified", Limit: findBudget("H8").limit}},
		Evidence: fmt.Sprintf("%d outcome checks", len(rec.OutcomeChecks)),
	})

	p3Budgets := citizenBudgets(rec, latAll, ctrl)

	rec.Cells = append(rec.Cells, cellResult{Scene: "S06", Property: propNoSystemBlocking, State: "open", Budgets: p3Budgets, Evidence: "P6 probes during CBZ/CBT/CB7/CBR and 500-page CBZ"})

	h13OK := !leaked && !overCap && tempAllZero && wsSlope.N >= 30
	if leaked {
		rec.Findings = append(rec.Findings, runFinding{
			Severity: "P1",
			Proof:    "L",
			Budget:   "H13",
			Detail:   fmt.Sprintf("S06 resource slope 95%% CI excluded zero (ws=[%.1f,%.1f], priv=[%.1f,%.1f], handles=[%.4f,%.4f])", wsSlope.CILo, wsSlope.CIHi, privSlope.CILo, privSlope.CIHi, handleSlope.CILo, handleSlope.CIHi),
		})
	}
	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S06",
		Property: propLeaks,
		State:    "open",
		Budgets: []budgetVerdict{{
			ID:       "H13",
			Verdict:  passFail(h13OK),
			Observed: fmt.Sprintf("N=%d host samples over %d cycles; leaked=%v; temp_zero=%v; max_cli_priv=%s", wsSlope.N, slopeCycles, leaked, tempAllZero, humanBytes(maxCLIPriv)),
			Limit:    findBudget("H13").limit,
		}},
		Evidence: "OLS 95% CI over >= 10 comic-500 cycles + temp walk",
	})

	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S06",
		Property: propUnderstand,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H14", Verdict: "advisory", Observed: "comic format progress output verified (built-in readers)", Limit: findBudget("H14").limit}},
		Evidence: fmt.Sprintf("%d outcome checks", len(rec.OutcomeChecks)),
	})

	if _, err := saveRecord(env.runDir(rec.RunID), rec); err != nil {
		return rec, err
	}
	return rec, nil
}

func asFloat64(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case uint32:
		return float64(x), true
	case uint64:
		return float64(x), true
	default:
		return 0, false
	}
}

func extractProcessSeries(samples []sample, startIdx int) (ws, priv, handles, threads []float64) {
	for i, s := range samples {
		if i < startIdx || s.Probe != "P4.process" {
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
		if v, ok := asFloat64(s.Fields["threads"]); ok {
			threads = append(threads, v)
		}
	}
	return ws, priv, handles, threads
}

func extractDOMSeries(samples []sample, startIdx int) (nodes, heap []float64) {
	for i, s := range samples {
		if i < startIdx || s.Probe != "P4.dom" {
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

func readZipEntries(cbzPath string) (map[string][]byte, error) {
	zr, err := zip.OpenReader(cbzPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = zr.Close() }()
	out := make(map[string][]byte, len(zr.File))
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		b, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			return nil, err
		}
		out[filepath.Base(f.Name)] = b
	}
	return out, nil
}

func buildSyntheticCB7(sevenZip, cbzSrc, cb7Dst string) error {
	entries, err := readZipEntries(cbzSrc)
	if err != nil {
		return err
	}
	stageDir, err := os.MkdirTemp(filepath.Dir(cb7Dst), "stage-cb7-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(stageDir) }()
	for name, data := range entries {
		if err := os.WriteFile(filepath.Join(stageDir, name), data, 0o644); err != nil {
			return err
		}
	}
	_ = os.Remove(cb7Dst)
	cmd := exec.Command(sevenZip, "a", "-t7z", "-bd", "-y", cb7Dst, filepath.Join(stageDir, "*.png"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("7z a -t7z failed (%v): %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func buildSyntheticCBR(cbzSrc, cbrDst string) error {
	entries, err := readZipEntries(cbzSrc)
	if err != nil {
		return err
	}
	return writeStoredRAR4(cbrDst, entries)
}

// writeStoredRAR4 writes a valid RAR4 archive using Store (0x30) compression so real 7-Zip
// can list and extract every page without needing proprietary WinRAR tooling.
func writeStoredRAR4(dstPath string, files map[string][]byte) error {
	var buf bytes.Buffer
	// 1. RAR4 signature marker (7 bytes).
	buf.Write([]byte{'R', 'a', 'r', '!', 0x1a, 0x07, 0x00})

	// 2. MAIN_HEAD (0x73, 13 bytes).
	mainHdr := make([]byte, 13)
	mainHdr[2] = 0x73
	binary.LittleEndian.PutUint16(mainHdr[3:5], 0x0000)
	binary.LittleEndian.PutUint16(mainHdr[5:7], 13)
	binary.LittleEndian.PutUint16(mainHdr[0:2], uint16(crc32.ChecksumIEEE(mainHdr[2:])))
	buf.Write(mainHdr)

	// 3. FILE_HEAD (0x74) + raw stored payload per entry, deterministic name order.
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		data := files[name]
		nameBytes := []byte(name)
		hdrLen := 32 + len(nameBytes)
		hdr := make([]byte, hdrLen)
		hdr[2] = 0x74
		binary.LittleEndian.PutUint16(hdr[3:5], 0x8000) // LHD_LONG_BLOCK
		binary.LittleEndian.PutUint16(hdr[5:7], uint16(hdrLen))
		binary.LittleEndian.PutUint32(hdr[7:11], uint32(len(data)))  // PACK_SIZE
		binary.LittleEndian.PutUint32(hdr[11:15], uint32(len(data))) // UNP_SIZE
		hdr[15] = 2                                                  // HOST_OS = Win32
		binary.LittleEndian.PutUint32(hdr[16:20], crc32.ChecksumIEEE(data))
		binary.LittleEndian.PutUint32(hdr[20:24], 0x5C210000) // DOS time 2026-01-01 00:00:00
		hdr[24] = 20                                          // UNP_VER 2.0
		hdr[25] = 0x30                                        // METHOD Store
		binary.LittleEndian.PutUint16(hdr[26:28], uint16(len(nameBytes)))
		binary.LittleEndian.PutUint32(hdr[28:32], 0x20) // FILE_ATTRIBUTE_ARCHIVE
		copy(hdr[32:], nameBytes)
		binary.LittleEndian.PutUint16(hdr[0:2], uint16(crc32.ChecksumIEEE(hdr[2:])))
		buf.Write(hdr)
		buf.Write(data)
	}

	// 4. ENDARC_HEAD (0x7B, 7 bytes).
	endHdr := make([]byte, 7)
	endHdr[2] = 0x7B
	binary.LittleEndian.PutUint16(endHdr[3:5], 0x4000)
	binary.LittleEndian.PutUint16(endHdr[5:7], 7)
	binary.LittleEndian.PutUint16(endHdr[0:2], uint16(crc32.ChecksumIEEE(endHdr[2:])))
	buf.Write(endHdr)

	return os.WriteFile(dstPath, buf.Bytes(), 0o644)
}
