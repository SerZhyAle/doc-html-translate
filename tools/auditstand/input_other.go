//go:build !windows

package main

func injectAuditTab(uintptr) error { return errNotWindows }

func injectAuditKey(uintptr, uint16, bool, bool) error { return errNotWindows }
