//go:build !windows

package outputpath

// heldOpen is always false here: an open file can still be unlinked.
func heldOpen(string) bool { return false }
