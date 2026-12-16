//go:build !windows

package main

import (
	"context"
	"time"
)

type hookStats struct {
	Delivered int `json:"delivered"`
	CBTEvents int `json:"cbt_events"`
}

func keyboardHookAvailable() (bool, string) {
	return false, errNotWindows.Error()
}

func takeHookStats() hookStats { return hookStats{} }

func runKeyboardHookProbe(context.Context, time.Duration, func(float64)) error {
	return errNotWindows
}
