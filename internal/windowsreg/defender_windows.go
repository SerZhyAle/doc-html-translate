//go:build windows

package windowsreg

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	// DefenderStateExcluded reports that all discovered path and process targets are excluded.
	DefenderStateExcluded = "excluded"
	// DefenderStatePartial reports that some, but not all, targets are excluded.
	DefenderStatePartial = "partial"
	// DefenderStateNotExcluded reports that none of the targets are excluded.
	DefenderStateNotExcluded = "not-excluded"
	// DefenderStateUnknown reports that Microsoft Defender is active but exclusions cannot be read without elevation.
	DefenderStateUnknown = "unknown"
)

// DefenderTargets holds the program's own executable paths and processes for Microsoft Defender exclusions.
type DefenderTargets struct {
	Paths     []string `json:"paths"`
	Processes []string `json:"processes"`
}

// DefenderStatus reports Microsoft Defender exclusion state for the program's targets.
type DefenderStatus struct {
	State     string   `json:"state"`
	Paths     []string `json:"paths"`
	Processes []string `json:"processes"`
}

// ErrDefenderCancelled reports that the user declined the Windows UAC elevation prompt.
var ErrDefenderCancelled = errors.New("administrator permission request was cancelled")

// ErrDefenderUnsupported reports that Windows Defender exclusions are unavailable on this OS.
var ErrDefenderUnsupported = errors.New("exclusions in Windows Defender are supported only on Windows")

// ErrDefenderNotActive reports that Microsoft Defender Antivirus is not active on this machine.
var ErrDefenderNotActive = errors.New("the Microsoft Defender Antivirus service is not active")

// ErrDefenderNeedsAdmin reports that modifying Microsoft Defender exclusions requires administrator rights.
var ErrDefenderNeedsAdmin = errors.New("administrator rights are required to modify Microsoft Defender exclusions")

// ErrDefenderVerifyFailed reports that Defender exclusions did not match the requested state on read-back.
var ErrDefenderVerifyFailed = errors.New("the Microsoft Defender exclusion verification failed after update")

const (
	seeMaskNoCloseProcess = 0x00000040
	// The ceiling of APP-BEHAVIOUR 0.15: a helper behind the consent prompt owes no Cancel only when the wait
	// for it ends within 10 s; a helper still running then is reported as a failure.
	defenderWaitTimeoutMs    = 10_000
	defenderWaitTimeout      = defenderWaitTimeoutMs * time.Millisecond
	defenderExitNotActive    = 11
	defenderExitVerifyFailed = 22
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

// Package hooks indirected so unit tests never touch live Defender settings or raise UAC.
var (
	isProcessElevated     = defaultIsProcessElevated
	defenderExecutable    = os.Executable
	defenderEnv           = os.Getenv
	runDirectPowerShell   = defaultRunDirectPowerShell
	runElevatedPowerShell = defaultRunElevatedPowerShell
)

func defaultIsProcessElevated() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

// IsProcessElevated reports whether the current process holds an elevated administrator token.
func IsProcessElevated() bool {
	return isProcessElevated()
}

func powershellExePath() string {
	sysRoot := strings.TrimSpace(defenderEnv("SystemRoot"))
	if sysRoot != "" {
		candidate := filepath.Join(sysRoot, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return "powershell.exe"
}

// buildElevatedPowerShellParams builds the Win32 lpParameters string for ShellExecuteExW.
// Per SECURITY_AND_PRIVACY section 3, PowerShell always receives a readable -Command
// script and never -EncodedCommand or -ExecutionPolicy Bypass.
func buildElevatedPowerShellParams(script string) string {
	return "-NoProfile -NonInteractive -WindowStyle Hidden -Command " + syscall.EscapeArg(script)
}

func defaultRunDirectPowerShell(script string) (string, int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), defenderWaitTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, powershellExePath(),
		"-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if err == nil {
		return stdout.String(), 0, nil
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return stdout.String(), -1, errors.New("timed out waiting for Windows Defender command")
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return stdout.String(), exitErr.ExitCode(), nil
	}
	msg := strings.TrimSpace(stderr.String())
	if msg != "" {
		return stdout.String(), -1, fmt.Errorf("run Windows Defender command: %w (%s)", err, msg)
	}
	return stdout.String(), -1, fmt.Errorf("run Windows Defender command: %w", err)
}

func defaultRunElevatedPowerShell(script string) (int, error) {
	verb, err := windows.UTF16PtrFromString("runas")
	if err != nil {
		return 0, err
	}
	file, err := windows.UTF16PtrFromString(powershellExePath())
	if err != nil {
		return 0, err
	}
	params, err := windows.UTF16PtrFromString(buildElevatedPowerShellParams(script))
	if err != nil {
		return 0, err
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
			return 0, ErrDefenderCancelled
		}
		return 0, fmt.Errorf("request administrator permission: %w", callErr)
	}
	if sei.hProcess == 0 {
		return 0, errors.New("elevated Windows Defender command did not return a process handle")
	}
	defer func() { _ = windows.CloseHandle(sei.hProcess) }()

	waitRes, err := windows.WaitForSingleObject(sei.hProcess, defenderWaitTimeoutMs)
	if err != nil {
		return 0, fmt.Errorf("wait for Windows Defender command: %w", err)
	}
	if waitRes == uint32(windows.WAIT_TIMEOUT) {
		return 0, errors.New("timed out waiting for Windows Defender command")
	}

	var exitCode uint32
	if err := windows.GetExitCodeProcess(sei.hProcess, &exitCode); err != nil {
		return 0, fmt.Errorf("read Windows Defender command exit code: %w", err)
	}
	return int(exitCode), nil
}

// DiscoverDefenderTargets resolves present own executables (doc-html-translate.exe,
// doc-html-ui.exe, and carried filedo.exe in flat <appDir>\filedo.exe or nested
// <appDir>\filedo\filedo.exe) for both Paths and Processes, deduplicated case-insensitively
// and filtered through the forbidden-path guard.
func DiscoverDefenderTargets(seedPaths ...string) DefenderTargets {
	seeds := seedPaths
	if len(seeds) == 0 {
		if exe, err := defenderExecutable(); err == nil && strings.TrimSpace(exe) != "" {
			seeds = []string{exe}
		}
	}

	seenDirs := make(map[string]struct{})
	dirs := make([]string, 0, len(seeds))
	addDir := func(dir string) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			return
		}
		dir = filepath.Clean(dir)
		if !isAbsLocalDrivePath(dir) {
			return
		}
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() {
			return
		}
		key := strings.ToLower(dir)
		if _, dup := seenDirs[key]; dup {
			return
		}
		seenDirs[key] = struct{}{}
		dirs = append(dirs, dir)
	}

	seenTargets := make(map[string]struct{})
	found := make([]string, 0, 4)
	addCandidate := func(path string) {
		p := strings.TrimSpace(path)
		if p == "" {
			return
		}
		p = filepath.Clean(p)
		if !validDefenderPath(p) {
			return
		}
		key := strings.ToLower(p)
		if _, dup := seenTargets[key]; dup {
			return
		}
		seenTargets[key] = struct{}{}
		found = append(found, p)
	}

	for _, raw := range seeds {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		p = filepath.Clean(p)
		if !isAbsLocalDrivePath(p) {
			continue
		}
		if info, err := os.Lstat(p); err == nil && info.IsDir() {
			addDir(p)
			continue
		}
		addCandidate(p)
		addDir(filepath.Dir(p))
	}

	for _, dir := range dirs {
		addCandidate(filepath.Join(dir, "doc-html-translate.exe"))
		addCandidate(filepath.Join(dir, "doc-html-ui.exe"))
		addCandidate(filepath.Join(dir, "filedo.exe"))
		addCandidate(filepath.Join(dir, "filedo", "filedo.exe"))
	}

	paths := make([]string, len(found))
	procs := make([]string, len(found))
	copy(paths, found)
	copy(procs, found)
	return DefenderTargets{
		Paths:     paths,
		Processes: procs,
	}
}

// QueryDefenderStatus checks whether Microsoft Defender Antivirus is active and returns
// the exclusion state for targets. When not elevated, it never raises UAC and returns
// DefenderStateUnknown if Defender is active.
func QueryDefenderStatus(targets DefenderTargets) (DefenderStatus, error) {
	clean, err := validateDefenderTargets(targets, "no executable targets to check")
	if err != nil {
		return DefenderStatus{}, err
	}

	if !IsProcessElevated() {
		_, exitCode, runErr := runDirectPowerShell(buildDefenderActiveScript())
		if runErr != nil {
			return DefenderStatus{}, runErr
		}
		if err := mapDefenderExitCode(exitCode); err != nil {
			return DefenderStatus{}, err
		}
		return DefenderStatus{
			State:     DefenderStateUnknown,
			Paths:     clean.Paths,
			Processes: clean.Processes,
		}, nil
	}

	stdout, exitCode, runErr := runDirectPowerShell(buildDefenderStatusScript())
	if runErr != nil {
		return DefenderStatus{}, runErr
	}
	if err := mapDefenderExitCode(exitCode); err != nil {
		return DefenderStatus{}, err
	}

	var pref defenderPreferenceJSON
	trimmed := strings.TrimSpace(stdout)
	if trimmed != "" {
		if err := json.Unmarshal([]byte(trimmed), &pref); err != nil {
			return DefenderStatus{}, fmt.Errorf("parse Windows Defender exclusions: %w", err)
		}
	}

	state := computeDefenderState(clean, pref.Paths, pref.Processes)
	return DefenderStatus{
		State:     state,
		Paths:     clean.Paths,
		Processes: clean.Processes,
	}, nil
}

// ApplyDefenderExclusions adds the given validated path and process targets to Microsoft Defender
// Antivirus exclusions and verifies them via read-back. When not elevated and allowElevationPrompt
// is false, it checks active Defender and returns ErrDefenderNeedsAdmin without raising UAC.
func ApplyDefenderExclusions(targets DefenderTargets, allowElevationPrompt bool) (DefenderStatus, error) {
	clean, err := validateDefenderTargets(targets, "no executable targets to exclude")
	if err != nil {
		return DefenderStatus{}, err
	}
	return mutateDefenderExclusions(clean, buildDefenderAddScript(clean), DefenderStateExcluded, allowElevationPrompt)
}

// RemoveDefenderExclusions idempotently removes the given validated path and process targets from
// Microsoft Defender Antivirus exclusions and verifies removal via read-back. When not elevated
// and allowElevationPrompt is false, it checks active Defender and returns ErrDefenderNeedsAdmin
// without raising UAC.
func RemoveDefenderExclusions(targets DefenderTargets, allowElevationPrompt bool) (DefenderStatus, error) {
	clean, err := validateDefenderTargets(targets, "no executable targets to remove")
	if err != nil {
		return DefenderStatus{}, err
	}
	return mutateDefenderExclusions(clean, buildDefenderRemoveScript(clean), DefenderStateNotExcluded, allowElevationPrompt)
}

func mutateDefenderExclusions(clean DefenderTargets, script, wantState string, allowElevationPrompt bool) (DefenderStatus, error) {
	if !IsProcessElevated() && !allowElevationPrompt {
		_, exitCode, runErr := runDirectPowerShell(buildDefenderActiveScript())
		if runErr != nil {
			return DefenderStatus{}, runErr
		}
		if err := mapDefenderExitCode(exitCode); err != nil {
			return DefenderStatus{}, err
		}
		return DefenderStatus{}, ErrDefenderNeedsAdmin
	}

	var exitCode int
	var runErr error
	if IsProcessElevated() {
		_, exitCode, runErr = runDirectPowerShell(script)
	} else {
		exitCode, runErr = runElevatedPowerShell(script)
	}
	if runErr != nil {
		return DefenderStatus{}, runErr
	}
	if err := mapDefenderExitCode(exitCode); err != nil {
		return DefenderStatus{}, err
	}
	return DefenderStatus{
		State:     wantState,
		Paths:     clean.Paths,
		Processes: clean.Processes,
	}, nil
}

// AddDefenderExclusions adds the given executable paths to Microsoft Defender Antivirus
// path exclusions using elevation when needed (backward-compatible helper for callers
// predating ApplyDefenderExclusions). It returns the normalized, deduplicated paths.
func AddDefenderExclusions(paths []string) ([]string, error) {
	cleaned := normalizeDefenderPaths(paths)
	if len(cleaned) == 0 {
		return nil, errors.New("no executable paths to exclude")
	}
	for _, path := range cleaned {
		if !validDefenderPath(path) {
			return nil, errors.New("expected a local application executable")
		}
	}
	status, err := ApplyDefenderExclusions(DefenderTargets{Paths: cleaned}, true)
	if err != nil {
		return nil, err
	}
	return status.Paths, nil
}

func mapDefenderExitCode(exitCode int) error {
	switch exitCode {
	case 0:
		return nil
	case defenderExitNotActive:
		return ErrDefenderNotActive
	case defenderExitVerifyFailed:
		return ErrDefenderVerifyFailed
	default:
		return fmt.Errorf("the Windows Defender command exited with code %d", exitCode)
	}
}

func validateDefenderTargets(targets DefenderTargets, emptyMsg string) (DefenderTargets, error) {
	paths := normalizeDefenderPaths(targets.Paths)
	procs := normalizeDefenderPaths(targets.Processes)
	if len(paths) == 0 && len(procs) == 0 {
		return DefenderTargets{}, errors.New(emptyMsg)
	}
	for _, p := range paths {
		if !validDefenderPath(p) {
			return DefenderTargets{}, errors.New("expected a local application executable")
		}
	}
	for _, p := range procs {
		if !validDefenderPath(p) {
			return DefenderTargets{}, errors.New("expected a local application executable")
		}
	}
	return DefenderTargets{
		Paths:     paths,
		Processes: procs,
	}, nil
}

func isAbsLocalDrivePath(path string) bool {
	if len(path) < 3 {
		return false
	}
	drive := path[0]
	if (drive < 'a' || drive > 'z') && (drive < 'A' || drive > 'Z') {
		return false
	}
	if path[1] != ':' || (path[2] != '\\' && path[2] != '/') {
		return false
	}
	return filepath.IsAbs(path) && len(filepath.VolumeName(path)) == 2
}

// validDefenderPath rejects any path that is not a regular local executable belonging to
// this application, or that sits in a forbidden location (drive/share root, profile root,
// Downloads, Desktop, temporary folder, or user data folder).
func validDefenderPath(path string) bool {
	path = filepath.Clean(strings.TrimSpace(path))
	if !isAbsLocalDrivePath(path) || len(path) < 4 ||
		strings.ContainsAny(path[2:], ":*?[]%\"<>|") {
		return false
	}
	switch strings.ToLower(filepath.Base(path)) {
	case "doc-html-ui.exe", "doc-html-translate.exe", "filedo.exe":
	default:
		return false
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || !strings.EqualFold(path, filepath.Clean(resolved)) {
		return false
	}
	if isForbiddenDefenderLocation(path) {
		return false
	}
	return true
}

func isForbiddenDefenderLocation(exePath string) bool {
	parent := normalizeDirCompare(filepath.Dir(exePath))
	if parent == "" {
		return true
	}
	volRoot := normalizeDirCompare(filepath.VolumeName(exePath) + `\`)
	if parent == volRoot {
		return true
	}

	exactDirs, subtreeDirs := collectForbiddenDefenderDirs()
	for _, dir := range exactDirs {
		if parent == dir {
			return true
		}
	}
	for _, dir := range subtreeDirs {
		if equalOrUnderDir(parent, dir) {
			return true
		}
	}
	return false
}

func collectForbiddenDefenderDirs() (exactDirs, subtreeDirs []string) {
	addDirVariants := func(dst *[]string, raw string) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return
		}
		cleaned := filepath.Clean(raw)
		if !isAbsLocalDrivePath(cleaned) {
			return
		}
		norm := normalizeDirCompare(cleaned)
		if norm != "" {
			*dst = append(*dst, norm)
		}
		if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
			resNorm := normalizeDirCompare(filepath.Clean(resolved))
			if resNorm != "" && resNorm != norm {
				*dst = append(*dst, resNorm)
			}
		}
	}

	userProfile := strings.TrimSpace(defenderEnv("USERPROFILE"))
	publicDir := strings.TrimSpace(defenderEnv("PUBLIC"))
	appData := strings.TrimSpace(defenderEnv("APPDATA"))
	localAppData := strings.TrimSpace(defenderEnv("LOCALAPPDATA"))
	systemRoot := strings.TrimSpace(defenderEnv("SystemRoot"))
	if systemRoot == "" {
		systemRoot = `C:\Windows`
	}

	// Direct-parent roots: forbid loose executables dropped at profile or AppData root,
	// while permitting legitimate per-user install subtrees such as %LOCALAPPDATA%\Programs.
	addDirVariants(&exactDirs, userProfile)
	addDirVariants(&exactDirs, publicDir)
	addDirVariants(&exactDirs, appData)
	addDirVariants(&exactDirs, localAppData)

	// Subtrees: forbid both the folder itself and anything nested underneath it.
	if userProfile != "" {
		for _, sub := range []string{"Downloads", "Desktop", "Documents", "Pictures", "Videos", "Music"} {
			addDirVariants(&subtreeDirs, filepath.Join(userProfile, sub))
		}
	}
	if publicDir != "" {
		for _, sub := range []string{"Downloads", "Desktop", "Documents", "Pictures", "Videos", "Music"} {
			addDirVariants(&subtreeDirs, filepath.Join(publicDir, sub))
		}
	}
	addDirVariants(&subtreeDirs, defenderEnv("TEMP"))
	addDirVariants(&subtreeDirs, defenderEnv("TMP"))
	if localAppData != "" {
		addDirVariants(&subtreeDirs, filepath.Join(localAppData, "Temp"))
		addDirVariants(&subtreeDirs, filepath.Join(localAppData, "doc-html-translate"))
	}
	if appData != "" {
		addDirVariants(&subtreeDirs, filepath.Join(appData, "doc-html-translate"))
	}
	addDirVariants(&subtreeDirs, filepath.Join(systemRoot, "Temp"))

	return exactDirs, subtreeDirs
}

func normalizeDirCompare(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return ""
	}
	cleaned := strings.ToLower(filepath.Clean(dir))
	if len(cleaned) > 3 {
		cleaned = strings.TrimRight(cleaned, `\`)
	}
	return cleaned
}

func equalOrUnderDir(path, dir string) bool {
	if path == "" || dir == "" {
		return false
	}
	if path == dir {
		return true
	}
	if strings.HasSuffix(dir, `\`) {
		return strings.HasPrefix(path, dir)
	}
	return strings.HasPrefix(path, dir+`\`)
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

func normalizeDefenderCompareKey(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	cleaned := strings.ToLower(filepath.Clean(p))
	if len(cleaned) > 3 {
		cleaned = strings.TrimRight(cleaned, `\`)
	}
	return cleaned
}

func computeDefenderState(targets DefenderTargets, exclPaths, exclProcs []string) string {
	pathSet := make(map[string]struct{}, len(exclPaths))
	for _, p := range exclPaths {
		if k := normalizeDefenderCompareKey(p); k != "" {
			pathSet[k] = struct{}{}
		}
	}
	procSet := make(map[string]struct{}, len(exclProcs))
	for _, p := range exclProcs {
		if k := normalizeDefenderCompareKey(p); k != "" {
			procSet[k] = struct{}{}
		}
	}

	total := len(targets.Paths) + len(targets.Processes)
	matched := 0
	for _, p := range targets.Paths {
		if _, ok := pathSet[normalizeDefenderCompareKey(p)]; ok {
			matched++
		}
	}
	for _, p := range targets.Processes {
		if _, ok := procSet[normalizeDefenderCompareKey(p)]; ok {
			matched++
		}
	}

	switch {
	case total > 0 && matched == total:
		return DefenderStateExcluded
	case matched == 0:
		return DefenderStateNotExcluded
	default:
		return DefenderStatePartial
	}
}

type defenderPreferenceJSON struct {
	Paths     flexStringSlice `json:"paths"`
	Processes flexStringSlice `json:"processes"`
}

// flexStringSlice decodes null, a single JSON string, or a JSON string array so
// Windows PowerShell 5.1 ConvertTo-Json edge cases never break status parsing.
type flexStringSlice []string

func (f *flexStringSlice) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*f = nil
		return nil
	}
	if trimmed[0] == '"' {
		var single string
		if err := json.Unmarshal(trimmed, &single); err != nil {
			return err
		}
		if single != "" {
			*f = []string{single}
		} else {
			*f = nil
		}
		return nil
	}
	var list []string
	if err := json.Unmarshal(trimmed, &list); err != nil {
		return err
	}
	*f = list
	return nil
}

func psSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func psStringArrayLiteral(items []string) string {
	if len(items) == 0 {
		return "@()"
	}
	var b strings.Builder
	b.WriteString("@(")
	for i, item := range items {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(psSingleQuote(item))
	}
	b.WriteByte(')')
	return b.String()
}

const psDefenderActiveGuard = "$ErrorActionPreference = 'Stop'; try { $st = Get-MpComputerStatus } catch { exit 11 }; if ($null -eq $st -or -not ($st.AntivirusEnabled -eq $true -and $st.AMServiceEnabled -eq $true)) { exit 11 }"

func buildDefenderActiveScript() string {
	return "& { " + psDefenderActiveGuard + "; exit 0 }"
}

func buildDefenderStatusScript() string {
	return "& { [Console]::OutputEncoding = [System.Text.Encoding]::UTF8; " + psDefenderActiveGuard +
		"; $pref = Get-MpPreference; $out = @{ paths = @($pref.ExclusionPath | Where-Object { $null -ne $_ -and $_ -ne '' }); processes = @($pref.ExclusionProcess | Where-Object { $null -ne $_ -and $_ -ne '' }) }; ConvertTo-Json -InputObject $out -Compress -Depth 3; exit 0 }"
}

func buildDefenderAddScript(targets DefenderTargets) string {
	var b strings.Builder
	b.WriteString("& { ")
	b.WriteString(psDefenderActiveGuard)
	b.WriteString("; $paths = ")
	b.WriteString(psStringArrayLiteral(targets.Paths))
	b.WriteString("; $procs = ")
	b.WriteString(psStringArrayLiteral(targets.Processes))
	switch {
	case len(targets.Paths) > 0 && len(targets.Processes) > 0:
		b.WriteString("; Add-MpPreference -ExclusionPath $paths -ExclusionProcess $procs")
	case len(targets.Paths) > 0:
		b.WriteString("; Add-MpPreference -ExclusionPath $paths")
	case len(targets.Processes) > 0:
		b.WriteString("; Add-MpPreference -ExclusionProcess $procs")
	}
	b.WriteString("; $pref = Get-MpPreference")
	b.WriteString("; $curPaths = @($pref.ExclusionPath | Where-Object { $null -ne $_ -and $_ -ne '' } | ForEach-Object { $_.Trim().TrimEnd('\\').ToLowerInvariant() })")
	b.WriteString("; $curProcs = @($pref.ExclusionProcess | Where-Object { $null -ne $_ -and $_ -ne '' } | ForEach-Object { $_.Trim().TrimEnd('\\').ToLowerInvariant() })")
	b.WriteString("; foreach ($p in $paths) { if ($curPaths -notcontains $p.Trim().TrimEnd('\\').ToLowerInvariant()) { exit 22 } }")
	b.WriteString("; foreach ($p in $procs) { if ($curProcs -notcontains $p.Trim().TrimEnd('\\').ToLowerInvariant()) { exit 22 } }")
	b.WriteString("; exit 0 }")
	return b.String()
}

func buildDefenderRemoveScript(targets DefenderTargets) string {
	var b strings.Builder
	b.WriteString("& { ")
	b.WriteString(psDefenderActiveGuard)
	b.WriteString("; $paths = ")
	b.WriteString(psStringArrayLiteral(targets.Paths))
	b.WriteString("; $procs = ")
	b.WriteString(psStringArrayLiteral(targets.Processes))
	b.WriteString("; $pathKeys = @($paths | ForEach-Object { $_.Trim().TrimEnd('\\').ToLowerInvariant() })")
	b.WriteString("; $procKeys = @($procs | ForEach-Object { $_.Trim().TrimEnd('\\').ToLowerInvariant() })")
	b.WriteString("; $pref = Get-MpPreference")
	b.WriteString("; $remPaths = @($pref.ExclusionPath | Where-Object { $null -ne $_ -and $_ -ne '' -and ($pathKeys -contains $_.Trim().TrimEnd('\\').ToLowerInvariant()) })")
	b.WriteString("; $remProcs = @($pref.ExclusionProcess | Where-Object { $null -ne $_ -and $_ -ne '' -and ($procKeys -contains $_.Trim().TrimEnd('\\').ToLowerInvariant()) })")
	b.WriteString("; if ($remPaths.Count -gt 0 -and $remProcs.Count -gt 0) { Remove-MpPreference -ExclusionPath $remPaths -ExclusionProcess $remProcs } elseif ($remPaths.Count -gt 0) { Remove-MpPreference -ExclusionPath $remPaths } elseif ($remProcs.Count -gt 0) { Remove-MpPreference -ExclusionProcess $remProcs }")
	b.WriteString("; $after = Get-MpPreference")
	b.WriteString("; $afterPaths = @($after.ExclusionPath | Where-Object { $null -ne $_ -and $_ -ne '' } | ForEach-Object { $_.Trim().TrimEnd('\\').ToLowerInvariant() })")
	b.WriteString("; $afterProcs = @($after.ExclusionProcess | Where-Object { $null -ne $_ -and $_ -ne '' } | ForEach-Object { $_.Trim().TrimEnd('\\').ToLowerInvariant() })")
	b.WriteString("; foreach ($k in $pathKeys) { if ($afterPaths -contains $k) { exit 22 } }")
	b.WriteString("; foreach ($k in $procKeys) { if ($afterProcs -contains $k) { exit 22 } }")
	b.WriteString("; exit 0 }")
	return b.String()
}
