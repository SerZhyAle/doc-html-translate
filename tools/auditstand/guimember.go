// guimember.go is the GUI-host member the D2HTML-0264 increment added for the scenes whose matrix
// rows name window budgets that their CLI members cannot reach (S08, S15, S16): one document
// converted through the real window while the host ping (H1), the window ping (H2), the P3 key
// reaction (H3), the P6 citizens (H9/H10) and the focus observer run; every dialog the run opens
// (the paid-translation question, the failure dialog) is recorded, answered with the keyboard on
// its focused safe button, and checked to close and hand focus back.

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// guiMemberOpts configures one GUI member run.
type guiMemberOpts struct {
	name    string
	input   string
	lang    string // the window language for the run ("" = en)
	engine  string // "" = none (the default "Don't translate" is not forced; chrome is the GUI default)
	ocr     bool
	plant   func(profile string) error
	timeout time.Duration
}

// guiDialogFacts is what the stand read from one dialog the run opened.
type guiDialogFacts struct {
	Open          bool   `json:"open"`
	Surface       string `json:"surface"`
	Text          string `json:"text"`
	FocusSafe     bool   `json:"focusSafe"`
	HasFocus      bool   `json:"hasFocus"`
	Lang          string `json:"lang"`
	Closed        bool   `json:"closed"`
	FocusReturned bool   `json:"focusReturned"`
	ByKeyboard    bool   `json:"byKeyboard"`
	Active        string `json:"active"`      // the focused element while the dialog was open
	ActiveAfter   string `json:"activeAfter"` // the focused element after it closed
}

// guiDialogOpenExpr checks whether #dlg is open for both native <dialog> (.open boolean)
// and Sza.UiKit.Web <sza-dialog> (.open() method + data-open attribute).
const guiDialogOpenExpr = `((d)=>!!d && (typeof d.open === 'boolean' ? d.open : d.hasAttribute('data-open')))(document.getElementById('dlg'))`

// guiEndFacts is the window's state after the run ended.
type guiEndFacts struct {
	InFlight bool   `json:"inFlight"`
	StageKey string `json:"stageKey"`
	StageCls string `json:"stageCls"`
	Stage    string `json:"stage"`
	Lang     string `json:"lang"`
	DlgOpen  bool   `json:"dlgOpen"`
}

// guiMemberResult is one GUI member's raw outcome.
type guiMemberResult struct {
	latencies   map[string][]float64
	keyMs       []float64
	focus       []focusEvent
	hwnd        uintptr
	dialogs     []guiDialogFacts
	end         guiEndFacts
	endErr      error
	canaryHits  int
	canaryWhere string
	tempOK      bool
	survivors   int
	out         string
	profile     string
}

// guiMemberJSONSafe turns a value into a JS literal.
func guiMemberJSONSafe(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// runGUIMember converts opts.input through the window and returns what the stand observed.
func runGUIMember(ctx context.Context, env *runEnv, rec *record, uiBin, cycleDir string, opts guiMemberOpts) (*guiMemberResult, error) {
	if opts.timeout <= 0 {
		opts.timeout = 3 * time.Minute
	}
	lang := opts.lang
	if lang == "" {
		lang = "en"
	}
	dir := filepath.Join(cycleDir, "gui-"+opts.name)
	res := &guiMemberResult{
		profile: filepath.Join(dir, "profile"),
		out:     filepath.Join(dir, "out"),
	}
	if err := os.MkdirAll(res.out, 0o755); err != nil {
		return nil, err
	}
	if err := env.prepareProfile(res.profile); err != nil {
		return nil, cannotVerify(err)
	}
	if opts.plant != nil {
		if err := opts.plant(res.profile); err != nil {
			return nil, err
		}
	}
	g, err := startGUIBrowser(ctx, env, uiBin, res.profile, filepath.Join(dir, "browser-profile"), dir, rec.Canary, nil)
	if err != nil {
		return nil, err
	}
	res.hwnd = g.hwnd
	_ = g.dismissAssocPromptIfVisible(ctx, res.profile)

	_ = takeFocusTransitions()
	mon := startSceneMonitors(ctx, g.host, g.hwnd, g.probe, cliCitizenProbes)

	cfg := map[string]any{"input": opts.input, "output": res.out, "lang": lang, "engine": opts.engine, "ocr": opts.ocr}
	setupExpr := fmt.Sprintf(`/*audit:gm-setup*/ (()=>{
		const cfg = %s;
		if (typeof applyLang === 'function') applyLang(cfg.lang);
		document.getElementById('outputFolder').value = cfg.output;
		document.getElementById('chkNoOpen').checked = true;
		const ocr = document.getElementById('chkOCR'); if (ocr) ocr.checked = !!cfg.ocr;
		if (cfg.engine) { const r = document.querySelector('input[name="engine"][value="' + cfg.engine + '"]'); if (r) { r.checked = true; r.dispatchEvent(new Event('change', {bubbles: true})); } }
		addPickedPaths([cfg.input]);
		return true;
	})()`, guiMemberJSONSafe(cfg))
	if _, err := g.probe.evalBool(ctx, setupExpr); err != nil {
		_, _, _ = mon.stop()
		g.close()
		return nil, fmt.Errorf("GUI member %s: setup failed: %w", opts.name, err)
	}
	if ms, _, kerr := measureP3KeyReaction(ctx, g.probe, g.hwnd); kerr == nil {
		res.keyMs = append(res.keyMs, ms)
	} else {
		appendNote(rec, "GUI member %s P3 key probe: %v", opts.name, kerr)
	}
	startExpr := fmt.Sprintf(`/*audit:gm-start*/ (()=>{
		const cfg = %s;
		const run = document.getElementById('btnRun');
		run.focus(); // the user's Run press leaves focus on Run, the invoker a dialog returns to
		run.click();
		return true;
	})()`, guiMemberJSONSafe(cfg))
	if _, err := g.probe.evalBool(ctx, startExpr); err != nil {
		_, _, _ = mon.stop()
		g.close()
		return nil, fmt.Errorf("GUI member %s: start failed: %w", opts.name, err)
	}

	// The run ends, or opens a dialog first: answer each dialog (at most three) on its focused safe
	// button, then wait for the end.
	deadline := time.Now().Add(opts.timeout)
	waitExpr := `/*audit:gm-wait*/ (()=>{ if (` + guiDialogOpenExpr + `) return true; return typeof runInFlight !== 'undefined' && !runInFlight && (document.getElementById('logArea')?.textContent || '').trim().length > 0; })()`
	for i := 0; i < 4; i++ {
		left := time.Until(deadline)
		if left <= 0 {
			res.endErr = fmt.Errorf("timed out after %s", opts.timeout)
			break
		}
		if werr := g.probe.waitCondition(ctx, waitExpr, left); werr != nil {
			res.endErr = werr
			break
		}
		d, open := readGUIDialog(ctx, g)
		if !open {
			break
		}
		if i == 3 {
			res.endErr = fmt.Errorf("more than three dialogs")
			break
		}
		answerGUIDialog(ctx, g, &d)
		res.dialogs = append(res.dialogs, d)
	}
	time.Sleep(200 * time.Millisecond)
	if raw, serr := g.probe.evalString(ctx, `/*audit:gm-state*/ JSON.stringify({
		inFlight: typeof runInFlight !== 'undefined' ? !!runInFlight : false,
		stageKey: (typeof liveStatus !== 'undefined' && liveStatus.progressStage) ? (liveStatus.progressStage.key || '') : '',
		stageCls: (typeof liveStatus !== 'undefined' && liveStatus.progressStage) ? (liveStatus.progressStage.cls || '') : '',
		stage: (document.getElementById('progressStage')?.textContent || '').trim(),
		lang: document.documentElement.lang || '',
		dlgOpen: `+guiDialogOpenExpr+`
	})`); serr == nil {
		_ = json.Unmarshal([]byte(raw), &res.end)
	}

	lat, p4s, skipped := mon.stop()
	res.latencies = lat
	res.focus = takeFocusTransitions()
	rec.Samples = append(rec.Samples, p4s...)
	for _, s := range skipped {
		appendNote(rec, "GUI member %s skipped probe: %s", opts.name, s)
	}
	res.survivors = len(g.close())
	res.canaryHits, res.canaryWhere = checkLogsForCanary(res.profile, rec.Canary)
	if n, where := countCanary(listFiles(res.out), rec.Canary); n > 0 {
		res.canaryHits += n
		res.canaryWhere = strings.TrimPrefix(res.canaryWhere+", "+strings.Join(where, ", "), ", ")
	}
	res.tempOK = tempResidueOK(&injectionResult{profile: res.profile})
	return res, nil
}

// readGUIDialog reads the open dialog, if any.
func readGUIDialog(ctx context.Context, g *guiBrowserSession) (guiDialogFacts, bool) {
	var d guiDialogFacts
	raw, err := g.probe.evalString(ctx, `/*audit:gm-dialog*/ JSON.stringify((()=>{
		const d = document.getElementById('dlg');
		const open = !!d && (typeof d.open === 'boolean' ? d.open : d.hasAttribute('data-open'));
		if (!open) return {open: false};
		const a = document.activeElement;
		return {open: true, surface: d.dataset.surface || '',
			text: ((document.getElementById('dlgTitle')?.textContent || '') + '\n' + (document.getElementById('dlgMsg')?.textContent || '')).trim(),
			focusSafe: !!a && a !== d && d.contains(a) && (a.value === 'no' || a.value === 'ok' || a.value === 'cancel' || a.value === 'close'),
			hasFocus: document.hasFocus(),
			lang: document.documentElement.lang || '',
			active: a ? (a.tagName + '#' + (a.id || '') + '[' + (a.value || '') + ']') : ''};
	})())`)
	if err != nil || json.Unmarshal([]byte(raw), &d) != nil {
		return d, false
	}
	return d, d.Open
}

// answerGUIDialog presses Enter on the focused (safe) answer; when the keystroke did not reach the
// page (no -allow-key-inject and no page hook), it clicks the focused answer instead and records
// that the keyboard did not close it. It then checks the dialog closed and focus left the dialog
// for a real element of the window.
func answerGUIDialog(ctx context.Context, g *guiBrowserSession, d *guiDialogFacts) {
	closedExpr := `/*audit:gm-closed*/ !(` + guiDialogOpenExpr + `)`
	if err := phase4DispatchKey(ctx, g.probe, g.hwnd, vkReturn, false, false); err == nil {
		if g.probe.waitCondition(ctx, closedExpr, 3*time.Second) == nil {
			d.ByKeyboard = true
		}
	}
	if !d.ByKeyboard {
		_, _ = g.probe.evalBool(ctx, `/*audit:gm-click*/ (()=>{ const d = document.getElementById('dlg'); const isOpen = !!d && (typeof d.open === 'boolean' ? d.open : d.hasAttribute('data-open')); const a = document.activeElement; if (isOpen && a && a !== d && d.contains(a)) { a.click(); return true; } return false; })()`)
	}
	d.Closed = g.probe.waitCondition(ctx, closedExpr, 3*time.Second) == nil
	time.Sleep(100 * time.Millisecond)
	d.FocusReturned, _ = g.probe.evalBool(ctx, `/*audit:gm-focus*/ (()=>{ const a = document.activeElement; const d = document.getElementById('dlg'); return !!a && a !== document.body && !(d && d.contains(a)); })()`)
	d.ActiveAfter, _ = g.probe.evalString(ctx, `/*audit:gm-active*/ (()=>{ const a = document.activeElement; return a ? (a.tagName + '#' + (a.id || '') + '[' + (a.value || '') + ']' + (a.disabled ? ' disabled' : '')) : ''; })()`)
}

// guiMemberCells turns one or more GUI member results into the window-side budget entries: H1
// (host ping), H2 (window ping), H3 (key reaction) for property 1 and the P6 citizens for property 3.
func guiMemberCells(rec *record, scene string, results []*guiMemberResult, ctrl *record, evidence string) {
	lat := map[string][]float64{}
	var keyMs []float64
	for _, r := range results {
		for k, vs := range r.latencies {
			lat[k] = append(lat[k], vs...)
		}
		keyMs = append(keyMs, r.keyMs...)
	}
	var p1 []budgetVerdict
	for _, spec := range []struct {
		probe string
		id    string
		limit float64
	}{{"P2.host", "H1", 500}, {"P1.window-ping", "H2", 50}} {
		if vs := lat[spec.probe]; len(vs) > 0 {
			m := summarize(spec.probe, vs)
			rec.Measurements = append(rec.Measurements, m)
			p1 = append(p1, budgetCheckWithLimit(findBudget(spec.id), spec.limit, fmt.Sprintf("p95 %.2f ms (max %.2f ms)", m.P95Ms, m.MaxMs), m.P95Ms, ctrl, spec.probe))
		} else {
			p1 = append(p1, budgetVerdict{ID: spec.id, Verdict: "advisory", Observed: spec.probe + " not sampled", Limit: findBudget(spec.id).limit})
		}
	}
	if len(keyMs) > 0 {
		m := summarize("P3.key-reaction", keyMs)
		rec.Measurements = append(rec.Measurements, m)
		p1 = append(p1, budgetCheckWithLimit(findBudget("H3"), 700, fmt.Sprintf("p95 %.1f ms", m.P95Ms), m.P95Ms, ctrl, ""))
	} else {
		p1 = append(p1, budgetVerdict{ID: "H3", Verdict: "advisory", Observed: "P3 key probe not executed", Limit: findBudget("H3").limit})
	}
	rec.Cells = append(rec.Cells, cellResult{Scene: scene, Property: propResponsiveness, State: "open", Budgets: p1, Evidence: evidence})
	rec.Cells = append(rec.Cells, cellResult{Scene: scene, Property: propNoSystemBlocking, State: "open", Budgets: citizenBudgets(rec, lat, ctrl), Evidence: evidence + "; P6 citizens"})
}
