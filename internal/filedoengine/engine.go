// Package filedoengine is the thin product adapter over the vendored
// filedo/engineclient package (WINDOWS-FILE-ENGINE v0.1).
//
// It centralizes product environment variables (DOCHT_FILEDO_DISABLE,
// DOCHT_FILEDO_EXE, backward-compatible DOCHT_FILEDO), host-isolated
// FILEDO_STATE_DIR, flat+nested carried-copy discovery, and strict rule 16
// fallback vs operational error separation.
package filedoengine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"doc-html-translate/internal/i18n"
)

const (
	// AppEnvPrefix is the prefix used by engineclient for <APP>_FILEDO_DISABLE
	// and <APP>_FILEDO_EXE.
	AppEnvPrefix = "DOCHT"
	// DisableEnv forces immediate in-process fallback when set to 1 or true.
	DisableEnv = "DOCHT_FILEDO_DISABLE"
	// ExeOverrideEnv names an explicit absolute path to filedo.exe.
	ExeOverrideEnv = "DOCHT_FILEDO_EXE"
	// LegacyOverrideEnv is the backward-compatible alias checked after ExeOverrideEnv.
	LegacyOverrideEnv = "DOCHT_FILEDO"
	// StateEnv is FileDO's state directory environment variable.
	StateEnv = "FILEDO_STATE_DIR"

	// ExeName is the FileDO executable filename.
	ExeName = "filedo.exe"
	// MarkerName beside ExeName marks a private carried copy (SIBLING-INVOCATION 0.6 rule 7).
	MarkerName = "filedo.carried"
)

// StateDir returns the host-isolated per-user FILEDO_STATE_DIR path for
// doc-html-translate (WINDOWS-FILE-ENGINE rule 6).
func StateDir() string {
	base := strings.TrimSpace(os.Getenv("LOCALAPPDATA"))
	if base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "doc-html-translate", "filedo-state")
}

// StateEnvEntry returns the KEY=VALUE entry isolating FileDO state to this app.
func StateEnvEntry() string {
	return StateEnv + "=" + StateDir()
}

// IsDisabled reports whether DOCHT_FILEDO_DISABLE forces in-process fallback.
func IsDisabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(DisableEnv))) {
	case "1", "true":
		return true
	default:
		return false
	}
}

// ErrChecksumMismatch reports that FileDO hashed a file and its digest did
// not match the expected value (operational outcome, never fallback-retried).
var ErrChecksumMismatch = errors.New("filedoengine: checksum mismatch")

// FileEntry is a direct file reported by FileDO list --depth 1 --type file.
type FileEntry struct {
	Name string
	Size int64
}

// DirSize holds direct-file count and byte total reported by FileDO sizes --depth 1.
type DirSize struct {
	Files int
	Bytes int64
}

// OpCause is the closed set of safe operational failure causes surfaced to
// callers and localized UI copy (never raw FileDO English prose).
type OpCause string

const (
	CauseNone            OpCause = ""
	CauseFileInUse       OpCause = "file-in-use"
	CauseAccessDenied    OpCause = "access-denied"
	CauseProtectedTarget OpCause = "protected-target"
	CauseTargetMissing   OpCause = "target-missing"
	CauseVolumeFull      OpCause = "volume-full"
	CauseExists          OpCause = "exists"
	CauseCancelled       OpCause = "cancelled"
	CauseFailed          OpCause = "failed"
)

// FallbackErr represents an engine unavailability or transport/protocol defect
// where callers may execute their in-process fallback (WINDOWS-FILE-ENGINE rule 16).
// It carries only safe sanitized tokens, never raw FileDO prose or user paths.
type FallbackErr struct {
	Kind    string
	Summary string
}

func (e *FallbackErr) Error() string {
	if e == nil {
		return ""
	}
	if e.Summary != "" {
		return e.Summary
	}
	if e.Kind != "" {
		return "filedoengine: fallback=" + e.Kind
	}
	return "filedoengine: fallback"
}

// OperationalErr represents a valid structured operational outcome from FileDO
// (including cancelled/stopped) that MUST NOT trigger in-process fallback retry
// (WINDOWS-FILE-ENGINE rule 16). It carries only safe sanitized tokens.
type OperationalErr struct {
	Cause    OpCause
	ExitCode int
	Reason   string
	Summary  string
}

func (e *OperationalErr) Error() string {
	if e == nil {
		return ""
	}
	if e.Summary != "" {
		return e.Summary
	}
	return "filedoengine: cause=" + string(e.Cause)
}

// Localized renders a plain-language message for e in lang (or the process
// language when lang is empty), never exposing raw FileDO English prose.
func (e *OperationalErr) Localized(lang string) string {
	if e == nil {
		return ""
	}
	key := opCauseMessageKey(e.Cause)
	if lang == "" {
		return i18n.S(key)
	}
	return i18n.T(lang, key)
}

func opCauseMessageKey(cause OpCause) string {
	switch cause {
	case CauseFileInUse:
		return "File operation stopped because a file is open in another program. Close that program, then try again."
	case CauseCancelled:
		return "File operation was cancelled."
	case CauseAccessDenied, CauseProtectedTarget:
		return "File operation was refused because access was denied or the target is protected. Check permissions, then try again."
	case CauseVolumeFull:
		return "File operation could not finish because the disk or Recycle Bin is full. Free some space, then try again."
	case CauseTargetMissing:
		return "File operation could not finish because the target file or folder was not found."
	case CauseExists:
		return "File operation stopped because the target already exists."
	default:
		return "File operation could not finish. Close any program using the files, then try again."
	}
}

type localizedOpError struct {
	op *OperationalErr
}

func (e *localizedOpError) Error() string                { return e.op.Localized("") }
func (e *localizedOpError) Localized(lang string) string { return e.op.Localized(lang) }
func (e *localizedOpError) Unwrap() error                { return e.op }

// LocalizeOpErr wraps an *OperationalErr so Error() returns localized
// plain-language text while errors.As(err, &opErr) still yields *OperationalErr.
// Non-operational errors are returned unchanged.
func LocalizeOpErr(err error) error {
	if err == nil {
		return nil
	}
	var op *OperationalErr
	if errors.As(err, &op) && op != nil {
		return &localizedOpError{op: op}
	}
	return err
}

// MapOpCause maps APP-COMMANDS 0.14 exit codes, reason tokens, and stop state
// onto a closed OpCause value.
func MapOpCause(exitCode int, reason string, stopped bool) OpCause {
	norm := strings.ToLower(strings.TrimSpace(reason))
	if stopped || exitCode == 16 || norm == "cancelled" || norm == "stopped" || norm == "interrupted" {
		return CauseCancelled
	}
	switch norm {
	case "file-in-use", "locked", "busy":
		return CauseFileInUse
	case "protected-target":
		return CauseProtectedTarget
	case "access-denied", "permission", "read-only", "elevation":
		return CauseAccessDenied
	case "target-missing", "missing", "missing-file":
		return CauseTargetMissing
	case "volume-full", "no-space":
		return CauseVolumeFull
	case "exists", "conflict", "already_exists", "destination_exists", "same_file":
		return CauseExists
	}
	switch exitCode {
	case 10:
		return CauseExists
	case 11:
		return CauseTargetMissing
	case 12:
		return CauseAccessDenied
	case 13:
		return CauseVolumeFull
	case 16:
		return CauseCancelled
	}
	return CauseFailed
}
