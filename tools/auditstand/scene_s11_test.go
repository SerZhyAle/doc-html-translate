package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func newS11FakeStore(t *testing.T, blockedExt string) *memoryRegistry {
	t.Helper()
	m := &memoryRegistry{keys: map[string]map[string]rawRegValue{}}
	ensureAncestors := func(path string) {
		parts := strings.Split(path, `\`)
		for i := 1; i <= len(parts); i++ {
			sub := strings.Join(parts[:i], `\`)
			if m.keys[sub] == nil {
				m.keys[sub] = map[string]rawRegValue{}
			}
		}
	}
	ensureAncestors(`Software\Classes\SystemFileAssociations`)
	ensureAncestors(`Software\Microsoft\Windows\CurrentVersion\Explorer\FileExts`)
	ensureAncestors(`Software\Classes\Applications`)
	if blockedExt != "" {
		leaf := `Software\Microsoft\Windows\CurrentVersion\Explorer\FileExts\` + blockedExt + `\UserChoice`
		ensureAncestors(leaf)
		m.keys[leaf]["ProgId"] = rawRegValue{Type: 1, Data: []byte("MSEdgeHTM\x00")}
	}
	return m
}

func TestS11RequiresBFullIsolation(t *testing.T) {
	_, env := setupStubGUIBrowser(t, "")
	env.isolation = "B-env"
	env.recovery = nil
	res, err := runScene(env, "S11", 1)
	if err == nil && res.verdict != verdictCouldNotVerify {
		t.Fatalf("S11 must refuse under B-env, got res=%+v err=%v", res, err)
	}
}

func TestS11PassesWithFakeStoreAndStubs(t *testing.T) {
	_, env := setupStubGUIBrowser(t, "")
	t.Chdir(filepath.Join("..", ".."))
	env.isolation = "B-full"
	env.sceneRunID = "RUN-S11-PASS"
	m := newS11FakeStore(t, ".pdf")
	regFile := filepath.Join(t.TempDir(), "s11-fake-reg.json")
	fs := newFileBackedRegistry(regFile, m)
	prevStore := s11RegistryStore
	s11RegistryStore = func() (registryStore, error) { return fs, nil }
	defer func() { s11RegistryStore = prevStore }()
	t.Setenv("AUDITSTAND_TEST_REG_FILE", regFile)

	roots, err := registrationRoots(".", env.appPath, env.uiPath)
	if err != nil {
		t.Fatal(err)
	}
	recov, err := backupProfile(fs, filepath.Join(env.artifactsDir, env.sceneRunID), roots, nil)
	if err != nil {
		t.Fatal(err)
	}
	env.recovery = recov

	rec, err := runSceneS11(env, context.Background(), 1)
	if err != nil {
		t.Fatalf("runSceneS11: %v", err)
	}
	if len(rec.OutcomeChecks) != 3 {
		t.Fatalf("want 3 outcome checks, got %d", len(rec.OutcomeChecks))
	}
	for _, oc := range rec.OutcomeChecks {
		if !oc.NamedOutcome || !oc.StateConsistent || oc.CanaryHits != 0 {
			t.Fatalf("S11 outcome check %s failed: %+v", oc.Injection, oc)
		}
	}
	if len(rec.StateChecks) != 2 || !rec.StateChecks[0].ok() || !rec.StateChecks[1].ok() {
		t.Fatalf("expected 2 passing P8 toggle checks, got %+v", rec.StateChecks)
	}
	if err := recov.restore(); err != nil {
		t.Fatalf("B-full restore failed: %v", err)
	}
	if err := recov.verifyRestored(); err != nil {
		t.Fatalf("B-full verifyRestored failed: %v", err)
	}
}

func TestS11CatchesUnrevertedOrSilentToggleAndSentinelMutation(t *testing.T) {
	_, env := setupStubGUIBrowser(t, "s11-toggle-sticky")
	env.isolation = "B-full"
	env.sceneRunID = "RUN-S11-FAIL"
	m := newS11FakeStore(t, ".pdf")
	regFile := filepath.Join(t.TempDir(), "s11-fake-reg-fail.json")
	fs := newFileBackedRegistry(regFile, m)
	prevStore := s11RegistryStore
	s11RegistryStore = func() (registryStore, error) { return fs, nil }
	defer func() { s11RegistryStore = prevStore }()
	t.Setenv("AUDITSTAND_TEST_REG_FILE", regFile)

	t.Chdir(filepath.Join("..", ".."))
	roots, err := registrationRoots(".", env.appPath, env.uiPath)
	if err != nil {
		t.Fatal(err)
	}
	recov, err := backupProfile(fs, filepath.Join(env.artifactsDir, env.sceneRunID), roots, nil)
	if err != nil {
		t.Fatal(err)
	}
	env.recovery = recov

	rec, err := runSceneS11(env, context.Background(), 1)
	if err != nil {
		t.Fatalf("runSceneS11: %v", err)
	}
	if len(rec.StateChecks) < 2 || rec.StateChecks[0].ok() {
		t.Fatalf("expected sticky default-handler toggle to fail P8 check, got %+v", rec.StateChecks)
	}
}

func TestS13Decision8DropReturnsCouldNotVerify(t *testing.T) {
	e := &runEnv{artifactsDir: t.TempDir(), fixturesDir: t.TempDir(), isolation: "B-env"}
	res, err := runScene(e, "S13", 1)
	if err == nil || !strings.Contains(err.Error(), "n/a") || !strings.Contains(err.Error(), "N7") {
		t.Fatalf("expected S13 to return n/a N7 refusal, got res=%+v err=%v", res, err)
	}
}
