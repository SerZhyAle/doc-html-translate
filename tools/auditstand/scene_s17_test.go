package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestSampleProcessWakeupsSelf(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows kernel wakeup probe test")
	}
	s1, ok := sampleProcessWakeups(os.Getpid())
	if !ok || s1.Threads < 1 || s1.ContextSwitches == 0 {
		t.Fatalf("sampleProcessWakeups(self) = %+v, ok=%v", s1, ok)
	}
	runtime.Gosched()
	time.Sleep(15 * time.Millisecond)
	s2, ok := sampleProcessWakeups(os.Getpid())
	if !ok || s2.ContextSwitches < s1.ContextSwitches {
		t.Fatalf("expected monotonic context switches, s1=%+v s2=%+v ok=%v", s1, s2, ok)
	}
}

func TestS17PassesInBothUpdateStatesAgainstStub(t *testing.T) {
	_, env := setupStubGUIBrowser(t, "")
	env.sceneRunID = "RUN-S17-PASS"
	env.soakDuration = 350 * time.Millisecond
	if err := os.WriteFile(filepath.Join(env.fixturesDir, "epub-small.epub"), []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}

	prevInt, prevBound, prevWake, prevProbe, prevCtrlDur, prevCtrlFn, prevSeed, prevSample, prevWarmup :=
		s17SampleInterval, s17BoundaryWait, s17WakeupWindow, s17ProbeWindow, s17ControlWakeupDur, measureControlWakeupsFn, s17SeedLogSize, s17SampleProcess, s17WarmupSamples
	s17SampleInterval = 10 * time.Millisecond
	s17BoundaryWait = 500 * time.Millisecond
	s17WakeupWindow = 80 * time.Millisecond
	s17ProbeWindow = 40 * time.Millisecond
	s17ControlWakeupDur = 40 * time.Millisecond
	s17WarmupSamples = 2
	s17SeedLogSize = 4 << 10
	s17SampleProcess = func(pid int) (procSample, bool) {
		ps, ok := sampleProcess(pid)
		if !ok {
			return procSample{PID: pid, Handles: 100, Threads: 4, PrivateBytes: 10 << 20, WorkingSetByte: 10 << 20}, true
		}
		ps.Handles = 100
		ps.GDI = 0
		ps.USER = 0
		ps.Threads = 4
		ps.PrivateBytes = 10 << 20
		ps.WorkingSetByte = 10 << 20
		return ps, true
	}
	measureControlWakeupsFn = func(context.Context, time.Duration) (wakeupRate, error) {
		return wakeupRate{SwitchesPerSec: 50000, DurationSec: 1}, nil
	}
	defer func() {
		s17SampleInterval, s17BoundaryWait, s17WakeupWindow, s17ProbeWindow, s17ControlWakeupDur, measureControlWakeupsFn, s17SeedLogSize, s17SampleProcess, s17WarmupSamples =
			prevInt, prevBound, prevWake, prevProbe, prevCtrlDur, prevCtrlFn, prevSeed, prevSample, prevWarmup
	}()

	rec, err := runSceneS17(env, context.Background(), 1)
	if err != nil {
		t.Fatalf("runSceneS17: %v", err)
	}
	if len(rec.OutcomeChecks) != 2 {
		t.Fatalf("want 2 outcome checks (off/on), got %d", len(rec.OutcomeChecks))
	}
	for _, oc := range rec.OutcomeChecks {
		if !oc.NamedOutcome || !oc.StateConsistent || oc.CanaryHits != 0 {
			t.Fatalf("S17 check %s failed: %+v", oc.Injection, oc)
		}
	}
	if len(rec.Cells) != 4 {
		t.Fatalf("want 4 matrix cells for S17 (property 5 n/a per N6), got %d", len(rec.Cells))
	}
	if len(rec.Cells[3].Budgets) != 1 || rec.Cells[3].Budgets[0].Verdict != "pass" {
		t.Fatalf("expected H13 pass, got %+v", rec.Cells[3])
	}
}

func TestS17CatchesOffStateCacheAdvanceAndUntrimmedLogs(t *testing.T) {
	_, env := setupStubGUIBrowser(t, "s17-bad-update-off")
	env.sceneRunID = "RUN-S17-FAIL"
	env.soakDuration = 350 * time.Millisecond
	if err := os.WriteFile(filepath.Join(env.fixturesDir, "epub-small.epub"), []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}

	prevInt, prevBound, prevWake, prevProbe, prevCtrlDur, prevCtrlFn, prevSeed, prevSample, prevWarmup :=
		s17SampleInterval, s17BoundaryWait, s17WakeupWindow, s17ProbeWindow, s17ControlWakeupDur, measureControlWakeupsFn, s17SeedLogSize, s17SampleProcess, s17WarmupSamples
	s17SampleInterval = 10 * time.Millisecond
	s17BoundaryWait = 500 * time.Millisecond
	s17WakeupWindow = 80 * time.Millisecond
	s17ProbeWindow = 40 * time.Millisecond
	s17ControlWakeupDur = 40 * time.Millisecond
	s17WarmupSamples = 2
	s17SeedLogSize = 4 << 10
	n := 0
	s17SampleProcess = func(pid int) (procSample, bool) {
		n++
		return procSample{
			PID:            pid,
			Handles:        100,
			Threads:        4,
			PrivateBytes:   float64((10 << 20) + n*(64<<10)),
			WorkingSetByte: float64(10 << 20),
		}, true
	}
	measureControlWakeupsFn = func(context.Context, time.Duration) (wakeupRate, error) {
		return wakeupRate{SwitchesPerSec: 50000, DurationSec: 1}, nil
	}
	defer func() {
		s17SampleInterval, s17BoundaryWait, s17WakeupWindow, s17ProbeWindow, s17ControlWakeupDur, measureControlWakeupsFn, s17SeedLogSize, s17SampleProcess, s17WarmupSamples =
			prevInt, prevBound, prevWake, prevProbe, prevCtrlDur, prevCtrlFn, prevSeed, prevSample, prevWarmup
	}()

	rec, err := runSceneS17(env, context.Background(), 1)
	if err != nil {
		t.Fatalf("runSceneS17: %v", err)
	}
	if rec.OutcomeChecks[0].NamedOutcome {
		t.Fatalf("expected S17 off-state to fail when update check advances cache while disabled: %+v", rec.OutcomeChecks[0])
	}
	if len(rec.Findings) == 0 || rec.Cells[3].Budgets[0].Verdict != "fail" {
		t.Fatalf("expected injected monotonic private_bytes leak to fail H13, got findings=%+v cell=%+v", rec.Findings, rec.Cells[3])
	}
}

func TestS17SeedsUpdateCacheBeforeLaunchPreventingStartupRace(t *testing.T) {
	_, env := setupStubGUIBrowser(t, "s17-startup-auto-update-check")
	env.sceneRunID = "RUN-S17-RACE"
	env.soakDuration = 350 * time.Millisecond
	if err := os.WriteFile(filepath.Join(env.fixturesDir, "epub-small.epub"), []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}

	prevInt, prevBound, prevWake, prevProbe, prevCtrlDur, prevCtrlFn, prevSeed, prevSample, prevWarmup :=
		s17SampleInterval, s17BoundaryWait, s17WakeupWindow, s17ProbeWindow, s17ControlWakeupDur, measureControlWakeupsFn, s17SeedLogSize, s17SampleProcess, s17WarmupSamples
	s17SampleInterval = 10 * time.Millisecond
	s17BoundaryWait = 500 * time.Millisecond
	s17WakeupWindow = 80 * time.Millisecond
	s17ProbeWindow = 40 * time.Millisecond
	s17ControlWakeupDur = 40 * time.Millisecond
	s17WarmupSamples = 2
	s17SeedLogSize = 4 << 10
	s17SampleProcess = func(pid int) (procSample, bool) {
		return procSample{PID: pid, Handles: 100, Threads: 4, PrivateBytes: 10 << 20, WorkingSetByte: 10 << 20}, true
	}
	measureControlWakeupsFn = func(context.Context, time.Duration) (wakeupRate, error) {
		return wakeupRate{SwitchesPerSec: 50000, DurationSec: 1}, nil
	}
	defer func() {
		s17SampleInterval, s17BoundaryWait, s17WakeupWindow, s17ProbeWindow, s17ControlWakeupDur, measureControlWakeupsFn, s17SeedLogSize, s17SampleProcess, s17WarmupSamples =
			prevInt, prevBound, prevWake, prevProbe, prevCtrlDur, prevCtrlFn, prevSeed, prevSample, prevWarmup
	}()

	rec, err := runSceneS17(env, context.Background(), 1)
	if err != nil {
		t.Fatalf("runSceneS17: %v", err)
	}
	if len(rec.OutcomeChecks) != 2 {
		t.Fatalf("want 2 outcome checks, got %d", len(rec.OutcomeChecks))
	}
	on := rec.OutcomeChecks[1]
	if on.Injection != "S17-idle-update-on" || !on.NamedOutcome || !on.BoundaryLogFound || !strings.Contains(on.Detail, "preCacheOK=true") || !strings.Contains(on.Detail, "boundaryOK=true") {
		t.Fatalf("startup automatic update check raced with update-cache seed: %+v", on)
	}
}

func TestExtractS17DOMSeriesSkipsByDOMSampleCount(t *testing.T) {
	var samples []sample
	for i := 0; i < 6; i++ {
		samples = append(samples,
			sample{Probe: "P4.process", Fields: map[string]any{"working_set_bytes": float64(i)}},
			sample{Probe: "P4.dom", Fields: map[string]any{"dom_nodes": float64(100 + i), "js_heap_bytes": float64(1000 + i)}},
		)
	}
	nodes, heap := extractS17DOMSeries(samples, 2)
	if len(nodes) != 4 || len(heap) != 4 || nodes[0] != 102 || heap[0] != 1002 {
		t.Fatalf("extractS17DOMSeries(warmup=2) = nodes=%v heap=%v, want 4 samples starting at 102/1002", nodes, heap)
	}
}
