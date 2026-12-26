package engineclient

import (
	"bytes"
	"time"
)

const (
	// DefaultCancelGrace bounds the wait after creating `--stop-file` before
	// terminating the child via Job Object (WINDOWS-FILE-ENGINE rule 13).
	DefaultCancelGrace = 5 * time.Second
	// DefaultEventPollInterval controls how often Tier A polls `--events`.
	DefaultEventPollInterval = 50 * time.Millisecond
	// DefaultMaxStdoutBytes caps buffered `--json` stdout per Tier A invocation.
	DefaultMaxStdoutBytes = 16 * 1024 * 1024
	// DefaultMaxStderrBytes caps buffered stderr scanned for closed rules.
	DefaultMaxStderrBytes = 1 * 1024 * 1024
)

// RunRequest describes one Tier A one-shot invocation of `filedo.exe`.
type RunRequest struct {
	Verb                  string
	Args                  []string
	RequiredOptions       []string
	WorkDir               string
	StateDir              string
	ShareDiskManagerState bool
	DisableNohist         bool
	SecretEnv             map[string]string
	BaseEnv               []string
	EventsPath            string
	StopFilePath          string
	OnEvent               func(StreamEvent)
	CancelGrace           time.Duration
	EventPollInterval     time.Duration
	StderrRules           []StderrLineRule
	MaxStdoutBytes        int64
	MaxStderrBytes        int64
	// Timeout bounds a single call (populates Tier B timeoutMs and triggers
	// timeout handling independently of the parent ctx).
	Timeout time.Duration
	// Mutating explicitly marks the call as potentially mutating. When neither
	// Mutating nor ReadOnly is set, IsMutatingOperation(Verb, Args) decides.
	Mutating bool
	// ReadOnly explicitly marks the call as non-mutating and safe to downgrade
	// to Tier A before completion.
	ReadOnly bool
	Copy     *ResolvedCopy
}

// PreparedInvocation is the validated argv, env, and flag set produced for a
// Tier A spawn.
type PreparedInvocation struct {
	Exe           string
	Args          []string
	Env           []string
	WorkDir       string
	StateDir      string
	IsolatedState bool
	NohistAdded   bool
	EventsPath    string
	StopFilePath  string
}

// RunResult summarizes a completed Tier A run without exposing raw stdout,
// stderr, or English message prose (WINDOWS-FILE-ENGINE rule 18).
type RunResult struct {
	Verb                string
	Source              CopySource
	Response            *Response
	Outcome             OutcomeSummary
	Decision            FallbackDecision
	ExitCode            int
	Verdict             Verdict
	Stopped             bool
	ForcedTermination   bool
	MatchedStderrTokens []string
	EventCount          int
	EventProtocolErr    error
	Transport           TransportKind
	DowngradedFromTierB bool
	TierBDowngradeCode  string
}

// HasStderrToken reports whether tok matched a caller-supplied StderrLineRule.
func (r *RunResult) HasStderrToken(tok string) bool {
	if r == nil {
		return false
	}
	for _, m := range r.MatchedStderrTokens {
		if m == tok {
			return true
		}
	}
	return false
}

// Diagnostic returns a safe, token-only DiagnosticRecord including integer
// counts extracted from Response.Numbers when available.
func (r *RunResult) Diagnostic() DiagnosticRecord {
	if r == nil {
		return DiagnosticRecord{}
	}
	rec := DiagnosticRecord{
		Verb:         r.Verb,
		Source:       r.Source,
		FallbackKind: r.Decision.Kind,
		ExitCode:     r.ExitCode,
		Code:         r.Outcome.Reason,
	}
	if r.Response != nil {
		rec.Counts = r.Response.SafeCounts()
	}
	return rec
}

// SafeSummary formats Diagnostic() as compact key=value tokens safe for logs.
func (r *RunResult) SafeSummary() string {
	return r.Diagnostic().SafeString()
}

func finalizeTierAResult(
	verb string,
	source CopySource,
	rawStdout []byte,
	processExitCode int,
	cancelRequested bool,
	forcedTermination bool,
	matchedStderr []string,
	eventCount int,
	lastResult *ResultEvent,
	eventProtocolErr error,
) (*RunResult, error) {
	res := &RunResult{
		Verb:                verb,
		Source:              source,
		ExitCode:            processExitCode,
		ForcedTermination:   forcedTermination,
		MatchedStderrTokens: matchedStderr,
		EventCount:          eventCount,
		EventProtocolErr:    eventProtocolErr,
		Transport:           TransportTierA,
	}

	var parseErr error
	if len(bytes.TrimSpace(rawStdout)) > 0 {
		resp, err := ParseResponse(rawStdout)
		if err != nil {
			parseErr = err
		} else {
			res.Response = resp
			res.Outcome = resp.OutcomeSummary()
			res.Verdict = resp.Verdict
		}
	} else {
		parseErr = &FallbackError{
			Kind: FallbackInvalidOutput,
			Verb: verb,
			Code: "empty-response",
		}
	}

	// Detect whether a defect was proven before cancellation arrived
	// (CLI-EVENT-STREAM rule 15, WINDOWS-FILE-ENGINE rule 13).
	priorDefect := false
	if res.Response != nil && res.Response.Verdict == VerdictFailed {
		priorDefect = true
	}
	if lastResult != nil && lastResult.Verdict == VerdictFailed {
		priorDefect = true
	}
	if (processExitCode == 1 || processExitCode == 20 || processExitCode == 21) && res.Response != nil {
		priorDefect = true
	}

	if priorDefect {
		res.Stopped = false
		res.Verdict = VerdictFailed
		if res.Response != nil && res.Response.ExitCode != 0 {
			res.ExitCode = res.Response.ExitCode
		}
		if res.ExitCode != 1 && res.ExitCode != 20 && res.ExitCode != 21 {
			res.ExitCode = 1
		}
		res.Outcome.Command = verb
		res.Outcome.Verdict = VerdictFailed
		res.Outcome.ExitCode = res.ExitCode
		res.Decision = FallbackDecision{AllowFallback: false, Kind: FallbackNone, Operational: true, Code: res.Outcome.Reason}
		if eventProtocolErr != nil {
			res.Verdict = VerdictNotProven
			res.Outcome.Verdict = VerdictNotProven
			res.Decision.Code = "event-schema-unsupported"
		}
		return res, nil
	}

	if cancelRequested {
		normVerb := normalizeOpName(verb)
		if forcedTermination {
			res.Stopped = true
			res.ExitCode = 16
			res.Verdict = VerdictStopped
			res.Outcome = OutcomeSummary{
				Command:  verb,
				Status:   "stopped",
				Verdict:  VerdictStopped,
				ExitCode: 16,
			}
			res.Decision = FallbackDecision{AllowFallback: false, Kind: FallbackNone, Operational: true}
			if eventProtocolErr != nil {
				res.Verdict = VerdictNotProven
				res.Outcome.Verdict = VerdictNotProven
				res.Decision.Code = "event-schema-unsupported"
			}
			return res, nil
		}
		if processExitCode == 16 || (processExitCode == 0 && normVerb == "reveal") {
			res.Stopped = true
			res.Verdict = VerdictStopped
			res.Outcome.Command = verb
			res.Outcome.Status = "stopped"
			res.Outcome.Verdict = VerdictStopped
			res.Outcome.ExitCode = processExitCode
			res.Decision = FallbackDecision{AllowFallback: false, Kind: FallbackNone, Operational: true, Code: res.Outcome.Reason}
			if eventProtocolErr != nil {
				res.Verdict = VerdictNotProven
				res.Outcome.Verdict = VerdictNotProven
				res.Decision.Code = "event-schema-unsupported"
			}
			return res, nil
		}
	}

	if eventProtocolErr != nil {
		res.Verdict = VerdictNotProven
		res.Outcome.Command = verb
		res.Outcome.Verdict = VerdictNotProven
		res.Outcome.ExitCode = res.ExitCode
		res.Decision = FallbackDecision{
			AllowFallback: false,
			Kind:          FallbackNone,
			Operational:   true,
			Code:          "event-schema-unsupported",
		}
		return res, nil
	}

	if lastResult != nil {
		checked := CrossCheckVerdict(lastResult.Verdict, res.ExitCode, verb, cancelRequested)
		res.Verdict = checked
		res.Outcome.Verdict = checked
		if res.Response == nil {
			res.Outcome.Command = verb
			res.Outcome.ExitCode = res.ExitCode
			res.Decision = FallbackDecision{AllowFallback: false, Kind: FallbackNone, Operational: res.ExitCode != 0}
			return res, nil
		}
	}

	if parseErr != nil {
		crashed := processExitCode != 0
		res.Decision = ClassifyOutcome(res.Outcome, parseErr, crashed)
		res.Verdict = VerdictNotProven
		res.Outcome.Command = verb
		res.Outcome.Verdict = VerdictNotProven
		res.Outcome.ExitCode = res.ExitCode
		if res.Decision.AllowFallback {
			return res, &FallbackError{
				Kind: res.Decision.Kind,
				Verb: verb,
				Code: res.Decision.Code,
				Err:  parseErr,
			}
		}
		return res, nil
	}

	if res.Response.ExitCode != 0 && res.ExitCode == 0 {
		res.ExitCode = res.Response.ExitCode
	}
	res.Outcome.ExitCode = res.ExitCode
	if res.Verdict == "" {
		res.Verdict = VerdictNotProven
		res.Outcome.Verdict = VerdictNotProven
	}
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
