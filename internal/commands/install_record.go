package commands

import (
	"runtime"

	"doc-html-translate/internal/windowsreg"
)

// RecordSiblingInstall is called by the desktop entry points when they start doing work.
func RecordSiblingInstall(version string) {
	if runtime.GOOS != "windows" || version == "dev" {
		return
	}
	manifest, err := Load()
	if err != nil {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	lock, acquired, err := AcquireInstanceLock("Local\\DocHtmlTranslateInstallRecord")
	if err != nil || !acquired {
		return
	}
	defer lock.Release()
	windowsreg.RecordSiblingInstall(version, manifest.CLIVersion)
}
