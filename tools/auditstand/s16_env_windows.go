//go:build windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// diskFullVolume represents a mounted small volume filled nearly to capacity for S16 disk-full.
type diskFullVolume struct {
	OutDir string
	Close  func() error
}

// createDiskFullVolume creates and mounts an 8 MB fixed VHD via diskpart on a free drive letter
// (scanning Z..M), formats it NTFS, and fills it to <= 8192 free bytes so conversion writes fail
// mid-run with disk-full. In unit tests, AUDITSTAND_DISKFULL_DIR bypasses diskpart.
func createDiskFullVolume(runDir string) (*diskFullVolume, error) {
	if override := os.Getenv("AUDITSTAND_DISKFULL_DIR"); override != "" {
		if err := os.MkdirAll(override, 0o755); err != nil {
			return nil, err
		}
		return &diskFullVolume{OutDir: override, Close: func() error { return nil }}, nil
	}
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return nil, err
	}
	letter, err := findFreeDriveLetter()
	if err != nil {
		return nil, err
	}
	vhdPath := filepath.Join(runDir, "diskfull.vhd")
	_ = os.Remove(vhdPath)

	mountScript := filepath.Join(runDir, "diskpart-mount.txt")
	scriptBody := diskpartMountScript(vhdPath, letter)
	if err := os.WriteFile(mountScript, []byte(scriptBody), 0o600); err != nil {
		return nil, err
	}
	defer func() { _ = os.Remove(mountScript) }()

	if out, err := exec.Command("diskpart", "/s", mountScript).CombinedOutput(); err != nil {
		_ = detachDiskFullVHD(runDir, vhdPath)
		_ = os.Remove(vhdPath)
		return nil, fmt.Errorf("diskpart mount failed (%v): %s", err, strings.TrimSpace(string(out)))
	}

	root := letter + `:\`
	cleanup := func() error {
		_ = os.Remove(filepath.Join(root, "filler.bin"))
		_ = os.RemoveAll(filepath.Join(root, "out"))
		derr := detachDiskFullVHD(runDir, vhdPath)
		_ = os.Remove(vhdPath)
		return derr
	}

	outDir := filepath.Join(root, "out")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		_ = cleanup()
		return nil, err
	}
	if err := fillVolumeNearFull(root, 8192); err != nil {
		_ = cleanup()
		return nil, err
	}
	return &diskFullVolume{OutDir: outDir, Close: cleanup}, nil
}

func findFreeDriveLetter() (string, error) {
	for c := byte('Z'); c >= byte('M'); c-- {
		drive := string(c) + `:\`
		if _, err := os.Stat(drive); os.IsNotExist(err) {
			return string(c), nil
		}
	}
	return "", fmt.Errorf("no free drive letter between M and Z")
}

func fillVolumeNearFull(root string, keepFree uint64) error {
	f, err := os.OpenFile(filepath.Join(root, "filler.bin"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	buf := make([]byte, 4096)
	for {
		free, err := freeBytes(root)
		if err != nil {
			return err
		}
		if free <= keepFree {
			return nil
		}
		chunk := buf
		if free-keepFree < uint64(len(buf)) {
			chunk = buf[:free-keepFree]
		}
		if _, err := f.Write(chunk); err != nil {
			// Volume reached disk-full cleanly.
			return nil
		}
	}
}

func detachDiskFullVHD(runDir, vhdPath string) error {
	if _, err := os.Stat(vhdPath); err != nil {
		return nil
	}
	detachScript := filepath.Join(runDir, "diskpart-detach.txt")
	body := diskpartDetachScript(vhdPath)
	if err := os.WriteFile(detachScript, []byte(body), 0o600); err != nil {
		return err
	}
	defer func() { _ = os.Remove(detachScript) }()
	out, err := exec.Command("diskpart", "/s", detachScript).CombinedOutput()
	if err != nil {
		return fmt.Errorf("diskpart detach failed (%v): %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// blockProgramOutbound adds per-program Windows Firewall outbound block rules for TCP 80,443
// and UDP 53,443 (leaving loopback 127.0.0.1 and SSH untouched). Returned cleanup deletes all
// rules added by exact name.
func blockProgramOutbound(rulePrefix string, exePaths []string) (func() error, error) {
	var added []string
	rollback := func() error {
		var firstErr error
		for _, name := range added {
			out, err := exec.Command("netsh", "advfirewall", "firewall", "delete", "rule", "name="+name).CombinedOutput()
			if err != nil && firstErr == nil {
				firstErr = fmt.Errorf("delete firewall rule %s: %v (%s)", name, err, strings.TrimSpace(string(out)))
			}
		}
		return firstErr
	}

	for i, exe := range exePaths {
		if exe == "" {
			continue
		}
		specs := []struct {
			suffix string
			proto  string
			ports  string
		}{
			{fmt.Sprintf("tcp-%d", i), "TCP", "80,443"},
			{fmt.Sprintf("udp-%d", i), "UDP", "53,443"},
		}
		for _, sp := range specs {
			name := rulePrefix + "-" + sp.suffix
			out, err := exec.Command(
				"netsh", "advfirewall", "firewall", "add", "rule",
				"name="+name,
				"dir=out",
				"action=block",
				"program="+exe,
				"protocol="+sp.proto,
				"remoteport="+sp.ports,
				"enable=yes",
			).CombinedOutput()
			if err != nil {
				_ = rollback()
				return nil, fmt.Errorf("netsh add rule %s: %v (%s)", name, err, strings.TrimSpace(string(out)))
			}
			added = append(added, name)
		}
	}
	return rollback, nil
}
