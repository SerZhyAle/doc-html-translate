//go:build windows

package engineclient

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"

	"golang.org/x/sys/windows"
)

func startTierBProcessWindows(exe string, residentArgs []string, env []string, workDir string) (*sessionProcess, error) {
	if !isAbsWindowsPath(exe) {
		return nil, &FallbackError{
			Kind: FallbackMissingExecutable,
			Code: "relative-path",
		}
	}

	job, err := createKillOnCloseJob()
	if err != nil {
		return nil, &FallbackError{
			Kind: FallbackStartFailed,
			Code: "tier-b-job-create",
			Err:  err,
		}
	}

	inR, inW, err := os.Pipe()
	if err != nil {
		_ = windows.CloseHandle(job)
		return nil, &FallbackError{Kind: FallbackStartFailed, Code: "tier-b-stdin-pipe", Err: err}
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		_ = inR.Close()
		_ = inW.Close()
		_ = windows.CloseHandle(job)
		return nil, &FallbackError{Kind: FallbackStartFailed, Code: "tier-b-stdout-pipe", Err: err}
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		_ = inR.Close()
		_ = inW.Close()
		_ = outR.Close()
		_ = outW.Close()
		_ = windows.CloseHandle(job)
		return nil, &FallbackError{Kind: FallbackStartFailed, Code: "tier-b-stderr-pipe", Err: err}
	}

	cmd := exec.Command(filepath.Clean(exe), residentArgs...)
	cmd.Dir = cleanIfNonEmpty(workDir)
	cmd.Env = env
	cmd.Stdin = inR
	cmd.Stdout = outW
	cmd.Stderr = errW
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_SUSPENDED | windows.CREATE_UNICODE_ENVIRONMENT,
	}

	if err := cmd.Start(); err != nil {
		_ = inR.Close()
		_ = inW.Close()
		_ = outR.Close()
		_ = outW.Close()
		_ = errR.Close()
		_ = errW.Close()
		_ = windows.CloseHandle(job)
		return nil, &FallbackError{
			Kind: ClassifyStartError(err),
			Code: "tier-b-start-failed",
			Err:  err,
		}
	}
	// Close child ends in the parent so EOF propagates cleanly.
	_ = inR.Close()
	_ = outW.Close()
	_ = errW.Close()

	if err := assignProcessAndResume(job, uint32(cmd.Process.Pid)); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = inW.Close()
		_ = outR.Close()
		_ = errR.Close()
		_ = windows.CloseHandle(job)
		return nil, &FallbackError{
			Kind: FallbackStartFailed,
			Code: "tier-b-job-assign",
			Err:  err,
		}
	}

	// Drain stderr continuously to prevent pipe deadlocks and retain zero raw prose.
	go func() {
		_, _ = io.Copy(io.Discard, errR)
		_ = errR.Close()
	}()

	exited := make(chan error, 1)
	go func() {
		exited <- cmd.Wait()
		close(exited)
	}()

	var closeOnce sync.Once
	return &sessionProcess{
		pid:    cmd.Process.Pid,
		stdin:  inW,
		stdout: outR,
		exited: exited,
		terminate: func(code uint32) error {
			return terminateJob(job, code)
		},
		closeHandles: func() {
			closeOnce.Do(func() {
				_ = inW.Close()
				_ = outR.Close()
				_ = windows.CloseHandle(job)
			})
		},
	}, nil
}
