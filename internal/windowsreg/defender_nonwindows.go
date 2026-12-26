//go:build !windows

package windowsreg

import "errors"

// ErrDefenderCancelled reports that the user declined the Windows UAC elevation prompt.
var ErrDefenderCancelled = errors.New("administrator permission request was cancelled")

// ErrDefenderUnsupported reports that Windows Defender exclusions are unavailable on this OS.
var ErrDefenderUnsupported = errors.New("exclusions in Windows Defender are supported only on Windows")

// AddDefenderExclusions is only supported on Windows.
func AddDefenderExclusions([]string) ([]string, error) {
	return nil, ErrDefenderUnsupported
}
