// scene_s07.go implements S07 convert-fdsec (Phase 1 step 01.03):
//   - creates a synthetic .fd-sec container using the installed FileDO with a fresh generated password
//   - S07-cli-wrong-password: CLI conversion with wrong password via -fdsec-password-env
//   - S07-cli-right-password: CLI conversion with right password via -fdsec-password-env
//   - S07-gui-secret-dialog: GUI /api/run + /api/secret driving wrong password first (retry=true)
//     then right password, timing dialog open (H6) and retry latency (H3), and verifying zero
//     secret/canary leaks and zero private-copy temp residue (H13).
package main

import (
	"context"
	"crypto/rand"
	"doc-html-translate/internal/fdsec"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	s07SecretEnv    = "AUDITSTAND_FDSEC_PW"
	s07SecretPrefix = "\x1edht:secret "
)

var s07CreateContainer = createFdsecContainer

func runSceneS07(env *runEnv, ctx context.Context, cycles int) (*record, error) {
	rec, err := newSceneRecord(env, "S07")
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
	srcEpub := filepath.Join(env.fixturesDir, "epub-small.epub")
	if !fileExists(srcEpub) {
		return rec, cannotVerify(fmt.Errorf("fixture epub-small.epub absent; run -Fixtures first"))
	}

	ctrl := latestControl(env)
	var dialogOpenMsAll []float64
	var dialogRetryMsAll []float64
	allResidueZero := true

	// Property 3: the citizen probes and the focus observer run across every member (CLI and the
	// host-driven secret dialog); the scene opens no window of its own.
	_ = takeFocusTransitions()
	citizens := startSceneMonitors(ctx, nil, 0, nil, cliCitizenProbes)
	citizensStopped := false
	stopCitizens := func() (map[string][]float64, []focusEvent) {
		if citizensStopped {
			return nil, nil
		}
		citizensStopped = true
		lat, _, _ := citizens.stop()
		return lat, takeFocusTransitions()
	}
	defer stopCitizens()

	for cycle := 1; cycle <= cycles; cycle++ {
		cDir := filepath.Join(runDir, fmt.Sprintf("c%d", cycle))
		if err := os.MkdirAll(cDir, 0o755); err != nil {
			return rec, err
		}

		container, pw, err := s07CreateContainer(cDir, srcEpub)
		if err != nil {
			return rec, cannotVerify(fmt.Errorf("create fd-sec container: %w", err))
		}
		wrongPw := "wrong-" + pw

		// 1. CLI wrong password.
		ocWrong, resZeroWrong, err := runS07CLIWrong(env, ctx, rec, container, pw, wrongPw, cDir)
		if err != nil {
			return rec, err
		}
		rec.OutcomeChecks = append(rec.OutcomeChecks, ocWrong)
		if !resZeroWrong {
			allResidueZero = false
		}

		// 2. CLI right password.
		ocRight, resZeroRight, err := runS07CLIRight(env, ctx, rec, container, pw, wrongPw, cDir)
		if err != nil {
			return rec, err
		}
		rec.OutcomeChecks = append(rec.OutcomeChecks, ocRight)
		if !resZeroRight {
			allResidueZero = false
		}

		// 3. GUI secret dialog: wrong password first, then right password.
		ocGUI, openMs, retryMs, resZeroGUI, err := runS07GUISecretDialog(env, ctx, rec, uiBin.Path, container, pw, wrongPw, cDir)
		if err != nil {
			return rec, err
		}
		rec.OutcomeChecks = append(rec.OutcomeChecks, ocGUI)
		dialogOpenMsAll = append(dialogOpenMsAll, openMs)
		dialogRetryMsAll = append(dialogRetryMsAll, retryMs)
		if !resZeroGUI {
			allResidueZero = false
		}
		rec.Measurements = append(rec.Measurements, summarize("S07.dialog-open-ms", []float64{openMs}))
		rec.Measurements = append(rec.Measurements, summarize("S07.dialog-retry-ms", []float64{retryMs}))
	}

	citizenMs, focusEvents := stopCitizens()
	guiAnswered := true
	for _, oc := range rec.OutcomeChecks {
		if strings.HasPrefix(oc.Injection, "S07-gui") {
			guiAnswered = guiAnswered && oc.NamedOutcome
		}
	}
	p3Budgets := citizenBudgets(rec, citizenMs, ctrl)
	h12 := h12FocusVerdict(focusEvents, 0, len(citizenMs["P6.focus-observer"]) > 0, "CLI members and the host-driven secret dialog")
	if h12.Verdict == "pass" && !guiAnswered {
		h12.Verdict = "fail"
	}
	h12.Observed += fmt.Sprintf("; secret dialog answered and closed through the host: %v", guiAnswered)
	p3Budgets = append(p3Budgets, h12)
	rec.Cells = append(rec.Cells, cellResult{
		Scene: "S07", Property: propNoSystemBlocking, State: "open",
		Budgets:  p3Budgets,
		Evidence: "citizen probes and focus observer across the CLI and secret-dialog members",
	})

	openMax := percentile(dialogOpenMsAll, 1.0)
	retryMax := percentile(dialogRetryMsAll, 1.0)
	h6Verdict := passFail(openMax <= 1500)
	h3Verdict := budgetCheck(findBudget("H3"), fmt.Sprintf("retry dialog %.0f ms", retryMax), retryMax, ctrl, "P6.message-latency")
	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S07",
		Property: propResponsiveness,
		State:    "open",
		Budgets: []budgetVerdict{
			{ID: "H6", Verdict: h6Verdict, Observed: fmt.Sprintf("secret dialog open %.0f ms", openMax), Limit: findBudget("H6").limit},
			h3Verdict,
		},
		Evidence: fmt.Sprintf("%d cycle(s) GUI secret dialog timings", cycles),
	})
	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S07",
		Property: propWrappedErrors,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H8", Verdict: "advisory", Observed: "wrong/right CLI + GUI secret retry paths checked", Limit: findBudget("H8").limit}},
		Evidence: fmt.Sprintf("%d outcome checks", len(rec.OutcomeChecks)),
	})
	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S07",
		Property: propLeaks,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H13", Verdict: passFail(allResidueZero), Observed: fmt.Sprintf("private-copy temp residue zero=%v", allResidueZero), Limit: findBudget("H13").limit}},
		Evidence: "redirected Temp + doc-html-translate-fdsec sweep",
	})
	rec.Cells = append(rec.Cells, cellResult{
		Scene:    "S07",
		Property: propUnderstand,
		State:    "open",
		Budgets:  []budgetVerdict{{ID: "H14", Verdict: "advisory", Observed: "wrong-password retry prompt checked", Limit: findBudget("H14").limit}},
		Evidence: fmt.Sprintf("%d outcome checks", len(rec.OutcomeChecks)),
	})

	if _, err := saveRecord(env.runDir(rec.RunID), rec); err != nil {
		return rec, err
	}
	return rec, nil
}

// createFdsecContainer creates a synthetic .fd-sec container using the installed FileDO with
// a freshly generated 24-hex-char password supplied only via environment variable.
func createFdsecContainer(runDir, srcEpub string) (string, string, error) {
	filedo, err := fdsec.Locate()
	if err != nil {
		return "", "", fmt.Errorf("FileDO not found: %w", err)
	}
	var rnd [12]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return "", "", err
	}
	pw := hex.EncodeToString(rnd[:])

	srcDir := filepath.Join(runDir, "sealed-src")
	if err := os.MkdirAll(srcDir, 0o700); err != nil {
		return "", "", err
	}
	defer func() { _ = os.RemoveAll(srcDir) }()

	srcCopy := filepath.Join(srcDir, "report.epub")
	raw, err := os.ReadFile(srcEpub)
	if err != nil {
		return "", "", err
	}
	if err := os.WriteFile(srcCopy, raw, 0o600); err != nil {
		return "", "", err
	}

	container := filepath.Join(runDir, "report.fd-sec")
	_ = os.Remove(container)

	cmd := exec.Command(filedo, "--no-history", srcCopy, "secure", "to", container, "pe:"+s07SecretEnv, "-y")
	cmd.Dir = runDir
	cmd.Env = append(os.Environ(), s07SecretEnv+"="+pw)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", "", fmt.Errorf("filedo secure failed (%v): %s", err, strings.TrimSpace(string(out)))
	}
	if !fileExists(container) {
		return "", "", fmt.Errorf("filedo secure succeeded but %s was not created (%s)", container, strings.TrimSpace(string(out)))
	}
	return container, pw, nil
}

func runS07CLIWrong(env *runEnv, ctx context.Context, rec *record, container, pw, wrongPw, cycleDir string) (outcomeCheck, bool, error) {
	profile := filepath.Join(cycleDir, "profile-cli-wrong")
	out := filepath.Join(cycleDir, "out-cli-wrong")
	mctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	res, err := env.execApp(mctx, rec.Binaries["app"].Path,
		[]string{container, "-noopen", "-ui-lang", "en", "-fdsec-password-env", s07SecretEnv, "-folder", out},
		execOptions{
			ProfileDir: profile,
			Dir:        cycleDir,
			ExtraEnv:   []string{s07SecretEnv + "=" + wrongPw},
		}, rec.Canary)
	if err != nil {
		return outcomeCheck{}, false, err
	}

	files := append(listFiles(profile), listFiles(out)...)
	hits, where := countSecrets(files, res.combinedTail, rec.Canary, pw, wrongPw)
	residue, rerr := fdsecTempResidue(profile)
	resZero := rerr == nil && len(residue) == 0
	noComp := noCompletionRecordOnFailure(&injectionResult{res: res, outDir: out})

	logText := ""
	if lp, lerr := findRunLog(profile); lerr == nil {
		if b, berr := os.ReadFile(lp); berr == nil {
			logText = string(b)
		}
	}
	boundary := containsAny(res.combinedTail, "password is wrong", "could not open") &&
		containsAny(logText, "password is wrong", "could not open")

	oc := outcomeCheck{
		Injection:        "S07-cli-wrong-password",
		ExitCode:         res.ExitCode,
		NamedOutcome:     res.ExitCode != 0,
		BoundaryLogFound: boundary,
		CanaryHits:       hits,
		CanaryWhere:      strings.Join(where, ", "),
		StateConsistent:  noComp && resZero,
		Detail:           fmt.Sprintf("exit %d, wall %.0f ms, residue=%d, noCompletion=%v", res.ExitCode, res.WallMs, len(residue), noComp),
	}
	return oc, resZero, nil
}

func runS07CLIRight(env *runEnv, ctx context.Context, rec *record, container, pw, wrongPw, cycleDir string) (outcomeCheck, bool, error) {
	profile := filepath.Join(cycleDir, "profile-cli-right")
	out := filepath.Join(cycleDir, "out-cli-right")
	mctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	res, err := env.execApp(mctx, rec.Binaries["app"].Path,
		[]string{container, "-noopen", "-ui-lang", "en", "-fdsec-password-env", s07SecretEnv, "-folder", out},
		execOptions{
			ProfileDir: profile,
			Dir:        cycleDir,
			ExtraEnv:   []string{s07SecretEnv + "=" + pw},
		}, rec.Canary)
	if err != nil {
		return outcomeCheck{}, false, err
	}

	files := append(listFiles(profile), listFiles(out)...)
	hits, where := countSecrets(files, res.combinedTail, rec.Canary, pw, wrongPw)
	residue, rerr := fdsecTempResidue(profile)
	resZero := rerr == nil && len(residue) == 0
	_, complete, cerr := completionOf(out)

	logText := ""
	if lp, lerr := findRunLog(profile); lerr == nil {
		if b, berr := os.ReadFile(lp); berr == nil {
			logText = string(b)
		}
	}
	boundary := containsAny(res.combinedTail, "Done.") && logText != ""

	oc := outcomeCheck{
		Injection:        "S07-cli-right-password",
		ExitCode:         res.ExitCode,
		NamedOutcome:     res.ExitCode == 0,
		BoundaryLogFound: boundary,
		CanaryHits:       hits,
		CanaryWhere:      strings.Join(where, ", "),
		StateConsistent:  cerr == nil && complete && resZero,
		Detail:           fmt.Sprintf("exit %d, wall %.0f ms, complete=%v, residue=%d", res.ExitCode, res.WallMs, complete, len(residue)),
	}
	return oc, resZero, nil
}

func runS07GUISecretDialog(env *runEnv, ctx context.Context, rec *record, uiBin, container, pw, wrongPw, cycleDir string) (outcomeCheck, float64, float64, bool, error) {
	profile := filepath.Join(cycleDir, "profile-gui-fdsec")
	out := filepath.Join(cycleDir, "out-gui-fdsec")
	host, err := startGUIHost(ctx, env, uiBin, profile, cycleDir, rec.Canary, nil)
	if err != nil {
		return outcomeCheck{}, 0, 0, false, err
	}
	defer func() { _ = host.close() }()

	tStart := time.Now()
	resp, err := host.startRunStream(ctx, map[string]any{
		"input":  container,
		"output": out,
		"noOpen": true,
		"uiLang": "en",
	})
	if err != nil {
		return outcomeCheck{}, 0, 0, false, err
	}
	defer func() { _ = resp.Body.Close() }()

	linesCh := make(chan string, 256)
	go readStreamLines(resp.Body, linesCh)

	var lines []string
	var firstPromptMs, retryPromptMs float64
	var retryPromptMsg string
	var endState string
	gotFirstPrompt := false
	gotRetryPrompt := false
	var tWrongSent time.Time

	deadline := time.NewTimer(60 * time.Second)
	defer deadline.Stop()

streamLoop:
	for {
		select {
		case l, ok := <-linesCh:
			if !ok {
				break streamLoop
			}
			lines = append(lines, l)
			if sp, okSecret := parseSecretLine(l); okSecret {
				if !sp.Retry && !gotFirstPrompt {
					gotFirstPrompt = true
					firstPromptMs = float64(time.Since(tStart).Microseconds()) / 1000
					tWrongSent = time.Now()
					_, _, _ = host.doJSON(ctx, http.MethodPost, "/api/secret", map[string]any{
						"input":  container,
						"output": out,
						"value":  wrongPw,
						"cancel": false,
					})
				} else if sp.Retry && !gotRetryPrompt {
					gotRetryPrompt = true
					retryPromptMsg = sp.Message
					retryPromptMs = float64(time.Since(tWrongSent).Microseconds()) / 1000
					_, _, _ = host.doJSON(ctx, http.MethodPost, "/api/secret", map[string]any{
						"input":  container,
						"output": out,
						"value":  pw,
						"cancel": false,
					})
				}
			} else if state, okEnd := parseEndLineState(l); okEnd {
				endState = state
			}
		case <-deadline.C:
			break streamLoop
		}
	}

	streamText := strings.Join(lines, "\n")
	files := append(listFiles(profile), listFiles(out)...)
	hits, where := countSecrets(files, streamText, rec.Canary, pw, wrongPw)
	residue, rerr := fdsecTempResidue(profile)
	resZero := rerr == nil && len(residue) == 0
	_, complete, cerr := completionOf(out)

	retryWordingOK := containsAny(retryPromptMsg, "did not open", "wrong")
	oc := outcomeCheck{
		Injection:        "S07-gui-secret-dialog",
		ExitCode:         0,
		NamedOutcome:     gotFirstPrompt && gotRetryPrompt && endState == "done",
		BoundaryLogFound: retryWordingOK && endState == "done",
		CanaryHits:       hits,
		CanaryWhere:      strings.Join(where, ", "),
		StateConsistent:  cerr == nil && complete && resZero,
		Detail: fmt.Sprintf("open=%.0f ms, retry=%.0f ms, firstPrompt=%v, retryPrompt=%v, endState=%q, complete=%v, residue=%d",
			firstPromptMs, retryPromptMs, gotFirstPrompt, gotRetryPrompt, endState, complete, len(residue)),
	}
	return oc, firstPromptMs, retryPromptMs, resZero, nil
}

type secretPromptPayload struct {
	Title   string `json:"title"`
	Message string `json:"message"`
	Retry   bool   `json:"retry"`
}

func parseSecretLine(line string) (secretPromptPayload, bool) {
	if !strings.HasPrefix(line, s07SecretPrefix) {
		return secretPromptPayload{}, false
	}
	var p secretPromptPayload
	if err := json.Unmarshal([]byte(strings.TrimPrefix(line, s07SecretPrefix)), &p); err != nil {
		return secretPromptPayload{}, false
	}
	return p, true
}

// fdsecTempResidue returns every leftover file or per-run workdir left inside redirected Temp
// (including Temp/doc-html-translate-fdsec).
func fdsecTempResidue(profileDir string) ([]string, error) {
	tmpDir := filepath.Join(profileDir, "Temp")
	files, _, err := tempResidue(tmpDir)
	if err != nil {
		return nil, err
	}
	fdsecRoot := filepath.Join(tmpDir, "doc-html-translate-fdsec")
	if entries, rerr := os.ReadDir(fdsecRoot); rerr == nil {
		for _, e := range entries {
			files = append(files, filepath.Join(fdsecRoot, e.Name()))
		}
	}
	return files, nil
}

// countSecrets scans files and captured console/stream text for canary and passwords.
func countSecrets(files []string, console, canary, pw, wrongPw string) (int, []string) {
	total := 0
	var where []string
	for _, secret := range []string{canary, pw, wrongPw} {
		if secret == "" {
			continue
		}
		hits, w := countCanary(files, secret)
		total += hits
		where = append(where, w...)
		if n := strings.Count(console, secret); n > 0 {
			total += n
			where = append(where, "console")
		}
	}
	return total, where
}
