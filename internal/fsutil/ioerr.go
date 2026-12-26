package fsutil

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"syscall"
)

// IOKind distinguishes fatal output-write failures from fatal source-read device failures.
type IOKind string

const (
	IOKindWrite IOKind = "write"
	IOKindRead  IOKind = "read"
)

// IOError marks a fatal filesystem or device I/O error that must abort extraction
// with exit code 2 instead of skipping pages as unreadable warnings.
type IOError struct {
	Kind   IOKind
	Target string // cleaned target or source disk/volume/folder label
	Path   string // file or directory path involved
	Err    error
}

func (e *IOError) Error() string {
	target := e.Target
	if target == "" {
		target = FormatLocation(e.Path)
	}
	if target == "" {
		if e.Kind == IOKindRead {
			target = "source"
		} else {
			target = "output"
		}
	}
	if e.Kind == IOKindRead {
		return fmt.Sprintf("read error on %s: %v", target, e.Err)
	}
	return fmt.Sprintf("write error on %s: %v", target, e.Err)
}

func (e *IOError) Unwrap() error { return e.Err }

// NewWriteIOError wraps an output-write failure with a cleaned target label.
func NewWriteIOError(path string, err error) *IOError {
	return &IOError{
		Kind:   IOKindWrite,
		Target: FormatLocation(path),
		Path:   path,
		Err:    err,
	}
}

// NewReadIOError wraps a source-read device/volume failure with a cleaned source label.
func NewReadIOError(path string, err error) *IOError {
	return &IOError{
		Kind:   IOKindRead,
		Target: FormatLocation(path),
		Path:   path,
		Err:    err,
	}
}

// IsNoSpace reports whether err is the system saying the disk is full.
func IsNoSpace(err error) bool {
	var en syscall.Errno
	if !errors.As(err, &en) {
		return false
	}
	return isNoSpaceErrno(en)
}

// IsReadIOError reports whether err is an OS device or volume I/O error on a source read
// (such as a detached drive), distinct from archive-format corruption errors.
func IsReadIOError(err error) bool {
	var en syscall.Errno
	if !errors.As(err, &en) {
		return false
	}
	return isDeviceIOErrno(en)
}

// IsWriteIOError reports whether err is a fatal output-write error: disk full,
// read-only/permission failure, or device/volume I/O failure.
func IsWriteIOError(err error) bool {
	if err == nil {
		return false
	}
	if IsNoSpace(err) || IsReadIOError(err) || errors.Is(err, fs.ErrPermission) {
		return true
	}
	var en syscall.Errno
	if errors.As(err, &en) {
		return isWriteErrno(en)
	}
	return false
}

// FormatLocation cleans a disk, volume, or folder path for error messages without
// touching the filesystem (safe when a volume has been detached).
func FormatLocation(path string) string {
	p := strings.TrimSpace(path)
	if p == "" {
		return ""
	}
	if len(p) == 2 && p[1] == ':' && isDriveLetter(p[0]) {
		return p + string(filepath.Separator)
	}
	clean := filepath.Clean(p)
	if vol := filepath.VolumeName(clean); vol != "" {
		root := volumeRoot(vol)
		if strings.EqualFold(clean, vol) || strings.EqualFold(clean, root) {
			return root
		}
		return clean
	}
	return clean
}

// FormatVolume returns the cleaned volume root (e.g. "E:\" or "\\server\share") for
// paths with a volume prefix, or the cleaned path otherwise, without touching the disk.
func FormatVolume(path string) string {
	p := strings.TrimSpace(path)
	if p == "" {
		return ""
	}
	if len(p) == 2 && p[1] == ':' && isDriveLetter(p[0]) {
		return p + string(filepath.Separator)
	}
	clean := filepath.Clean(p)
	if vol := filepath.VolumeName(clean); vol != "" {
		return volumeRoot(vol)
	}
	return clean
}

// FormatDiskAndPath returns "E:\ (E:\folder)" when the volume root differs from the
// full location, or the single cleaned path otherwise.
func FormatDiskAndPath(path string) string {
	loc := FormatLocation(path)
	if loc == "" {
		return ""
	}
	vol := FormatVolume(loc)
	if vol != "" && !strings.EqualFold(vol, loc) {
		return fmt.Sprintf("%s (%s)", vol, loc)
	}
	return loc
}

func volumeRoot(vol string) string {
	if len(vol) == 2 && vol[1] == ':' && isDriveLetter(vol[0]) {
		return vol + string(filepath.Separator)
	}
	return vol
}

func isDriveLetter(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}
