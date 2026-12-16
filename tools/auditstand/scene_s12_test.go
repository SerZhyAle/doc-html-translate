package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type fakePowerDriver struct {
	caps  powerCapabilities
	calls int
	err   error
}

func (f *fakePowerDriver) capabilities() powerCapabilities { return f.caps }
func (f *fakePowerDriver) suspendAndResume(context.Context, time.Duration, bool) (bool, string, error) {
	f.calls++
	if f.err != nil {
		return false, "fake power failure", f.err
	}
	return true, "fake WM_POWERBROADCAST + tscon", nil
}

func TestS12PassesWithMockedPowerDriver(t *testing.T) {
	_, env := setupStubGUIBrowser(t, "")
	env.sceneRunID = "RUN-S12-PASS"
	for _, fx := range []string{"comic-500.cbz", "epub-nested.epub"} {
		if err := os.WriteFile(filepath.Join(env.fixturesDir, fx), []byte("stub"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	prevDriver := s12PowerDriver
	prevPre, prevHold, prevWake := s12PreSuspendDelay, s12HoldDuration, s12WakeupWindow
	fp := &fakePowerDriver{caps: powerCapabilities{Summary: "none (Hyper-V VM)"}}
	s12PowerDriver = fp
	s12PreSuspendDelay = 20 * time.Millisecond
	s12HoldDuration = 30 * time.Millisecond
	s12WakeupWindow = 60 * time.Millisecond
	defer func() {
		s12PowerDriver = prevDriver
		s12PreSuspendDelay, s12HoldDuration, s12WakeupWindow = prevPre, prevHold, prevWake
	}()

	rec, err := runSceneS12(env, context.Background(), 1)
	if err != nil {
		t.Fatalf("runSceneS12: %v", err)
	}
	if fp.calls != 2 {
		t.Fatalf("expected 2 power transitions (active + idle), got %d", fp.calls)
	}
	if len(rec.OutcomeChecks) != 2 {
		t.Fatalf("want 2 outcome checks, got %d", len(rec.OutcomeChecks))
	}
	for _, oc := range rec.OutcomeChecks {
		if !oc.NamedOutcome || !oc.StateConsistent || oc.CanaryHits != 0 {
			t.Fatalf("S12 check %s failed: %+v", oc.Injection, oc)
		}
	}
}

func TestS12CatchesHalfWrittenCompletionOnFailure(t *testing.T) {
	_, env := setupStubGUIBrowser(t, "s12-half-complete")
	env.sceneRunID = "RUN-S12-FAIL"
	for _, fx := range []string{"comic-500.cbz", "epub-nested.epub"} {
		if err := os.WriteFile(filepath.Join(env.fixturesDir, fx), []byte("stub"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	prevDriver := s12PowerDriver
	prevPre, prevHold, prevWake := s12PreSuspendDelay, s12HoldDuration, s12WakeupWindow
	s12PowerDriver = &fakePowerDriver{caps: powerCapabilities{Summary: "none (Hyper-V VM)"}}
	s12PreSuspendDelay = 10 * time.Millisecond
	s12HoldDuration = 20 * time.Millisecond
	s12WakeupWindow = 40 * time.Millisecond
	defer func() {
		s12PowerDriver = prevDriver
		s12PreSuspendDelay, s12HoldDuration, s12WakeupWindow = prevPre, prevHold, prevWake
	}()

	rec, err := runSceneS12(env, context.Background(), 1)
	if err != nil {
		t.Fatalf("runSceneS12: %v", err)
	}
	if len(rec.Findings) == 0 || rec.OutcomeChecks[0].NamedOutcome {
		t.Fatalf("expected half-written completion to produce a finding and fail S12 active check, got findings=%+v oc=%+v", rec.Findings, rec.OutcomeChecks[0])
	}
}
