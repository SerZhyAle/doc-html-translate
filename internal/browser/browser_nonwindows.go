//go:build !windows

package browser

import "errors"

// PathLen returns 0 off Windows, where the 259-character Win32 browser path limit does not apply.
func PathLen(_ string) int { return 0 }

// PathTooLong is always false off Windows.
func PathTooLong(_ string) bool { return false }

// Open is not supported on non-Windows platforms.
func Open(_ string) error {
	return errors.New("browser open is supported only on Windows")
}
