//go:build windows

package main

import "testing"

func TestUIAInitAndRootElement(t *testing.T) {
	name, err := queryUIARootName()
	if err != nil {
		t.Fatalf("queryUIARootName: %v", err)
	}
	if name == "" {
		t.Fatal("expected non-empty UIA root desktop name")
	}
}
