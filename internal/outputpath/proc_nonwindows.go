//go:build !windows

package outputpath

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

func processAlive(pid int) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	err = p.Signal(syscall.Signal(0))
	return err == nil || errors.Is(err, syscall.EPERM)
}

func processStartTime(pid int) (uint64, bool) {
	if runtime.GOOS != "linux" {
		return 0, false
	}
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, false
	}
	// Field 2 (comm) is wrapped in parentheses and may contain spaces or ')'.
	i := strings.LastIndexByte(string(data), ')')
	if i < 0 || i+2 >= len(data) {
		return 0, false
	}
	fields := strings.Fields(string(data[i+2:]))
	// After comm (field 2), state is index 0 (field 3), so starttime (field 22) is index 19.
	if len(fields) <= 19 {
		return 0, false
	}
	v, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func processImageName(pid int) (string, bool) {
	if runtime.GOOS != "linux" {
		return "", false
	}
	exe, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
	if err != nil {
		return "", false
	}
	return strings.TrimSuffix(filepath.Base(exe), " (deleted)"), true
}

func lockOwnerAlive(pid int, recordedStart uint64, hasStart bool) bool {
	if !processAlive(pid) {
		return false
	}
	if hasStart {
		if actual, ok := processStartTime(pid); ok && actual != recordedStart {
			return false
		}
		return true
	}
	if name, ok := processImageName(pid); ok && !isExpectedLockImage(name) {
		return false
	}
	return true
}

// hideFile is a no-op: the dot prefix already hides the file here.
func hideFile(string) {}

type fileID struct {
	dev uint64
	ino uint64
}

func readFileID(path string) (fileID, bool) {
	fi, err := os.Lstat(path)
	if err != nil {
		return fileID{}, false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fileID{}, false
	}
	return fileID{dev: uint64(st.Dev), ino: uint64(st.Ino)}, true
}
