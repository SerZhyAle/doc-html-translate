//go:build windows

package main

import (
	"os"
	"time"

	"golang.org/x/sys/windows"

	"doc-html-translate/internal/dialog"
)

func processGone(pid int) bool {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return true
	}
	defer func() { _ = windows.CloseHandle(h) }()
	ev, err := windows.WaitForSingleObject(h, 0)
	return err == nil && ev == windows.WAIT_OBJECT_0
}

func waitForGracefulCancel() {
	name := os.Getenv(dialog.CancelEventEnv)
	if name == "" {
		time.Sleep(60 * time.Second)
		return
	}
	namePtr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		time.Sleep(60 * time.Second)
		return
	}
	ev, err := windows.OpenEvent(windows.SYNCHRONIZE, false, namePtr)
	if err != nil {
		time.Sleep(60 * time.Second)
		return
	}
	defer func() { _ = windows.CloseHandle(ev) }()
	_, _ = windows.WaitForSingleObject(ev, windows.INFINITE)
}
