package main

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeUIAObserver struct {
	mu           sync.Mutex
	controls     map[string]uiaControlInfo
	toggleSeq    map[string][]int32
	events       []uiaEvent
	elementCount int
}

func newPassingFakeUIA() *fakeUIAObserver {
	return &fakeUIAObserver{
		elementCount: 42,
		controls: map[string]uiaControlInfo{
			"updateStatus": {Found: true, AutomationID: "updateStatus", Name: "Up to date", LiveSetting: 1, ToggleState: -1},
			"shellStatus":  {Found: true, AutomationID: "shellStatus", Name: "Shell entries removed", LiveSetting: 1, ToggleState: -1},
		},
		toggleSeq: map[string][]int32{
			"chkOCR":          {0, 1, 0},
			"chkAutoUpdates":  {1, 0},
			"chkShellEntries": {1, 0},
		},
		events: []uiaEvent{
			{Kind: "focus", AutomationID: "tab-ollama", AtMs: 10},
			{Kind: "focus", AutomationID: "chkOCR", AtMs: 25},
			{Kind: "live-region", AutomationID: "updateStatus", LiveSetting: 1, AtMs: 50},
			{Kind: "live-region", AutomationID: "shellStatus", LiveSetting: 1, AtMs: 75},
		},
	}
}

func (f *fakeUIAObserver) QueryControl(automationID string) (uiaControlInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if seq, ok := f.toggleSeq[automationID]; ok && len(seq) > 0 {
		st := seq[0]
		f.toggleSeq[automationID] = seq[1:]
		return uiaControlInfo{
			Found:        true,
			AutomationID: automationID,
			ToggleState:  st,
			LiveSetting:  0,
		}, nil
	}
	if c, ok := f.controls[automationID]; ok {
		return c, nil
	}
	return uiaControlInfo{}, nil
}

func (f *fakeUIAObserver) Events() []uiaEvent {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]uiaEvent, len(f.events))
	copy(out, f.events)
	return out
}

func (f *fakeUIAObserver) ElementCount() int { return f.elementCount }
func (f *fakeUIAObserver) Close() error      { return nil }

func setupPhase4Env(t *testing.T, mode string) (*runEnv, *fileBackedRegistry) {
	t.Helper()
	t.Chdir(filepath.Join("..", ".."))
	_, env := setupStubGUIBrowser(t, mode)
	env.isolation = "B-full"
	env.sceneRunID = ""
	testBase := filepath.Join(repoRoot(), "temp", "auditstand-test")
	if err := os.MkdirAll(testBase, 0o755); err != nil {
		t.Fatalf("MkdirAll testBase: %v", err)
	}
	root, err := os.MkdirTemp(testBase, "phase4-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	env.artifactsDir = filepath.Join(root, "artifacts")
	env.fixturesDir = filepath.Join(root, "fixtures")
	if err := os.MkdirAll(env.fixturesDir, 0o755); err != nil {
		t.Fatalf("MkdirAll fixtures: %v", err)
	}

	if _, err := generateFixtures(env.fixturesDir, false); err != nil {
		t.Fatalf("generateFixtures: %v", err)
	}
	now := time.Now()
	ctrl := &record{
		Format:    recordFormat,
		RunID:     now.Format("20060102") + "-000000.000000000-control",
		Kind:      "control",
		CreatedAt: now,
		Isolation: "B-env",
		Valid:     true,
		Measurements: []measurement{
			{Probe: "P1.window-ping", N: 10, P50Ms: 0.5, P95Ms: 1.0, MaxMs: 1.5},
			{Probe: "P2.host", N: 10, P50Ms: 0.5, P95Ms: 1.0, MaxMs: 1.5},
		},
	}
	if _, err := saveRecord(env.runDir(ctrl.RunID), ctrl); err != nil {
		t.Fatalf("saveRecord control: %v", err)
	}

	m := newS11FakeStore(t, ".pdf")
	// Pre-existing extension keys allow clean OFF -> ON -> OFF byte-identical revert in stub tests.
	_ = m.create(`Software\Classes\.epub`)
	_ = m.create(`Software\Classes\.pdf`)
	regFile := filepath.Join(t.TempDir(), "phase4-reg.json")
	fs := newFileBackedRegistry(regFile, m)
	prevStore := phase4RegistryStore
	phase4RegistryStore = func() (registryStore, error) { return fs, nil }
	prevStepDelay, prevUIADelay := phase4StepDelay, phase4UIADelay
	phase4StepDelay, phase4UIADelay = 5*time.Millisecond, 5*time.Millisecond
	prevDesktop, prevCPU := desktopCheckSource, cpuSource
	desktopCheckSource = func() error { return nil }
	cpuSource = func() (map[int]cpuCounter, error) { return map[int]cpuCounter{}, nil }
	t.Cleanup(func() {
		phase4RegistryStore = prevStore
		phase4StepDelay, phase4UIADelay = prevStepDelay, prevUIADelay
		desktopCheckSource, cpuSource = prevDesktop, prevCPU
	})
	t.Setenv("AUDITSTAND_TEST_REG_FILE", regFile)
	return env, fs
}

func loadPhase4Record(t *testing.T, env *runEnv, runID string) *record {
	t.Helper()
	r, err := loadRecord(filepath.Join(env.runDir(runID), "record.json"))
	if err != nil {
		t.Fatalf("loadRecord(%s): %v", runID, err)
	}
	return r
}

func TestPhase4RequiresBFullIsolation(t *testing.T) {
	_, env := setupStubGUIBrowser(t, "")
	env.isolation = "B-env"
	res, err := runPhase4(env)
	if err == nil && res.verdict != verdictCouldNotVerify {
		t.Fatalf("Phase 4 must refuse under B-env, got res=%+v err=%v", res, err)
	}
}

func TestPhase4PassesAgainstStubs(t *testing.T) {
	env, _ := setupPhase4Env(t, "")
	prevUIA := phase4StartUIA
	phase4StartUIA = func(uintptr) (uiaObserver, error) { return newPassingFakeUIA(), nil }
	t.Cleanup(func() { phase4StartUIA = prevUIA })

	res, err := runPhase4(env)
	if err != nil {
		t.Fatalf("runPhase4: %v", err)
	}
	if res.verdict != verdictAdvisory {
		t.Fatalf("want verdictAdvisory (decision 7 human pass owed), got %v (%s)", res.verdict, res.detail)
	}
	rec := loadPhase4Record(t, env, res.runID)
	if !rec.Valid || !rec.RestoreVerified {
		t.Fatalf("expected valid + restore_verified record, got valid=%v restore=%v reasons=%v", rec.Valid, rec.RestoreVerified, rec.InvalidReasons)
	}
	if len(rec.StateChecks) != 5 {
		t.Fatalf("want 5 StateChecks, got %d (%+v)", len(rec.StateChecks), rec.StateChecks)
	}
	for _, sc := range rec.StateChecks {
		if !sc.ok() {
			t.Fatalf("toggle %s failed: %+v", sc.Toggle, sc)
		}
	}
	if len(rec.LocaleChecks) != 13 {
		t.Fatalf("want 13 LocaleChecks, got %d", len(rec.LocaleChecks))
	}
	for _, lc := range rec.LocaleChecks {
		if !lc.DirOK || len(lc.MissingFields) > 0 || len(lc.FallbackFields) > 0 || !lc.CLILocalized {
			t.Fatalf("locale %s failed: %+v", lc.Locale, lc)
		}
		if (lc.Locale == "ar" || lc.Locale == "ur") && lc.DocDir != "rtl" {
			t.Fatalf("locale %s want rtl, got %s", lc.Locale, lc.DocDir)
		}
	}
	if len(rec.A11yChecks) != 5 {
		t.Fatalf("want 5 A11yChecks, got %d", len(rec.A11yChecks))
	}
	for _, ac := range rec.A11yChecks {
		if !ac.KeyboardComplete || !ac.NoFocusTrap || !ac.UIAVerified {
			t.Fatalf("a11y flow %s failed: %+v", ac.Flow, ac)
		}
	}
	if len(rec.UIAEvents) == 0 {
		t.Fatal("expected UIAEvents summary to be populated")
	}
}

func TestPhase4CatchesStickyToggle(t *testing.T) {
	env, _ := setupPhase4Env(t, "phase4-sticky-toggle")
	prevUIA := phase4StartUIA
	phase4StartUIA = func(uintptr) (uiaObserver, error) { return newPassingFakeUIA(), nil }
	t.Cleanup(func() { phase4StartUIA = prevUIA })

	res, err := runPhase4(env)
	if err != nil {
		t.Fatalf("runPhase4: %v", err)
	}
	if res.verdict != verdictFail || !strings.Contains(res.detail, "auto-updates") {
		t.Fatalf("expected verdictFail naming auto-updates, got %v (%s)", res.verdict, res.detail)
	}
	rec := loadPhase4Record(t, env, res.runID)
	if v, _ := h14Phase4Verdict(rec); v.Verdict != "fail" {
		t.Fatalf("expected H14 fail, got %+v", v)
	}
}

func TestPhase4CatchesMissingOrFallbackLocale(t *testing.T) {
	env, _ := setupPhase4Env(t, "phase4-missing-locale")
	prevUIA := phase4StartUIA
	phase4StartUIA = func(uintptr) (uiaObserver, error) { return newPassingFakeUIA(), nil }
	t.Cleanup(func() { phase4StartUIA = prevUIA })

	res, err := runPhase4(env)
	if err != nil {
		t.Fatalf("runPhase4: %v", err)
	}
	if res.verdict != verdictFail || !strings.Contains(res.detail, "locale uk") {
		t.Fatalf("expected verdictFail naming locale uk, got %v (%s)", res.verdict, res.detail)
	}
	rec := loadPhase4Record(t, env, res.runID)
	foundP3 := false
	for _, f := range rec.Findings {
		if f.Severity == "P3" && f.Proof == "T" && strings.Contains(f.Detail, "locale uk") {
			foundP3 = true
		}
	}
	if !foundP3 {
		t.Fatalf("expected P3/T finding for locale uk, got %+v", rec.Findings)
	}
}

func TestPhase4CatchesFocusTrapOrMissingUIA(t *testing.T) {
	env, _ := setupPhase4Env(t, "phase4-focus-trap")
	prevUIA := phase4StartUIA
	badUIA := newPassingFakeUIA()
	badUIA.events = []uiaEvent{{Kind: "focus", AutomationID: "tab-ollama", AtMs: 10}} // 0 live-region events
	phase4StartUIA = func(uintptr) (uiaObserver, error) { return badUIA, nil }
	t.Cleanup(func() { phase4StartUIA = prevUIA })

	res, err := runPhase4(env)
	if err != nil {
		t.Fatalf("runPhase4: %v", err)
	}
	if res.verdict != verdictFail || !strings.Contains(res.detail, "tab-no-trap") || !strings.Contains(res.detail, "keyboard-toggles-and-uia") {
		t.Fatalf("expected verdictFail catching tab-no-trap and missing UIA live events, got %v (%s)", res.verdict, res.detail)
	}
}
