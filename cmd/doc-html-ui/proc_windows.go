//go:build windows

package main

import (
	"crypto/rand"
	"fmt"
	"os/exec"
	"unsafe"

	"golang.org/x/sys/windows"

	"doc-html-translate/internal/dialog"
)

// treePrep holds per-run OS handles prepared before Start and handed off to attachTree.
type treePrep struct{ cancelEv windows.Handle }

func (p *treePrep) cleanup() {
	if p != nil && p.cancelEv != 0 {
		_ = windows.CloseHandle(p.cancelEv)
		p.cancelEv = 0
	}
}

// prepareTree sets up a child before Start so its whole process tree can be stopped later,
// and creates a per-run manual-reset event so Cancel can ask the converter to unwind cleanly
// before falling back to TerminateJobObject.
func prepareTree(cmd *exec.Cmd) *treePrep {
	hideWindow(cmd)
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return &treePrep{}
	}
	name := fmt.Sprintf("Local\\docht-cancel-%x", b)
	namePtr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return &treePrep{}
	}
	ev, err := windows.CreateEvent(nil, 1, 0, namePtr)
	if err != nil {
		return &treePrep{}
	}
	cmd.Env = append(cmd.Env, dialog.CancelEventEnv+"="+name)
	return &treePrep{cancelEv: ev}
}

// jobTree holds the converter in a job object. Kill-on-close is what stops the child when
// the GUI dies without a word (Task Manager, a crash): the kernel closes the job handle and
// takes every process in the job down with it. Grandchildren (tesseract, calibre, 7z) join the
// job by inheritance, so one TerminateJobObject stops them all. Processes the converter
// started in its first instant, before AssignProcessToJobObject, escape; the converter
// spawns nothing that early.
type jobTree struct {
	job      windows.Handle
	cancelEv windows.Handle
}

func attachTree(cmd *exec.Cmd, prep *treePrep) (procTree, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	if err := setJobLimits(job, windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE); err != nil {
		_ = windows.CloseHandle(job)
		return nil, err
	}
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		_ = windows.CloseHandle(job)
		return nil, err
	}
	defer func() { _ = windows.CloseHandle(h) }()
	if err := windows.AssignProcessToJobObject(job, h); err != nil {
		_ = windows.CloseHandle(job)
		return nil, err
	}
	var ev windows.Handle
	if prep != nil {
		ev = prep.cancelEv
		prep.cancelEv = 0
	}
	return &jobTree{job: job, cancelEv: ev}, nil
}

func (t *jobTree) Interrupt() error {
	if t.cancelEv == 0 {
		return nil
	}
	return windows.SetEvent(t.cancelEv)
}

func (t *jobTree) Kill() error { return windows.TerminateJobObject(t.job, 1) }

// Release lets go of the job after a run ended on its own. The converter may have opened
// the result in a browser that is now a member of the job; kill-on-close is lifted first so
// closing the handle leaves that browser running.
func (t *jobTree) Release() {
	_ = setJobLimits(t.job, 0)
	_ = windows.CloseHandle(t.job)
	if t.cancelEv != 0 {
		_ = windows.CloseHandle(t.cancelEv)
		t.cancelEv = 0
	}
}

func setJobLimits(job windows.Handle, flags uint32) error {
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = flags
	_, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	return err
}
