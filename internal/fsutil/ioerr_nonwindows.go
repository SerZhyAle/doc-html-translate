//go:build !windows

package fsutil

import "syscall"

func isNoSpaceErrno(en syscall.Errno) bool {
	return en == syscall.ENOSPC
}

func isDeviceIOErrno(en syscall.Errno) bool {
	switch en {
	case syscall.EIO, syscall.ENXIO, syscall.ENODEV:
		return true
	default:
		return false
	}
}

func isWriteErrno(en syscall.Errno) bool {
	switch en {
	case syscall.ENOSPC, syscall.EROFS, syscall.EACCES, syscall.EPERM:
		return true
	default:
		return isDeviceIOErrno(en)
	}
}
