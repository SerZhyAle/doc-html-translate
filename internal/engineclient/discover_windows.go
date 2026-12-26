//go:build windows

package engineclient

import (
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows/registry"
)

func systemDiscoveryDeps(probeTimeout time.Duration) discoveryDeps {
	return discoveryDeps{
		getenv: os.Getenv,
		appDir: func() (string, error) {
			exe, err := os.Executable()
			if err != nil {
				return "", err
			}
			if real, err := filepath.EvalSymlinks(exe); err == nil {
				exe = real
			}
			return filepath.Dir(exe), nil
		},
		stat:         os.Stat,
		lstat:        os.Lstat,
		evalSymlinks: filepath.EvalSymlinks,
		sameFile: func(a, b string) bool {
			sa, errA := os.Stat(a)
			sb, errB := os.Stat(b)
			return errA == nil && errB == nil && os.SameFile(sa, sb)
		},
		readRegistry:  readWindowsRegistryString,
		probeManifest: defaultProbeManifest,
		probeTimeout:  probeTimeout,
	}
}

func readWindowsRegistryString(hive regHive, keyPath, valueName string, wow64 bool) string {
	root := registry.CURRENT_USER
	if hive == regHKLM {
		root = registry.LOCAL_MACHINE
	}
	access := uint32(registry.QUERY_VALUE)
	if wow64 {
		access |= registry.WOW64_64KEY
	}
	k, err := registry.OpenKey(root, keyPath, access)
	if err != nil {
		return ""
	}
	defer k.Close()
	val, _, err := k.GetStringValue(valueName)
	if err != nil {
		return ""
	}
	return val
}
