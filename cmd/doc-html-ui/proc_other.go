//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

type treePrep struct{}

func (*treePrep) cleanup() {}

// prepareTree puts the child in its own process group, so one signal reaches its children.
func prepareTree(cmd *exec.Cmd) *treePrep {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return &treePrep{}
}

type groupTree struct{ pgid int }

func attachTree(cmd *exec.Cmd, _ *treePrep) (procTree, error) {
	return &groupTree{pgid: cmd.Process.Pid}, nil
}

func (t *groupTree) Interrupt() error { return syscall.Kill(-t.pgid, syscall.SIGINT) }

func (t *groupTree) Kill() error { return syscall.Kill(-t.pgid, syscall.SIGKILL) }

func (t *groupTree) Release() {}
