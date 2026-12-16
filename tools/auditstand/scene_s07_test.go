package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func setupS07Stub(t *testing.T, mode string) (*runEnv, string) {
	t.Helper()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const pw = "stub-secret-987654"
	t.Setenv("AUDITSTAND_STUB_CLI", "1")
	t.Setenv("AUDITSTAND_STUB_UI", "1")
	t.Setenv("AUDITSTAND_STUB_MODE", mode)
	t.Setenv("AUDITSTAND_STUB_FDSEC_PW", pw)

	origCreate := s07CreateContainer
	s07CreateContainer = func(runDir, _ string) (string, string, error) {
		c := filepath.Join(runDir, "report.fd-sec")
		if err := os.WriteFile(c, make([]byte, 5632), 0o600); err != nil {
			return "", "", err
		}
		return c, pw, nil
	}
	t.Cleanup(func() { s07CreateContainer = origCreate })

	root := t.TempDir()
	env := &runEnv{
		artifactsDir: filepath.Join(root, "artifacts"),
		fixturesDir:  filepath.Join(root, "fixtures"),
		appPath:      bin,
		uiPath:       bin,
		isolation:    "B-env",
		sceneRunID:   "RUN-S07",
	}
	if err := os.MkdirAll(env.fixturesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(env.fixturesDir, "epub-small.epub"), []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}
	return env, pw
}

func TestS07PassesAgainstStubUIAndCLI(t *testing.T) {
	env, _ := setupS07Stub(t, "")
	rec, err := runSceneS07(env, context.Background(), 1)
	if err != nil {
		t.Fatalf("runSceneS07: %v", err)
	}
	if len(rec.OutcomeChecks) != 3 {
		t.Fatalf("want 3 outcome checks, got %d", len(rec.OutcomeChecks))
	}
	// D2HTML-0264: the property-3 cell exists with its H9 and H12 entries.
	for _, id := range []string{"H9", "H12"} {
		if _, ok := cellBudget(rec, "S07", propNoSystemBlocking, id); !ok {
			t.Errorf("S07 property 3 lacks %s", id)
		}
	}
	for _, oc := range rec.OutcomeChecks {
		if !oc.NamedOutcome || !oc.BoundaryLogFound || !oc.StateConsistent || oc.CanaryHits != 0 {
			t.Fatalf("S07 check failed: %+v", oc)
		}
	}
}

func TestS07CatchesTempResiduePasswordLeakAndWrongExit0(t *testing.T) {
	for _, tc := range []struct {
		mode string
		want func(oc outcomeCheck) bool
		msg  string
	}{
		{
			mode: "fdsec-leak-temp",
			want: func(oc outcomeCheck) bool { return !oc.StateConsistent },
			msg:  "temp residue must fail StateConsistent",
		},
		{
			mode: "fdsec-leak-pw",
			want: func(oc outcomeCheck) bool { return oc.CanaryHits > 0 },
			msg:  "password leak must be counted in CanaryHits",
		},
		{
			mode: "fdsec-exit0-wrong",
			want: func(oc outcomeCheck) bool { return !oc.NamedOutcome },
			msg:  "wrong password exiting 0 must fail NamedOutcome",
		},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			env, pw := setupS07Stub(t, tc.mode)
			appBin, err := env.resolveApp()
			if err != nil {
				t.Fatal(err)
			}
			rec := &record{RunID: env.sceneRunID, Canary: "dht-audit-canary-s07", Binaries: map[string]binaryID{"app": appBin}}
			cDir := filepath.Join(env.runDir(env.sceneRunID), "c1")
			if err := os.MkdirAll(cDir, 0o755); err != nil {
				t.Fatal(err)
			}
			container, _, err := s07CreateContainer(cDir, "")
			if err != nil {
				t.Fatal(err)
			}
			oc, _, err := runS07CLIWrong(env, context.Background(), rec, container, pw, "wrong-"+pw, cDir)
			if err != nil {
				t.Fatal(err)
			}
			if !tc.want(oc) {
				t.Fatalf("%s: got %+v", tc.msg, oc)
			}
		})
	}
}
