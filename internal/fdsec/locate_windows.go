//go:build windows

package fdsec

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"doc-html-translate/internal/engineclient"
	"doc-html-translate/internal/filedoengine"
)

type resolvedFileDO struct {
	Exe     string
	Carried bool
	Modern  bool
	Copy    engineclient.ResolvedCopy
}

func explicitOverridePath() string {
	for _, key := range []string{filedoengine.ExeOverrideEnv, OverrideEnv} {
		if v := strings.TrimSpace(strings.Trim(os.Getenv(key), `"`)); v != "" {
			return v
		}
	}
	return ""
}

func locateResolved(ctx context.Context) (resolvedFileDO, error) {
	if filedoengine.IsDisabled() {
		return resolvedFileDO{}, &Error{Class: NotFound}
	}
	rc := filedoengine.ResolveFor(ctx, "unsecure", "to", "-y", "pe:")
	if rc.Available() {
		return resolvedFileDO{
			Exe:     rc.Exe,
			Carried: rc.Carried,
			Modern:  true,
			Copy:    rc,
		}, nil
	}
	// Backward compatibility: allow an explicit DOCHT_FILEDO_EXE / DOCHT_FILEDO
	// override pointing at a pre-manifest FileDO binary (no `commands --json`)
	// so legacy builds still run and report their banner build.
	if ov := explicitOverridePath(); ov != "" {
		if rc.Fallback == engineclient.FallbackInvalidOutput || rc.Fallback == engineclient.FallbackUnsupportedVerbOrOption {
			if abs, err := filepath.Abs(ov); err == nil {
				if st, serr := os.Stat(abs); serr == nil && !st.IsDir() {
					return resolvedFileDO{
						Exe:    abs,
						Modern: false,
					}, nil
				}
			}
		}
	}
	return resolvedFileDO{}, &Error{Class: NotFound}
}

func resolveAlternateShared(ctx context.Context, excludeExe string) (resolvedFileDO, bool) {
	if filedoengine.IsDisabled() {
		return resolvedFileDO{}, false
	}
	rc := filedoengine.ResolveSharedFor(ctx, "unsecure", "to", "-y", "pe:")
	if !rc.Available() {
		return resolvedFileDO{}, false
	}
	if excludeExe != "" && strings.EqualFold(filepath.Clean(rc.Exe), filepath.Clean(excludeExe)) {
		return resolvedFileDO{}, false
	}
	return resolvedFileDO{
		Exe:     rc.Exe,
		Carried: false,
		Modern:  true,
		Copy:    rc,
	}, true
}
