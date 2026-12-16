//go:build !windows

package windowsreg

import "errors"

// SupportedExtensions mirrors the Windows implementation.
var SupportedExtensions = []string{".epub", ".pdf", ".txt", ".md", ".fb2", ".rtf", ".html", ".htm", ".mobi", ".azw3", ".cbz", ".cbr", ".cb7", ".cbt"}

// ImageExtensions mirrors the Windows implementation.
var ImageExtensions = []string{".png", ".jpg", ".jpeg", ".webp", ".gif", ".bmp", ".tif", ".tiff", ".jxl"}

// ShellOnlyExtensions mirrors the Windows implementation.
var ShellOnlyExtensions = []string{".fd-sec", ".png", ".jpg", ".jpeg", ".webp", ".gif", ".bmp", ".tif", ".tiff", ".jxl"}

var errUnsupported = errors.New("windows registry registration is supported only on Windows")

func RegisterHandler() (Registration, error) {
	return Registration{}, errUnsupported
}

func RegisterHandlerFor(string) (Registration, error) {
	return Registration{}, errUnsupported
}

func RegisterOpenWith() ([]string, error) {
	return nil, errUnsupported
}

func RegisterOpenWithFor(string) ([]string, error) {
	return nil, errUnsupported
}

func RegisterContextMenu() ([]string, error) {
	return nil, errUnsupported
}

func RegisterContextMenuFor(string) ([]string, error) {
	return nil, errUnsupported
}

func HasShellEntries() bool {
	return false
}

func RemoveShellEntries() ([]string, error) {
	return nil, errUnsupported
}

func Unregister() ([]string, error) {
	return nil, errUnsupported
}

func HandlerStatus() Status {
	return Status{Other: append([]string(nil), SupportedExtensions...)}
}

func IsDefaultHandler() bool {
	return false
}

func OpenDefaultAppsSettings() error {
	return errUnsupported
}

func ApplyShellConfig(ShellConfig, string, string) (ShellStatus, error) {
	return ShellStatus{}, errUnsupported
}

func ReadShellStatus() ShellStatus {
	return ShellStatus{ConvertInWindow: true}
}

// Batch executes fn directly on non-Windows platforms where Explorer shell notifications do not exist.
func Batch(fn func()) {
	fn()
}
