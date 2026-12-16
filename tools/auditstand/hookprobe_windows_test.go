//go:build windows

package main

import (
	"context"
	"testing"
	"time"
	"unsafe"
)

func TestKeyboardHookAvailabilityGate(t *testing.T) {
	prev := allowKeyInject
	defer setKeyInject(prev)

	setKeyInject(false)
	if ok, reason := keyboardHookAvailable(); ok || reason == "" {
		t.Fatalf("expected unavailable when allowKeyInject=false, got ok=%v reason=%q", ok, reason)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := runKeyboardHookProbe(ctx, 50*time.Millisecond, func(float64) {}); err == nil {
		t.Fatal("runKeyboardHookProbe must refuse when allowKeyInject=false")
	}

	setKeyInject(true)
	if ok, reason := keyboardHookAvailable(); !ok || reason != "" {
		t.Fatalf("expected available when allowKeyInject=true, got ok=%v reason=%q", ok, reason)
	}
}

func TestKeyboardHookStructLayoutAndTag(t *testing.T) {
	wantSize := uintptr(20)
	if unsafe.Sizeof(uintptr(0)) == 8 {
		wantSize = 24
	}
	if got := unsafe.Sizeof(kbdLLHookStruct{}); got != wantSize {
		t.Fatalf("kbdLLHookStruct size = %d, want %d", got, wantSize)
	}
	if !isTaggedAuditHookKey(vkF24, auditHookExtraTag) {
		t.Fatal("tagged VK_F24 did not match")
	}
	if isTaggedAuditHookKey(vkF24, 0) || isTaggedAuditHookKey(0x41, auditHookExtraTag) {
		t.Fatal("untagged or foreign key must not match audit hook tag")
	}
}

func TestKeyboardHookProbeLiveWhenInteractive(t *testing.T) {
	if testing.Short() {
		t.Skip("live SendInput hook test skipped in -short")
	}
	if err := desktopUnlocked(); err != nil {
		t.Skipf("interactive unlocked desktop unavailable: %v", err)
	}
	prev := allowKeyInject
	setKeyInject(true)
	defer setKeyInject(prev)

	for run := 0; run < 2; run++ {
		var samples []float64
		ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
		err := runKeyboardHookProbe(ctx, 200*time.Millisecond, func(ms float64) {
			samples = append(samples, ms)
		})
		cancel()
		if err != nil {
			t.Fatalf("run %d: %v", run, err)
		}
		if len(samples) == 0 {
			t.Fatalf("run %d: expected >= 1 keyboard hook samples", run)
		}
		stats := takeHookStats()
		if stats.Delivered == 0 {
			t.Fatalf("run %d: expected Delivered > 0, got %+v", run, stats)
		}
	}
}
