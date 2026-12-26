//go:build windows

package engineclient

import (
	"bytes"
	"context"
	"io"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

const maxManifestProbeBytes = 2 * 1024 * 1024

// defaultProbeManifest invokes `<exe> commands --json` with CREATE_NO_WINDOW
// and null stdin, bounding stdout to 2 MiB.
func defaultProbeManifest(ctx context.Context, exe string) ([]byte, error) {
	if !isAbsWindowsPath(exe) {
		return nil, &FallbackError{
			Kind: FallbackMissingExecutable,
			Verb: "commands",
			Code: "relative-path",
		}
	}
	cmd := exec.CommandContext(ctx, exe, "commands", "--json")
	cmd.Stdin = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NO_WINDOW,
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, &FallbackError{
			Kind: FallbackStartFailed,
			Verb: "commands",
			Code: "probe-pipe",
			Err:  err,
		}
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return nil, &FallbackError{
			Kind: ClassifyStartError(err),
			Verb: "commands",
			Code: "probe-start-failed",
			Err:  err,
		}
	}
	data, readErr := io.ReadAll(io.LimitReader(stdout, maxManifestProbeBytes+1))
	waitErr := cmd.Wait()
	if readErr != nil {
		return nil, &FallbackError{
			Kind: FallbackInvalidOutput,
			Verb: "commands",
			Code: "probe-read-failed",
			Err:  readErr,
		}
	}
	if len(data) > maxManifestProbeBytes {
		return nil, &FallbackError{
			Kind: FallbackInvalidOutput,
			Verb: "commands",
			Code: "manifest-too-large",
		}
	}
	trimmed := bytes.TrimSpace(data)
	if waitErr != nil && len(trimmed) == 0 {
		return nil, &FallbackError{
			Kind: FallbackInvalidOutput,
			Verb: "commands",
			Code: "probe-exit-nonzero",
			Err:  waitErr,
		}
	}
	if waitErr != nil {
		if _, parseErr := ParseManifest(trimmed); parseErr != nil {
			return nil, &FallbackError{
				Kind: FallbackInvalidOutput,
				Verb: "commands",
				Code: "probe-exit-nonzero",
				Err:  waitErr,
			}
		}
	}
	return trimmed, nil
}
