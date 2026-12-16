//go:build !windows

package main

import (
	"context"
	"fmt"
	"time"
)

type powerCapabilities struct {
	SystemS1         bool   `json:"system_s1"`
	SystemS2         bool   `json:"system_s2"`
	SystemS3         bool   `json:"system_s3"`
	SystemS4         bool   `json:"system_s4"`
	AoAc             bool   `json:"aoac"`
	HiberFilePresent bool   `json:"hiber_file_present"`
	Summary          string `json:"summary"`
}

type powerDriver interface {
	capabilities() powerCapabilities
	suspendAndResume(ctx context.Context, hold time.Duration, allowTSDiscon bool) (usedTSCon bool, detail string, err error)
}

type stubPowerDriver struct{}

var s12PowerDriver powerDriver = stubPowerDriver{}

func (stubPowerDriver) capabilities() powerCapabilities {
	return powerCapabilities{Summary: "unsupported off Windows"}
}

func (stubPowerDriver) suspendAndResume(context.Context, time.Duration, bool) (bool, string, error) {
	return false, "", fmt.Errorf("power transitions require Windows")
}
