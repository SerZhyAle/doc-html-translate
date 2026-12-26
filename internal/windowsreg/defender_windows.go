//go:build windows

package windowsreg

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ErrDefenderCancelled reports that the user declined the Windows UAC elevation prompt.
var ErrDefenderCancelled = errors.New("administrator permission request was cancelled")

// ErrDefenderUnsupported reports that Windows Defender exclusions are unavailable on this OS.
var ErrDefenderUnsupported = errors.New("exclusions in Windows Defender are supported only on Windows")

const (
	seeMaskNoCloseProcess = 0x00000040
	defenderWaitTimeoutMs = 60_000
)

// shellExecuteInfo mirrors Win32 SHELLEXECUTEINFOW for both 386 and amd64 ABIs.
type shellExecuteInfo struct {
	cbSize         uint32
	fMask          uint32
	hwnd           uintptr
	lpVerb         *uint16
	lpFile         *uint16
	lpParameters   *uint16
	lpDirectory    *uint16
	nShow          int32
	hInstApp       uintptr
	lpIDList       uintptr
	lpClass        *uint16
	hkeyClass      uintptr
	dwHotKey       uint32
	hIconOrMonitor uintptr
	hProcess       windows.Handle
}

var procShellExecuteExW = windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")

// runElevatedPowerShell is indirected so tests never raise a UAC prompt or touch Defender.
var runElevatedPowerShell = defaultRunElevatedPowerShell

func defaultRunElevatedPowerShell(encodedCommand string) error {
	verb, err := windows.UTF16PtrFromString("runas")
	if err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString("powershell.exe")
	if err != nil {
		return err
	}
	params, err := windows.UTF16PtrFromString("-NoProfile -NonInteractive -WindowStyle Hidden -EncodedCommand " + encodedCommand)
	if err != nil {
		return err
	}

	sei := shellExecuteInfo{
		cbSize:       uint32(unsafe.Sizeof(shellExecuteInfo{})),
		fMask:        seeMaskNoCloseProcess,
		lpVerb:       verb,
		lpFile:       file,
		lpParameters: params,
		nShow:        windows.SW_HIDE,
	}

	r1, _, callErr := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&sei)))
	if r1 == 0 {
		if errors.Is(callErr, windows.ERROR_CANCELLED) {
			return ErrDefenderCancelled
		}
		return fmt.Errorf("request administrator permission: %w", callErr)
	}
	if sei.hProcess == 0 {
		return nil
	}
	defer func() { _ = windows.CloseHandle(sei.hProcess) }()

	waitRes, err := windows.WaitForSingleObject(sei.hProcess, defenderWaitTimeoutMs)
	if err != nil {
		return fmt.Errorf("wait for Windows Defender command: %w", err)
	}
	if waitRes == uint32(windows.WAIT_TIMEOUT) {
		return errors.New("timed out waiting for Windows Defender command")
	}

	var exitCode uint32
	if err := windows.GetExitCodeProcess(sei.hProcess, &exitCode); err != nil {
		return fmt.Errorf("read Windows Defender command exit code: %w", err)
	}
	if exitCode != 0 {
		return fmt.Errorf("the Windows Defender command exited with code %d", exitCode)
	}
	return nil
}

// AddDefenderExclusions adds the given executable paths to Microsoft Defender Antivirus
// path exclusions using an elevated PowerShell invocation (UAC prompt). It returns the
// normalized, deduplicated paths passed to Add-MpPreference.
func AddDefenderExclusions(paths []string) ([]string, error) {
	cleaned := normalizeDefenderPaths(paths)
	if len(cleaned) == 0 {
		return nil, errors.New("no executable paths to exclude")
	}
	script := buildDefenderExclusionScript(cleaned)
	encoded := encodePowerShellUTF16LE(script)
	if err := runElevatedPowerShell(encoded); err != nil {
		return nil, err
	}
	return cleaned, nil
}

func normalizeDefenderPaths(paths []string) []string {
	seen := make(map[string]struct{}, len(paths))
	out := make([]string, 0, len(paths))
	for _, raw := range paths {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		p = filepath.Clean(p)
		key := strings.ToLower(p)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, p)
	}
	return out
}

func buildDefenderExclusionScript(paths []string) string {
	var b strings.Builder
	b.WriteString("$ErrorActionPreference = 'Stop'\n$paths = @(\n")
	for i, p := range paths {
		escaped := strings.ReplaceAll(p, "'", "''")
		b.WriteString("  '")
		b.WriteString(escaped)
		b.WriteByte('\'')
		if i+1 < len(paths) {
			b.WriteByte(',')
		}
		b.WriteByte('\n')
	}
	b.WriteString(")\nAdd-MpPreference -ExclusionPath $paths\n")
	return b.String()
}

func encodePowerShellUTF16LE(script string) string {
	units := utf16.Encode([]rune(script))
	buf := make([]byte, len(units)*2)
	for i, u := range units {
		binary.LittleEndian.PutUint16(buf[i*2:], u)
	}
	return base64.StdEncoding.EncodeToString(buf)
}
