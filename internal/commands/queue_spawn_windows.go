package commands

import (
	"os"
	"path/filepath"

	"doc-html-translate/internal/windowsreg"
)

// PackagedQueueSpawn is Env.QueueSpawn of the console converter: inside a Windows package it starts the window
// program shipped beside this executable, detached; an unpackaged copy gets nil.
func PackagedQueueSpawn() func() (SpawnedProcess, error) {
	if !windowsreg.Packaged() {
		return nil
	}
	return func() (SpawnedProcess, error) {
		exe, err := os.Executable()
		if err != nil {
			return nil, err
		}
		return spawnDetachedNoInherit(filepath.Join(filepath.Dir(exe), "doc-html-ui.exe"), nil, nil)
	}
}
