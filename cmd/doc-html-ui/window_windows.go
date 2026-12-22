//go:build windows

package main

import (
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32Win               = windows.NewLazySystemDLL("user32.dll")
	procEnumWindows         = user32Win.NewProc("EnumWindows")
	procIsWindow            = user32Win.NewProc("IsWindow")
	procIsWindowVisible     = user32Win.NewProc("IsWindowVisible")
	procGetClassNameW       = user32Win.NewProc("GetClassNameW")
	procGetWindowTextW      = user32Win.NewProc("GetWindowTextW")
	procIsIconic            = user32Win.NewProc("IsIconic")
	procShowWindow          = user32Win.NewProc("ShowWindow")
	procBringWindowToTop    = user32Win.NewProc("BringWindowToTop")
	procSetForegroundWindow = user32Win.NewProc("SetForegroundWindow")
	procPostMessageW        = user32Win.NewProc("PostMessageW")
)

const (
	swRestore       = 9
	wmClose         = 0x0010
	appWindowPrefix = "DOC-HTML-UI"
	appWindowClass  = "Chrome_WidgetWin_1"
	windowClosePoll = 25 * time.Millisecond
)

// raiseLauncherWindow finds the browser --app window titled "DOC-HTML-UI" via EnumWindows, restores it if
// minimized, and brings it to the foreground. Windows refusal to foreground is never a failure (APP-COMMANDS 0.2 N.2).
var raiseLauncherWindow = findAndRaiseLauncherWindow

func findAndRaiseLauncherWindow() (found bool, focused bool) {
	target := launcherWindow()
	if target == 0 {
		return false, false
	}
	if iconic, _, _ := procIsIconic.Call(target); iconic != 0 {
		_, _, _ = procShowWindow.Call(target, swRestore)
	}
	_, _, _ = procBringWindowToTop.Call(target)
	r, _, _ := procSetForegroundWindow.Call(target)
	return true, r != 0
}

func isLauncherWindow(hwnd uintptr) bool {
	vis, _, _ := procIsWindowVisible.Call(hwnd)
	if vis == 0 {
		return false
	}
	var buf [256]uint16
	n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	title := windows.UTF16ToString(buf[:n])
	return title == appWindowPrefix || strings.HasPrefix(title, appWindowPrefix+" - ")
}

var findLauncherWindow = syscall.NewCallback(func(hwnd uintptr, result *uintptr) uintptr {
	if !isLauncherWindow(hwnd) {
		return 1
	}
	*result = hwnd
	return 0
})

func launcherWindow() uintptr {
	var target uintptr
	_, _, _ = procEnumWindows.Call(findLauncherWindow, uintptr(unsafe.Pointer(&target)))
	return target
}

// closeLauncherWindows posts WM_CLOSE to visible Chrome_WidgetWin_1 app windows titled "DOC-HTML-UI"
// (or "DOC-HTML-UI - <profile>", excluding regular browser windows) and polls up to timeout until
// they disappear. It returns the number of posted windows still visible when the timeout elapses.
var closeLauncherWindows = func(timeout time.Duration) int {
	return closeLauncherWindowsWith(timeout, listClosableLauncherWindows, postWindowClose, isWindowStillVisible)
}

func isClosableLauncherTitle(className, title string) bool {
	if className != appWindowClass {
		return false
	}
	if title == appWindowPrefix {
		return true
	}
	if !strings.HasPrefix(title, appWindowPrefix+" - ") {
		return false
	}
	normalized := strings.ReplaceAll(title, "\u200b", "")
	return !strings.HasSuffix(normalized, " - Microsoft Edge") &&
		!strings.HasSuffix(normalized, " - Google Chrome")
}

func closeLauncherWindowsWith(
	timeout time.Duration,
	listFn func() []uintptr,
	postClose func(uintptr) bool,
	stillVisible func(uintptr) bool,
) int {
	targets := listFn()
	if len(targets) == 0 {
		return 0
	}
	waiting := make([]uintptr, 0, len(targets))
	for _, hwnd := range targets {
		if postClose(hwnd) {
			waiting = append(waiting, hwnd)
		}
	}
	if len(waiting) == 0 {
		return 0
	}
	countVisible := func() int {
		n := 0
		for _, hwnd := range waiting {
			if stillVisible(hwnd) {
				n++
			}
		}
		return n
	}
	if timeout <= 0 {
		return countVisible()
	}
	deadline := time.Now().Add(timeout)
	for {
		rem := countVisible()
		if rem == 0 || time.Now().After(deadline) {
			return rem
		}
		time.Sleep(windowClosePoll)
	}
}

var (
	closableMu    sync.Mutex
	closableFound []uintptr
)

var collectClosableLauncherWindows = syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
	if isClosableLauncherWindow(hwnd) {
		closableFound = append(closableFound, hwnd)
	}
	return 1
})

func listClosableLauncherWindows() []uintptr {
	closableMu.Lock()
	defer closableMu.Unlock()
	closableFound = closableFound[:0]
	_, _, _ = procEnumWindows.Call(collectClosableLauncherWindows, 0)
	if len(closableFound) == 0 {
		return nil
	}
	out := make([]uintptr, len(closableFound))
	copy(out, closableFound)
	return out
}

func isClosableLauncherWindow(hwnd uintptr) bool {
	vis, _, _ := procIsWindowVisible.Call(hwnd)
	if vis == 0 {
		return false
	}
	var classBuf [128]uint16
	cn, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&classBuf[0])), uintptr(len(classBuf)))
	if cn == 0 {
		return false
	}
	className := windows.UTF16ToString(classBuf[:cn])
	if className != appWindowClass {
		return false
	}
	var titleBuf [256]uint16
	tn, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&titleBuf[0])), uintptr(len(titleBuf)))
	title := windows.UTF16ToString(titleBuf[:tn])
	return isClosableLauncherTitle(className, title)
}

func postWindowClose(hwnd uintptr) bool {
	r, _, _ := procPostMessageW.Call(hwnd, wmClose, 0, 0)
	return r != 0
}

func isWindowStillVisible(hwnd uintptr) bool {
	if ok, _, _ := procIsWindow.Call(hwnd); ok == 0 {
		return false
	}
	vis, _, _ := procIsWindowVisible.Call(hwnd)
	return vis != 0
}
