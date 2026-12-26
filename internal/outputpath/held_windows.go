//go:build windows

package outputpath

import (
	"errors"
	"syscall"
)

const (
	accessDelete          = 0x00010000
	errorSharingViolation = syscall.Errno(32)
)

// heldOpen reports whether another handle on path forbids deleting it: asking for delete
// access then fails with a sharing violation. Every other failure is left to the removal.
func heldOpen(path string) bool {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	h, err := syscall.CreateFile(p, accessDelete,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		nil, syscall.OPEN_EXISTING,
		syscall.FILE_FLAG_OPEN_REPARSE_POINT|syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return errors.Is(err, errorSharingViolation)
	}
	_ = syscall.CloseHandle(h)
	return false
}
