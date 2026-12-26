//go:build !windows

package filedoengine

import "context"

// ResetCache is a no-op outside Windows.
func ResetCache() {}

// SetExecutableForTest is a no-op outside Windows.
func SetExecutableForTest(func() (string, error)) func() { return func() {} }

// SetSharedLookupForTest is a no-op outside Windows.
func SetSharedLookupForTest(string) func() { return func() {} }

// Close is a no-op outside Windows.
func Close() error { return nil }

// CanRecycle reports false outside Windows (FileDO is Windows-only).
func CanRecycle(context.Context) bool { return false }

// Recycle always returns a FallbackErr outside Windows so callers use their
// in-process deletion fallback.
func Recycle(context.Context, string) error {
	return &FallbackErr{
		Kind:    "MissingExecutable",
		Summary: "verb=delete fallback=MissingExecutable",
	}
}

// DeleteFiles always returns a FallbackErr outside Windows.
func DeleteFiles(context.Context, []string) error {
	return &FallbackErr{
		Kind:    "MissingExecutable",
		Summary: "verb=delete fallback=MissingExecutable",
	}
}

// ListFiles always returns a FallbackErr outside Windows.
func ListFiles(context.Context, string) ([]FileEntry, []string, error) {
	return nil, nil, &FallbackErr{
		Kind:    "MissingExecutable",
		Summary: "verb=list fallback=MissingExecutable",
	}
}

// DirSizes always returns a FallbackErr outside Windows.
func DirSizes(context.Context, string) (DirSize, error) {
	return DirSize{}, &FallbackErr{
		Kind:    "MissingExecutable",
		Summary: "verb=sizes fallback=MissingExecutable",
	}
}

// VerifySHA256 always returns a FallbackErr outside Windows.
func VerifySHA256(context.Context, string, string) error {
	return &FallbackErr{
		Kind:    "MissingExecutable",
		Summary: "verb=hash fallback=MissingExecutable",
	}
}

// CopyFile always returns a FallbackErr outside Windows.
func CopyFile(context.Context, string, string) error {
	return &FallbackErr{
		Kind:    "MissingExecutable",
		Summary: "verb=copy fallback=MissingExecutable",
	}
}
