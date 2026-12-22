// Package carried runs the private copy of filedo.exe that ships inside the x64 packages
// (canon "Carried FileDO"): filedo.exe with a filedo.carried file beside it, in the folder of
// our own executables. The copy is never put on PATH, registered or installed, and it is run by
// absolute path only. Nothing here is required for the program to work: without the copy every
// caller does the work itself.
package carried

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"doc-html-translate/internal/procrun"
)

const (
	// ExeName is the carried executable.
	ExeName = "filedo.exe"
	// MarkerName beside ExeName marks the copy as carried: FileDO then writes no install
	// record (SIBLING-INVOCATION rule 7), and this package takes no other filedo.exe.
	MarkerName = "filedo.carried"
	// StateEnv names FileDO's state folder.
	StateEnv = "FILEDO_STATE_DIR"

	recycleTimeout = 10 * time.Minute
)

// executable is replaceable so a test can place the carried copy in its own folder.
var executable = os.Executable

// Path returns the carried copy beside this program. Links are followed first, so a winget
// command link still finds the file in the package folder.
func Path() (string, bool) {
	if runtime.GOOS != "windows" {
		return "", false
	}
	self, err := executable()
	if err != nil {
		return "", false
	}
	if real, err := filepath.EvalSymlinks(self); err == nil {
		self = real
	}
	dir := filepath.Dir(self)
	exe := filepath.Join(dir, ExeName)
	for _, p := range []string{exe, filepath.Join(dir, MarkerName)} {
		if st, err := os.Stat(p); err != nil || st.IsDir() {
			return "", false
		}
	}
	return exe, true
}

// Env sends the carried copy's state into this product's data folder, so it never mixes with
// the state of a FileDO the user installed.
func Env() []string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base = os.TempDir()
	}
	return []string{StateEnv + "=" + filepath.Join(base, "doc-html-translate", "filedo")}
}

// ErrNoCopy says there is no carried FileDO beside this program.
var ErrNoCopy = errors.New("no carried FileDO beside the program")

// Recycle moves path to the Recycle Bin with the carried copy, which records an undo run. The
// caller has already confirmed with the user and checked that the folder is its own: that is
// what --yes stands for. On any error the caller does the deletion itself and logs why.
func Recycle(ctx context.Context, path string) error {
	exe, ok := Path()
	if !ok {
		return ErrNoCopy
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	// The error carries FileDO's stderr for the log; it is never shown to the user.
	_, err = procrun.Run(ctx, procrun.Cmd{
		Tool:      "FileDO",
		Path:      exe,
		Args:      []string{"delete", abs, "--yes", "--json", "nohist"},
		Env:       Env(),
		Timeout:   recycleTimeout,
		MaxStdout: 64 << 10,
		MaxStderr: 4 << 10,
	})
	if err != nil {
		return err
	}
	if _, err := os.Lstat(abs); err == nil {
		return errors.New("FileDO reported success but the folder is still there")
	}
	return nil
}
