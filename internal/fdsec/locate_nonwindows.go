//go:build !windows

package fdsec

import (
	"context"
	"os"
	"os/exec"
	"strings"

	"doc-html-translate/internal/filedoengine"
)

// lookPath is replaceable so a test on non-Windows does not depend on PATH.
var lookPath = exec.LookPath

type resolvedFileDO struct {
	Exe     string
	Carried bool
	Modern  bool
}

func locateResolved(_ context.Context) (resolvedFileDO, error) {
	if filedoengine.IsDisabled() {
		return resolvedFileDO{}, &Error{Class: NotFound}
	}
	for _, key := range []string{filedoengine.ExeOverrideEnv, OverrideEnv} {
		if p := strings.TrimSpace(os.Getenv(key)); p != "" {
			if st, err := os.Stat(p); err != nil || st.IsDir() {
				return resolvedFileDO{}, &Error{Class: NotFound}
			}
			return resolvedFileDO{Exe: p, Modern: false}, nil
		}
	}
	if p, err := lookPath("filedo"); err == nil {
		return resolvedFileDO{Exe: p, Modern: false}, nil
	}
	return resolvedFileDO{}, &Error{Class: NotFound}
}

func resolveAlternateShared(context.Context, string) (resolvedFileDO, bool) {
	return resolvedFileDO{}, false
}
