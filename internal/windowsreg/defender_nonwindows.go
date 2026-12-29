//go:build !windows

package windowsreg

import "errors"

const (
	// DefenderStateExcluded reports that all discovered path and process targets are excluded.
	DefenderStateExcluded = "excluded"
	// DefenderStatePartial reports that some, but not all, targets are excluded.
	DefenderStatePartial = "partial"
	// DefenderStateNotExcluded reports that none of the targets are excluded.
	DefenderStateNotExcluded = "not-excluded"
	// DefenderStateUnknown reports that Microsoft Defender is active but exclusions cannot be read without elevation.
	DefenderStateUnknown = "unknown"
)

// DefenderTargets holds the program's own executable paths and processes for Microsoft Defender exclusions.
type DefenderTargets struct {
	Paths     []string `json:"paths"`
	Processes []string `json:"processes"`
}

// DefenderStatus reports Microsoft Defender exclusion state for the program's targets.
type DefenderStatus struct {
	State     string   `json:"state"`
	Paths     []string `json:"paths"`
	Processes []string `json:"processes"`
}

// ErrDefenderCancelled reports that the user declined the Windows UAC elevation prompt.
var ErrDefenderCancelled = errors.New("administrator permission request was cancelled")

// ErrDefenderUnsupported reports that Windows Defender exclusions are unavailable on this OS.
var ErrDefenderUnsupported = errors.New("exclusions in Windows Defender are supported only on Windows")

// ErrDefenderNotActive reports that Microsoft Defender Antivirus is not active on this machine.
var ErrDefenderNotActive = errors.New("the Microsoft Defender Antivirus service is not active")

// ErrDefenderNeedsAdmin reports that modifying Microsoft Defender exclusions requires administrator rights.
var ErrDefenderNeedsAdmin = errors.New("administrator rights are required to modify Microsoft Defender exclusions")

// ErrDefenderVerifyFailed reports that Defender exclusions did not match the requested state on read-back.
var ErrDefenderVerifyFailed = errors.New("the Microsoft Defender exclusion verification failed after update")

// IsProcessElevated reports false on non-Windows platforms.
func IsProcessElevated() bool {
	return false
}

// DiscoverDefenderTargets returns empty targets on non-Windows platforms.
func DiscoverDefenderTargets(...string) DefenderTargets {
	return DefenderTargets{
		Paths:     []string{},
		Processes: []string{},
	}
}

// QueryDefenderStatus is only supported on Windows.
func QueryDefenderStatus(DefenderTargets) (DefenderStatus, error) {
	return DefenderStatus{}, ErrDefenderUnsupported
}

// ApplyDefenderExclusions is only supported on Windows.
func ApplyDefenderExclusions(DefenderTargets, bool) (DefenderStatus, error) {
	return DefenderStatus{}, ErrDefenderUnsupported
}

// RemoveDefenderExclusions is only supported on Windows.
func RemoveDefenderExclusions(DefenderTargets, bool) (DefenderStatus, error) {
	return DefenderStatus{}, ErrDefenderUnsupported
}

// AddDefenderExclusions is only supported on Windows.
func AddDefenderExclusions([]string) ([]string, error) {
	return nil, ErrDefenderUnsupported
}
