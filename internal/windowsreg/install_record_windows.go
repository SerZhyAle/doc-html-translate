package windowsreg

import (
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	siblingProductID = "SerZhyAle.DocHtmlTranslate"
	siblingRecordKey = "Software\\SZA\\Programs\\" + siblingProductID
	siblingCLI       = "doc-html-translate.exe"
	uninstallKey     = "Software\\Microsoft\\Windows\\CurrentVersion\\Uninstall"
)

var getCurrentPackageFullName = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetCurrentPackageFullName")

// Packaged reports whether this process runs with a Windows package identity (the Store build).
func Packaged() bool {
	if getCurrentPackageFullName.Find() != nil {
		return false
	}
	var length uint32
	result, _, _ := getCurrentPackageFullName.Call(uintptr(unsafe.Pointer(&length)), 0)
	return result != uintptr(windows.APPMODEL_ERROR_NO_PACKAGE)
}

// RecordSiblingInstall publishes the executable lookup record. A packaged copy records its execution alias
// (SIBLING-INVOCATION rule 1); the package may keep that HKCU write to itself, and a finder then reaches the
// alias on PATH (rule 2). Discovery can fall back to those paths whenever HKCU is unavailable.
func RecordSiblingInstall(version, manifestVersion string) {
	if Packaged() {
		local := os.Getenv("LOCALAPPDATA")
		alias := filepath.Join(local, "Microsoft", "WindowsApps", siblingCLI)
		// The person can switch an alias off in Windows settings; then nothing is recorded.
		if local != "" && installedExecutable(alias) {
			writeSiblingRecord(alias, "msix", version, manifestVersion)
		}
		return
	}

	exe, err := os.Executable()
	if err != nil {
		return
	}
	// A WinGet Links alias can be the launch path. Publish the installed CLI, even on a GUI start.
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return
	}
	exe = filepath.Join(filepath.Dir(exe), siblingCLI)
	if !installedExecutable(exe) {
		return
	}

	channel := "copy"
	if isWinGetPortable(filepath.Dir(exe)) {
		channel = "winget"
	}
	writeSiblingRecord(exe, channel, version, manifestVersion)
}

func writeSiblingRecord(exe, channel, version, manifestVersion string) {
	key, err := createKey(siblingRecordKey)
	if err != nil {
		return
	}
	defer key.Close()

	read := func(name string) string {
		value, kind, err := key.GetStringValue(name)
		if err != nil || kind != registry.SZ {
			return ""
		}
		return value
	}
	recordedExe, recordedChannel := read("Exe"), read("Channel")
	if installedExecutable(recordedExe) {
		if keepSiblingRecord(recordedExe, recordedChannel, exe, channel) {
			return
		}
		if sameInstallPath(recordedExe, exe) && recordedChannel == channel &&
			read("Version") == version && read("ManifestVersion") == manifestVersion {
			return
		}
		if key.DeleteValue("Exe") != nil {
			return
		}
	}

	// Publish the lookup path last so an interrupted update leaves no usable record.
	for _, field := range []struct{ name, value string }{
		{"Channel", channel},
		{"Version", version},
		{"ManifestVersion", manifestVersion},
		{"Exe", exe},
	} {
		if key.SetStringValue(field.name, field.value) != nil {
			return
		}
	}
}

func keepSiblingRecord(recordedExe, recordedChannel, exe, channel string) bool {
	switch recordedChannel {
	case "installer", "msi":
		return true
	case "msix":
		return channel != "msix" || !sameInstallPath(recordedExe, exe) // the package refreshes its own version
	case "winget":
		return channel != "winget" || !sameInstallPath(recordedExe, exe)
	case "copy":
		return channel == "copy" && !sameInstallPath(recordedExe, exe)
	default:
		return false
	}
}

func sameInstallPath(a, b string) bool {
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

func installedExecutable(path string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	if info, err := os.Stat(path); err == nil {
		return info.Mode().IsRegular()
	}
	// An execution alias is a reparse point that Stat cannot follow.
	info, err := os.Lstat(path)
	return err == nil && isAppExecLink(info.Mode(), path)
}

func isAppExecLink(mode os.FileMode, path string) bool {
	if mode.IsDir() || mode&os.ModeSymlink != 0 {
		return false
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	var data windows.Win32finddata
	h, err := windows.FindFirstFile(name, &data)
	if err != nil {
		return false
	}
	_ = windows.FindClose(h)
	const reparseTagAppExecLink = 0x8000001B
	return data.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 && data.Reserved0 == reparseTagAppExecLink
}

func isWinGetPortable(dir string) bool {
	// The package's ARP entry holds the location even for WinGet --location and custom roots.
	return hasWinGetInstallLocation(registry.CURRENT_USER, 0, dir) ||
		hasWinGetInstallLocation(registry.LOCAL_MACHINE, registry.WOW64_64KEY, dir) ||
		hasWinGetInstallLocation(registry.LOCAL_MACHINE, registry.WOW64_32KEY, dir)
}

func hasWinGetInstallLocation(hive registry.Key, view uint32, dir string) bool {
	root, err := registry.OpenKey(hive, uninstallKey, registry.ENUMERATE_SUB_KEYS|view)
	if err != nil {
		return false
	}
	defer root.Close()
	names, err := root.ReadSubKeyNames(-1)
	if err != nil {
		return false
	}
	for _, name := range names {
		if !strings.HasPrefix(strings.ToLower(name), strings.ToLower(siblingProductID)+"_") {
			continue
		}
		entry, err := registry.OpenKey(root, name, registry.QUERY_VALUE|view)
		if err != nil {
			continue
		}
		productID, _, _ := entry.GetStringValue("WinGetPackageIdentifier")
		installerType, _, _ := entry.GetStringValue("WinGetInstallerType")
		location, _, _ := entry.GetStringValue("InstallLocation")
		_ = entry.Close()
		if matchesWinGetInstallLocation(productID, installerType, location, dir) {
			return true
		}
	}
	return false
}

func matchesWinGetInstallLocation(productID, installerType, location, dir string) bool {
	if !strings.EqualFold(productID, siblingProductID) ||
		!strings.EqualFold(installerType, "portable") || !filepath.IsAbs(location) {
		return false
	}
	if sameInstallPath(location, dir) {
		return true
	}
	resolved, err := filepath.EvalSymlinks(location)
	return err == nil && sameInstallPath(resolved, dir)
}
