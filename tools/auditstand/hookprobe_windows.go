//go:build windows

// hookprobe_windows.go implements P6's low-level keyboard-hook negative control (strategic
// section 6): a locked OS thread with a Win32 message loop running WH_KEYBOARD_LL (and a
// thread-local WH_CBT counter) that injects synthetic tagged VK_F24 events via SendInput and
// measures insertion-to-hook latency. Only its own tagged VK_F24 events are swallowed so no key
// leaks to any window.

package main

import (
	"context"
	"fmt"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	whCBT        = 5
	whKeyboardLL = 13
	wmKeyDown    = 0x0100
	wmKeyUp      = 0x0101
	vkF24        = 0x87
	// auditHookExtraTag identifies VK_F24 events injected by P6.keyboard-hook ("DHT1").
	auditHookExtraTag uintptr = 0x44485431
)

var (
	procSetWindowsHookExW   = user32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx = user32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx      = user32.NewProc("CallNextHookEx")
	procSendInput           = user32.NewProc("SendInput")
	procGetCurrentThreadID  = kernel32.NewProc("GetCurrentThreadId")
)

type kbdLLHookStruct struct {
	VkCode      uint32
	ScanCode    uint32
	Flags       uint32
	Time        uint32
	DwExtraInfo uintptr
}

type hookStats struct {
	Delivered int `json:"delivered"`
	CBTEvents int `json:"cbt_events"`
}

type hookSessionState struct {
	active    bool
	delivered bool
	stats     hookStats
}

var (
	hookOnce      sync.Once
	hookLLCb      uintptr
	hookCBTCb     uintptr
	hookMu        sync.Mutex
	hookState     hookSessionState
	lastHookStats hookStats
)

func isTaggedAuditHookKey(vk uint32, extra uintptr) bool {
	return vk == vkF24 && extra == auditHookExtraTag
}

func initHookCallbacks() {
	hookOnce.Do(func() {
		hookLLCb = windows.NewCallback(func(nCode int32, wParam, lParam uintptr) uintptr {
			if nCode >= 0 && (wParam == wmKeyDown || wParam == wmKeyUp) && lParam != 0 {
				kbd := (*kbdLLHookStruct)(*(*unsafe.Pointer)(unsafe.Pointer(&lParam)))
				if isTaggedAuditHookKey(kbd.VkCode, kbd.DwExtraInfo) {
					hookMu.Lock()
					if hookState.active && wParam == wmKeyDown {
						hookState.delivered = true
						hookState.stats.Delivered++
					}
					hookMu.Unlock()
					return 1
				}
			}
			r, _, _ := procCallNextHookEx.Call(0, uintptr(nCode), wParam, lParam)
			return r
		})
		hookCBTCb = windows.NewCallback(func(nCode int32, wParam, lParam uintptr) uintptr {
			if nCode >= 0 {
				hookMu.Lock()
				if hookState.active {
					hookState.stats.CBTEvents++
				}
				hookMu.Unlock()
			}
			r, _, _ := procCallNextHookEx.Call(0, uintptr(nCode), wParam, lParam)
			return r
		})
	})
}

func keyboardHookAvailable() (bool, string) {
	if !allowKeyInject {
		return false, "P6.keyboard-hook requires -allow-key-inject on a stand-owned desktop"
	}
	return true, ""
}

func takeHookStats() hookStats {
	hookMu.Lock()
	defer hookMu.Unlock()
	out := lastHookStats
	lastHookStats = hookStats{}
	return out
}

func injectTaggedHookKey() error {
	type keyboardInput struct {
		VK, Scan    uint16
		Flags, Time uint32
		Extra       uintptr
	}
	size := uintptr(28)
	offset := uintptr(4)
	if unsafe.Sizeof(uintptr(0)) == 8 {
		size = 40
		offset = 8
	}
	data := make([]byte, size*2)
	for i := uintptr(0); i < 2; i++ {
		*(*uint32)(unsafe.Pointer(&data[i*size])) = 1 // INPUT_KEYBOARD
		key := (*keyboardInput)(unsafe.Pointer(&data[i*size+offset]))
		key.VK = vkF24
		key.Extra = auditHookExtraTag
		if i == 1 {
			key.Flags = 2 // KEYEVENTF_KEYUP
		}
	}
	count, _, err := procSendInput.Call(2, uintptr(unsafe.Pointer(&data[0])), size)
	if count != 2 {
		return fmt.Errorf("keyboard hook SendInput delivered %d/2 events: %v", count, err)
	}
	return nil
}

// runKeyboardHookProbe installs WH_KEYBOARD_LL and a thread-local WH_CBT listener on a locked
// OS thread, pumps Win32 messages while injecting tagged VK_F24 probes, and records insertion
// latency in milliseconds.
func runKeyboardHookProbe(ctx context.Context, d time.Duration, sink func(ms float64)) error {
	if !allowKeyInject {
		return fmt.Errorf("P6.keyboard-hook requires -allow-key-inject on a stand-owned desktop")
	}
	initHookCallbacks()

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	proc := windows.NewCallback(func(hwnd, msg, wParam, lParam uintptr) uintptr {
		r, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
		return r
	})
	_, cleanupWin, err := newHiddenWindow(fmt.Sprintf("auditstandHookProbe_%d", time.Now().UnixNano()), proc)
	if err != nil {
		return fmt.Errorf("keyboard hook probe: %w", err)
	}
	defer cleanupWin()

	hookMu.Lock()
	hookState = hookSessionState{active: true}
	hookMu.Unlock()
	defer func() {
		hookMu.Lock()
		lastHookStats = hookState.stats
		hookState = hookSessionState{}
		hookMu.Unlock()
	}()

	tid, _, _ := procGetCurrentThreadID.Call()
	hCBT, _, cbtErr := procSetWindowsHookExW.Call(whCBT, hookCBTCb, 0, tid)
	if hCBT == 0 {
		return fmt.Errorf("keyboard hook probe: SetWindowsHookEx(WH_CBT): %v", cbtErr)
	}
	defer func() { _, _, _ = procUnhookWindowsHookEx.Call(hCBT) }()

	hLL, _, llErr := procSetWindowsHookExW.Call(whKeyboardLL, hookLLCb, 0, 0)
	if hLL == 0 {
		return fmt.Errorf("keyboard hook probe: SetWindowsHookEx(WH_KEYBOARD_LL): %v", llErr)
	}
	defer func() { _, _, _ = procUnhookWindowsHookEx.Call(hLL) }()

	type msg struct {
		hwnd, message, wParam, lParam uintptr
		time                          uint32
		pt                            struct{ x, y int32 }
	}
	var m msg
	pump := func() {
		for {
			if r, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1 /*PM_REMOVE*/); r == 0 {
				return
			}
			_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
	}

	deadline := time.Now().Add(d)
	for d == 0 || time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return nil
		default:
		}
		hookMu.Lock()
		hookState.delivered = false
		hookMu.Unlock()

		start := time.Now()
		if err := injectTaggedHookKey(); err != nil {
			return err
		}
		for {
			pump()
			hookMu.Lock()
			got := hookState.delivered
			hookMu.Unlock()
			if got {
				break
			}
			if time.Since(start) > 2*time.Second {
				return fmt.Errorf("keyboard hook probe: tagged VK_F24 not observed within 2 s (hook interference)")
			}
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(500 * time.Microsecond):
			}
		}
		sink(float64(time.Since(start).Nanoseconds()) / 1e6)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(25 * time.Millisecond):
		}
	}
	return nil
}
