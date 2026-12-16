//go:build !windows

package main

import "errors"

func startUIAObserver(hwnd uintptr) (uiaObserver, error) {
	return nil, cannotVerify(errors.New("UI Automation requires Windows"))
}
