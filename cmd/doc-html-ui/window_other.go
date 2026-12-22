//go:build !windows

package main

import "time"

var raiseLauncherWindow = func() (found bool, focused bool) {
	return false, false
}

var closeLauncherWindows = func(time.Duration) int {
	return 0
}
