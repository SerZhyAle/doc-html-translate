//go:build windows

package fsutil

import "syscall"

// Windows system error codes for disk-full, write-protected, and device/volume I/O failures.
const (
	winErrAccessDenied   syscall.Errno = 5
	winErrWriteProtect   syscall.Errno = 19
	winErrBadUnit        syscall.Errno = 20
	winErrNotReady       syscall.Errno = 21
	winErrSectorNotFound syscall.Errno = 27
	winErrWriteFault     syscall.Errno = 29
	winErrReadFault      syscall.Errno = 30
	winErrGenFailure     syscall.Errno = 31
	winErrHandleDiskFull syscall.Errno = 39
	winErrDevNotExist    syscall.Errno = 55
	winErrDiskFull       syscall.Errno = 112
	winErrNoSuchDevice   syscall.Errno = 433
	winErrFileInvalid    syscall.Errno = 1006
	winErrIODevice       syscall.Errno = 1117
)

func isNoSpaceErrno(en syscall.Errno) bool {
	return en == winErrHandleDiskFull || en == winErrDiskFull
}

func isDeviceIOErrno(en syscall.Errno) bool {
	switch en {
	case winErrBadUnit,
		winErrNotReady,
		winErrSectorNotFound,
		winErrReadFault,
		winErrGenFailure,
		winErrDevNotExist,
		winErrNoSuchDevice,
		winErrFileInvalid,
		winErrIODevice:
		return true
	default:
		return false
	}
}

func isWriteErrno(en syscall.Errno) bool {
	switch en {
	case winErrAccessDenied,
		winErrWriteProtect,
		winErrWriteFault,
		winErrHandleDiskFull,
		winErrDiskFull:
		return true
	default:
		return isDeviceIOErrno(en)
	}
}
