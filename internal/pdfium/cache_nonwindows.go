//go:build !windows

package pdfium

import "os"

func processElevatedOS() bool { return os.Geteuid() == 0 }
