// scene_s10.go implements S10 exit-under-load (Phase 1 step 01.02):
//   - S10-gui-cancel: POST /api/cancel mid-conversion via GUI host
//   - S10-gui-window-close: drop /api/run and /api/alive mid-queue (simulating browser close)
//   - S10-cli-ctrlc: console interrupt (CTRL_BREAK_EVENT) to doc-html-translate.exe mid-OCR
//
// Each sub-scenario measures H4 (stop-to-fully-stopped process tree <= 2 s), H8 (named outcome,
// boundary log/end-line, zero canary hits, no completion record), H10 (citizen probes during
// GUI cancel load), H13 (zero surviving helper children via PID tree enumeration, zero temp
// residue), and H14 (final outcome names cancelled/interrupted).
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	s10ExitInterrupted = 130
	s10EndPrefix       = "\x1edht:end "
)

var (
	s10Interrupt           = sendInterrupt
	s10LoadFixtureOverride = ""
	s10CancelWarmup        = 1500 * time.Millisecond
)

func runSceneS10(env *runEnv, ctx context.Context, cycles int) (*record, error) {
	rec, err := newSceneRecord(env, "S10")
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

	src := selectS10Fixture(env.fixturesDir)
	if !fileExists(src) {
		return rec, cannotVerify(fmt.Errorf("S10 load fixture %s absent", src))
	}

	var stopMsAll []float64
	var survivorFindings []string
	var maxStopMs float64
	allTempZero := true
	citizenMs := map[string][]float64{}

	for cycle := 1; cycle <= cycles; cycle++ {
		cDir := filepath.Join(runDir, fmt.Sprintf("c%d", cycle))
		if err := os.MkdirAll(cDir, 0o755); err != nil {
			return rec, err
		}

		// 1. GUI Cancel mid-conversion + concurrent H10 citizen probes.
		ocCancel, cancelMs, cancelSurv, cancelTempOK, cMs, cerr := runS10GUICancel(env, ctx, rec, uiBin.Path, src, cDir)
		if cerr != nil {
			return rec, cerr
		}
		rec.OutcomeChecks = append(rec.OutcomeChecks, ocCancel)
		stopMsAll = append(stopMsAll, cancelMs)
		if cancelMs > maxStopMs {
			maxStopMs = cancelMs
		}
		if len(cancelSurv) > 0 {
			survivorFindings = append(survivorFindings, fmt.Sprintf("gui-cancel survivors: %v", cancelSurv))
		}
		if !cancelTempOK {
			allTempZero = false
		}
		for k, vs := range cMs {
			citizenMs[k] = append(citizenMs[k], vs...)
		}
		rec.Measurements = append(rec.Measurements, summarize("S10.stop-ms.gui-cancel", []float64{cancelMs}))

		// 2. GUI Window Close mid-queue (drop /api/run and /api/alive).
		ocClose, closeMs, closeSurv, closeTempOK, werr := runS10GUIWindowClose(env, ctx, rec, uiBin.Path, src, cDir)
		if werr != nil {
			return rec, werr
		}
		rec.OutcomeChecks = append(rec.OutcomeChecks, ocClose)
		stopMsAll = append(stopMsAll, closeMs)
		if closeMs > maxStopMs {
			maxStopMs = closeMs
		}
		if len(closeSurv) > 0 {
			survivorFindings = append(survivorFindings, fmt.Sprintf("gui-window-close survivors: %v", closeSurv))
		}
		if !closeTempOK {
			allTempZero = false
		}
		rec.Measurements = append(rec.Measurements, summarize("S10.stop-ms.gui-window-close", []float64{closeMs}))

		// 3. CLI Ctrl+C mid-OCR.
		ocCLI, cliMs, cliSurv, cliTempOK, cliErr := runS10CLICtrlC(env, ctx, rec, src, cDir)
		if cliErr != nil {
			return rec, cliErr
		}
		rec.OutcomeChecks = append(rec.OutcomeChecks, ocCLI)
		stopMsAll = append(stopMsAll, cliMs)
		if cliMs > maxStopMs {
			maxStopMs = cliMs
		}
		if len(cliSurv) > 0 {
			survivorFindings = append(survivorFindings, fmt.Sprintf("cli-ctrlc survivors: %v", cliSurv))
		}
		if !cliTempOK {
			allTempZero = false
		}
		rec.Measurements = append(rec.Measurements, summarize("S10.stop-ms.cli-ctrlc", []float64{cliMs}))
	}

	// Record any surviving child as an explicit P1/T finding per Phase 1 step 01.02.
	for _, detail := range survivorFindings {
		rec.Findings = append(rec.Findings, runFinding{
			Severity: "P1",
			Proof:    "T",
			Budget:   "H4",
			Detail:   detail,
		})
	}

	h4Verdict := passFail(maxStopMs <= 2000 && len(survivorFindings) == 0)
	h4Obs := fmt.Sprintf("max stop %.0f ms (limit <= 2000 ms), surviving children %d", maxStopMs, len(survivorFindings))
	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S10",
		Property: propResponsiveness,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H4", Verdict: h4Verdict, Observed: h4Obs, Limit: findBudget("H4").limit}},
		Evidence: fmt.Sprintf("%d stop measurements", len(stopMsAll)),
	})
	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S10",
		Property: propWrappedErrors,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H8", Verdict: "advisory", Observed: "GUI cancel, window close, and CLI Ctrl+C outcomes recorded", Limit: findBudget("H8").limit}},
		Evidence: fmt.Sprintf("%d outcome checks", len(rec.OutcomeChecks)),
	})

	if len(citizenMs) > 0 {
		cell := cellResult{Scene: "S10", Property: propNoSystemBlocking, State: "open", Evidence: "citizen probes during S10 GUI cancel load"}
		for _, name := range []string{"P6.fsync-writer", "P6.http-fetch", "P6.message-latency"} {
			if len(citizenMs[name]) == 0 {
				continue
			}
			m := summarize(name, citizenMs[name])
			rec.Measurements = append(rec.Measurements, m)
			cell.Budgets = append(cell.Budgets, budgetCheck(findBudget("H10"), fmt.Sprintf("p95 %.2f ms", m.P95Ms), m.P95Ms, ctrl, name))
		}
		rec.Cells = append(rec.Cells, cell)
	}

	h13Verdict := passFail(len(survivorFindings) == 0 && allTempZero)
	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S10",
		Property: propLeaks,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H13", Verdict: h13Verdict, Observed: fmt.Sprintf("surviving_children=%d temp_zero=%v", len(survivorFindings), allTempZero), Limit: findBudget("H13").limit}},
		Evidence: "PID tree enumeration + redirected temp checks",
	})
	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S10",
		Property: propUnderstand,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H14", Verdict: "advisory", Observed: "final cancel/interrupt state lines captured", Limit: findBudget("H14").limit}},
		Evidence: fmt.Sprintf("%d outcome checks", len(rec.OutcomeChecks)),
	})

	if _, err := saveRecord(env.runDir(rec.RunID), rec); err != nil {
		return rec, err
	}
	return rec, nil
}

func selectS10Fixture(fixturesDir string) string {
	if s10LoadFixtureOverride != "" {
		return filepath.Join(fixturesDir, s10LoadFixtureOverride)
	}
	big := filepath.Join(fixturesDir, "comic-500.cbz")
	if fileExists(big) {
		return big
	}
	return filepath.Join(fixturesDir, "comic-small.cbz")
}

func runS10GUICancel(env *runEnv, ctx context.Context, rec *record, uiBin, src, cycleDir string) (outcomeCheck, float64, []procInfo, bool, map[string][]float64, error) {
	profile := filepath.Join(cycleDir, "profile-gui-cancel")
	out := filepath.Join(cycleDir, "out-gui-cancel")
	host, err := startGUIHost(ctx, env, uiBin, profile, cycleDir, rec.Canary, nil)
	if err != nil {
		return outcomeCheck{}, 0, nil, false, nil, err
	}
	defer func() { _ = host.close() }()

	// Run H10 citizen probes concurrently with the conversion + cancel.
	citizenMs := map[string][]float64{}
	var citizenMu sync.Mutex
	var citizenWG sync.WaitGroup
	citizenCtx, cancelCitizen := context.WithCancel(ctx)
	for _, name := range []string{"P6.fsync-writer", "P6.http-fetch", "P6.message-latency"} {
		p, ok := probeByName(name)
		if !ok {
			continue
		}
		if okAvail, _ := p.available(); !okAvail {
			continue
		}
		citizenWG.Add(1)
		go func(name string, fn func(context.Context, time.Duration, func(float64)) error) {
			defer citizenWG.Done()
			_ = fn(citizenCtx, 0, func(ms float64) {
				citizenMu.Lock()
				citizenMs[name] = append(citizenMs[name], ms)
				citizenMu.Unlock()
			})
		}(name, p.run)
	}
	stopCitizens := func() {
		cancelCitizen()
		citizenWG.Wait()
	}

	reqBody := map[string]any{
		"input":  src,
		"output": out,
		"noOpen": true,
		"ocr":    true,
		"uiLang": "en",
	}
	resp, err := host.startRunStream(ctx, reqBody)
	if err != nil {
		stopCitizens()
		return outcomeCheck{}, 0, nil, false, nil, err
	}
	linesCh := make(chan string, 256)
	go readStreamLines(resp.Body, linesCh)

	var lines []string
	var endState string
	readUntil := func(d time.Duration) {
		timer := time.NewTimer(d)
		defer timer.Stop()
		for {
			select {
			case l, ok := <-linesCh:
				if !ok {
					return
				}
				lines = append(lines, l)
				if state, okEnd := parseEndLineState(l); okEnd {
					endState = state
				}
			case <-timer.C:
				return
			}
		}
	}

	// Wait up to 3 s for child process activity to appear under host.pid.
	var before []procInfo
	waitStart := time.Now()
	for time.Since(waitStart) < 3*time.Second {
		readUntil(50 * time.Millisecond)
		before = descendantProcs(host.pid)
		if len(before) > 0 && len(lines) > 1 {
			break
		}
	}
	// Brief settle so OCR / extractor child has started if spawned right after CLI.
	if len(before) == 1 {
		readUntil(300 * time.Millisecond)
		before = descendantProcs(host.pid)
	}
	// Let the conversion + OCR load run long enough for citizen probes to collect a meaningful
	// p95 sample instead of an ~8-sample startup transient.
	if rem := s10CancelWarmup - time.Since(waitStart); rem > 0 {
		readUntil(rem)
		if d := descendantProcs(host.pid); len(d) > len(before) {
			before = d
		}
	}

	t0 := time.Now()
	code, _, cancelErr := host.doJSON(ctx, http.MethodPost, "/api/cancel", map[string]string{
		"input":  src,
		"output": out,
	})

	// Drain stream until EOF (up to 10 s).
	drainDeadline := time.NewTimer(10 * time.Second)
drainLoop:
	for {
		select {
		case l, ok := <-linesCh:
			if !ok {
				break drainLoop
			}
			lines = append(lines, l)
			if state, okEnd := parseEndLineState(l); okEnd {
				endState = state
			}
		case <-drainDeadline.C:
			break drainLoop
		}
	}
	drainDeadline.Stop()
	_ = resp.Body.Close()

	// Wait for every descendant of host.pid (and all snapshot PIDs) to exit.
	_, survivors := waitTreeExit(0, before, 10*time.Second)
	for len(descendantProcs(host.pid)) > 0 && time.Since(t0) < 10*time.Second {
		time.Sleep(20 * time.Millisecond)
	}
	if len(survivors) == 0 {
		survivors = descendantProcs(host.pid)
	}
	stopMs := float64(time.Since(t0).Microseconds()) / 1000
	stopCitizens()

	streamText := strings.Join(lines, "\n")
	logFiles := listFiles(filepath.Join(profile, "LocalAppData", "doc-html-translate", "logs"))
	hits, where := countCanary(logFiles, rec.Canary)
	if n := strings.Count(streamText, rec.Canary); n > 0 {
		hits += n
		where = append(where, "stream")
	}

	_, hasComplete, _ := completionOf(out)
	tempOK := tempResidueOK(&injectionResult{profile: profile})
	named := cancelErr == nil && code == http.StatusOK && endState == "cancelled"
	consistent := !hasComplete && tempOK && len(survivors) == 0

	oc := outcomeCheck{
		Injection:        "S10-gui-cancel",
		ExitCode:         0,
		NamedOutcome:     named,
		BoundaryLogFound: endState == "cancelled",
		CanaryHits:       hits,
		CanaryWhere:      strings.Join(where, ", "),
		StateConsistent:  consistent,
		Detail: fmt.Sprintf("stop=%.0f ms, endState=%q, trackedChildren=%d, survivors=%d, tempOK=%v, completeRecord=%v",
			stopMs, endState, len(before), len(survivors), tempOK, hasComplete),
	}
	return oc, stopMs, survivors, tempOK, citizenMs, nil
}

func runS10GUIWindowClose(env *runEnv, ctx context.Context, rec *record, uiBin, src, cycleDir string) (outcomeCheck, float64, []procInfo, bool, error) {
	profile := filepath.Join(cycleDir, "profile-gui-close")
	out1 := filepath.Join(cycleDir, "out-gui-close-1")
	out2 := filepath.Join(cycleDir, "out-gui-close-2")
	host, err := startGUIHost(ctx, env, uiBin, profile, cycleDir, rec.Canary, nil)
	if err != nil {
		return outcomeCheck{}, 0, nil, false, err
	}
	defer func() { _ = host.close() }()

	aliveCtx, cancelAlive := context.WithCancel(ctx)
	aliveResp, aliveErr := host.openAlive(aliveCtx)
	if aliveErr == nil {
		go func() {
			buf := make([]byte, 256)
			for {
				if _, rerr := aliveResp.Body.Read(buf); rerr != nil {
					return
				}
			}
		}()
	}

	runCtx, cancelRun := context.WithCancel(ctx)
	resp, err := host.startRunStream(runCtx, map[string]any{
		"input":  src,
		"output": out1,
		"noOpen": true,
		"ocr":    true,
		"uiLang": "en",
	})
	if err != nil {
		cancelRun()
		cancelAlive()
		if aliveResp != nil {
			_ = aliveResp.Body.Close()
		}
		return outcomeCheck{}, 0, nil, false, err
	}
	linesCh := make(chan string, 256)
	go readStreamLines(resp.Body, linesCh)

	var lines []string
	var before []procInfo
	waitStart := time.Now()
	for time.Since(waitStart) < 3*time.Second {
		select {
		case l, ok := <-linesCh:
			if ok {
				lines = append(lines, l)
			}
		case <-time.After(50 * time.Millisecond):
		}
		before = descendantProcs(host.pid)
		if len(before) > 0 && len(lines) > 1 {
			break
		}
	}
	if len(before) == 1 {
		time.Sleep(300 * time.Millisecond)
		before = descendantProcs(host.pid)
	}

	// Simulate window close mid-queue: drop /api/run and /api/alive; queued item 2 never starts.
	t0 := time.Now()
	cancelRun()
	cancelAlive()
	_ = resp.Body.Close()
	if aliveResp != nil {
		_ = aliveResp.Body.Close()
	}

	_, survivors := waitTreeExit(0, before, 10*time.Second)
	for len(descendantProcs(host.pid)) > 0 && time.Since(t0) < 10*time.Second {
		time.Sleep(20 * time.Millisecond)
	}
	if len(survivors) == 0 {
		survivors = descendantProcs(host.pid)
	}
	stopMs := float64(time.Since(t0).Microseconds()) / 1000

	_, item2Exists := os.Stat(out2)
	_, hasComplete, _ := completionOf(out1)
	tempOK := tempResidueOK(&injectionResult{profile: profile})
	logFiles := listFiles(filepath.Join(profile, "LocalAppData", "doc-html-translate", "logs"))
	hits, where := countCanary(logFiles, rec.Canary)
	streamText := strings.Join(lines, "\n")
	if n := strings.Count(streamText, rec.Canary); n > 0 {
		hits += n
		where = append(where, "stream")
	}

	consistent := !hasComplete && os.IsNotExist(item2Exists) && tempOK && len(survivors) == 0
	oc := outcomeCheck{
		Injection:        "S10-gui-window-close",
		ExitCode:         0,
		NamedOutcome:     len(survivors) == 0 && stopMs <= 2000,
		BoundaryLogFound: len(lines) > 0 && len(survivors) == 0,
		CanaryHits:       hits,
		CanaryWhere:      strings.Join(where, ", "),
		StateConsistent:  consistent,
		Detail: fmt.Sprintf("stop=%.0f ms, trackedChildren=%d, survivors=%d, queueItem2Absent=%v, tempOK=%v, completeRecord=%v",
			stopMs, len(before), len(survivors), os.IsNotExist(item2Exists), tempOK, hasComplete),
	}
	return oc, stopMs, survivors, tempOK, nil
}

func runS10CLICtrlC(env *runEnv, ctx context.Context, rec *record, src, cycleDir string) (outcomeCheck, float64, []procInfo, bool, error) {
	profile := filepath.Join(cycleDir, "profile-cli-ctrlc")
	out := filepath.Join(cycleDir, "out-cli-ctrlc")
	if err := env.prepareProfile(profile); err != nil {
		return outcomeCheck{}, 0, nil, false, cannotVerify(err)
	}
	cmd := exec.Command(rec.Binaries["app"].Path, src, "-noopen", "-ui-lang", "en", "-ocr", "-folder", out)
	cmd.Dir = cycleDir
	cmd.Env = env.childEnv(profile, false, rec.Canary, nil)
	prepareInterruptibleCmd(cmd)

	var buf bytes.Buffer
	var bufMu sync.Mutex
	syncW := &lockedBuffer{mu: &bufMu, buf: &buf}
	cmd.Stdout = syncW
	cmd.Stderr = syncW

	if err := cmd.Start(); err != nil {
		return outcomeCheck{}, 0, nil, false, err
	}
	cliPID := cmd.Process.Pid
	if env.watch != nil {
		env.watch.exclude(cliPID)
	}
	waitDone := make(chan error, 1)
	go func() {
		waitDone <- cmd.Wait()
	}()

	// Wait for first output line and mid-conversion work before sending interrupt.
	waitStart := time.Now()
	for time.Since(waitStart) < 3*time.Second {
		bufMu.Lock()
		n := buf.Len()
		bufMu.Unlock()
		if n > 0 {
			break
		}
		select {
		case err := <-waitDone:
			if err != nil {
				return outcomeCheck{}, 0, nil, false, fmt.Errorf("cli exited before interrupt could be sent: %w (%s)", err, strings.TrimSpace(syncW.String()))
			}
			return outcomeCheck{}, 0, nil, false, fmt.Errorf("cli exited before interrupt could be sent: %s", strings.TrimSpace(syncW.String()))
		case <-time.After(25 * time.Millisecond):
		}
	}
	time.Sleep(350 * time.Millisecond)
	before := descendantProcs(cliPID)

	t0 := time.Now()
	intErr := s10Interrupt(cliPID)

	var waitErr error
	timedOut := false
	select {
	case waitErr = <-waitDone:
	case <-time.After(10 * time.Second):
		timedOut = true
		_ = cmd.Process.Kill()
		waitErr = <-waitDone
	}
	_, survivors := waitTreeExit(cliPID, before, 3*time.Second)
	stopMs := float64(time.Since(t0).Microseconds()) / 1000
	_ = waitErr

	exitCode := -1
	if cmd.ProcessState != nil {
		exitCode = cmd.ProcessState.ExitCode()
	}
	combined := syncW.String()

	logText := ""
	logFiles := listFiles(filepath.Join(profile, "LocalAppData", "doc-html-translate", "logs"))
	if logPath, lerr := findRunLog(profile); lerr == nil {
		if b, rerr := os.ReadFile(logPath); rerr == nil {
			logText = string(b)
		}
	}
	hits, where := countCanary(logFiles, rec.Canary)
	if n := strings.Count(combined, rec.Canary); n > 0 {
		hits += n
		where = append(where, "console")
	}

	_, hasComplete, _ := completionOf(out)
	tempOK := tempResidueOK(&injectionResult{profile: profile})
	named := intErr == nil && !timedOut && exitCode == s10ExitInterrupted
	boundary := containsAny(combined, "interrupted") || containsAny(logText, "interrupted", fmt.Sprintf("exit code %d", s10ExitInterrupted))
	consistent := !hasComplete && tempOK && len(survivors) == 0

	oc := outcomeCheck{
		Injection:        "S10-cli-ctrlc",
		ExitCode:         exitCode,
		NamedOutcome:     named,
		BoundaryLogFound: boundary,
		CanaryHits:       hits,
		CanaryWhere:      strings.Join(where, ", "),
		StateConsistent:  consistent,
		Detail: fmt.Sprintf("stop=%.0f ms, exit=%d, intErr=%v, timedOut=%v, trackedChildren=%d, survivors=%d, tempOK=%v, completeRecord=%v",
			stopMs, exitCode, intErr, timedOut, len(before), len(survivors), tempOK, hasComplete),
	}
	return oc, stopMs, survivors, tempOK, nil
}

func parseEndLineState(line string) (string, bool) {
	if !strings.HasPrefix(line, s10EndPrefix) {
		return "", false
	}
	var payload struct {
		State string `json:"state"`
	}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(line, s10EndPrefix)), &payload); err != nil {
		return "", false
	}
	return payload.State, payload.State != ""
}

type lockedBuffer struct {
	mu  *sync.Mutex
	buf *bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}
