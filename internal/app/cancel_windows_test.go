//go:build windows

package app

import (
	"context"
	"crypto/rand"
	"fmt"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"doc-html-translate/internal/dialog"
)

func newTestCancelEvent(t *testing.T) (string, windows.Handle) {
	t.Helper()
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("Local\\docht-cancel-test-%x", b)
	namePtr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		t.Fatal(err)
	}
	ev, err := windows.CreateEvent(nil, 1, 0, namePtr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = windows.CloseHandle(ev) })
	return name, ev
}

func TestWatchCancelNoEnvIsNoOp(t *testing.T) {
	t.Setenv(dialog.CancelEventEnv, "")
	ctx, stop := watchCancel(context.Background())
	defer stop()
	if ctx.Err() != nil {
		t.Fatalf("unexpected cancel: %v", ctx.Err())
	}
}

func TestWatchCancelSignalsContext(t *testing.T) {
	name, ev := newTestCancelEvent(t)
	t.Setenv(dialog.CancelEventEnv, name)

	ctx, stop := watchCancel(context.Background())
	defer stop()

	if err := windows.SetEvent(ev); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("context was not cancelled after SetEvent")
	}
}

func TestWatchCancelPreSignalledEventCancelsImmediately(t *testing.T) {
	name, ev := newTestCancelEvent(t)
	if err := windows.SetEvent(ev); err != nil {
		t.Fatal(err)
	}
	t.Setenv(dialog.CancelEventEnv, name)

	ctx, stop := watchCancel(context.Background())
	defer stop()

	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("pre-signalled event did not cancel context")
	}
}

func TestWatchCancelStopReleasesCleanly(t *testing.T) {
	name, _ := newTestCancelEvent(t)
	t.Setenv(dialog.CancelEventEnv, name)

	ctx, stop := watchCancel(context.Background())
	if ctx.Err() != nil {
		t.Fatalf("cancelled before signal: %v", ctx.Err())
	}
	done := make(chan struct{})
	go func() {
		stop()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("stop() hung waiting for watcher goroutine")
	}
}
