//go:build windows

package resultviewer

import (
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const viewerAppCommandKey = `Software\Classes\Applications\FastMediaSorter_LITE.exe\shell\open\command`

// readRegistryCommand reads the registered open command for FastMediaSorter_LITE.exe from HKCU.
// Indirected so tests never depend on the host machine's registry state.
var readRegistryCommand = defaultReadRegistryCommand

func defaultReadRegistryCommand() (string, bool) {
	k, err := registry.OpenKey(registry.CURRENT_USER, viewerAppCommandKey, registry.QUERY_VALUE)
	if err != nil {
		return "", false
	}
	defer k.Close()
	val, _, err := k.GetStringValue("")
	if err != nil {
		return "", false
	}
	val = strings.TrimSpace(val)
	if val == "" {
		return "", false
	}
	return val, true
}

func isAbsoluteExePath(p string) bool {
	if p == "" || strings.IndexByte(p, 0) >= 0 {
		return false
	}
	return filepath.IsAbs(p) && filepath.VolumeName(p) != ""
}
