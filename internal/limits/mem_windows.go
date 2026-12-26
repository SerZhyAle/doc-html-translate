//go:build windows

package limits

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32                    = windows.NewLazySystemDLL("kernel32.dll")
	procGlobalMemoryStatusEx    = kernel32.NewProc("GlobalMemoryStatusEx")
	procK32GetProcessMemoryInfo = kernel32.NewProc("K32GetProcessMemoryInfo")
)

type memoryStatusEx struct {
	length               uint32
	memoryLoad           uint32
	totalPhys            uint64
	availPhys            uint64
	totalPageFile        uint64
	availPageFile        uint64
	totalVirtual         uint64
	availVirtual         uint64
	availExtendedVirtual uint64
}

type processMemoryCounters struct {
	cb                         uint32
	pageFaultCount             uint32
	peakWorkingSetSize         uintptr
	workingSetSize             uintptr
	quotaPeakPagedPoolUsage    uintptr
	quotaPagedPoolUsage        uintptr
	quotaPeakNonPagedPoolUsage uintptr
	quotaNonPagedPoolUsage     uintptr
	pagefileUsage              uintptr
	peakPagefileUsage          uintptr
}

// availableMemoryOS returns a conservative estimate of the remaining commit memory available
// to this process on Windows: the smallest of system available commit (AvailPageFile),
// virtual address space (AvailVirtual, critical on 32-bit x86 builds), and any active Job
// Object job/process memory limit minus current process commit.
func availableMemoryOS() (uint64, bool) {
	var avail uint64
	var ok bool

	var ms memoryStatusEx
	ms.length = uint32(unsafe.Sizeof(ms))
	if r1, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&ms))); r1 != 0 {
		if ms.availPageFile > 0 {
			avail = ms.availPageFile
			ok = true
		}
		if ms.availVirtual > 0 && (!ok || ms.availVirtual < avail) {
			avail = ms.availVirtual
			ok = true
		}
	}

	if limit, hasLimit := processMemoryLimitOS(); hasLimit && limit > 0 {
		var rem uint64
		if used, hasUsed := processCommitBytes(); hasUsed {
			if uint64(limit) > used {
				rem = uint64(limit) - used
			}
		} else {
			rem = uint64(limit)
		}
		if !ok || rem < avail {
			avail = rem
			ok = true
		}
	}

	return avail, ok
}

// processMemoryLimitOS returns the tightest active Windows Job Object commit limit
// (JOB_OBJECT_LIMIT_JOB_MEMORY or JOB_OBJECT_LIMIT_PROCESS_MEMORY) for the current process.
func processMemoryLimitOS() (int64, bool) {
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	err := windows.QueryInformationJobObject(
		0,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
		nil,
	)
	if err != nil {
		return 0, false
	}

	var limit uint64
	flags := info.BasicLimitInformation.LimitFlags
	if flags&windows.JOB_OBJECT_LIMIT_JOB_MEMORY != 0 && info.JobMemoryLimit > 0 {
		limit = uint64(info.JobMemoryLimit)
	}
	if flags&windows.JOB_OBJECT_LIMIT_PROCESS_MEMORY != 0 && info.ProcessMemoryLimit > 0 {
		pLimit := uint64(info.ProcessMemoryLimit)
		if limit == 0 || pLimit < limit {
			limit = pLimit
		}
	}
	if limit == 0 {
		return 0, false
	}
	return int64(limit), true
}

func processCommitBytes() (uint64, bool) {
	var pmc processMemoryCounters
	pmc.cb = uint32(unsafe.Sizeof(pmc))
	r1, _, _ := procK32GetProcessMemoryInfo.Call(
		uintptr(windows.CurrentProcess()),
		uintptr(unsafe.Pointer(&pmc)),
		uintptr(unsafe.Sizeof(pmc)),
	)
	if r1 == 0 {
		return 0, false
	}
	return uint64(pmc.pagefileUsage), true
}
