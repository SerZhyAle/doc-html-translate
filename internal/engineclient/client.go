package engineclient

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultProbeTimeout bounds `filedo commands --json` probes.
	DefaultProbeTimeout = 5 * time.Second
	// DefaultResidentVerb is the candidate Tier B stdio NDJSON session verb
	// (WINDOWS-FILE-ENGINE rule 9).
	DefaultResidentVerb = "engine serve"
)

type tierBSessionKey struct {
	exe        string
	modTimeUTC int64
	stateDir   string
}

// Client resolves and probes local filedo.exe copies using cached capability
// manifests and safe token-only diagnostics.
type Client struct {
	cfg   Config
	cache *ManifestCache
	deps  discoveryDeps

	sessionMu       sync.Mutex
	session         *TierBSession
	sessionKey      tierBSessionKey
	tierBStarter    sessionStarter
	tierBLaunchArgs []string
	tierBBaseEnv    []string
	tierARunner     func(context.Context, Config, ResolvedCopy, RunRequest) (*RunResult, error)
}

// New constructs a Client with safe defaults.
func New(cfg Config) *Client {
	if cfg.ProbeTimeout <= 0 {
		cfg.ProbeTimeout = DefaultProbeTimeout
	}
	if cfg.CancelGrace <= 0 {
		cfg.CancelGrace = DefaultCancelGrace
	}
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = DefaultIdleTimeout
	}
	if strings.TrimSpace(cfg.ResidentVerb) == "" {
		cfg.ResidentVerb = DefaultResidentVerb
	}
	cache := cfg.Cache
	if cache == nil {
		cache = NewManifestCache()
	}
	cfg.Cache = cache
	return &Client{
		cfg:   cfg,
		cache: cache,
		deps:  systemDiscoveryDeps(cfg.ProbeTimeout),
	}
}

// Config returns a copy of the client's effective configuration.
func (c *Client) Config() Config {
	return c.cfg
}

// Cache returns the client's manifest cache.
func (c *Client) Cache() *ManifestCache {
	return c.cache
}

// Resolve locates the best qualifying filedo.exe copy using the hybrid
// read-only discovery order (WINDOWS-FILE-ENGINE rule 4, E2).
func (c *Client) Resolve(ctx context.Context) ResolvedCopy {
	return resolve(ctx, c.cfg, c.cache, c.deps, ResolveRequest{})
}

// ResolveFor locates the best qualifying filedo.exe copy advertising op and
// every option in requiredOptions.
func (c *Client) ResolveFor(ctx context.Context, op string, requiredOptions ...string) ResolvedCopy {
	return resolve(ctx, c.cfg, c.cache, c.deps, ResolveRequest{
		Operation:       op,
		RequiredOptions: requiredOptions,
	})
}

// FilterOptionalFlags returns only the optional flags advertised by copy's
// manifest for op (WINDOWS-FILE-ENGINE rule 3, E1).
func (c *Client) FilterOptionalFlags(copy ResolvedCopy, op string, optionalFlags ...string) []string {
	if !copy.Available() || copy.Manifest == nil {
		return nil
	}
	return copy.Manifest.FilterOptionalFlags(op, optionalFlags)
}

// Diagnostic builds a safe, token-only DiagnosticRecord without raw user paths
// or FileDO English message prose (WINDOWS-FILE-ENGINE rule 18).
func (c *Client) Diagnostic(verb string, copy ResolvedCopy, out *OutcomeSummary) DiagnosticRecord {
	rec := DiagnosticRecord{
		Verb:         verb,
		Source:       copy.Source,
		FallbackKind: copy.Fallback,
	}
	if out != nil {
		rec.ExitCode = out.ExitCode
		rec.Code = out.Reason
	}
	return rec
}

// SupportsTierB reports whether copy's manifest advertises the configured
// resident session verb and Tier B is enabled on c.
func (c *Client) SupportsTierB(copy ResolvedCopy) bool {
	if c.cfg.DisableTierB || !copy.Available() || copy.Manifest == nil {
		return false
	}
	return copy.Manifest.HasOperation(c.cfg.ResidentVerb)
}

// Close shuts down any active Tier B resident session cleanly via EOF.
// Close is idempotent.
func (c *Client) Close() error {
	c.sessionMu.Lock()
	s := c.session
	c.session = nil
	c.sessionKey = tierBSessionKey{}
	c.sessionMu.Unlock()
	if s != nil {
		return s.Close()
	}
	return nil
}

func (c *Client) runTierAInternal(ctx context.Context, copy ResolvedCopy, req RunRequest) (*RunResult, error) {
	if c.tierARunner != nil {
		return c.tierARunner(ctx, c.cfg, copy, req)
	}
	return runTierAWindows(ctx, c.cfg, copy, req)
}

func (c *Client) getOrCreateTierBSession(copy ResolvedCopy, stateDir string) *TierBSession {
	key := tierBSessionKey{
		exe:        strings.ToLower(filepath.Clean(copy.Exe)),
		modTimeUTC: copy.ModTimeUTC.UTC().UnixNano(),
		stateDir:   strings.ToLower(cleanIfNonEmpty(stateDir)),
	}
	c.sessionMu.Lock()
	if c.session != nil && c.sessionKey == key {
		s := c.session
		c.sessionMu.Unlock()
		return s
	}
	old := c.session
	s := newTierBSession(c.cfg, copy, stateDir, c.tierBLaunchArgs, c.tierBBaseEnv, c.tierBStarter)
	c.session = s
	c.sessionKey = key
	c.sessionMu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	return s
}

func (c *Client) tierBEligibility(copy ResolvedCopy, req RunRequest) (bool, string) {
	if c.cfg.DisableTierB {
		return false, "tier-b-disabled"
	}
	if !c.SupportsTierB(copy) {
		return false, "resident-verb-absent"
	}
	if IsVDOperation(req.Verb, req.Args) && req.ShareDiskManagerState {
		return false, "tier-b-vd-shared"
	}
	if len(req.SecretEnv) > 0 {
		return false, "tier-b-secret-env"
	}
	if strings.TrimSpace(req.EventsPath) != "" || strings.TrimSpace(req.StopFilePath) != "" {
		return false, "tier-b-file-channels"
	}
	if strings.TrimSpace(req.StateDir) != "" && strings.TrimSpace(c.cfg.StateDir) != "" &&
		!strings.EqualFold(filepath.Clean(req.StateDir), filepath.Clean(c.cfg.StateDir)) {
		return false, "tier-b-custom-statedir"
	}
	return true, ""
}

// Run resolves a qualifying filedo.exe copy for req and executes it using Tier B
// automatically when the manifest advertises the resident session verb, or
// transparently downgrading to Tier A otherwise (WINDOWS-FILE-ENGINE rule 9, E5).
func (c *Client) Run(ctx context.Context, req RunRequest) (*RunResult, error) {
	if req.Copy != nil {
		return c.RunWithCopy(ctx, *req.Copy, req)
	}
	copy := c.ResolveFor(ctx, req.Verb, req.RequiredOptions...)
	if !copy.Available() {
		kind := copy.Fallback
		if !kind.IsFallback() {
			kind = FallbackMissingExecutable
		}
		res := &RunResult{
			Verb:     req.Verb,
			Source:   copy.Source,
			Verdict:  VerdictNotProven,
			Decision: FallbackDecision{AllowFallback: true, Kind: kind, Code: copy.FallbackDetail},
			Outcome: OutcomeSummary{
				Command: req.Verb,
				Verdict: VerdictNotProven,
			},
		}
		return res, &FallbackError{Kind: kind, Verb: req.Verb, Code: copy.FallbackDetail}
	}
	return c.RunWithCopy(ctx, copy, req)
}

// RunWithCopy executes req against copy, auto-activating Tier B when supported
// and transparently downgrading to Tier A when absent or on pre-mutation
// start failure, crash, malformed NDJSON, or timeout.
func (c *Client) RunWithCopy(ctx context.Context, copy ResolvedCopy, req RunRequest) (*RunResult, error) {
	if !copy.Available() {
		kind := copy.Fallback
		if !kind.IsFallback() {
			kind = FallbackMissingExecutable
		}
		res := &RunResult{
			Verb:     req.Verb,
			Source:   copy.Source,
			Verdict:  VerdictNotProven,
			Decision: FallbackDecision{AllowFallback: true, Kind: kind, Code: copy.FallbackDetail},
			Outcome: OutcomeSummary{
				Command: req.Verb,
				Verdict: VerdictNotProven,
			},
		}
		return res, &FallbackError{Kind: kind, Verb: req.Verb, Code: copy.FallbackDetail}
	}

	eligible, skipCode := c.tierBEligibility(copy, req)
	if !eligible {
		res, err := c.runTierAInternal(ctx, copy, req)
		if res != nil {
			res.TierBDowngradeCode = skipCode
			if skipCode == "resident-verb-absent" {
				res.DowngradedFromTierB = true
			}
		}
		return res, err
	}

	effectiveStateDir := strings.TrimSpace(req.StateDir)
	if effectiveStateDir == "" {
		effectiveStateDir = strings.TrimSpace(c.cfg.StateDir)
	}
	s := c.getOrCreateTierBSession(copy, effectiveStateDir)
	res, err := s.Call(ctx, req)
	var de *tierBDowngradeError
	if errors.As(err, &de) && de != nil {
		if de.beforeMutation {
			aRes, aErr := c.runTierAInternal(ctx, copy, req)
			if aRes != nil {
				aRes.DowngradedFromTierB = true
				aRes.TierBDowngradeCode = de.code
			}
			return aRes, aErr
		}
		return &RunResult{
			Verb:             req.Verb,
			Source:           copy.Source,
			Transport:        TransportTierB,
			Verdict:          VerdictNotProven,
			EventProtocolErr: de.err,
			Outcome: OutcomeSummary{
				Command: req.Verb,
				Verdict: VerdictNotProven,
			},
			Decision: FallbackDecision{
				AllowFallback: false,
				Kind:          FallbackNone,
				Operational:   true,
				Code:          de.code,
			},
		}, nil
	}
	return res, err
}

// RunTierA resolves a qualifying filedo.exe copy for req and executes it as a
// Tier A one-shot process (WINDOWS-FILE-ENGINE rules 6, 8, 13, 18).
func (c *Client) RunTierA(ctx context.Context, req RunRequest) (*RunResult, error) {
	if req.Copy != nil {
		return c.RunTierAWithCopy(ctx, *req.Copy, req)
	}
	copy := c.ResolveFor(ctx, req.Verb, req.RequiredOptions...)
	if !copy.Available() {
		kind := copy.Fallback
		if !kind.IsFallback() {
			kind = FallbackMissingExecutable
		}
		res := &RunResult{
			Verb:     req.Verb,
			Source:   copy.Source,
			Verdict:  VerdictNotProven,
			Decision: FallbackDecision{AllowFallback: true, Kind: kind, Code: copy.FallbackDetail},
			Outcome: OutcomeSummary{
				Command: req.Verb,
				Verdict: VerdictNotProven,
			},
		}
		return res, &FallbackError{Kind: kind, Verb: req.Verb, Code: copy.FallbackDetail}
	}
	return c.RunTierAWithCopy(ctx, copy, req)
}

// RunTierAWithCopy executes req against an already-resolved filedo.exe copy
// using the Tier A one-shot baseline (Job Object, CREATE_NO_WINDOW, null stdin,
// --json, optional --events and --stop-file).
func (c *Client) RunTierAWithCopy(ctx context.Context, copy ResolvedCopy, req RunRequest) (*RunResult, error) {
	if !copy.Available() {
		kind := copy.Fallback
		if !kind.IsFallback() {
			kind = FallbackMissingExecutable
		}
		res := &RunResult{
			Verb:     req.Verb,
			Source:   copy.Source,
			Verdict:  VerdictNotProven,
			Decision: FallbackDecision{AllowFallback: true, Kind: kind, Code: copy.FallbackDetail},
			Outcome: OutcomeSummary{
				Command: req.Verb,
				Verdict: VerdictNotProven,
			},
		}
		return res, &FallbackError{Kind: kind, Verb: req.Verb, Code: copy.FallbackDetail}
	}
	return c.runTierAInternal(ctx, copy, req)
}
