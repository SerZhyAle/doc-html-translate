//go:build !windows

package main

import (
	"context"
	"time"
)

type wakeupSnapshot struct {
	ContextSwitches uint64    `json:"context_switches"`
	CPUTicks        uint64    `json:"cpu_ticks"`
	IOOps           uint64    `json:"io_ops"`
	Threads         int       `json:"threads"`
	At              time.Time `json:"at"`
}

type wakeupRate struct {
	SwitchesPerSec float64 `json:"switches_per_sec"`
	CPUMsPerSec    float64 `json:"cpu_ms_per_sec"`
	IOOpsPerSec    float64 `json:"io_ops_per_sec"`
	DurationSec    float64 `json:"duration_sec"`
}

func sampleProcessWakeups(int) (wakeupSnapshot, bool) { return wakeupSnapshot{}, false }

func computeWakeupRate(start, end wakeupSnapshot) wakeupRate { return wakeupRate{} }

var measureControlWakeupsFn = func(context.Context, time.Duration) (wakeupRate, error) {
	return wakeupRate{}, nil
}
