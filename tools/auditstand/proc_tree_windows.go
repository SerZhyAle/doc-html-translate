//go:build windows

package main

import (
	"os/exec"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// procInfo describes one process entry from Toolhelp32 snapshot.
type procInfo struct {
	PID       int
	ParentPID int
	Name      string
}

const stillActiveExitCode = 259

// descendantProcs returns every live descendant process of rootPID via BFS over Toolhelp32.
// rootPID itself is excluded.
func descendantProcs(rootPID int) []procInfo {
	if rootPID <= 0 {
		return nil
	}
	snap, err := windows.CreateToolhelp32Snapshot(th32csSnapProcess, 0)
	if err != nil {
		return nil
	}
	defer func() { _ = windows.CloseHandle(snap) }()

	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	if err := windows.Process32First(snap, &pe); err != nil {
		return nil
	}
	byParent := map[int][]procInfo{}
	for {
		info := procInfo{
			PID:       int(pe.ProcessID),
			ParentPID: int(pe.ParentProcessID),
			Name:      windows.UTF16ToString(pe.ExeFile[:]),
		}
		if info.PID > 0 && info.PID != info.ParentPID {
			byParent[info.ParentPID] = append(byParent[info.ParentPID], info)
		}
		if err := windows.Process32Next(snap, &pe); err != nil {
			break
		}
	}

	var out []procInfo
	seen := map[int]bool{rootPID: true}
	queue := []int{rootPID}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, child := range byParent[cur] {
			if seen[child.PID] {
				continue
			}
			seen[child.PID] = true
			out = append(out, child)
			queue = append(queue, child.PID)
		}
	}
	return out
}

// isPIDAlive reports whether pid is still running (STILL_ACTIVE).
func isPIDAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := windows.OpenProcess(processQueryLimited, false, uint32(pid))
	if err != nil {
		return false
	}
	defer func() { _ = windows.CloseHandle(h) }()
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == stillActiveExitCode
}

// waitTreeExit polls every 20 ms until rootPID (when > 0) and every tracked + newly discovered
// descendant PID have exited, or timeout elapses. It returns the elapsed time and any survivors.
func waitTreeExit(rootPID int, tracked []procInfo, timeout time.Duration) (time.Duration, []procInfo) {
	start := time.Now()
	known := map[int]procInfo{}
	for _, p := range tracked {
		if p.PID > 0 {
			known[p.PID] = p
		}
	}
	for {
		if rootPID > 0 {
			for _, d := range descendantProcs(rootPID) {
				known[d.PID] = d
			}
		}
		var alive []procInfo
		if rootPID > 0 && isPIDAlive(rootPID) {
			alive = append(alive, procInfo{PID: rootPID, Name: "root"})
		}
		for _, p := range known {
			if isPIDAlive(p.PID) {
				alive = append(alive, p)
			}
		}
		if len(alive) == 0 {
			return time.Since(start), nil
		}
		if time.Since(start) >= timeout {
			return time.Since(start), alive
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// prepareInterruptibleCmd puts the child in its own console process group so
// GenerateConsoleCtrlEvent can target it without killing the stand itself.
func prepareInterruptibleCmd(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NEW_PROCESS_GROUP
}

// sendInterrupt delivers CTRL_BREAK_EVENT to the child's process group (mapped by Go's
// os/signal to os.Interrupt, unlike CTRL_C_EVENT which Windows ignores on non-zero groups).
func sendInterrupt(pid int) error {
	return windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(pid))
}
