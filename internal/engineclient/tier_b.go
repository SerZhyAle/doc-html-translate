package engineclient

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultIdleTimeout bounds how long an idle Tier B resident child remains
	// alive before clean stdin EOF shutdown (WINDOWS-FILE-ENGINE rule 9).
	DefaultIdleTimeout = 60 * time.Second
	// DefaultShutdownGrace bounds how long EOF shutdown waits before forced
	// Job Object termination.
	DefaultShutdownGrace = 2 * time.Second
)

// readOnlyOperations lists FileDO verbs that do not mutate target data and
// are safe to downgrade to Tier A even after emitting initial events.
var readOnlyOperations = map[string]bool{
	"exists":           true,
	"info":             true,
	"list":             true,
	"select":           true,
	"sizes":            true,
	"hash":             true,
	"compare":          true,
	"check":            true,
	"check-duplicates": true,
	"read-text":        true,
	"text-info":        true,
	"find-text":        true,
	"holders":          true,
	"tail":             true,
	"wait":             true,
	"speed":            true,
	"probe":            true,
	"probe-port":       true,
	"can":              true,
	"copies":           true,
	"hist":             true,
	"query":            true,
	"fdsec info":       true,
	"fdsec verify":     true,
	"fdsec list":       true,
	"vd info":          true,
	"vd verify":        true,
	"vd list":          true,
	"vd status":        true,
	"vd disks":         true,
	"archive list":     true,
	"archive test":     true,
	"backup verify":    true,
	"receipt verify":   true,
	"data validate":    true,
	"data get":         true,
	"data query":       true,
	"lock status":      true,
	"tempdir":          true,
}

// IsMutatingOperation reports whether verb/args may mutate files or state.
// Unknown verbs conservatively return true so post-execution transport errors
// are never retried silently on Tier A.
func IsMutatingOperation(verb string, args []string) bool {
	norm := normalizeOpName(verb)
	if norm == "" {
		norm = normalizeOpName(inferVerbFromArgs(args))
	}
	if norm == "" {
		return true
	}
	if strings.HasPrefix(norm, "query ") {
		return false
	}
	return !readOnlyOperations[norm]
}

// PrepareTierBArgv validates argv hygiene and adds `--json` and default
// `nohist` (when supported by copy's manifest) for a Tier B `call` frame.
func PrepareTierBArgv(copy ResolvedCopy, req RunRequest) ([]string, bool, error) {
	if err := ValidateArgsHygiene(req.Args, req.SecretEnv); err != nil {
		return nil, false, err
	}
	args := append([]string(nil), req.Args...)
	if !hasArgFlag(args, "--json") {
		args = append(args, "--json")
	}
	effectiveVerb := strings.TrimSpace(req.Verb)
	if effectiveVerb == "" && len(req.Args) > 0 {
		effectiveVerb = inferVerbFromArgs(req.Args)
	}
	nohistAdded := false
	if !req.DisableNohist && !hasExactWordFold(args, "nohist") {
		if copy.Manifest == nil || copy.Manifest.SupportsNohist(effectiveVerb) {
			args = append(args, "nohist")
			nohistAdded = true
		}
	}
	return args, nohistAdded, nil
}

func prepareTierBSessionEnv(baseEnv []string, stateDir string) []string {
	if baseEnv == nil {
		baseEnv = os.Environ()
	}
	env := append([]string(nil), baseEnv...)
	if sd := cleanIfNonEmpty(stateDir); sd != "" {
		env = setEnvFold(env, filedoStateDirEnv, sd)
	}
	return env
}

type sessionProcess struct {
	pid          int
	stdin        io.WriteCloser
	stdout       io.ReadCloser
	exited       <-chan error
	terminate    func(exitCode uint32) error
	closeHandles func()
}

type sessionStarter func(exe string, residentArgs []string, env []string, workDir string) (*sessionProcess, error)

type readFrameResult struct {
	frame NDJSONFrame
	err   error
}

type liveSessionProc struct {
	sp           *sessionProcess
	frames       chan readFrameResult
	shutdownOnce sync.Once
}

func newLiveSessionProc(sp *sessionProcess, maxLineBytes int) *liveSessionProc {
	lp := &liveSessionProc{
		sp:     sp,
		frames: make(chan readFrameResult, 16),
	}
	go func() {
		defer close(lp.frames)
		reader := NewNDJSONReader(sp.stdout, maxLineBytes)
		for {
			frame, err := reader.ReadFrame()
			lp.frames <- readFrameResult{frame: frame, err: err}
			if err != nil {
				return
			}
		}
	}()
	return lp
}

type tierBDowngradeError struct {
	code           string
	beforeMutation bool
	err            error
}

func (e *tierBDowngradeError) Error() string {
	if e == nil {
		return ""
	}
	code := SanitizeDiagnosticToken(e.code)
	if code == "" {
		code = "tier-b-downgrade"
	}
	return "engineclient: " + code
}

func (e *tierBDowngradeError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.err
}

// TierBSession manages a lazily started resident stdio NDJSON child process
// attached to the host's Job Object (WINDOWS-FILE-ENGINE rule 9, E5).
type TierBSession struct {
	cfg           Config
	copy          ResolvedCopy
	stateDir      string
	residentArgs  []string
	baseEnv       []string
	starter       sessionStarter
	shutdownGrace time.Duration
	maxLineBytes  int

	callMu sync.Mutex

	mu         sync.Mutex
	proc       *liveSessionProc
	closed     bool
	inFlight   bool
	idleTimer  *time.Timer
	generation uint64
	nextReqID  uint64
}

func newTierBSession(cfg Config, copy ResolvedCopy, stateDir string, launchArgs []string, baseEnv []string, starter sessionStarter) *TierBSession {
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = DefaultIdleTimeout
	}
	if cfg.CancelGrace <= 0 {
		cfg.CancelGrace = DefaultCancelGrace
	}
	if strings.TrimSpace(cfg.ResidentVerb) == "" {
		cfg.ResidentVerb = DefaultResidentVerb
	}
	if starter == nil {
		starter = startTierBProcessWindows
	}
	args := append([]string(nil), launchArgs...)
	if len(args) == 0 {
		args = strings.Fields(cfg.ResidentVerb)
	}
	return &TierBSession{
		cfg:           cfg,
		copy:          copy,
		stateDir:      cleanIfNonEmpty(stateDir),
		residentArgs:  args,
		baseEnv:       baseEnv,
		starter:       starter,
		shutdownGrace: DefaultShutdownGrace,
		maxLineBytes:  DefaultMaxNDJSONLineBytes,
	}
}

// Active reports whether a resident child process is currently attached.
func (s *TierBSession) Active() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	active := s.proc != nil
	s.mu.Unlock()
	return active
}

// Close shuts down the resident child cleanly via stdin EOF (falling back to
// Job Object termination after ShutdownGrace). Close is idempotent.
func (s *TierBSession) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	s.closed = true
	s.generation++
	if s.idleTimer != nil {
		s.idleTimer.Stop()
		s.idleTimer = nil
	}
	lp := s.proc
	s.proc = nil
	s.mu.Unlock()
	if lp != nil {
		s.shutdownProc(lp, false)
	}
	return nil
}

func (s *TierBSession) detachProc(target *liveSessionProc) {
	s.mu.Lock()
	if s.proc == target {
		s.proc = nil
		s.generation++
		if s.idleTimer != nil {
			s.idleTimer.Stop()
			s.idleTimer = nil
		}
	}
	s.mu.Unlock()
}

func (s *TierBSession) shutdownProc(lp *liveSessionProc, force bool) {
	if lp == nil || lp.sp == nil {
		return
	}
	lp.shutdownOnce.Do(func() {
		grace := s.shutdownGrace
		if grace <= 0 {
			grace = DefaultShutdownGrace
		}
		if force {
			if lp.sp.terminate != nil {
				_ = lp.sp.terminate(16)
			}
			waitExitedBounded(lp.sp.exited, grace)
			if lp.sp.closeHandles != nil {
				lp.sp.closeHandles()
			}
			return
		}
		if lp.sp.stdin != nil {
			_ = lp.sp.stdin.Close()
		}
		if !waitExitedBounded(lp.sp.exited, grace) {
			if lp.sp.terminate != nil {
				_ = lp.sp.terminate(0)
			}
			waitExitedBounded(lp.sp.exited, grace)
		}
		if lp.sp.closeHandles != nil {
			lp.sp.closeHandles()
		}
	})
}

func waitExitedBounded(exited <-chan error, timeout time.Duration) bool {
	if exited == nil {
		return true
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case _, ok := <-exited:
		_ = ok
		return true
	case <-timer.C:
		return false
	}
}

func (s *TierBSession) beginCall(baseEnv []string, workDir string) (*liveSessionProc, string, error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, "", &tierBDowngradeError{
			code:           "tier-b-closed",
			beforeMutation: true,
		}
	}
	s.inFlight = true
	s.generation++
	if s.idleTimer != nil {
		s.idleTimer.Stop()
		s.idleTimer = nil
	}
	lp := s.proc
	s.nextReqID++
	reqID := "r" + i64toa(int64(s.nextReqID))
	s.mu.Unlock()

	if lp != nil {
		return lp, reqID, nil
	}

	envSource := s.baseEnv
	if envSource == nil {
		envSource = baseEnv
	}
	env := prepareTierBSessionEnv(envSource, s.stateDir)
	sp, err := s.starter(filepath.Clean(s.copy.Exe), s.residentArgs, env, workDir)
	if err != nil {
		s.mu.Lock()
		s.inFlight = false
		s.mu.Unlock()
		return nil, "", &tierBDowngradeError{
			code:           "tier-b-start-failed",
			beforeMutation: true,
			err:            err,
		}
	}

	lp = newLiveSessionProc(sp, s.maxLineBytes)
	s.mu.Lock()
	if s.closed {
		s.inFlight = false
		s.mu.Unlock()
		s.shutdownProc(lp, false)
		return nil, "", &tierBDowngradeError{
			code:           "tier-b-closed",
			beforeMutation: true,
		}
	}
	s.proc = lp
	s.mu.Unlock()
	return lp, reqID, nil
}

func (s *TierBSession) endCall() {
	s.mu.Lock()
	s.inFlight = false
	if s.closed || s.proc == nil {
		s.mu.Unlock()
		return
	}
	idle := s.cfg.IdleTimeout
	if idle <= 0 {
		idle = DefaultIdleTimeout
	}
	s.generation++
	gen := s.generation
	if s.idleTimer != nil {
		s.idleTimer.Stop()
	}
	s.idleTimer = time.AfterFunc(idle, func() {
		s.onIdleExpire(gen)
	})
	s.mu.Unlock()
}

func (s *TierBSession) onIdleExpire(gen uint64) {
	s.mu.Lock()
	if s.closed || s.inFlight || s.proc == nil || s.generation != gen {
		s.mu.Unlock()
		return
	}
	lp := s.proc
	s.proc = nil
	s.idleTimer = nil
	s.generation++
	s.mu.Unlock()
	s.shutdownProc(lp, false)
}

func (s *TierBSession) handleTransportError(lp *liveSessionProc, verb, code string, err error, beforeMutation bool, force bool) (*RunResult, error) {
	s.detachProc(lp)
	s.shutdownProc(lp, force)
	if beforeMutation {
		return nil, &tierBDowngradeError{
			code:           code,
			beforeMutation: true,
			err:            err,
		}
	}
	return &RunResult{
		Verb:             verb,
		Source:           s.copy.Source,
		Transport:        TransportTierB,
		Verdict:          VerdictNotProven,
		EventProtocolErr: err,
		Outcome: OutcomeSummary{
			Command: verb,
			Verdict: VerdictNotProven,
		},
		Decision: FallbackDecision{
			AllowFallback: false,
			Kind:          FallbackNone,
			Operational:   true,
			Code:          code,
		},
	}, nil
}

func (s *TierBSession) handleSchemaMismatch(lp *liveSessionProc, verb string, protoErr *NDJSONProtocolError) (*RunResult, error) {
	s.detachProc(lp)
	s.shutdownProc(lp, true)
	code := protoErr.Code
	if code == "" {
		code = "ndjson-schema-unsupported"
	}
	return &RunResult{
		Verb:             verb,
		Source:           s.copy.Source,
		Transport:        TransportTierB,
		Verdict:          VerdictNotProven,
		EventProtocolErr: protoErr,
		Outcome: OutcomeSummary{
			Command: verb,
			Verdict: VerdictNotProven,
		},
		Decision: FallbackDecision{
			AllowFallback: false,
			Kind:          FallbackNone,
			Operational:   true,
			Code:          code,
		},
	}, nil
}

// Call executes one request sequentially over the resident Tier B NDJSON
// session, starting the child lazily on first use.
func (s *TierBSession) Call(ctx context.Context, req RunRequest) (*RunResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return &RunResult{
			Verb:      req.Verb,
			Source:    s.copy.Source,
			ExitCode:  16,
			Verdict:   VerdictStopped,
			Stopped:   true,
			Transport: TransportTierB,
			Outcome: OutcomeSummary{
				Command:  req.Verb,
				Status:   "stopped",
				Verdict:  VerdictStopped,
				ExitCode: 16,
			},
			Decision: FallbackDecision{AllowFallback: false, Kind: FallbackNone, Operational: true},
		}, nil
	}
	if req.WorkDir != "" && !isAbsWindowsPath(req.WorkDir) {
		return nil, &FallbackError{
			Kind: FallbackStartFailed,
			Verb: req.Verb,
			Code: "workdir-relative",
		}
	}
	argv, _, err := PrepareTierBArgv(s.copy, req)
	if err != nil {
		return nil, err
	}

	s.callMu.Lock()
	defer s.callMu.Unlock()

	lp, reqID, err := s.beginCall(req.BaseEnv, req.WorkDir)
	if err != nil {
		return nil, err
	}
	defer s.endCall()

	// Derive per-call timeout context if configured or requested.
	callCtx := ctx
	var cancelTimeout context.CancelFunc
	var timeoutMs int64
	if req.Timeout > 0 {
		timeoutMs = req.Timeout.Milliseconds()
		if timeoutMs <= 0 {
			timeoutMs = 1
		}
		callCtx, cancelTimeout = context.WithTimeout(ctx, req.Timeout)
		defer cancelTimeout()
	} else if deadline, hasDeadline := ctx.Deadline(); hasDeadline {
		if rem := time.Until(deadline); rem > 0 {
			timeoutMs = rem.Milliseconds()
			if timeoutMs <= 0 {
				timeoutMs = 1
			}
		}
	} else if s.cfg.CallTimeout > 0 {
		timeoutMs = s.cfg.CallTimeout.Milliseconds()
		if timeoutMs <= 0 {
			timeoutMs = 1
		}
		callCtx, cancelTimeout = context.WithTimeout(ctx, s.cfg.CallTimeout)
		defer cancelTimeout()
	}

	callBytes, err := MarshalCallFrame(reqID, argv, cleanIfNonEmpty(req.WorkDir), req.OnEvent != nil, timeoutMs)
	if err != nil {
		return nil, err
	}
	if _, err := lp.sp.stdin.Write(callBytes); err != nil {
		return s.handleTransportError(lp, req.Verb, "tier-b-crash", err, true, true)
	}

	isMutating := req.Mutating || (!req.ReadOnly && IsMutatingOperation(req.Verb, req.Args))
	executionStarted := false
	eventCount := 0
	var lastResult *ResultEvent

	doneCh := callCtx.Done()
	cancelRequested := false
	var graceTimer *time.Timer
	var graceCh <-chan time.Time

	grace := req.CancelGrace
	if grace <= 0 {
		grace = s.cfg.CancelGrace
	}
	if grace <= 0 {
		grace = DefaultCancelGrace
	}
	defer func() {
		if graceTimer != nil {
			graceTimer.Stop()
		}
	}()

	for {
		select {
		case res, ok := <-lp.frames:
			if !ok {
				if cancelRequested {
					s.detachProc(lp)
					s.shutdownProc(lp, true)
					return forcedStopTierBResult(req.Verb, s.copy.Source, eventCount), nil
				}
				return s.handleTransportError(lp, req.Verb, "tier-b-crash", io.EOF, !executionStarted || !isMutating, true)
			}
			if res.err != nil {
				if cancelRequested {
					var protoErr *NDJSONProtocolError
					if errors.As(res.err, &protoErr) && protoErr.IsSchemaMismatch() {
						return s.handleSchemaMismatch(lp, req.Verb, protoErr)
					}
					s.detachProc(lp)
					s.shutdownProc(lp, true)
					return forcedStopTierBResult(req.Verb, s.copy.Source, eventCount), nil
				}
				var protoErr *NDJSONProtocolError
				if errors.As(res.err, &protoErr) {
					if protoErr.IsSchemaMismatch() {
						return s.handleSchemaMismatch(lp, req.Verb, protoErr)
					}
					return s.handleTransportError(lp, req.Verb, "tier-b-malformed-ndjson", protoErr, !executionStarted || !isMutating, true)
				}
				return s.handleTransportError(lp, req.Verb, "tier-b-crash", res.err, !executionStarted || !isMutating, true)
			}

			frame := res.frame
			if !frame.Kind.IsKnownResponse() {
				continue
			}
			if frame.RequestID != "" && frame.RequestID != reqID {
				continue
			}
			switch frame.Kind {
			case FrameKindEvent:
				if frame.Event == nil || !frame.Event.Kind.IsKnown() {
					continue
				}
				eventCount++
				switch frame.Event.Kind {
				case EventKindRun, EventKindStep, EventKindProgress, EventKindFinding:
					executionStarted = true
				case EventKindResult:
					if frame.Event.Result != nil {
						copied := *frame.Event.Result
						lastResult = &copied
					}
				}
				if req.OnEvent != nil {
					req.OnEvent(*frame.Event)
				}
			case FrameKindResult:
				return finalizeTierBResult(req.Verb, s.copy.Source, frame.Result, cancelRequested, eventCount, lastResult)
			}

		case <-doneCh:
			doneCh = nil
			explicitCancel := errors.Is(ctx.Err(), context.Canceled)
			if cancelBytes, merr := MarshalCancelFrame(reqID); merr == nil {
				_, _ = lp.sp.stdin.Write(cancelBytes)
			}
			if explicitCancel {
				cancelRequested = true
				graceTimer = time.NewTimer(grace)
				graceCh = graceTimer.C
				continue
			}
			// Call timeout or deadline exceeded: tear down hung child cleanly and downgrade if before mutation.
			return s.handleTransportError(lp, req.Verb, "tier-b-timeout", context.DeadlineExceeded, !executionStarted || !isMutating, true)

		case <-graceCh:
			graceCh = nil
			s.detachProc(lp)
			s.shutdownProc(lp, true)
			return forcedStopTierBResult(req.Verb, s.copy.Source, eventCount), nil
		}
	}
}

func forcedStopTierBResult(verb string, source CopySource, eventCount int) *RunResult {
	return &RunResult{
		Verb:              verb,
		Source:            source,
		ExitCode:          16,
		Verdict:           VerdictStopped,
		Stopped:           true,
		ForcedTermination: true,
		EventCount:        eventCount,
		Transport:         TransportTierB,
		Outcome: OutcomeSummary{
			Command:  verb,
			Status:   "stopped",
			Verdict:  VerdictStopped,
			ExitCode: 16,
		},
		Decision: FallbackDecision{
			AllowFallback: false,
			Kind:          FallbackNone,
			Operational:   true,
		},
	}
}

func finalizeTierBResult(
	verb string,
	source CopySource,
	resp *Response,
	cancelRequested bool,
	eventCount int,
	lastResult *ResultEvent,
) (*RunResult, error) {
	if resp == nil {
		return nil, &tierBDowngradeError{
			code:           "tier-b-malformed-ndjson",
			beforeMutation: true,
		}
	}
	res := &RunResult{
		Verb:       verb,
		Source:     source,
		Response:   resp,
		Outcome:    resp.OutcomeSummary(),
		ExitCode:   resp.ExitCode,
		Verdict:    resp.Verdict,
		EventCount: eventCount,
		Transport:  TransportTierB,
	}

	// Defect recorded before cancellation outranks stop (CLI-EVENT-STREAM rule 15).
	priorDefect := resp.Verdict == VerdictFailed ||
		(lastResult != nil && lastResult.Verdict == VerdictFailed) ||
		resp.ExitCode == 1 || resp.ExitCode == 20 || resp.ExitCode == 21
	if priorDefect {
		res.Stopped = false
		res.Verdict = VerdictFailed
		if res.ExitCode != 1 && res.ExitCode != 20 && res.ExitCode != 21 {
			res.ExitCode = 1
		}
		res.Outcome.Command = verb
		res.Outcome.Verdict = VerdictFailed
		res.Outcome.ExitCode = res.ExitCode
		res.Decision = FallbackDecision{
			AllowFallback: false,
			Kind:          FallbackNone,
			Operational:   true,
			Code:          res.Outcome.Reason,
		}
		return res, nil
	}

	if cancelRequested {
		normVerb := normalizeOpName(verb)
		if res.ExitCode == 16 || (res.ExitCode == 0 && normVerb == "reveal") {
			res.Stopped = true
			res.Verdict = VerdictStopped
			res.Outcome.Command = verb
			res.Outcome.Status = "stopped"
			res.Outcome.Verdict = VerdictStopped
			res.Outcome.ExitCode = res.ExitCode
			res.Decision = FallbackDecision{
				AllowFallback: false,
				Kind:          FallbackNone,
				Operational:   true,
				Code:          res.Outcome.Reason,
			}
			return res, nil
		}
	}

	if lastResult != nil {
		checked := CrossCheckVerdict(lastResult.Verdict, res.ExitCode, verb, cancelRequested)
		res.Verdict = checked
		res.Outcome.Verdict = checked
	}
	if res.Verdict == "" {
		res.Verdict = VerdictNotProven
		res.Outcome.Verdict = VerdictNotProven
	}
	res.Outcome.ExitCode = res.ExitCode
	res.Decision = ClassifyOutcome(res.Outcome, nil, false)
	if res.Decision.AllowFallback {
		return res, &FallbackError{
			Kind: res.Decision.Kind,
			Verb: verb,
			Code: res.Decision.Code,
		}
	}
	return res, nil
}
