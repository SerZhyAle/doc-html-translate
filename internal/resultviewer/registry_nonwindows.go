//go:build !windows

package resultviewer

import (
	"path/filepath"
	"strings"
)

// readRegistryCommand is indirected so cross-platform tests can exercise registry lookup.
var readRegistryCommand = func() (string, bool) {
	return "", false
}

func isAbsoluteExePath(p string) bool {
	if p == "" || strings.IndexByte(p, 0) >= 0 {
		return false
	}
	return filepath.IsAbs(p)
}
