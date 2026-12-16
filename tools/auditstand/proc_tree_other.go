//go:build !windows

package main

import (
	"os/exec"
	"time"
)

type procInfo struct {
	PID       int
	ParentPID int
	Name      string
}

func descendantProcs(int) []procInfo { return nil }

func isPIDAlive(int) bool { return false }

func waitTreeExit(int, []procInfo, time.Duration) (time.Duration, []procInfo) {
	return 0, nil
}

func prepareInterruptibleCmd(*exec.Cmd) {}

func sendInterrupt(int) error { return errNotWindows }
