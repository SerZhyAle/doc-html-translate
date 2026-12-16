//go:build !windows

package main

type diskFullVolume struct {
	OutDir string
	Close  func() error
}

func createDiskFullVolume(string) (*diskFullVolume, error) {
	return nil, errNotWindows
}

func blockProgramOutbound(string, []string) (func() error, error) {
	return nil, errNotWindows
}
