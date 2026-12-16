//go:build windows

package app

import (
	"context"
	"os"

	"golang.org/x/sys/windows"

	"doc-html-translate/internal/dialog"
)

// watchCancel cancels the returned context when the GUI signals the per-run manual-reset event
// named in DOCHT_CANCEL_EVENT. When the env var is absent (normal CLI run) it is a no-op.
func watchCancel(parent context.Context) (context.Context, func()) {
	name := os.Getenv(dialog.CancelEventEnv)
	if name == "" {
		return parent, func() {}
	}
	namePtr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return parent, func() {}
	}
	cancelEv, err := windows.OpenEvent(windows.SYNCHRONIZE, false, namePtr)
	if err != nil {
		return parent, func() {}
	}
	doneEv, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = windows.CloseHandle(cancelEv)
		return parent, func() {}
	}
	ctx, cancel := context.WithCancel(parent)
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		defer func() {
			_ = windows.CloseHandle(cancelEv)
			_ = windows.CloseHandle(doneEv)
		}()
		handles := []windows.Handle{cancelEv, doneEv}
		r, _ := windows.WaitForMultipleObjects(handles, false, windows.INFINITE)
		if r == windows.WAIT_OBJECT_0 {
			cancel()
		}
	}()
	return ctx, func() {
		_ = windows.SetEvent(doneEv)
		<-exited
		cancel()
	}
}
