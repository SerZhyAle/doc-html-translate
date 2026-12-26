//go:build !windows

package limits

func availableMemoryOS() (uint64, bool) {
	return 0, false
}

func processMemoryLimitOS() (int64, bool) {
	return 0, false
}
