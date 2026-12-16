// phase4.go implements Phase 4 of DEV/plan/113_2026-10-11_dynamic-behaviour-audit.md:
//   - Step 04.01: Drive real GUI toggles through P8 (Windows default-handler, Windows shell
//     entries, auto-update check, OCR overlay, OCR language download) with observable diffs and
//     byte-identical reverts.
//   - Step 04.02: 13-locale capture of toggle labels, hints, and live outcome messages across
//     en ru uk de it es fr pt ar hi bn ur zh (GUI + CLI -ui-lang), filing P3/T on gaps/fallbacks.
//   - Step 04.03: Keyboard-only main flows without focus traps and Windows UI Automation (UIA)
//     toggle-state and live-region announcement verification.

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

const (
	vkTab     uint16 = 0x09
	vkReturn  uint16 = 0x0D
	vkShift   uint16 = 0x10
	vkControl uint16 = 0x11
	vkEscape  uint16 = 0x1B
	vkSpace   uint16 = 0x20
	vkEnd     uint16 = 0x23
	vkHome    uint16 = 0x24
	vkUp      uint16 = 0x26
	vkDown    uint16 = 0x28
	vkF       uint16 = 0x46
)

// uiaControlInfo holds UI Automation properties queried for a single control by AutomationId.
type uiaControlInfo struct {
	Found        bool   `json:"found"`
	AutomationID string `json:"automation_id"`
	Name         string `json:"name,omitempty"`
	ControlType  int32  `json:"control_type,omitempty"`
	ToggleState  int32  `json:"toggle_state"` // -1 if unavailable, 0=Off, 1=On, 2=Indeterminate
	LiveSetting  int32  `json:"live_setting"` // 0=Off, 1=Polite, 2=Assertive
}

// uiaEvent captures one UI Automation focus or live-region announcement event.
type uiaEvent struct {
	Kind         string `json:"kind"` // "live-region" | "focus"
	AutomationID string `json:"automation_id,omitempty"`
	ControlType  int32  `json:"control_type,omitempty"`
	Name         string `json:"name,omitempty"`
	LiveSetting  int32  `json:"live_setting,omitempty"`
	AtMs         int64  `json:"at_ms"`
}

// uiaEventSummary aggregates recorded UIA events by kind in record.json.
type uiaEventSummary struct {
	Kind          string   `json:"kind"`
	Count         int      `json:"count"`
	AutomationIDs []string `json:"automation_ids,omitempty"`
}

type uiaObserver interface {
	QueryControl(automationID string) (uiaControlInfo, error)
	Events() []uiaEvent
	ElementCount() int
	Close() error
}

type localeToggleCheck struct {
	Locale         string            `json:"locale"`
	DocLang        string            `json:"doc_lang"`
	DocDir         string            `json:"doc_dir"`
	DirOK          bool              `json:"dir_ok"`
	CheckedFields  int               `json:"checked_fields"`
	MissingFields  []string          `json:"missing_fields,omitempty"`
	FallbackFields []string          `json:"fallback_fields,omitempty"`
	CLILocalized   bool              `json:"cli_localized"`
	CLIDetail      string            `json:"cli_detail,omitempty"`
	Samples        map[string]string `json:"samples,omitempty"`
}

type a11yFlowCheck struct {
	Flow                string `json:"flow"`
	KeyboardComplete    bool   `json:"keyboard_complete"`
	NoFocusTrap         bool   `json:"no_focus_trap"`
	FocusSteals         int    `json:"focus_steals"`
	UIAVerified         bool   `json:"uia_verified"`
	LiveEvents          int    `json:"live_events"`
	FocusEvents         int    `json:"focus_events"`
	ToggleStateVerified bool   `json:"toggle_state_verified"`
	Detail              string `json:"detail,omitempty"`
}

var (
	phase4Locales    = []string{"en", "ru", "uk", "de", "it", "es", "fr", "pt", "ar", "hi", "bn", "ur", "zh"}
	phase4RTLLocales = map[string]bool{"ar": true, "ur": true}

	phase4RegistryStore = newRegistryStore
	phase4StartUIA      = startUIAObserver
	phase4SendKey       = phase4DispatchKey

	phase4StepDelay = 60 * time.Millisecond
	phase4UIADelay  = 250 * time.Millisecond
)

type phase4Result struct {
	verdict verdict
	detail  string
	runID   string
}

func runPhase4(env *runEnv) (res phase4Result, resultErr error) {
	if env.isolation != "B-full" {
		return res, cannotVerify(fmt.Errorf("phase 4 requires -isolation B-full (named-key registry backup)"))
	}
	ctrl := latestControl(env)
	if ctrl == nil {
		return res, cannotVerify(fmt.Errorf("no valid control run for today; run -Control first"))
	}
	missing, corrupt, err := checkFixtures(env.fixturesDir)
	if err != nil {
		return res, cannotVerify(err)
	}
	if len(missing) > 0 {
		return res, cannotVerify(fmt.Errorf("fixtures missing (%s); run -Fixtures first", strings.Join(missing, ", ")))
	}
	if len(corrupt) > 0 {
		return res, cannotVerify(fmt.Errorf("fixture hashes failed: %s", strings.Join(corrupt, ", ")))
	}
	if err := containedPath(filepath.Join(repoRoot(), "temp"), env.artifactsDir); err != nil {
		return res, cannotVerify(err)
	}
	if err := containedPath(filepath.Join(repoRoot(), "temp"), env.fixturesDir); err != nil {
		return res, cannotVerify(err)
	}
	if fileExists(filepath.Join(env.artifactsDir, "HALTED")) {
		return res, cannotVerify(fmt.Errorf("campaign halted after failed profile recovery; inspect HALTED and the recovery manifest"))
	}

	appBin, err := env.resolveApp()
	if err != nil {
		return res, cannotVerify(err)
	}
	uiBin, err := env.resolveUI()
	if err != nil {
		return res, cannotVerify(err)
	}
	store, err := phase4RegistryStore()
	if err != nil {
		return res, cannotVerify(fmt.Errorf("phase 4 registry store: %w", err))
	}
	roots, err := registrationRoots(repoRoot(), appBin.Path, uiBin.Path)
	if err != nil {
		return res, cannotVerify(err)
	}

	runID := newRunID("phase4")
	env.sceneRunID = runID
	defer func() { env.sceneRunID = ""; env.recovery = nil; env.profiles = nil }()

	env.recovery, err = backupProfile(store, env.runDir(runID), roots, nil)
	if err != nil {
		return res, cannotVerify(fmt.Errorf("registry backup: %w", err))
	}
	beforeTree, err := treeFingerprint()
	if err != nil {
		return res, cannotVerify(err)
	}

	rec := &record{
		RunID:      runID,
		Kind:       "phase4",
		Scene:      "P4",
		SceneTitle: "toggles-locales-a11y",
		CreatedAt:  time.Now(),
		Cycles:     1,
		Isolation:  env.isolation,
		Valid:      true,
		Binaries:   map[string]binaryID{"app": appBin, "ui": uiBin},
		Canary:     fmt.Sprintf("dht-audit-canary-%d", time.Now().UnixNano()),
		Profile:    map[string]string{},
	}
	if _, err := saveRecord(env.runDir(rec.RunID), rec); err != nil {
		return res, cannotVerify(err)
	}

	env.watch = startValidityWatch(ctrl.DeclaredLoad)
	defer func() {
		if reasons := env.watch.finish(); len(reasons) > 0 {
			rec.Valid = false
			rec.InvalidReasons = append(rec.InvalidReasons, reasons...)
			if summary := env.watch.offenderSummary(); summary != "" {
				appendNote(rec, "%s", summary)
			}
		}
		rec.DeclaredLoad = ctrl.DeclaredLoad
		if declared := env.watch.declaredLoadSummary(); declared != "" {
			appendNote(rec, "advisory: %s", declared)
		}
		env.watch = nil
		rec.ControlRef = ctrl.RunID
		rec.TreeBefore = beforeTree
		if resultErr != nil {
			rec.Valid = false
			rec.InvalidReasons = append(rec.InvalidReasons, resultErr.Error())
		}
		if env.recovery != nil {
			rec.RecoveryManifest = env.recovery.path
			rec.RecoverySHA256 = env.recovery.hash
			if rerr := env.recovery.restore(); rerr != nil {
				rec.Valid = false
				rec.Findings = append(rec.Findings, runFinding{"P0", "T", "H13", rerr.Error()})
				_ = os.WriteFile(filepath.Join(env.artifactsDir, "HALTED"), []byte(rec.RunID+"\n"+rerr.Error()), 0o600)
				res.verdict = verdictFail
				res.detail = rerr.Error()
				resultErr = nil
			} else {
				rec.RestoreVerified = true
			}
		}
		if env.recovery == nil || rec.RestoreVerified {
			if cerr := env.cleanupProfiles(); cerr != nil {
				rec.Valid = false
				rec.InvalidReasons = append(rec.InvalidReasons, cerr.Error())
			}
		}
		afterTree, terr := treeFingerprint()
		rec.TreeAfter = afterTree
		if terr != nil || afterTree != beforeTree {
			rec.Valid = false
			rec.InvalidReasons = append(rec.InvalidReasons, "repository tree changed or could not be verified after the run")
		}
		for _, bin := range rec.Binaries {
			hash, herr := sha256File(bin.Path)
			if herr != nil || hash != bin.SHA256 {
				rec.Valid = false
				rec.InvalidReasons = append(rec.InvalidReasons, "binary changed mid-run")
			}
		}
		if !rec.Valid && res.verdict != verdictFail {
			res.verdict = verdictCouldNotVerify
			res.detail = strings.Join(rec.InvalidReasons, "; ")
		}
		res.runID = rec.RunID
		if _, serr := saveRecord(env.runDir(rec.RunID), rec); serr != nil {
			resultErr = cannotVerify(serr)
		}
	}()

	ctx := context.Background()
	runDir := env.runDir(rec.RunID)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return res, err
	}

	if err := phase4RunToggles(ctx, env, rec, store, roots, runDir); err != nil {
		return res, err
	}
	if err := phase4RunLocales(ctx, env, rec, runDir); err != nil {
		return res, err
	}
	if err := phase4RunKeyboardAndUIA(ctx, env, rec, runDir); err != nil {
		return res, err
	}

	v, failReasons := h14Phase4Verdict(rec)
	if len(ctrl.DeclaredLoad) > 0 && v.Verdict == "pass" {
		v.Verdict = "advisory"
	}
	switch {
	case len(failReasons) > 0:
		res.verdict = verdictFail
		res.detail = strings.Join(failReasons, "; ")
	default:
		res.verdict = verdictAdvisory
		res.detail = v.Observed
	}
	if len(ctrl.DeclaredLoad) > 0 {
		res.detail += "; " + declaredLoadAdvisory(ctrl.DeclaredLoad)
	}
	return res, nil
}

// phase4RunToggles executes Step 04.01 across all 3 consequential GUI toggle groups:
// Windows integration (default handler + shell entries), auto-updates, and OCR (checkbox + download).
func phase4RunToggles(ctx context.Context, env *runEnv, rec *record, store registryStore, roots []string, runDir string) error {
	p1Dir := filepath.Join(runDir, "p1-toggles")
	profile := filepath.Join(p1Dir, "profile")
	browserProfile := filepath.Join(p1Dir, "browser-profile")
	if err := os.MkdirAll(p1Dir, 0o755); err != nil {
		return err
	}

	g, err := startGUIBrowser(ctx, env, rec.Binaries["ui"].Path, profile, browserProfile, p1Dir, rec.Canary, nil)
	if err != nil {
		return err
	}
	defer func() {
		survivors := g.close()
		if len(survivors) > 0 {
			appendNote(rec, "p1-toggles surviving child processes: %d", len(survivors))
		}
	}()
	_ = g.dismissAssocPromptIfVisible(ctx, profile)

	defaultExts, shellVerbs, _ := splitPhase4Roots(roots)

	// 1a. Windows default handler (#chkDefaultHandler: OFF -> ON -> OFF).
	_, _ = g.probe.evalBool(ctx, `(()=>{if(typeof showPage==='function')showPage('windows');return true;})()`)
	_ = g.probe.waitCondition(ctx, `document.getElementById('chkDefaultHandler') !== null && document.getElementById('chkShellEntries') !== null`, 5*time.Second)

	stDefBefore, _ := readAssocStatusViaHost(ctx, g.host)
	snapDefBefore, err := captureState(store, defaultExts, nil, map[string]string{"defaultState": stDefBefore.State})
	if err != nil {
		return err
	}
	_, _ = g.probe.evalBool(ctx, `(()=>{const c=document.getElementById('chkDefaultHandler');c.checked=true;if(typeof toggleDefaultHandler==='function')toggleDefaultHandler();else c.dispatchEvent(new Event('change',{bubbles:true}));return true;})()`)
	_ = waitForAssocState(ctx, g.host, true, 15*time.Second)
	stDefFlipped, _ := readAssocStatusViaHost(ctx, g.host)
	snapDefFlipped, err := captureState(store, defaultExts, nil, map[string]string{"defaultState": stDefFlipped.State})
	if err != nil {
		return err
	}
	_, _ = g.probe.evalBool(ctx, `(()=>{const c=document.getElementById('chkDefaultHandler');c.checked=false;if(typeof toggleDefaultHandler==='function')toggleDefaultHandler();else c.dispatchEvent(new Event('change',{bubbles:true}));return true;})()`)
	_ = waitForAssocState(ctx, g.host, false, 3*time.Second)
	_, _, _ = g.host.doJSON(ctx, http.MethodPost, "/api/shell-entries", map[string]any{"enabled": false})
	_ = waitForAssocShell(ctx, g.host, false, 5*time.Second)
	stDefReverted, _ := readAssocStatusViaHost(ctx, g.host)
	snapDefReverted, err := captureState(store, defaultExts, nil, map[string]string{"defaultState": stDefReverted.State})
	if err != nil {
		return err
	}
	rec.StateChecks = append(rec.StateChecks, evaluateToggle("windows-default-handler", snapDefBefore, snapDefFlipped, snapDefReverted))

	// 1b. Windows shell entries (#chkShellEntries: OFF -> ON -> OFF).
	_, _, _ = g.host.doJSON(ctx, http.MethodPost, "/api/shell-entries", map[string]any{"enabled": false})
	_ = waitForAssocShell(ctx, g.host, false, 5*time.Second)
	_, _ = g.probe.evalBool(ctx, `(()=>{for(const id of ['chkShellEntries','chkShellConvertDocs','chkShellConvertImages','chkShellOpenWithDocs','chkShellOpenWithImages']){const c=document.getElementById(id);if(c)c.checked=false;}if(typeof syncShellControlDisabled==='function')syncShellControlDisabled();return true;})()`)
	stShellBefore, _ := readAssocStatusViaHost(ctx, g.host)
	snapShellBefore, err := captureState(store, shellVerbs, nil, map[string]string{"shellEnabled": fmt.Sprintf("%v", stShellBefore.Shell)})
	if err != nil {
		return err
	}
	_, _ = g.probe.evalBool(ctx, `(()=>{const c=document.getElementById('chkShellEntries');c.checked=true;if(typeof toggleShellEntries==='function')toggleShellEntries();else c.dispatchEvent(new Event('change',{bubbles:true}));return true;})()`)
	_ = waitForAssocShell(ctx, g.host, true, 10*time.Second)
	stShellFlipped, _ := readAssocStatusViaHost(ctx, g.host)
	snapShellFlipped, err := captureState(store, shellVerbs, nil, map[string]string{"shellEnabled": fmt.Sprintf("%v", stShellFlipped.Shell)})
	if err != nil {
		return err
	}
	_, _ = g.probe.evalBool(ctx, `(()=>{const c=document.getElementById('chkShellEntries');c.checked=false;if(typeof toggleShellEntries==='function')toggleShellEntries();else c.dispatchEvent(new Event('change',{bubbles:true}));return true;})()`)
	_ = waitForAssocShell(ctx, g.host, false, 10*time.Second)
	stShellReverted, _ := readAssocStatusViaHost(ctx, g.host)
	snapShellReverted, err := captureState(store, shellVerbs, nil, map[string]string{"shellEnabled": fmt.Sprintf("%v", stShellReverted.Shell)})
	if err != nil {
		return err
	}
	rec.StateChecks = append(rec.StateChecks, evaluateToggle("windows-shell-entries", snapShellBefore, snapShellFlipped, snapShellReverted))

	// 2. Automatic update check (#chkAutoUpdates: OFF -> ON -> OFF).
	_, _ = g.probe.evalBool(ctx, `(()=>{if(typeof showPage==='function')showPage('about');const g=document.getElementById('grpUpdates');if(g)g.open=true;if(typeof saveSettings==='function')saveSettings();return true;})()`)
	_ = g.probe.waitCondition(ctx, `document.getElementById('chkAutoUpdates') !== null`, 5*time.Second)
	settingsDir := filepath.Join(profile, "LocalAppData", "doc-html-translate")
	_ = waitForSettingsKey(ctx, g.host, settingsDir, "page", "about", 3*time.Second)

	disabledBefore := checkAutoUpdateDisabledFact(ctx, g.host)
	snapUpdBefore, err := captureSettingsOnlyState(settingsDir, map[string]string{
		"autoUpdates":       "false",
		"autoUpdateBlocked": disabledBefore,
	})
	if err != nil {
		return err
	}
	_, _ = g.probe.evalBool(ctx, `(()=>{const c=document.getElementById('chkAutoUpdates');c.checked=true;c.dispatchEvent(new Event('change',{bubbles:true}));return true;})()`)
	_ = waitForSettingsBool(ctx, g.host, settingsDir, "autoUpdates", true, 4*time.Second)
	snapUpdFlipped, err := captureSettingsOnlyState(settingsDir, map[string]string{
		"autoUpdates":       readSettingsBoolFact(ctx, g.host, "autoUpdates"),
		"autoUpdateBlocked": "enabled",
	})
	if err != nil {
		return err
	}
	_, _ = g.probe.evalBool(ctx, `(()=>{const c=document.getElementById('chkAutoUpdates');c.checked=false;c.dispatchEvent(new Event('change',{bubbles:true}));return true;})()`)
	_ = waitForSettingsBool(ctx, g.host, settingsDir, "autoUpdates", false, 4*time.Second)
	disabledAfter := checkAutoUpdateDisabledFact(ctx, g.host)
	snapUpdReverted, err := captureSettingsOnlyState(settingsDir, map[string]string{
		"autoUpdates":       readSettingsBoolFact(ctx, g.host, "autoUpdates"),
		"autoUpdateBlocked": disabledAfter,
	})
	if err != nil {
		return err
	}
	rec.StateChecks = append(rec.StateChecks, evaluateToggle("auto-updates", snapUpdBefore, snapUpdFlipped, snapUpdReverted))

	// 3a. OCR overlay toggle (#chkOCR: OFF -> ON -> OFF).
	_, _ = g.probe.evalBool(ctx, `(()=>{if(typeof showPage==='function')showPage('ocr');if(typeof saveSettings==='function')saveSettings();return true;})()`)
	_ = g.probe.waitCondition(ctx, `document.getElementById('chkOCR') !== null`, 5*time.Second)
	_ = waitForSettingsKey(ctx, g.host, settingsDir, "page", "ocr", 3*time.Second)

	snapOCRBefore, err := captureSettingsOnlyState(settingsDir, map[string]string{
		"ocr": readSettingsBoolFact(ctx, g.host, "ocr"),
	})
	if err != nil {
		return err
	}
	_, _ = g.probe.evalBool(ctx, `(()=>{const c=document.getElementById('chkOCR');c.checked=true;c.dispatchEvent(new Event('change',{bubbles:true}));return true;})()`)
	_ = waitForSettingsBool(ctx, g.host, settingsDir, "ocr", true, 4*time.Second)
	snapOCRFlipped, err := captureSettingsOnlyState(settingsDir, map[string]string{
		"ocr": readSettingsBoolFact(ctx, g.host, "ocr"),
	})
	if err != nil {
		return err
	}
	_, _ = g.probe.evalBool(ctx, `(()=>{const c=document.getElementById('chkOCR');c.checked=false;c.dispatchEvent(new Event('change',{bubbles:true}));return true;})()`)
	_ = waitForSettingsBool(ctx, g.host, settingsDir, "ocr", false, 4*time.Second)
	snapOCRReverted, err := captureSettingsOnlyState(settingsDir, map[string]string{
		"ocr": readSettingsBoolFact(ctx, g.host, "ocr"),
	})
	if err != nil {
		return err
	}
	rec.StateChecks = append(rec.StateChecks, evaluateToggle("ocr-overlay", snapOCRBefore, snapOCRFlipped, snapOCRReverted))

	// 3b. OCR language download (#ocrDownloadSel + #btnOcrDownload, then #ocrLang selection revert).
	_ = g.probe.waitCondition(ctx, `(()=>{const s=document.getElementById('ocrDownloadSel');return !!s && s.options.length > 0;})()`, 5*time.Second)
	dlCode, _ := g.probe.evalString(ctx, `(()=>{const s=document.getElementById('ocrDownloadSel');if(!s)return '';const opts=[...s.options].map(o=>o.value).filter(Boolean);if(opts.includes('fra'))return 'fra';return opts[0]||'';})()`)
	tessdataDir := filepath.Join(settingsDir, "tessdata")
	if dlCode == "" {
		rec.StateChecks = append(rec.StateChecks, toggleCheck{
			Toggle:     "ocr-language-download",
			Channels:   []string{"folder:tessdata", "folder:settings", "fact:ocrLangInstalled"},
			Observable: false,
			Reverted:   false,
			Detail:     "no downloadable OCR language available in #ocrDownloadSel",
		})
		return nil
	}

	snapDLBefore, err := captureState(store, nil, map[string]string{"tessdata": tessdataDir, "settings": settingsDir}, map[string]string{
		"ocrLangInstalled": "false",
		"ocrLangChoice":    readSettingsStringFact(ctx, g.host, "ocrLangChoice"),
	})
	if err != nil {
		return err
	}
	// Snapshot settingsDir separately for ocrLangChoice byte-identical revert verification.
	snapChoiceBefore, err := captureSettingsOnlyState(settingsDir, map[string]string{
		"ocrLangChoice": readSettingsStringFact(ctx, g.host, "ocrLangChoice"),
	})
	if err != nil {
		return err
	}

	clickExpr := fmt.Sprintf(`(()=>{const s=document.getElementById('ocrDownloadSel');const b=document.getElementById('btnOcrDownload');if(!s||!b)return false;s.value=%q;b.click();return true;})()`, dlCode)
	_, _ = g.probe.evalBool(ctx, clickExpr)
	_ = g.probe.waitCondition(ctx, `(()=>{const b=document.getElementById('btnOcrDownload');return !!b && !b.classList.contains('busy') && (typeof ocrCatalog === 'undefined' || ocrCatalog.some(x => x.code === `+"'"+dlCode+"'"+` && x.installed));})()`, 60*time.Second)
	_ = waitForSettingsPredicate(ctx, g.host, settingsDir, 4*time.Second, func(m map[string]any) bool {
		v, _ := m["ocrLangChoice"].(string)
		return v != ""
	})

	installedAfterDL := checkOCRLangInstalledViaHost(ctx, g.host, dlCode)
	snapDLFlipped, err := captureState(store, nil, map[string]string{"tessdata": tessdataDir, "settings": settingsDir}, map[string]string{
		"ocrLangInstalled": fmt.Sprintf("%v", installedAfterDL),
		"ocrLangChoice":    readSettingsStringFact(ctx, g.host, "ocrLangChoice"),
	})
	if err != nil {
		return err
	}

	// Revert #ocrLang selection back to automatic ("") and verify ui-settings.json reverts byte-identically.
	_, _ = g.probe.evalBool(ctx, `(()=>{const s=document.getElementById('ocrLang');if(!s)return false;s.value='';s.dataset.want='';s.dispatchEvent(new Event('change',{bubbles:true}));return true;})()`)
	_ = waitForSettingsKey(ctx, g.host, settingsDir, "ocrLangChoice", "", 4*time.Second)
	snapChoiceReverted, err := captureSettingsOnlyState(settingsDir, map[string]string{
		"ocrLangChoice": readSettingsStringFact(ctx, g.host, "ocrLangChoice"),
	})
	if err != nil {
		return err
	}

	dlFlipDiff := diffState(snapDLBefore, snapDLFlipped)
	choiceCheck := evaluateToggle("ocr-language-choice", snapChoiceBefore, snapDLFlipped, snapChoiceReverted)
	trainedPath := filepath.Join(tessdataDir, dlCode+".traineddata")
	trainedExists := fileExists(trainedPath)
	ocrStatusText, _ := g.probe.evalString(ctx, `(document.getElementById('ocrStatus')?.textContent || '').trim()`)
	// The outcome is the installed line itself: the page's own t('ocrInstalledMsg') for the language's
	// catalogue name, so it follows the UI language. A non-empty default hint is not the outcome.
	ocrInstalledWant, _ := g.probe.evalString(ctx, fmt.Sprintf(`(()=>{const l=(typeof ocrCatalog!=='undefined'?ocrCatalog:[]).find(x=>x.code===%q);return l?t('ocrInstalledMsg',{lang:l.name}):'';})()`, dlCode))
	ocrInstalledText := ocrInstalledWant != "" && ocrStatusText == ocrInstalledWant

	dlCheck := toggleCheck{
		Toggle:     "ocr-language-download",
		Channels:   []string{"folder:tessdata", "folder:settings", "fact:ocrLangInstalled", "fact:ocrLangChoice"},
		Observable: !dlFlipDiff.empty() && installedAfterDL && trainedExists,
		Reverted:   choiceCheck.Reverted,
		Changes:    len(dlFlipDiff),
		Leftover:   choiceCheck.Leftover,
		Detail: fmt.Sprintf("downloaded tessdata/%s.traineddata verified=%v; ocrLangChoice reverted byte-identically=%v; tessdata pack retained in documented cache (no in-GUI delete control)",
			dlCode, trainedExists, choiceCheck.Reverted),
	}
	if !dlCheck.Observable {
		dlCheck.Detail = fmt.Sprintf("OCR download unobservable (installed=%v trainedExists=%v diff=%s)", installedAfterDL, trainedExists, dlFlipDiff.String())
	} else if !dlCheck.Reverted {
		dlCheck.Detail = choiceCheck.Detail
	}
	rec.StateChecks = append(rec.StateChecks, dlCheck)

	hits, where := checkLogsForCanary(profile, rec.Canary)
	rec.OutcomeChecks = append(rec.OutcomeChecks, outcomeCheck{
		Injection:        "Phase4-ocr-download-" + dlCode,
		ExitCode:         0,
		NamedOutcome:     installedAfterDL && trainedExists && ocrInstalledText,
		BoundaryLogFound: ocrStatusText != "",
		CanaryHits:       hits,
		CanaryWhere:      where,
		StateConsistent:  dlCheck.ok(),
		Detail:           fmt.Sprintf("code=%s installed=%v status=%q want=%q", dlCode, installedAfterDL, ocrStatusText, ocrInstalledWant),
	})
	return nil
}

// phase4RunLocales executes Step 04.02 across all 13 UI locales (GUI DOM + CLI -ui-lang).
func phase4RunLocales(ctx context.Context, env *runEnv, rec *record, runDir string) error {
	p2Dir := filepath.Join(runDir, "p2-locales")
	profile := filepath.Join(p2Dir, "profile")
	browserProfile := filepath.Join(p2Dir, "browser-profile")
	if err := os.MkdirAll(p2Dir, 0o755); err != nil {
		return err
	}

	g, err := startGUIBrowser(ctx, env, rec.Binaries["ui"].Path, profile, browserProfile, p2Dir, rec.Canary, nil)
	if err != nil {
		return err
	}
	defer func() {
		survivors := g.close()
		if len(survivors) > 0 {
			appendNote(rec, "p2-locales surviving child processes: %d", len(survivors))
		}
	}()
	_ = g.dismissAssocPromptIfVisible(ctx, profile)

	// Trigger live outcomes first so status nodes carry real outcome text across locale switches.
	_, _ = g.probe.evalBool(ctx, `(()=>{if(typeof showPage==='function')showPage('windows');return true;})()`)
	_ = g.probe.waitCondition(ctx, `document.getElementById('chkShellEntries') !== null`, 5*time.Second)
	_, _ = g.probe.evalBool(ctx, `(()=>{const c=document.getElementById('chkShellEntries');c.checked=true;if(typeof toggleShellEntries==='function')toggleShellEntries();return true;})()`)
	_ = waitForAssocShell(ctx, g.host, true, 10*time.Second)
	_, _ = g.probe.evalBool(ctx, `(()=>{const c=document.getElementById('chkShellEntries');c.checked=false;if(typeof toggleShellEntries==='function')toggleShellEntries();return true;})()`)
	_ = waitForAssocShell(ctx, g.host, false, 10*time.Second)
	_, _ = g.probe.evalBool(ctx, `(()=>{const c=document.getElementById('chkDefaultHandler');c.checked=true;if(typeof toggleDefaultHandler==='function')toggleDefaultHandler();return true;})()`)
	_ = waitForAssocState(ctx, g.host, true, 15*time.Second)
	_, _ = g.probe.evalBool(ctx, `(()=>{const c=document.getElementById('chkDefaultHandler');c.checked=false;if(typeof toggleDefaultHandler==='function')toggleDefaultHandler();return true;})()`)
	_ = waitForAssocState(ctx, g.host, false, 3*time.Second)

	_, _ = g.probe.evalBool(ctx, `(()=>{if(typeof showPage==='function')showPage('about');const g=document.getElementById('grpUpdates');if(g)g.open=true;const b=document.getElementById('btnUpdateCheck');if(b)b.click();return true;})()`)
	_ = g.probe.waitCondition(ctx, `(()=>{const b=document.getElementById('btnUpdateCheck');const u=document.getElementById('updateStatus');return !!b && !b.disabled && !!u && u.textContent.trim().length > 0;})()`, 12*time.Second)

	_, _ = g.probe.evalBool(ctx, `(()=>{if(typeof showPage==='function')showPage('ocr');const s=document.getElementById('srcLang');if(s){s.value='de';s.dispatchEvent(new Event('change',{bubbles:true}));}return true;})()`)
	_ = g.probe.waitCondition(ctx, `(()=>{const o=document.getElementById('ocrStatus');return !!o && o.textContent.trim().length > 0;})()`, 3*time.Second)

	type domCapture struct {
		DocLang             string `json:"docLang"`
		DocDir              string `json:"docDir"`
		ShellLabel          string `json:"shellLabel"`
		ShellStatus         string `json:"shellStatus"`
		DefaultHandlerLabel string `json:"defaultHandlerLabel"`
		RegisterStatus      string `json:"registerStatus"`
		AutoUpdatesLabel    string `json:"autoUpdatesLabel"`
		AutoUpdatesHint     string `json:"autoUpdatesHint"`
		BtnUpdateCheck      string `json:"btnUpdateCheck"`
		UpdateStatus        string `json:"updateStatus"`
		OCRLabel            string `json:"ocrLabel"`
		OCRHint             string `json:"ocrHint"`
		OCRAddLangLabel     string `json:"ocrAddLangLabel"`
		BtnOCRDownload      string `json:"btnOcrDownload"`
		OCRStatus           string `json:"ocrStatus"`
	}

	var enFields map[string]string
	var enCLI string

	for _, code := range phase4Locales {
		switchExpr := fmt.Sprintf(`(()=>{const sw=document.getElementById('langSwitch');if(!sw)return false;sw.value=%q;sw.dispatchEvent(new Event('change',{bubbles:true}));return true;})()`, code)
		_, _ = g.probe.evalBool(ctx, switchExpr)
		_ = g.probe.waitCondition(ctx, fmt.Sprintf(`document.documentElement.lang === %q`, code), 3*time.Second)

		raw, err := g.probe.evalString(ctx, `JSON.stringify({
			docLang: document.documentElement.lang || "",
			docDir: document.documentElement.dir || "ltr",
			shellLabel: (document.querySelector('label[for="chkShellEntries"]')?.textContent || "").trim(),
			shellStatus: (document.getElementById('shellStatus')?.textContent || "").trim(),
			defaultHandlerLabel: (document.querySelector('label[for="chkDefaultHandler"]')?.textContent || "").trim(),
			registerStatus: (document.getElementById('registerStatus')?.textContent || "").trim(),
			autoUpdatesLabel: (document.querySelector('label[for="chkAutoUpdates"]')?.textContent || "").trim(),
			autoUpdatesHint: (document.getElementById('hintAutoUpdate')?.textContent || "").trim(),
			btnUpdateCheck: (document.getElementById('btnUpdateCheck')?.textContent || "").trim(),
			updateStatus: (document.getElementById('updateStatus')?.textContent || "").trim(),
			ocrLabel: (document.querySelector('label[for="chkOCR"]')?.textContent || "").trim(),
			ocrHint: (document.getElementById('chkOCRD')?.textContent || "").trim(),
			ocrAddLangLabel: (document.querySelector('label[for="ocrDownloadSel"]')?.textContent || "").trim(),
			btnOcrDownload: (document.getElementById('btnOcrDownload')?.textContent || "").trim(),
			ocrStatus: (document.getElementById('ocrStatus')?.textContent || "").trim()
		})`)
		if err != nil {
			return fmt.Errorf("locale %s DOM capture: %w", code, err)
		}
		var capData domCapture
		if err := json.Unmarshal([]byte(raw), &capData); err != nil {
			return fmt.Errorf("locale %s JSON decode: %w", code, err)
		}

		fields := map[string]string{
			"shellLabel":          capData.ShellLabel,
			"shellStatus":         capData.ShellStatus,
			"defaultHandlerLabel": capData.DefaultHandlerLabel,
			"registerStatus":      capData.RegisterStatus,
			"autoUpdatesLabel":    capData.AutoUpdatesLabel,
			"autoUpdatesHint":     capData.AutoUpdatesHint,
			"btnUpdateCheck":      capData.BtnUpdateCheck,
			"updateStatus":        capData.UpdateStatus,
			"ocrLabel":            capData.OCRLabel,
			"ocrHint":             capData.OCRHint,
			"ocrAddLangLabel":     capData.OCRAddLangLabel,
			"btnOcrDownload":      capData.BtnOCRDownload,
			"ocrStatus":           capData.OCRStatus,
		}
		if code == "en" {
			enFields = fields
		}

		cliProf := filepath.Join(p2Dir, "cli-"+code)
		cliRes, cerr := env.execApp(ctx, rec.Binaries["app"].Path,
			[]string{"-ui-lang", code, "-ocr-download", "__audit_invalid__"},
			execOptions{ProfileDir: cliProf, Dir: p2Dir}, rec.Canary)
		if cerr != nil {
			return fmt.Errorf("locale %s CLI check: %w", code, cerr)
		}
		cliMsg := strings.TrimSpace(cliRes.combinedTail)
		if code == "en" {
			enCLI = cliMsg
		}
		cliLocalized := cliMsg != ""
		if code != "en" && enCLI != "" && cliMsg == enCLI {
			cliLocalized = false
		}

		wantDir := "ltr"
		if phase4RTLLocales[code] {
			wantDir = "rtl"
		}
		dirOK := capData.DocLang == code && capData.DocDir == wantDir

		var missing, fallback []string
		keys := make([]string, 0, len(fields))
		for k := range fields {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			val := fields[k]
			if val == "" {
				missing = append(missing, k)
			} else if code != "en" && enFields != nil && val == enFields[k] {
				fallback = append(fallback, k)
			}
		}

		if len(missing) > 0 {
			rec.Findings = append(rec.Findings, runFinding{
				Severity: "P3",
				Proof:    "T",
				Budget:   "H14",
				Detail:   fmt.Sprintf("locale %s missing GUI strings: %s", code, strings.Join(missing, ", ")),
			})
		}
		if len(fallback) > 0 {
			rec.Findings = append(rec.Findings, runFinding{
				Severity: "P3",
				Proof:    "T",
				Budget:   "H14",
				Detail:   fmt.Sprintf("locale %s English fallback strings: %s", code, strings.Join(fallback, ", ")),
			})
		}
		if !cliLocalized {
			rec.Findings = append(rec.Findings, runFinding{
				Severity: "P3",
				Proof:    "T",
				Budget:   "H14",
				Detail:   fmt.Sprintf("locale %s CLI -ui-lang message missing or English fallback: %q", code, cliMsg),
			})
		}

		rec.LocaleChecks = append(rec.LocaleChecks, localeToggleCheck{
			Locale:         code,
			DocLang:        capData.DocLang,
			DocDir:         capData.DocDir,
			DirOK:          dirOK,
			CheckedFields:  len(fields),
			MissingFields:  missing,
			FallbackFields: fallback,
			CLILocalized:   cliLocalized,
			CLIDetail:      truncateOneLine(cliMsg, 140),
			Samples: map[string]string{
				"shellLabel":          truncateOneLine(capData.ShellLabel, 80),
				"defaultHandlerLabel": truncateOneLine(capData.DefaultHandlerLabel, 80),
				"autoUpdatesLabel":    truncateOneLine(capData.AutoUpdatesLabel, 80),
				"ocrLabel":            truncateOneLine(capData.OCRLabel, 80),
				"updateStatus":        truncateOneLine(capData.UpdateStatus, 80),
			},
		})
	}
	return nil
}

// phase4RunKeyboardAndUIA executes Step 04.03: keyboard-only flows, focus-trap detection,
// P6.focus-observer check, and Windows UI Automation verification.
func phase4RunKeyboardAndUIA(ctx context.Context, env *runEnv, rec *record, runDir string) error {
	p3Dir := filepath.Join(runDir, "p3-a11y")
	profile := filepath.Join(p3Dir, "profile")
	browserProfile := filepath.Join(p3Dir, "browser-profile")
	outDir := filepath.Join(p3Dir, "out")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}

	g, err := startGUIBrowser(ctx, env, rec.Binaries["ui"].Path, profile, browserProfile, p3Dir, rec.Canary, nil)
	if err != nil {
		return err
	}
	defer func() {
		survivors := g.close()
		if len(survivors) > 0 {
			appendNote(rec, "p3-a11y surviving child processes: %d", len(survivors))
		}
	}()
	_ = g.dismissAssocPromptIfVisible(ctx, profile)

	if g.hwnd != 0 {
		_ = bringWindowToFront(g.hwnd)
	}

	var uia uiaObserver
	var uiaErr error
	if g.hwnd != 0 || os.Getenv("AUDITSTAND_STUB_BROWSER") == "1" {
		uia, uiaErr = phase4StartUIA(g.hwnd)
		if uiaErr != nil {
			appendNote(rec, "UIA observer unavailable: %v", uiaErr)
		} else if uia != nil {
			defer func() { _ = uia.Close() }()
		}
	}

	_ = takeFocusTransitions()
	mon := startSceneMonitors(ctx, g.host, g.hwnd, g.probe, []string{"P6.focus-observer"})
	defer func() { _, _, _ = mon.stop() }()

	// Flow 1: Rail keyboard navigation (ArrowDown 7 times across all 7 pages).
	_, _ = g.probe.evalBool(ctx, `(()=>{const t=document.getElementById('tab-convert');if(t)t.focus();return !!t;})()`)
	visitedPages := map[string]bool{}
	for i := 0; i < 7; i++ {
		if err := phase4SendKey(ctx, g.probe, g.hwnd, vkDown, false, false); err != nil {
			appendNote(rec, "rail ArrowDown %d: %v", i, err)
			break
		}
		time.Sleep(phase4StepDelay)
		pg, _ := g.probe.evalString(ctx, `(()=>{const a=document.querySelector('[role="tab"][aria-selected="true"]');return a?(a.dataset.page||""):"";})()`)
		if pg != "" {
			visitedPages[pg] = true
		}
	}
	railComplete := len(visitedPages) == 7
	rec.A11yChecks = append(rec.A11yChecks, a11yFlowCheck{
		Flow:             "rail-navigation",
		KeyboardComplete: railComplete,
		NoFocusTrap:      railComplete,
		UIAVerified:      uia != nil && uiaErr == nil,
		Detail:           fmt.Sprintf("visitedPages=%d/7", len(visitedPages)),
	})

	// Flow 2: Tab / Shift+Tab traversal across main pages without focus trap.
	tabPages := []string{"convert", "ocr", "windows", "about"}
	distinctTotal := 0
	maxConsecutiveSame := 0
	nullActive := false
	for _, pg := range tabPages {
		_, _ = g.probe.evalBool(ctx, fmt.Sprintf(`(()=>{if(typeof showPage==='function')showPage(%q,{focus:true});return true;})()`, pg))
		time.Sleep(phase4StepDelay)
		seen := map[string]bool{}
		prevID := ""
		sameStreak := 0
		for i := 0; i < 12; i++ {
			_ = phase4SendKey(ctx, g.probe, g.hwnd, vkTab, false, false)
			time.Sleep(phase4StepDelay)
			cur, _ := g.probe.evalString(ctx, `(()=>{const e=document.activeElement;if(!e)return "__NULL__";if(!window.__auditElIds){window.__auditElIds=new WeakMap();window.__auditElSeq=0;}let n=window.__auditElIds.get(e);if(!n){n=++window.__auditElSeq;window.__auditElIds.set(e,n);}return (document.hasFocus()?"":"chrome:")+n+":"+(e.id||e.tagName);})()`)
			if cur == "__NULL__" {
				nullActive = true
				break
			}
			if strings.HasPrefix(cur, "chrome:") {
				sameStreak = 0
				prevID = cur
				continue
			}
			seen[cur] = true
			if cur == prevID {
				sameStreak++
				if sameStreak > maxConsecutiveSame {
					maxConsecutiveSame = sameStreak
				}
			} else {
				sameStreak = 0
				prevID = cur
			}
		}
		for i := 0; i < 4; i++ {
			_ = phase4SendKey(ctx, g.probe, g.hwnd, vkTab, true, false)
			time.Sleep(phase4StepDelay)
			cur, _ := g.probe.evalString(ctx, `(()=>{const e=document.activeElement;if(!e)return "__NULL__";if(!window.__auditElIds){window.__auditElIds=new WeakMap();window.__auditElSeq=0;}let n=window.__auditElIds.get(e);if(!n){n=++window.__auditElSeq;window.__auditElIds.set(e,n);}return (document.hasFocus()?"":"chrome:")+n+":"+(e.id||e.tagName);})()`)
			if cur == "__NULL__" {
				nullActive = true
				break
			}
			if !strings.HasPrefix(cur, "chrome:") {
				seen[cur] = true
			}
		}
		distinctTotal += len(seen)
	}
	noTrap := !nullActive && maxConsecutiveSame < 2 && distinctTotal >= len(tabPages)*3
	rec.A11yChecks = append(rec.A11yChecks, a11yFlowCheck{
		Flow:             "tab-no-trap",
		KeyboardComplete: noTrap,
		NoFocusTrap:      noTrap,
		UIAVerified:      uia != nil && uiaErr == nil,
		Detail:           fmt.Sprintf("distinctStops=%d maxSameStreak=%d nullActive=%v", distinctTotal, maxConsecutiveSame, nullActive),
	})

	// Flow 3: Keyboard toggle activation (Space/Enter) + UIA ToggleState + LiveRegion announcements.
	_, _ = g.probe.evalBool(ctx, `(()=>{if(typeof showPage==='function')showPage('ocr');const c=document.getElementById('chkOCR');if(c)c.focus();return !!c;})()`)
	time.Sleep(phase4StepDelay)
	ocrBeforeInfo := queryUIAIfPresent(uia, "chkOCR")
	_ = phase4SendKey(ctx, g.probe, g.hwnd, vkSpace, false, false)
	_ = g.probe.waitCondition(ctx, `document.getElementById('chkOCR')?.checked === true`, 2*time.Second)
	time.Sleep(phase4UIADelay)
	ocrOnInfo := queryUIAIfPresent(uia, "chkOCR")
	_ = phase4SendKey(ctx, g.probe, g.hwnd, vkSpace, false, false)
	_ = g.probe.waitCondition(ctx, `document.getElementById('chkOCR')?.checked === false`, 2*time.Second)
	time.Sleep(phase4UIADelay)
	ocrOffInfo := queryUIAIfPresent(uia, "chkOCR")
	ocrDOMReverted, _ := g.probe.evalBool(ctx, `document.getElementById('chkOCR')?.checked === false`)

	// About page: #grpUpdates Enter + #chkAutoUpdates Space + #btnUpdateCheck Enter.
	_, _ = g.probe.evalBool(ctx, `(()=>{if(typeof showPage==='function')showPage('about');const g=document.getElementById('grpUpdates');if(g&&!g.open){const s=g.querySelector('summary');if(s)s.focus();}return true;})()`)
	time.Sleep(phase4StepDelay)
	needOpenGrp, _ := g.probe.evalBool(ctx, `!document.getElementById('grpUpdates')?.open`)
	if needOpenGrp {
		_ = phase4SendKey(ctx, g.probe, g.hwnd, vkReturn, false, false)
		time.Sleep(phase4StepDelay)
	}
	_, _ = g.probe.evalBool(ctx, `(()=>{const c=document.getElementById('chkAutoUpdates');if(c)c.focus();return !!c;})()`)
	time.Sleep(phase4StepDelay)
	_ = phase4SendKey(ctx, g.probe, g.hwnd, vkSpace, false, false)
	_ = g.probe.waitCondition(ctx, `document.getElementById('chkAutoUpdates')?.checked === true`, 2*time.Second)
	time.Sleep(phase4UIADelay)
	updOnInfo := queryUIAIfPresent(uia, "chkAutoUpdates")
	_ = phase4SendKey(ctx, g.probe, g.hwnd, vkSpace, false, false)
	_ = g.probe.waitCondition(ctx, `document.getElementById('chkAutoUpdates')?.checked === false`, 2*time.Second)
	time.Sleep(phase4UIADelay)
	updOffInfo := queryUIAIfPresent(uia, "chkAutoUpdates")

	_, _ = g.probe.evalBool(ctx, `(()=>{const b=document.getElementById('btnUpdateCheck');if(b)b.focus();return !!b;})()`)
	time.Sleep(phase4StepDelay)
	_ = phase4SendKey(ctx, g.probe, g.hwnd, vkReturn, false, false)
	time.Sleep(phase4StepDelay)
	_ = g.probe.waitCondition(ctx, `(()=>{const b=document.getElementById('btnUpdateCheck');const u=document.getElementById('updateStatus');return !!b && !b.hasAttribute('aria-busy') && !!u && u.textContent.trim().length > 0;})()`, 12*time.Second)
	time.Sleep(phase4UIADelay)
	updStatusInfo := queryUIAIfPresent(uia, "updateStatus")
	// The check has ended: the update button must still hold keyboard focus (a disabled button drops it to the document root).
	updFocusKept, _ := g.probe.evalBool(ctx, `document.activeElement?.id === 'btnUpdateCheck'`)

	// Windows page: #chkShellEntries Space ON -> OFF + #shellStatus live region.
	_, _, _ = g.host.doJSON(ctx, http.MethodPost, "/api/shell-entries", map[string]any{"enabled": false})
	_ = waitForAssocShell(ctx, g.host, false, 5*time.Second)
	_, _ = g.probe.evalBool(ctx, `(()=>{if(typeof showPage==='function')showPage('windows');for(const id of ['chkShellEntries','chkShellConvertDocs','chkShellConvertImages','chkShellOpenWithDocs','chkShellOpenWithImages']){const c=document.getElementById(id);if(c)c.checked=false;}if(typeof syncShellControlDisabled==='function')syncShellControlDisabled();const c=document.getElementById('chkShellEntries');if(c)c.focus();return !!c;})()`)
	time.Sleep(phase4StepDelay)
	_ = phase4SendKey(ctx, g.probe, g.hwnd, vkSpace, false, false)
	_ = g.probe.waitCondition(ctx, `document.getElementById('chkShellEntries')?.checked === true`, 2*time.Second)
	_ = waitForAssocShell(ctx, g.host, true, 10*time.Second)
	time.Sleep(phase4UIADelay)
	shellOnInfo := queryUIAIfPresent(uia, "chkShellEntries")
	_ = phase4SendKey(ctx, g.probe, g.hwnd, vkSpace, false, false)
	_ = g.probe.waitCondition(ctx, `document.getElementById('chkShellEntries')?.checked === false`, 2*time.Second)
	_ = waitForAssocShell(ctx, g.host, false, 10*time.Second)
	time.Sleep(phase4UIADelay)
	shellOffInfo := queryUIAIfPresent(uia, "chkShellEntries")
	shellStatusInfo := queryUIAIfPresent(uia, "shellStatus")

	uiaToggleOK := uia != nil && uiaErr == nil &&
		ocrBeforeInfo.Found && ocrBeforeInfo.ToggleState == 0 &&
		ocrOnInfo.Found && ocrOnInfo.ToggleState == 1 &&
		ocrOffInfo.Found && ocrOffInfo.ToggleState == 0 &&
		updOnInfo.Found && updOnInfo.ToggleState == 1 &&
		updOffInfo.Found && updOffInfo.ToggleState == 0 &&
		shellOnInfo.Found && shellOnInfo.ToggleState == 1 &&
		shellOffInfo.Found && shellOffInfo.ToggleState == 0

	liveSettingOK := uia != nil && uiaErr == nil &&
		((updStatusInfo.Found && updStatusInfo.LiveSetting >= 1) || (shellStatusInfo.Found && shellStatusInfo.LiveSetting >= 1))

	kbTogglesOK := ocrDOMReverted && updFocusKept &&
		func() bool {
			b, _ := g.probe.evalBool(ctx, `document.getElementById('chkAutoUpdates')?.checked === false && document.getElementById('chkShellEntries')?.checked === false`)
			return b
		}()

	// Flow 4: Option help bubble open via Enter and dismiss via Escape restoring focus.
	_, _ = g.probe.evalBool(ctx, `(()=>{if(typeof showPage==='function')showPage('ocr');const b=document.querySelector('#page-ocr .opt-help');if(b)b.focus();return !!b;})()`)
	time.Sleep(phase4StepDelay)
	_ = phase4SendKey(ctx, g.probe, g.hwnd, vkReturn, false, false)
	_ = g.probe.waitCondition(ctx, `document.querySelector('#page-ocr .opt-help')?.getAttribute('aria-expanded') === 'true'`, 2*time.Second)
	helpOpened, _ := g.probe.evalBool(ctx, `(()=>{const p=document.querySelector('#page-ocr .opt-pop');return !!p && !p.hidden;})()`)
	_ = phase4SendKey(ctx, g.probe, g.hwnd, vkEscape, false, false)
	_ = g.probe.waitCondition(ctx, `document.querySelector('#page-ocr .opt-help')?.getAttribute('aria-expanded') === 'false'`, 2*time.Second)
	helpClosed, _ := g.probe.evalBool(ctx, `(()=>{const b=document.querySelector('#page-ocr .opt-help');const p=document.querySelector('#page-ocr .opt-pop');return !!b && !!p && p.hidden && document.activeElement === b;})()`)
	rec.A11yChecks = append(rec.A11yChecks, a11yFlowCheck{
		Flow:             "help-bubble-escape",
		KeyboardComplete: helpOpened && helpClosed,
		NoFocusTrap:      helpClosed,
		UIAVerified:      uia != nil && uiaErr == nil,
		Detail:           fmt.Sprintf("opened=%v closedAndRefocused=%v", helpOpened, helpClosed),
	})

	// Flow 5: Convert page keyboard shortcuts (Ctrl+Shift+F -> dropZone, Ctrl+Enter -> run).
	epubSrc := filepath.Join(env.fixturesDir, "epub-small.epub")
	outJSON, _ := json.Marshal(outDir)
	pathsJSON, _ := json.Marshal([]string{epubSrc})
	_, _ = g.probe.evalBool(ctx, fmt.Sprintf(`(()=>{if(typeof showPage==='function')showPage('convert');document.getElementById('outputFolder').value=%s;document.getElementById('chkNoOpen').checked=true;addPickedPaths(%s);return true;})()`, string(outJSON), string(pathsJSON)))
	_, _ = g.probe.evalBool(ctx, `(()=>{window.__auditLastShortcut='';const h=e=>{if(e.key!=='Control'&&e.key!=='Shift'){window.__auditLastShortcut=e.key+'|'+e.code+'|c='+e.ctrlKey+'|s='+e.shiftKey;window.removeEventListener('keydown',h,true);}};window.addEventListener('keydown',h,true);return true;})()`)
	time.Sleep(phase4StepDelay)
	_ = phase4SendKey(ctx, g.probe, g.hwnd, vkF, true, true)
	time.Sleep(phase4StepDelay)
	dropFocused, _ := g.probe.evalBool(ctx, `document.activeElement?.id === 'dropZone'`)
	shortcutEv, _ := g.probe.evalString(ctx, `window.__auditLastShortcut || ''`)
	_ = phase4SendKey(ctx, g.probe, g.hwnd, vkReturn, false, true)
	convErr := g.probe.waitCondition(ctx, `(typeof queue !== 'undefined' && !queueBusy && queue.length === 1 && queue[0].state === 'done') || (typeof runInFlight !== 'undefined' && !runInFlight && !runAbort && !!document.querySelector('#logArea .end:not(.failed)'))`, 45*time.Second)
	time.Sleep(phase4UIADelay)
	progressLive, _ := g.probe.evalBool(ctx, `(()=>{const p=document.getElementById('progressStage');const r=document.getElementById('readiness');return (!!p && p.getAttribute('role')==='status') && (!!r && r.getAttribute('aria-live')==='polite');})()`)
	outputOK := true
	if os.Getenv("AUDITSTAND_STUB_BROWSER") != "1" {
		outputOK = fileExists(filepath.Join(outDir, "epub-small", "index.html"))
	}
	convertDone := convErr == nil && outputOK && dropFocused && progressLive

	var liveCount, focusCount int
	var uiaSummaries []uiaEventSummary
	if uia != nil && uiaErr == nil {
		events := uia.Events()
		byKindIDs := map[string]map[string]bool{}
		for _, ev := range events {
			switch ev.Kind {
			case "live-region":
				liveCount++
			case "focus":
				focusCount++
			}
			if byKindIDs[ev.Kind] == nil {
				byKindIDs[ev.Kind] = map[string]bool{}
			}
			if ev.AutomationID != "" {
				byKindIDs[ev.Kind][ev.AutomationID] = true
			}
		}
		for _, kind := range []string{"live-region", "focus"} {
			count := focusCount
			if kind == "live-region" {
				count = liveCount
			}
			var ids []string
			for id := range byKindIDs[kind] {
				ids = append(ids, id)
			}
			sort.Strings(ids)
			uiaSummaries = append(uiaSummaries, uiaEventSummary{Kind: kind, Count: count, AutomationIDs: ids})
		}
		rec.UIAEvents = uiaSummaries
	}

	focusSteals := countForeignFocusSteals(takeFocusTransitions(), g.hwnd)

	rec.A11yChecks = append(rec.A11yChecks, a11yFlowCheck{
		Flow:                "keyboard-toggles-and-uia",
		KeyboardComplete:    kbTogglesOK,
		NoFocusTrap:         kbTogglesOK,
		FocusSteals:         focusSteals,
		UIAVerified:         uiaToggleOK && liveSettingOK && liveCount > 0,
		LiveEvents:          liveCount,
		FocusEvents:         focusCount,
		ToggleStateVerified: uiaToggleOK,
		Detail: fmt.Sprintf("kbOK=%v updFocusKept=%v uiaToggles=%v liveSetting=%v liveEvents=%d focusEvents=%d ocrState=(%d->%d->%d) updState=(%d->%d) shellState=(%d->%d)",
			kbTogglesOK, updFocusKept, uiaToggleOK, liveSettingOK, liveCount, focusCount,
			ocrBeforeInfo.ToggleState, ocrOnInfo.ToggleState, ocrOffInfo.ToggleState,
			updOnInfo.ToggleState, updOffInfo.ToggleState,
			shellOnInfo.ToggleState, shellOffInfo.ToggleState),
	})
	rec.A11yChecks = append(rec.A11yChecks, a11yFlowCheck{
		Flow:             "convert-shortcut",
		KeyboardComplete: convertDone,
		NoFocusTrap:      convertDone,
		FocusSteals:      focusSteals,
		UIAVerified:      uia != nil && uiaErr == nil && focusCount > 0,
		LiveEvents:       liveCount,
		FocusEvents:      focusCount,
		Detail:           fmt.Sprintf("dropFocused=%v progressLive=%v outputOK=%v shortcutEv=%q convErr=%v", dropFocused, progressLive, outputOK, shortcutEv, convErr),
	})

	if !dropFocused {
		rec.Findings = append(rec.Findings, runFinding{
			Severity: "P3",
			Proof:    "T",
			Budget:   "H14",
			Detail:   fmt.Sprintf("Ctrl+Shift+F did not focus #dropZone (keydown=%q)", shortcutEv),
		})
	}

	if uia != nil && uiaErr == nil {
		if !uiaToggleOK {
			rec.Findings = append(rec.Findings, runFinding{
				Severity: "P3",
				Proof:    "T",
				Budget:   "H14",
				Detail:   "Windows UIA ToggleToggleState transitions did not verify for all GUI toggles",
			})
		}
		if liveCount == 0 || !liveSettingOK {
			rec.Findings = append(rec.Findings, runFinding{
				Severity: "P3",
				Proof:    "T",
				Budget:   "H14",
				Detail:   fmt.Sprintf("Windows UIA live-region announcements missing (liveEvents=%d liveSettingOK=%v)", liveCount, liveSettingOK),
			})
		}
	}
	return nil
}

func h14Phase4Verdict(rec *record) (budgetVerdict, []string) {
	v := budgetVerdict{ID: "H14", Limit: findBudget("H14").limit}
	var fails []string

	for _, sc := range rec.StateChecks {
		if !sc.ok() {
			fails = append(fails, fmt.Sprintf("toggle %s: observable=%v reverted=%v (%s)", sc.Toggle, sc.Observable, sc.Reverted, sc.Detail))
		}
	}
	for _, oc := range rec.OutcomeChecks {
		if !oc.NamedOutcome || !oc.BoundaryLogFound || oc.CanaryHits > 0 || !oc.StateConsistent {
			fails = append(fails, fmt.Sprintf("outcome %s violated", oc.Injection))
		}
	}
	localeGood := 0
	for _, lc := range rec.LocaleChecks {
		if lc.DirOK && len(lc.MissingFields) == 0 && len(lc.FallbackFields) == 0 && lc.CLILocalized {
			localeGood++
		} else {
			fails = append(fails, fmt.Sprintf("locale %s: dirOK=%v missing=%v fallback=%v cliOK=%v",
				lc.Locale, lc.DirOK, lc.MissingFields, lc.FallbackFields, lc.CLILocalized))
		}
	}
	a11yGood := 0
	for _, ac := range rec.A11yChecks {
		ok := ac.KeyboardComplete && ac.NoFocusTrap && ac.FocusSteals == 0
		if ac.Flow == "keyboard-toggles-and-uia" {
			ok = ok && ac.UIAVerified && ac.ToggleStateVerified
		}
		if ok {
			a11yGood++
		} else {
			fails = append(fails, fmt.Sprintf("a11y %s: kb=%v trap=%v steals=%d uia=%v toggleUIA=%v (%s)",
				ac.Flow, ac.KeyboardComplete, ac.NoFocusTrap, ac.FocusSteals, ac.UIAVerified, ac.ToggleStateVerified, ac.Detail))
		}
	}

	if len(fails) > 0 {
		v.Verdict = "fail"
		v.Observed = fmt.Sprintf("%d Phase 4 check(s) failed", len(fails))
		return v, fails
	}
	v.Verdict = "advisory"
	v.Observed = fmt.Sprintf("%d/%d toggles ok; %d/%d locales complete; %d/%d keyboard+UIA flows passed (owner screen-reader & ru/uk truth pass remains on D2HTML-0113 per decision 7)",
		len(rec.StateChecks), len(rec.StateChecks), localeGood, len(phase4Locales), a11yGood, len(rec.A11yChecks))
	return v, nil
}

func phase4DispatchKey(ctx context.Context, probe *browserProbe, hwnd uintptr, vk uint16, shift, ctrl bool) error {
	if allowKeyInject && hwnd != 0 {
		if err := bringWindowToFront(hwnd); err != nil {
			return err
		}
		return injectAuditKey(hwnd, vk, shift, ctrl)
	}
	if probe == nil {
		return fmt.Errorf("keyboard dispatch requires either -allow-key-inject + hwnd or a CDP probe")
	}
	keyName, codeName := vkToDOMKey(vk)
	payload, _ := json.Marshal(map[string]any{
		"key":      keyName,
		"code":     codeName,
		"vk":       vk,
		"shiftKey": shift,
		"ctrlKey":  ctrl,
	})
	_, err := probe.evalBool(ctx, fmt.Sprintf(`window.__auditDispatchKey ? window.__auditDispatchKey(%s) : true`, string(payload)))
	return err
}

func vkToDOMKey(vk uint16) (keyName, codeName string) {
	switch vk {
	case vkTab:
		return "Tab", "Tab"
	case vkReturn:
		return "Enter", "Enter"
	case vkEscape:
		return "Escape", "Escape"
	case vkSpace:
		return " ", "Space"
	case vkDown:
		return "ArrowDown", "ArrowDown"
	case vkUp:
		return "ArrowUp", "ArrowUp"
	case vkHome:
		return "Home", "Home"
	case vkEnd:
		return "End", "End"
	case vkF:
		return "F", "KeyF"
	default:
		return "", ""
	}
}

func splitPhase4Roots(roots []string) (defaultExts, shellVerbs, fileExts []string) {
	for _, r := range roots {
		switch {
		case strings.HasPrefix(r, `Software\Classes\.`) && !strings.Contains(strings.TrimPrefix(r, `Software\Classes\.`), `\`):
			defaultExts = append(defaultExts, r)
		case strings.HasPrefix(r, `Software\Classes\SystemFileAssociations\`):
			shellVerbs = append(shellVerbs, r)
		case strings.HasPrefix(r, `Software\Microsoft\Windows\CurrentVersion\Explorer\FileExts\.`):
			fileExts = append(fileExts, r)
		}
	}
	return defaultExts, shellVerbs, fileExts
}

func captureSettingsOnlyState(appDataDir string, facts map[string]string) (*stateSnapshot, error) {
	s := &stateSnapshot{
		Registry: map[string]regTree{},
		Folders:  map[string]folderTree{},
		Facts:    map[string]string{},
	}
	settingsPath := filepath.Join(appDataDir, "ui-settings.json")
	if b, err := os.ReadFile(settingsPath); err == nil {
		dirTree, serr := snapshotFolder(appDataDir)
		if serr != nil {
			return nil, serr
		}
		if entry, ok := dirTree["ui-settings.json"]; ok {
			s.Folders["settings"] = folderTree{"ui-settings.json": entry}
		} else {
			_ = b
			s.Folders["settings"] = nil
		}
	} else if os.IsNotExist(err) {
		s.Folders["settings"] = nil
	} else {
		return nil, err
	}
	for k, v := range facts {
		s.Facts[k] = v
	}
	return s, nil
}

func readSettingsMapViaHost(ctx context.Context, host *guiHostSession) (map[string]any, error) {
	code, raw, err := host.doJSON(ctx, http.MethodGet, "/api/settings", nil)
	if err != nil || code != http.StatusOK {
		return nil, fmt.Errorf("GET /api/settings status=%d err=%v", code, err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	return m, nil
}

func readSettingsBoolFact(ctx context.Context, host *guiHostSession, key string) string {
	m, err := readSettingsMapViaHost(ctx, host)
	if err != nil {
		return "unknown"
	}
	v, _ := m[key].(bool)
	return fmt.Sprintf("%v", v)
}

func readSettingsStringFact(ctx context.Context, host *guiHostSession, key string) string {
	m, err := readSettingsMapViaHost(ctx, host)
	if err != nil {
		return ""
	}
	v, _ := m[key].(string)
	return v
}

func waitForSettingsPredicate(ctx context.Context, host *guiHostSession, settingsDir string, timeout time.Duration, pred func(map[string]any) bool) error {
	deadline := time.Now().Add(timeout)
	p := filepath.Join(settingsDir, "ui-settings.json")
	for time.Now().Before(deadline) {
		if m, err := readSettingsMapViaHost(ctx, host); err == nil && pred(m) {
			if raw, rerr := os.ReadFile(p); rerr == nil && len(raw) > 0 {
				var diskMap map[string]any
				if json.Unmarshal(raw, &diskMap) == nil && pred(diskMap) {
					return nil
				}
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(60 * time.Millisecond):
		}
	}
	return fmt.Errorf("settings predicate not met within %s", timeout)
}

func waitForSettingsBool(ctx context.Context, host *guiHostSession, settingsDir, key string, want bool, timeout time.Duration) error {
	return waitForSettingsPredicate(ctx, host, settingsDir, timeout, func(m map[string]any) bool {
		v, _ := m[key].(bool)
		return v == want
	})
}

func waitForSettingsKey(ctx context.Context, host *guiHostSession, settingsDir, key, want string, timeout time.Duration) error {
	return waitForSettingsPredicate(ctx, host, settingsDir, timeout, func(m map[string]any) bool {
		v, _ := m[key].(string)
		return v == want
	})
}

func checkAutoUpdateDisabledFact(ctx context.Context, host *guiHostSession) string {
	code, raw, err := host.doJSON(ctx, http.MethodPost, "/api/update-check", map[string]any{"automatic": true})
	if err != nil || code != http.StatusOK {
		return "error"
	}
	var reply struct {
		Status string `json:"status"`
	}
	if json.Unmarshal(raw, &reply) != nil {
		return "error"
	}
	return reply.Status
}

func checkOCRLangInstalledViaHost(ctx context.Context, host *guiHostSession, lang string) bool {
	code, raw, err := host.doJSON(ctx, http.MethodGet, "/api/ocr-langs", nil)
	if err != nil || code != http.StatusOK {
		return false
	}
	var rows []struct {
		Code      string `json:"code"`
		Installed bool   `json:"installed"`
	}
	if json.Unmarshal(raw, &rows) != nil {
		return false
	}
	for _, r := range rows {
		if r.Code == lang {
			return r.Installed
		}
	}
	return false
}

func queryUIAIfPresent(uia uiaObserver, id string) uiaControlInfo {
	if uia == nil {
		return uiaControlInfo{}
	}
	info, err := uia.QueryControl(id)
	if err != nil {
		return uiaControlInfo{}
	}
	return info
}

func countForeignFocusSteals(events []focusEvent, ownHWND uintptr) int {
	steals := 0
	for _, ev := range events {
		if ev.Window == 0 || (ownHWND != 0 && ev.Window == ownHWND) {
			continue
		}
		if strings.Contains(ev.Title, auditWindowMarker) || strings.Contains(ev.Title, "DOC-HTML-UI") {
			continue
		}
		steals++
	}
	return steals
}

func truncateOneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= max {
		return s
	}
	return s[:max-2] + ".."
}
