//go:build !windows

package commands

// PackagedQueueSpawn has no packaged form outside Windows.
func PackagedQueueSpawn() func() (SpawnedProcess, error) { return nil }
