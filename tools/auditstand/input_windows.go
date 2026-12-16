//go:build windows

package main

import (
	"fmt"
	"unsafe"
)

func injectAuditTab(hwnd uintptr) error {
	return injectAuditKey(hwnd, vkTab, false, false)
}

func injectAuditKey(hwnd uintptr, vk uint16, shift, ctrl bool) error {
	if !allowKeyInject {
		return fmt.Errorf("P3 requires -allow-key-inject on the approved audit desktop")
	}
	foreground, _, _ := procGetForegroundWindow.Call()
	if hwnd == 0 || foreground != hwnd {
		return fmt.Errorf("P3 refuses injection: the audit window is not foreground")
	}
	// INPUT is 40 bytes on amd64 and 28 on 386; the union follows pointer alignment.
	type keyboardInput struct {
		VK, Scan    uint16
		Flags, Time uint32
		Extra       uintptr
	}
	type keyStep struct {
		vk    uint16
		flags uint32
	}
	var seq []keyStep
	if ctrl {
		seq = append(seq, keyStep{vkControl, 0})
	}
	if shift {
		seq = append(seq, keyStep{vkShift, 0})
	}
	seq = append(seq, keyStep{vk, 0}, keyStep{vk, 2})
	if shift {
		seq = append(seq, keyStep{vkShift, 2})
	}
	if ctrl {
		seq = append(seq, keyStep{vkControl, 2})
	}

	size := uintptr(28)
	offset := uintptr(4)
	if unsafe.Sizeof(uintptr(0)) == 8 {
		size = 40
		offset = 8
	}
	mapVK := user32.NewProc("MapVirtualKeyW")
	data := make([]byte, size*uintptr(len(seq)))
	for i, step := range seq {
		base := uintptr(i) * size
		*(*uint32)(unsafe.Pointer(&data[base])) = 1
		scan, _, _ := mapVK.Call(uintptr(step.vk), 0) // MAPVK_VK_TO_VSC
		key := (*keyboardInput)(unsafe.Pointer(&data[base+offset]))
		key.VK = step.vk
		key.Scan = uint16(scan)
		key.Flags = step.flags
	}
	count, _, err := user32.NewProc("SendInput").Call(uintptr(len(seq)), uintptr(unsafe.Pointer(&data[0])), size)
	if int(count) != len(seq) {
		return fmt.Errorf("SendInput delivered %d/%d events: %v", count, len(seq), err)
	}
	return nil
}
