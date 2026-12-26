package engineclient

import (
	"errors"
	"sort"
	"strings"
	"time"
)

// FallbackKind identifies the closed set of engine unavailability and
// transport/protocol defects where callers may fall back to an in-process
// implementation (WINDOWS-FILE-ENGINE rule 16, E3).
type FallbackKind string

const (
	FallbackNone                      FallbackKind = ""
	FallbackMissingExecutable         FallbackKind = "MissingExecutable"
	FallbackMissingCarriedMarker      FallbackKind = "MissingCarriedMarker"
	FallbackBlockedOrQuarantined      FallbackKind = "BlockedOrQuarantined"
	FallbackStartFailed               FallbackKind = "StartFailed"
	FallbackUnsupportedVerbOrOption   FallbackKind = "UnsupportedVerbOrOption"
	FallbackInvalidOutput             FallbackKind = "InvalidOutput"
	FallbackEngineCrashBeforeMutation FallbackKind = "EngineCrashBeforeMutation"
)

// IsFallback reports whether k is one of the seven fallback-eligible engine or
// transport failure kinds.
func (k FallbackKind) IsFallback() bool {
	return ShouldFallback(k)
}

// FallbackError carries a safe, token-only description of an engine or
// transport defect that permits in-process fallback. Error never exposes raw
// file paths or underlying OS error prose (WINDOWS-FILE-ENGINE rule 18).
type FallbackError struct {
	Kind FallbackKind
	Verb string
	Code string
	Err  error
}

// Error formats only sanitized tokens identifying the fallback defect.
func (e *FallbackError) Error() string {
	if e == nil {
		return ""
	}
	var parts []string
	if k := SanitizeDiagnosticToken(string(e.Kind)); k != "" {
		parts = append(parts, "fallback="+k)
	}
	if v := SanitizeDiagnosticToken(e.Verb); v != "" {
		parts = append(parts, "verb="+v)
	}
	if c := SanitizeDiagnosticToken(e.Code); c != "" {
		parts = append(parts, "code="+c)
	}
	if len(parts) == 0 {
		return "engineclient: fallback"
	}
	return "engineclient: " + strings.Join(parts, " ")
}

// Unwrap returns the underlying error, if any.
func (e *FallbackError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// FallbackKindOf extracts the FallbackKind from err when err wraps a
// *FallbackError carrying a valid fallback kind.
func FallbackKindOf(err error) (FallbackKind, bool) {
	var fe *FallbackError
	if errors.As(err, &fe) && fe != nil && fe.Kind.IsFallback() {
		return fe.Kind, true
	}
	return FallbackNone, false
}

// TransportKind identifies which execution transport handled a call
// (WINDOWS-FILE-ENGINE rules 8-9).
type TransportKind string

const (
	TransportNone  TransportKind = ""
	TransportTierA TransportKind = "tier-a"
	TransportTierB TransportKind = "tier-b"
)

// CopySource records where a resolved filedo.exe came from during discovery
// (WINDOWS-FILE-ENGINE rule 4, SIBLING-INVOCATION 0.6).
type CopySource string

const (
	SourceNone           CopySource = ""
	SourceDisabled       CopySource = "disabled"
	SourceEnvOverride    CopySource = "env-override"
	SourceLegacyOverride CopySource = "legacy-override"
	SourceSharedRegistry CopySource = "shared-registry"
	SourceSharedAppCmd   CopySource = "shared-appcmd"
	SourceSharedPath     CopySource = "shared-path"
	SourceSharedSetup    CopySource = "shared-setup"
	SourceSharedWinGet   CopySource = "shared-winget"
	SourceSharedStore    CopySource = "shared-store"
	SourceCarried        CopySource = "carried"
)

// Verdict matches the closed word list of CLI-EVENT-STREAM rule 10.
type Verdict string

const (
	VerdictPassed    Verdict = "Passed"
	VerdictFailed    Verdict = "Failed"
	VerdictDone      Verdict = "Done"
	VerdictStopped   Verdict = "Stopped"
	VerdictNotProven Verdict = "Not proven"
)

// OutcomeSummary captures the minimal structured verdict fields of an
// APP-COMMANDS 0.14 response needed for fallback classification and safe
// diagnostics without retaining raw user paths or English message prose.
type OutcomeSummary struct {
	Command       string
	Status        string
	Verdict       Verdict
	ExitCode      int
	Reason        string
	SchemaVersion int
}

// DiagnosticRecord holds strictly safe, non-sensitive diagnostic tokens for
// logging (WINDOWS-FILE-ENGINE rule 18).
type DiagnosticRecord struct {
	Verb         string
	Source       CopySource
	FallbackKind FallbackKind
	ExitCode     int
	Code         string
	Counts       map[string]int64
}

// SanitizeDiagnosticToken returns s trimmed only when it is non-empty, at most
// 64 ASCII bytes, and contains only [A-Za-z0-9._-]. Paths, colons, slashes,
// whitespace, and control characters are rejected and return "".
func SanitizeDiagnosticToken(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 64 {
		return ""
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		isPunct := c == '.' || c == '_' || c == '-'
		if !isAlpha && !isDigit && !isPunct {
			return ""
		}
	}
	return s
}

// SafeString renders compact key=value tokens safe for diagnostic logs.
// Values that fail SanitizeDiagnosticToken are omitted.
func (d DiagnosticRecord) SafeString() string {
	var parts []string
	if v := SanitizeDiagnosticToken(d.Verb); v != "" {
		parts = append(parts, "verb="+v)
	}
	if s := SanitizeDiagnosticToken(string(d.Source)); s != "" {
		parts = append(parts, "source="+s)
	}
	if f := SanitizeDiagnosticToken(string(d.FallbackKind)); f != "" {
		parts = append(parts, "fallback="+f)
	}
	parts = append(parts, "exitCode="+itoa(d.ExitCode))
	if c := SanitizeDiagnosticToken(d.Code); c != "" {
		parts = append(parts, "reason="+c)
	}
	if len(d.Counts) > 0 {
		keys := make([]string, 0, len(d.Counts))
		for k := range d.Counts {
			if sk := SanitizeDiagnosticToken(k); sk != "" {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			parts = append(parts, SanitizeDiagnosticToken(k)+"="+i64toa(d.Counts[k]))
		}
	}
	return strings.Join(parts, " ")
}

func itoa(n int) string {
	return i64toa(int64(n))
}

func i64toa(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	var buf [20]byte
	i := len(buf)
	u := uint64(n)
	if neg {
		u = uint64(-(n + 1))
		u++
	}
	for u > 0 {
		i--
		buf[i] = byte('0' + u%10)
		u /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// ResolvedCopy is the result of hybrid read-only discovery (rule 4, E2).
type ResolvedCopy struct {
	Exe            string
	Source         CopySource
	Carried        bool
	ModTimeUTC     time.Time
	Manifest       *Manifest
	Fallback       FallbackKind
	FallbackDetail string
}

// Available reports whether a qualifying filedo.exe was resolved.
func (r ResolvedCopy) Available() bool {
	return r.Exe != "" && r.Fallback == FallbackNone && r.Manifest != nil
}

// ResolveRequest optionally filters discovery to copies advertising Operation
// and every option in RequiredOptions.
type ResolveRequest struct {
	Operation       string
	RequiredOptions []string
}

// Config configures a Client instance.
type Config struct {
	// AppEnvPrefix names the host app prefix used for <APP>_FILEDO_DISABLE and
	// <APP>_FILEDO_EXE (for example "D2HTML" or "OCR").
	AppEnvPrefix string
	// LegacyExeEnvNames lists optional backward-compatible override env vars
	// checked after <APP>_FILEDO_EXE (for example []string{"DOCHT_FILEDO"}).
	LegacyExeEnvNames []string
	// MinCLIVersion is the minimum required manifest cliVersion (empty means
	// any valid cliVersion).
	MinCLIVersion string
	// AppDir overrides the host executable directory used to locate the private
	// carried copy <realAppDir>\filedo\filedo.exe. Empty uses os.Executable.
	AppDir string
	// StateDir is the host's isolated per-user FILEDO_STATE_DIR path for
	// non-vd calls (used by Tier A / Tier B runners).
	StateDir string
	// ProbeTimeout bounds `filedo commands --json` probes (default 5s).
	ProbeTimeout time.Duration
	// CancelGrace bounds the wait after creating `--stop-file` or sending an
	// in-band `cancel` frame before Job Object termination (default 5000 ms,
	// WINDOWS-FILE-ENGINE rule 13).
	CancelGrace time.Duration
	// IdleTimeout bounds how long an idle Tier B resident child remains alive
	// before clean stdin EOF shutdown (default 60 s, WINDOWS-FILE-ENGINE rule 9).
	IdleTimeout time.Duration
	// CallTimeout is an optional default per-call timeout for Tier B calls.
	// Zero relies on RunRequest.Timeout or ctx deadline.
	CallTimeout time.Duration
	// DisableTierB forces Client.Run / Client.RunWithCopy to bypass Tier B and
	// execute directly on Tier A.
	DisableTierB bool
	// ResidentVerb names the optional Tier B session verb (default "engine serve").
	ResidentVerb string
	// Cache is an optional caller-shared manifest cache.
	Cache *ManifestCache
}
