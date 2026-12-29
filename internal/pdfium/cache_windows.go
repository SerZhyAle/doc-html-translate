package pdfium

import "golang.org/x/sys/windows"

func processElevatedOS() bool { return windows.GetCurrentProcessToken().IsElevated() }
