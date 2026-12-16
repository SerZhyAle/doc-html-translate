//go:build windows

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	ntdllDLL                     = windows.NewLazySystemDLL("ntdll.dll")
	procNtQuerySystemInformation = ntdllDLL.NewProc("NtQuerySystemInformation")
	procGetProcessIoCounters     = kernel32.NewProc("GetProcessIoCounters")
)

const (
	systemProcessInformationClass = 5
	statusInfoLengthMismatch      = 0xC0000004
)

type wakeupSnapshot struct {
	ContextSwitches uint64    `json:"context_switches"`
	CPUTicks        uint64    `json:"cpu_ticks"`
	IOOps           uint64    `json:"io_ops"`
	Threads         int       `json:"threads"`
	At              time.Time `json:"at"`
}

type wakeupRate struct {
	SwitchesPerSec float64 `json:"switches_per_sec"`
	CPUMsPerSec    float64 `json:"cpu_ms_per_sec"`
	IOOpsPerSec    float64 `json:"io_ops_per_sec"`
	DurationSec    float64 `json:"duration_sec"`
}

type ntUnicodeString struct {
	Length        uint16
	MaximumLength uint16
	Buffer        uintptr
}

// systemProcessInformation matches Windows SYSTEM_PROCESS_INFORMATION on both 386 and amd64.
type systemProcessInformation struct {
	NextEntryOffset              uint32
	NumberOfThreads              uint32
	WorkingSetPrivateSize        int64
	HardFaultCount               uint32
	NumberOfThreadsHighWatermark uint32
	CycleTime                    uint64
	CreateTime                   int64
	UserTime                     int64
	KernelTime                   int64
	ImageName                    ntUnicodeString
	BasePriority                 int32
	UniqueProcessID              uintptr
	InheritedFromUniqueProcessID uintptr
	HandleCount                  uint32
	SessionID                    uint32
	UniqueProcessKey             uintptr
	PeakVirtualSize              uintptr
	VirtualSize                  uintptr
	PageFaultCount               uint32
	PeakWorkingSetSize           uintptr
	WorkingSetSize               uintptr
	QuotaPeakPagedPoolUsage      uintptr
	QuotaPagedPoolUsage          uintptr
	QuotaPeakNonPagedPoolUsage   uintptr
	QuotaNonPagedPoolUsage       uintptr
	PagefileUsage                uintptr
	PeakPagefileUsage            uintptr
	PrivatePageCount             uintptr
	ReadOperationCount           int64
	WriteOperationCount          int64
	OtherOperationCount          int64
	ReadTransferCount            int64
	WriteTransferCount           int64
	OtherTransferCount           int64
}

type ntClientID struct {
	UniqueProcess uintptr
	UniqueThread  uintptr
}

// systemThreadInformation matches Windows SYSTEM_THREAD_INFORMATION on both 386 and amd64.
type systemThreadInformation struct {
	KernelTime      int64
	UserTime        int64
	CreateTime      int64
	WaitTime        uint32
	StartAddress    uintptr
	ClientID        ntClientID
	Priority        int32
	BasePriority    int32
	ContextSwitches uint32
	ThreadState     uint32
	WaitReason      uint32
}

type ioCounters struct {
	ReadOperationCount  uint64
	WriteOperationCount uint64
	OtherOperationCount uint64
	ReadTransferCount   uint64
	WriteTransferCount  uint64
	OtherTransferCount  uint64
}

// sampleProcessWakeups reads cumulative kernel thread context switches, CPU ticks, and I/O ops for pid.
func sampleProcessWakeups(pid int) (wakeupSnapshot, bool) {
	if pid <= 0 {
		return wakeupSnapshot{}, false
	}
	bufSize := uint32(512 << 10)
	var buf []byte
	for attempt := 0; attempt < 6; attempt++ {
		buf = make([]byte, bufSize)
		var retLen uint32
		st, _, _ := procNtQuerySystemInformation.Call(
			systemProcessInformationClass,
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(bufSize),
			uintptr(unsafe.Pointer(&retLen)),
		)
		if st == 0 {
			break
		}
		if uint32(st) == statusInfoLengthMismatch {
			if retLen > bufSize {
				bufSize = retLen + 64<<10
			} else {
				bufSize *= 2
			}
			continue
		}
		return wakeupSnapshot{}, false
	}

	spiSize := unsafe.Sizeof(systemProcessInformation{})
	stiSize := unsafe.Sizeof(systemThreadInformation{})
	offset := uintptr(0)
	for offset+spiSize <= uintptr(len(buf)) {
		spi := (*systemProcessInformation)(unsafe.Pointer(&buf[offset]))
		if spi.UniqueProcessID == uintptr(pid) {
			var switches uint64
			threadsBase := offset + spiSize
			for i := uint32(0); i < spi.NumberOfThreads; i++ {
				tOff := threadsBase + uintptr(i)*stiSize
				if tOff+stiSize > uintptr(len(buf)) {
					break
				}
				sti := (*systemThreadInformation)(unsafe.Pointer(&buf[tOff]))
				switches += uint64(sti.ContextSwitches)
			}
			snap := wakeupSnapshot{
				ContextSwitches: switches,
				CPUTicks:        uint64(spi.KernelTime + spi.UserTime),
				IOOps:           uint64(spi.ReadOperationCount + spi.WriteOperationCount + spi.OtherOperationCount),
				Threads:         int(spi.NumberOfThreads),
				At:              time.Now(),
			}
			if h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid)); err == nil {
				var ioc ioCounters
				if r, _, _ := procGetProcessIoCounters.Call(uintptr(h), uintptr(unsafe.Pointer(&ioc))); r != 0 {
					snap.IOOps = ioc.ReadOperationCount + ioc.WriteOperationCount + ioc.OtherOperationCount
				}
				_ = windows.CloseHandle(h)
			}
			return snap, true
		}
		if spi.NextEntryOffset == 0 {
			break
		}
		offset += uintptr(spi.NextEntryOffset)
	}
	return wakeupSnapshot{}, false
}

func computeWakeupRate(start, end wakeupSnapshot) wakeupRate {
	dt := end.At.Sub(start.At).Seconds()
	if dt <= 0 {
		return wakeupRate{}
	}
	var dSw, dCPU, dIO uint64
	if end.ContextSwitches >= start.ContextSwitches {
		dSw = end.ContextSwitches - start.ContextSwitches
	}
	if end.CPUTicks >= start.CPUTicks {
		dCPU = end.CPUTicks - start.CPUTicks
	}
	if end.IOOps >= start.IOOps {
		dIO = end.IOOps - start.IOOps
	}
	return wakeupRate{
		SwitchesPerSec: float64(dSw) / dt,
		CPUMsPerSec:    (float64(dCPU) / 1e4) / dt,
		IOOpsPerSec:    float64(dIO) / dt,
		DurationSec:    dt,
	}
}

// measureControlIdleWakeups measures the baseline thread context-switch rate of a quiescent Go
// child process (-idle-control-child) over d so S17 can compare app idle wakeups against 2x control.
var measureControlWakeupsFn = defaultMeasureControlIdleWakeups

func defaultMeasureControlIdleWakeups(ctx context.Context, d time.Duration) (wakeupRate, error) {
	exe, err := os.Executable()
	if err != nil {
		return wakeupRate{}, err
	}
	cmd := exec.CommandContext(ctx, exe, "-idle-control-child")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return wakeupRate{}, err
	}
	if err := cmd.Start(); err != nil {
		return wakeupRate{}, err
	}
	defer func() {
		_ = stdin.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}()
	// Brief warmup for Go runtime startup before taking baseline snapshot.
	select {
	case <-ctx.Done():
		return wakeupRate{}, ctx.Err()
	case <-time.After(200 * time.Millisecond):
	}
	start, ok := sampleProcessWakeups(cmd.Process.Pid)
	if !ok {
		return wakeupRate{}, fmt.Errorf("control idle child wakeup snapshot unavailable")
	}
	select {
	case <-ctx.Done():
		return wakeupRate{}, ctx.Err()
	case <-time.After(d):
	}
	end, ok := sampleProcessWakeups(cmd.Process.Pid)
	if !ok {
		return wakeupRate{}, fmt.Errorf("control idle child wakeup end snapshot unavailable")
	}
	return computeWakeupRate(start, end), nil
}
