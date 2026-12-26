//go:build windows

package engineclient

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

const (
	tierADrainTimeout = 2 * time.Second
)

func runTierAWindows(ctx context.Context, cfg Config, copy ResolvedCopy, req RunRequest) (*RunResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return &RunResult{
			Verb:      req.Verb,
			Source:    copy.Source,
			ExitCode:  16,
			Verdict:   VerdictStopped,
			Stopped:   true,
			Transport: TransportTierA,
			Outcome: OutcomeSummary{
				Command:  req.Verb,
				Status:   "stopped",
				Verdict:  VerdictStopped,
				ExitCode: 16,
			},
			Decision: FallbackDecision{AllowFallback: false, Kind: FallbackNone, Operational: true},
		}, nil
	}

	eventsPath := strings.TrimSpace(req.EventsPath)
	if eventsPath == "" && req.OnEvent != nil {
		tmp, err := makeTempPath("filedo-events-", ".jsonl")
		if err != nil {
			return nil, &FallbackError{Kind: FallbackStartFailed, Verb: req.Verb, Code: "events-temp", Err: err}
		}
		eventsPath = tmp
		defer os.Remove(eventsPath)
	}

	stopFilePath := strings.TrimSpace(req.StopFilePath)
	if stopFilePath == "" {
		tmp, err := makeUniqueControlPath("filedo-stop-", ".flag")
		if err != nil {
			return nil, &FallbackError{Kind: FallbackStartFailed, Verb: req.Verb, Code: "stopfile-temp", Err: err}
		}
		stopFilePath = tmp
		defer os.Remove(stopFilePath)
	}

	inv, err := PrepareTierAInvocation(cfg, copy, req, eventsPath, stopFilePath)
	if err != nil {
		return nil, err
	}

	job, err := createKillOnCloseJob()
	if err != nil {
		return nil, &FallbackError{Kind: FallbackStartFailed, Verb: req.Verb, Code: "job-create", Err: err}
	}
	defer windows.CloseHandle(job)

	outR, outW, err := os.Pipe()
	if err != nil {
		return nil, &FallbackError{Kind: FallbackStartFailed, Verb: req.Verb, Code: "stdout-pipe", Err: err}
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		_ = outR.Close()
		_ = outW.Close()
		return nil, &FallbackError{Kind: FallbackStartFailed, Verb: req.Verb, Code: "stderr-pipe", Err: err}
	}

	cmd := exec.Command(inv.Exe, inv.Args...)
	cmd.Dir = inv.WorkDir
	cmd.Env = inv.Env
	cmd.Stdin = nil
	cmd.Stdout = outW
	cmd.Stderr = errW
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_SUSPENDED | windows.CREATE_UNICODE_ENVIRONMENT,
	}

	if err := cmd.Start(); err != nil {
		_ = outW.Close()
		_ = errW.Close()
		_ = outR.Close()
		_ = errR.Close()
		kind := ClassifyStartError(err)
		return &RunResult{
			Verb:      req.Verb,
			Source:    copy.Source,
			Verdict:   VerdictNotProven,
			Transport: TransportTierA,
			Decision:  FallbackDecision{AllowFallback: true, Kind: kind, Code: "start-failed"},
			Outcome:   OutcomeSummary{Command: req.Verb, Verdict: VerdictNotProven},
		}, &FallbackError{Kind: kind, Verb: req.Verb, Code: "start-failed", Err: err}
	}
	_ = outW.Close()
	_ = errW.Close()

	if err := assignProcessAndResume(job, uint32(cmd.Process.Pid)); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = outR.Close()
		_ = errR.Close()
		return &RunResult{
			Verb:      req.Verb,
			Source:    copy.Source,
			Verdict:   VerdictNotProven,
			Transport: TransportTierA,
			Decision:  FallbackDecision{AllowFallback: true, Kind: FallbackStartFailed, Code: "job-assign"},
			Outcome:   OutcomeSummary{Command: req.Verb, Verdict: VerdictNotProven},
		}, &FallbackError{Kind: FallbackStartFailed, Verb: req.Verb, Code: "job-assign", Err: err}
	}

	maxOut := req.MaxStdoutBytes
	if maxOut <= 0 {
		maxOut = DefaultMaxStdoutBytes
	}
	maxErr := req.MaxStderrBytes
	if maxErr <= 0 {
		maxErr = DefaultMaxStderrBytes
	}

	var stdoutBuf, stderrBuf bytes.Buffer
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = io.Copy(&stdoutBuf, io.LimitReader(outR, maxOut+1))
	}()
	go func() {
		defer wg.Done()
		_, _ = io.Copy(&stderrBuf, io.LimitReader(errR, maxErr+1))
	}()

	drained := make(chan struct{})
	go func() {
		wg.Wait()
		close(drained)
	}()

	exited := make(chan error, 1)
	go func() {
		exited <- cmd.Wait()
	}()

	var tailer *EventTailer
	var eventTicker *time.Ticker
	var eventTick <-chan time.Time
	if eventsPath != "" {
		tailer = NewEventTailer(eventsPath)
		interval := req.EventPollInterval
		if interval <= 0 {
			interval = DefaultEventPollInterval
		}
		eventTicker = time.NewTicker(interval)
		defer eventTicker.Stop()
		eventTick = eventTicker.C
	}

	eventCount := 0
	var lastResult *ResultEvent
	var eventProtocolErr error
	pollEvents := func() {
		if tailer == nil {
			return
		}
		evs, perr := tailer.Poll()
		for _, ev := range evs {
			eventCount++
			if ev.Result != nil {
				copied := *ev.Result
				lastResult = &copied
			}
			if req.OnEvent != nil {
				req.OnEvent(ev)
			}
		}
		if perr != nil && eventProtocolErr == nil {
			eventProtocolErr = perr
		}
	}

	grace := req.CancelGrace
	if grace <= 0 {
		grace = cfg.CancelGrace
	}
	if grace <= 0 {
		grace = DefaultCancelGrace
	}

	cancelRequested := false
	forcedTermination := false
	var graceTimer *time.Timer
	var graceCh <-chan time.Time
	doneCh := ctx.Done()

	var waitErr error
watch:
	for {
		select {
		case waitErr = <-exited:
			break watch
		case <-doneCh:
			doneCh = nil
			cancelRequested = true
			_ = os.WriteFile(inv.StopFilePath, nil, 0o600)
			graceTimer = time.NewTimer(grace)
			graceCh = graceTimer.C
		case <-graceCh:
			graceCh = nil
			forcedTermination = true
			_ = terminateJob(job, 16)
			waitErr = <-exited
			break watch
		case <-eventTick:
			pollEvents()
		}
	}
	if graceTimer != nil {
		graceTimer.Stop()
	}

	select {
	case <-drained:
	case <-time.After(tierADrainTimeout):
		_ = outR.Close()
		_ = errR.Close()
		<-drained
	}
	_ = outR.Close()
	_ = errR.Close()

	pollEvents()

	processExit := 0
	if cmd.ProcessState != nil {
		processExit = cmd.ProcessState.ExitCode()
	} else if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			processExit = exitErr.ExitCode()
		}
	}

	matchedStderr := MatchStderrLines(stderrBuf.Bytes(), req.StderrRules)
	stdoutBytes := stdoutBuf.Bytes()
	if int64(len(stdoutBytes)) > maxOut {
		stdoutBytes = nil
	}

	return finalizeTierAResult(
		req.Verb,
		copy.Source,
		stdoutBytes,
		processExit,
		cancelRequested,
		forcedTermination,
		matchedStderr,
		eventCount,
		lastResult,
		eventProtocolErr,
	)
}

func makeTempPath(prefix, suffix string) (string, error) {
	f, err := os.CreateTemp("", prefix+"*"+suffix)
	if err != nil {
		return "", err
	}
	name := f.Name()
	_ = f.Close()
	return filepath.Clean(name), nil
}

func makeUniqueControlPath(prefix, suffix string) (string, error) {
	f, err := os.CreateTemp("", prefix+"*"+suffix)
	if err != nil {
		return "", err
	}
	name := f.Name()
	_ = f.Close()
	if err := os.Remove(name); err != nil && !os.IsNotExist(err) {
		return "", fmt.Errorf("remove stop placeholder: %w", err)
	}
	return filepath.Clean(name), nil
}
