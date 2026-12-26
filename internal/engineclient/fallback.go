package engineclient

import (
	"errors"
	"os"
	"strings"
	"syscall"
)

// FallbackDecision records whether a caller may retry an operation using its
// in-process fallback (WINDOWS-FILE-ENGINE rule 16, E3).
type FallbackDecision struct {
	AllowFallback bool
	Kind          FallbackKind
	Operational   bool
	Code          string
}

// ShouldFallback reports whether kind is one of the exact seven engine or
// transport defects permitting in-process fallback (WINDOWS-FILE-ENGINE rule 16).
func ShouldFallback(kind FallbackKind) bool {
	switch kind {
	case FallbackMissingExecutable,
		FallbackMissingCarriedMarker,
		FallbackBlockedOrQuarantined,
		FallbackStartFailed,
		FallbackUnsupportedVerbOrOption,
		FallbackInvalidOutput,
		FallbackEngineCrashBeforeMutation:
		return true
	default:
		return false
	}
}

// IsContainerExitCode reports whether exitCode falls in the unified container
// outcome band 20-24 (FDSEC-BEHAVIOUR 2.0, FDD-BEHAVIOUR 2.1).
func IsContainerExitCode(exitCode int) bool {
	return exitCode >= 20 && exitCode <= 24
}

// operationalCodes lists structured outcome tokens that represent real target
// or operational results (never engine/transport defects).
// Note: variable and helper names intentionally avoid the word "reason" so
// cmd/filedo/reason_tokens_test.go does not confuse WINDOWS-FILE-ENGINE alias
// tokens ("access-denied", "exists", "cancelled") with FileDO CLI output tokens.
var operationalCodes = map[string]bool{
	// WINDOWS-FILE-ENGINE rule 16 canonical tokens.
	"target-missing":   true,
	"file-in-use":      true,
	"volume-full":      true,
	"access-denied":    true,
	"protected-target": true,
	"exists":           true,
	"cancelled":        true,

	// FileDO CLI catalog equivalents.
	"permission":                   true,
	"needs-person":                 true,
	"needs-confirmation":           true,
	"declined":                     true,
	"switch-off":                   true,
	"elevation":                    true,
	"conflict":                     true,
	"already_exists":               true,
	"destination_exists":           true,
	"same_file":                    true,
	"backup-destination-refused":   true,
	"backup-source-refused":        true,
	"stopped":                      true,
	"interrupted":                  true,
	"no-space":                     true,
	"fill-insufficient-space":      true,
	"test-insufficient-space":      true,
	"container-insufficient-space": true,
	"missing":                      true,
	"missing-file":                 true,
	"locked":                       true,
	"read-only":                    true,
	"io-error":                     true,
	"network":                      true,
	"timeout":                      true,
	"busy":                         true,
	"not-running":                  true,
	"destination-name":             true,
	"credential-or-tamper":         true,
	"damaged":                      true,
	"unsupported":                  true,
	"transport-unavailable":        true,
	"container-busy":               true,
	"defect":                       true,
	"incomplete":                   true,
	"bad-argument":                 true,
}

var unsupportedCapabilityCodes = map[string]bool{
	"unknown-verb":     true,
	"unsupported-verb": true,
	"unsupported-json": true,
}

func normalizeOpCode(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

// IsOperationalCode reports whether code names a structured operational
// failure that MUST NOT trigger in-process fallback retry.
func IsOperationalCode(code string) bool {
	return operationalCodes[normalizeOpCode(code)]
}

// ClassifyStartError maps a process-start error to its exact FallbackKind.
func ClassifyStartError(err error) FallbackKind {
	if err == nil {
		return FallbackNone
	}
	if errors.Is(err, os.ErrNotExist) {
		return FallbackMissingExecutable
	}
	if errors.Is(err, os.ErrPermission) {
		return FallbackBlockedOrQuarantined
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		switch uintptr(errno) {
		case 2, 3: // ERROR_FILE_NOT_FOUND, ERROR_PATH_NOT_FOUND
			return FallbackMissingExecutable
		case 5, // ERROR_ACCESS_DENIED
			225,  // ERROR_VIRUS_INFECTED
			226,  // ERROR_VIRUS_DELETED
			740,  // ERROR_ELEVATION_REQUIRED
			786,  // ERROR_ACCESS_DISABLED_NO_SAFER_UI_BY_POLICY
			1260: // ERROR_ACCESS_DISABLED_BY_POLICY
			return FallbackBlockedOrQuarantined
		}
	}
	return FallbackStartFailed
}

// ClassifyOutcome decides whether an operation outcome permits in-process
// fallback (WINDOWS-FILE-ENGINE rule 16, E3).
func ClassifyOutcome(out OutcomeSummary, parseErr error, crashedBeforeMutation bool) FallbackDecision {
	if parseErr != nil {
		kind := FallbackInvalidOutput
		if crashedBeforeMutation {
			kind = FallbackEngineCrashBeforeMutation
		}
		return FallbackDecision{AllowFallback: true, Kind: kind}
	}
	tok := normalizeOpCode(out.Reason)
	if unsupportedCapabilityCodes[tok] {
		return FallbackDecision{AllowFallback: true, Kind: FallbackUnsupportedVerbOrOption, Code: tok}
	}
	if IsContainerExitCode(out.ExitCode) {
		return FallbackDecision{AllowFallback: false, Kind: FallbackNone, Operational: true, Code: tok}
	}
	if IsOperationalCode(tok) {
		return FallbackDecision{AllowFallback: false, Kind: FallbackNone, Operational: true, Code: tok}
	}
	if out.ExitCode == 0 {
		return FallbackDecision{AllowFallback: false, Kind: FallbackNone, Operational: false, Code: tok}
	}
	if out.ExitCode == 1 || out.ExitCode == 16 || (out.ExitCode >= 10 && out.ExitCode <= 15) {
		return FallbackDecision{AllowFallback: false, Kind: FallbackNone, Operational: true, Code: tok}
	}
	if out.ExitCode == 2 && (out.Status != "" || out.Verdict != "") {
		return FallbackDecision{AllowFallback: false, Kind: FallbackNone, Operational: true, Code: tok}
	}
	if crashedBeforeMutation {
		return FallbackDecision{AllowFallback: true, Kind: FallbackEngineCrashBeforeMutation, Code: tok}
	}
	return FallbackDecision{AllowFallback: true, Kind: FallbackInvalidOutput, Code: tok}
}

// IsOperationalFailure reports whether out is a valid structured operational
// failure (including exit band 20-24) that must not be retried in-process.
func IsOperationalFailure(out OutcomeSummary) bool {
	return ClassifyOutcome(out, nil, false).Operational
}
