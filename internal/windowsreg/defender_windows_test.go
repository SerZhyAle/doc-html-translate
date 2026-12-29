//go:build windows

package windowsreg

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

type testDefenderSandbox struct {
	root         string
	installDir   string
	perUserDir   string
	userProfile  string
	publicDir    string
	appData      string
	localAppData string
	tempDir      string
	systemRoot   string
}

func newTestDefenderSandbox(t *testing.T) testDefenderSandbox {
	t.Helper()
	root := t.TempDir()
	sb := testDefenderSandbox{
		root:         root,
		installDir:   filepath.Join(root, "Apps", "doc-html-translate"),
		userProfile:  filepath.Join(root, "Users", "alice"),
		publicDir:    filepath.Join(root, "Users", "Public"),
		appData:      filepath.Join(root, "Users", "alice", "AppData", "Roaming"),
		localAppData: filepath.Join(root, "Users", "alice", "AppData", "Local"),
		tempDir:      filepath.Join(root, "TempRoot"),
		systemRoot:   filepath.Join(root, "Windows"),
	}
	sb.perUserDir = filepath.Join(sb.localAppData, "Programs", "doc-html-translate")
	for _, dir := range []string{
		sb.installDir,
		sb.perUserDir,
		sb.userProfile,
		sb.publicDir,
		sb.appData,
		sb.localAppData,
		sb.tempDir,
		filepath.Join(sb.systemRoot, "Temp"),
	} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}

	origEnv := defenderEnv
	t.Cleanup(func() { defenderEnv = origEnv })
	envMap := map[string]string{
		"USERPROFILE":  sb.userProfile,
		"PUBLIC":       sb.publicDir,
		"APPDATA":      sb.appData,
		"LOCALAPPDATA": sb.localAppData,
		"TEMP":         sb.tempDir,
		"TMP":          sb.tempDir,
		"SystemRoot":   sb.systemRoot,
	}
	defenderEnv = func(key string) string {
		for k, v := range envMap {
			if strings.EqualFold(k, key) {
				return v
			}
		}
		return ""
	}
	return sb
}

func writeFakeExe(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("MZ"), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDefenderIsProcessElevated(t *testing.T) {
	orig := isProcessElevated
	defer func() { isProcessElevated = orig }()

	// Smoke-check the real Windows token lookup does not panic.
	_ = defaultIsProcessElevated()

	isProcessElevated = func() bool { return true }
	if !IsProcessElevated() {
		t.Fatal("IsProcessElevated() = false, want true")
	}
	isProcessElevated = func() bool { return false }
	if IsProcessElevated() {
		t.Fatal("IsProcessElevated() = true, want false")
	}
}

func TestDefenderShellExecuteInfoSize(t *testing.T) {
	got := unsafe.Sizeof(shellExecuteInfo{})
	switch runtime.GOARCH {
	case "386":
		if got != 60 {
			t.Fatalf("sizeof(shellExecuteInfo) on 386 = %d, want 60", got)
		}
	case "amd64", "arm64":
		if got != 112 {
			t.Fatalf("sizeof(shellExecuteInfo) on %s = %d, want 112", runtime.GOARCH, got)
		}
	}
}

func TestDefenderScriptEscapingAndReadableCommand(t *testing.T) {
	paths := []string{
		`C:\Users\O'Brien\Apps\$test\doc-html-ui.exe`,
		`C:\Users\Тест\doc-html-translate.exe`,
	}
	targets := DefenderTargets{
		Paths:     paths,
		Processes: paths,
	}

	addScript := buildDefenderAddScript(targets)
	removeScript := buildDefenderRemoveScript(targets)
	statusScript := buildDefenderStatusScript()
	activeScript := buildDefenderActiveScript()

	for name, script := range map[string]string{
		"add":    addScript,
		"remove": removeScript,
		"status": statusScript,
		"active": activeScript,
	} {
		if strings.Contains(script, `"`) {
			t.Fatalf("%s script must not contain double quotes:\n%s", name, script)
		}
		if strings.ContainsAny(script, "\r\n") {
			t.Fatalf("%s script must stay single-line for -Command:\n%s", name, script)
		}
		if !strings.Contains(script, "Get-MpComputerStatus") {
			t.Fatalf("%s script missing active Defender check:\n%s", name, script)
		}
		params := buildElevatedPowerShellParams(script)
		lowerParams := strings.ToLower(params)
		if strings.Contains(lowerParams, "-encodedcommand") || strings.Contains(lowerParams, "-executionpolicy") || strings.Contains(lowerParams, "bypass") {
			t.Fatalf("%s params must never use -EncodedCommand or -ExecutionPolicy Bypass (SECURITY_AND_PRIVACY section 3): %s", name, params)
		}
		if !strings.Contains(params, "-NoProfile -NonInteractive -WindowStyle Hidden -Command ") {
			t.Fatalf("%s params missing readable -Command flags: %s", name, params)
		}
		ptr, err := windows.UTF16PtrFromString(params)
		if err != nil {
			t.Fatalf("%s UTF16PtrFromString failed: %v", name, err)
		}
		if got := windows.UTF16PtrToString(ptr); got != params {
			t.Fatalf("%s UTF-16 round-trip mismatch:\ngot:  %q\nwant: %q", name, got, params)
		}
	}

	for name, script := range map[string]string{"add": addScript, "remove": removeScript} {
		if !strings.Contains(script, `'C:\Users\O''Brien\Apps\$test\doc-html-ui.exe'`) {
			t.Fatalf("%s script did not escape single quote:\n%s", name, script)
		}
		if !strings.Contains(script, `'C:\Users\Тест\doc-html-translate.exe'`) {
			t.Fatalf("%s script did not preserve Unicode path:\n%s", name, script)
		}
		if !strings.Contains(script, "Get-MpPreference") {
			t.Fatalf("%s script missing Get-MpPreference read-back:\n%s", name, script)
		}
		if !strings.Contains(script, "exit 22") {
			t.Fatalf("%s script missing verify-failed exit code:\n%s", name, script)
		}
	}

	if !strings.Contains(addScript, "Add-MpPreference -ExclusionPath $paths -ExclusionProcess $procs") {
		t.Fatalf("add script missing Add-MpPreference with both path and process:\n%s", addScript)
	}
	if !strings.Contains(removeScript, "Remove-MpPreference -ExclusionPath $remPaths -ExclusionProcess $remProcs") {
		t.Fatalf("remove script missing idempotent filtered Remove-MpPreference:\n%s", removeScript)
	}
	if !strings.Contains(statusScript, "ConvertTo-Json") || !strings.Contains(statusScript, "UTF8") {
		t.Fatalf("status script missing UTF-8 JSON output:\n%s", statusScript)
	}
}

func TestDefenderDiscoverTargetsAndForbiddenGuard(t *testing.T) {
	sb := newTestDefenderSandbox(t)

	// Flat + nested carried filedo.exe alongside GUI and CLI executables.
	cli := writeFakeExe(t, filepath.Join(sb.installDir, "doc-html-translate.exe"))
	ui := writeFakeExe(t, filepath.Join(sb.installDir, "doc-html-ui.exe"))
	flatFileDO := writeFakeExe(t, filepath.Join(sb.installDir, "filedo.exe"))
	nestedFileDO := writeFakeExe(t, filepath.Join(sb.installDir, "filedo", "filedo.exe"))
	_ = writeFakeExe(t, filepath.Join(sb.installDir, "other.exe"))

	// Seed with mixed case duplicates and extra spaces.
	got := DiscoverDefenderTargets(" "+strings.ToUpper(ui)+" ", cli, sb.installDir)
	want := []string{cli, ui, flatFileDO, nestedFileDO}
	// Note: ui was added directly first when seeded, then dir scan preserves order without duplicates.
	// Verify exact set (case-insensitive) and Paths == Processes.
	if len(got.Paths) != len(want) || len(got.Processes) != len(want) {
		t.Fatalf("DiscoverDefenderTargets count mismatch: got=%+v want=%v", got, want)
	}
	if !reflect.DeepEqual(got.Paths, got.Processes) {
		t.Fatalf("Paths != Processes: %+v", got)
	}
	for _, w := range want {
		found := false
		for _, g := range got.Paths {
			if strings.EqualFold(g, w) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("missing discovered target %q in %+v", w, got.Paths)
		}
	}

	// Default no-arg discovery uses defenderExecutable hook.
	origExe := defenderExecutable
	defer func() { defenderExecutable = origExe }()
	perUserUI := writeFakeExe(t, filepath.Join(sb.perUserDir, "doc-html-ui.exe"))
	perUserNested := writeFakeExe(t, filepath.Join(sb.perUserDir, "filedo", "filedo.exe"))
	defenderExecutable = func() (string, error) { return perUserUI, nil }

	autoGot := DiscoverDefenderTargets()
	if len(autoGot.Paths) != 2 || !strings.EqualFold(autoGot.Paths[0], perUserUI) || !strings.EqualFold(autoGot.Paths[1], perUserNested) {
		t.Fatalf("per-user install discovery unexpected: got=%+v", autoGot)
	}

	// Forbidden locations must be rejected even when regular executables exist inside them.
	forbiddenLocations := []struct {
		name string
		path string
	}{
		{"drive root", `C:\`},
		{"drive root exe", `C:\doc-html-ui.exe`},
		{"UNC share root", `\\server\share`},
		{"UNC share exe", `\\server\share\doc-html-ui.exe`},
		{"profile root exe", writeFakeExe(t, filepath.Join(sb.userProfile, "doc-html-ui.exe"))},
		{"downloads direct", writeFakeExe(t, filepath.Join(sb.userProfile, "Downloads", "doc-html-ui.exe"))},
		{"downloads subdir", writeFakeExe(t, filepath.Join(sb.userProfile, "Downloads", "app", "doc-html-ui.exe"))},
		{"desktop direct", writeFakeExe(t, filepath.Join(sb.userProfile, "Desktop", "doc-html-ui.exe"))},
		{"public desktop", writeFakeExe(t, filepath.Join(sb.publicDir, "Desktop", "doc-html-ui.exe"))},
		{"temp direct", writeFakeExe(t, filepath.Join(sb.tempDir, "doc-html-ui.exe"))},
		{"temp subdir", writeFakeExe(t, filepath.Join(sb.tempDir, "extract", "doc-html-ui.exe"))},
		{"localappdata temp", writeFakeExe(t, filepath.Join(sb.localAppData, "Temp", "doc-html-ui.exe"))},
		{"windows temp", writeFakeExe(t, filepath.Join(sb.systemRoot, "Temp", "doc-html-ui.exe"))},
		{"documents user data", writeFakeExe(t, filepath.Join(sb.userProfile, "Documents", "doc-html-ui.exe"))},
		{"app local user data", writeFakeExe(t, filepath.Join(sb.localAppData, "doc-html-translate", "doc-html-ui.exe"))},
		{"app roaming user data", writeFakeExe(t, filepath.Join(sb.appData, "doc-html-translate", "doc-html-ui.exe"))},
		{"appdata root", writeFakeExe(t, filepath.Join(sb.appData, "doc-html-ui.exe"))},
		{"localappdata root", writeFakeExe(t, filepath.Join(sb.localAppData, "doc-html-ui.exe"))},
		{"directory named exe", func() string {
			d := filepath.Join(sb.installDir, "dir-trap", "filedo.exe")
			if err := os.MkdirAll(d, 0700); err != nil {
				t.Fatal(err)
			}
			return d
		}()},
		{"non-own exe", writeFakeExe(t, filepath.Join(sb.installDir, "unrelated.exe"))},
		{"wildcard path", filepath.Join(sb.installDir, "*", "doc-html-ui.exe")},
		{"env token path", filepath.Join(sb.installDir, "%TEMP%", "doc-html-ui.exe")},
		{"alternate data stream", ui + ":filedo.exe"},
		{"relative path", "doc-html-ui.exe"},
	}

	for _, tc := range forbiddenLocations {
		if validDefenderPath(tc.path) {
			t.Errorf("validDefenderPath(%s = %q) = true, want false", tc.name, tc.path)
		}
		discovered := DiscoverDefenderTargets(tc.path)
		// For cases inside sb.installDir (unrelated.exe, ADS), dir scan finds valid siblings,
		// so assert the forbidden path itself never appears.
		for _, p := range discovered.Paths {
			if strings.EqualFold(p, tc.path) {
				t.Errorf("DiscoverDefenderTargets(%s) leaked forbidden path %q", tc.name, tc.path)
			}
		}
	}

	// Dedicated Downloads/Temp/Profile/UserData seed must yield zero targets.
	for _, dir := range []string{
		filepath.Join(sb.userProfile, "Downloads"),
		filepath.Join(sb.userProfile, "Desktop"),
		sb.tempDir,
		filepath.Join(sb.userProfile, "Documents"),
		filepath.Join(sb.localAppData, "doc-html-translate"),
	} {
		gotForbidden := DiscoverDefenderTargets(dir)
		if len(gotForbidden.Paths) != 0 || len(gotForbidden.Processes) != 0 {
			t.Fatalf("DiscoverDefenderTargets(%q) = %+v, want empty", dir, gotForbidden)
		}
	}
}

func TestDefenderQueryStatusStates(t *testing.T) {
	sb := newTestDefenderSandbox(t)
	cli := writeFakeExe(t, filepath.Join(sb.installDir, "doc-html-translate.exe"))
	ui := writeFakeExe(t, filepath.Join(sb.installDir, "doc-html-ui.exe"))
	targets := DefenderTargets{
		Paths:     []string{cli, ui},
		Processes: []string{cli, ui},
	}

	origElev := isProcessElevated
	origDirect := runDirectPowerShell
	origRunElev := runElevatedPowerShell
	defer func() {
		isProcessElevated = origElev
		runDirectPowerShell = origDirect
		runElevatedPowerShell = origRunElev
	}()

	uacCalls := 0
	runElevatedPowerShell = func(string) (int, error) {
		uacCalls++
		return 0, nil
	}

	// 1. Non-elevated with active Defender -> State "unknown", zero UAC calls.
	isProcessElevated = func() bool { return false }
	runDirectPowerShell = func(script string) (string, int, error) {
		if !strings.Contains(script, "Get-MpComputerStatus") {
			t.Fatalf("expected active check script, got: %s", script)
		}
		return "", 0, nil
	}
	st, err := QueryDefenderStatus(targets)
	if err != nil {
		t.Fatalf("non-elevated status failed: %v", err)
	}
	if st.State != DefenderStateUnknown || !reflect.DeepEqual(st.Paths, targets.Paths) || !reflect.DeepEqual(st.Processes, targets.Processes) {
		t.Fatalf("non-elevated status = %+v, want state=%q", st, DefenderStateUnknown)
	}
	if uacCalls != 0 {
		t.Fatalf("QueryDefenderStatus invoked UAC %d times", uacCalls)
	}

	// 2. Non-elevated with inactive Defender -> ErrDefenderNotActive.
	runDirectPowerShell = func(string) (string, int, error) {
		return "", defenderExitNotActive, nil
	}
	if _, err := QueryDefenderStatus(targets); !errors.Is(err, ErrDefenderNotActive) {
		t.Fatalf("non-elevated inactive status err = %v, want ErrDefenderNotActive", err)
	}

	// 3. Elevated with inactive Defender -> ErrDefenderNotActive.
	isProcessElevated = func() bool { return true }
	if _, err := QueryDefenderStatus(targets); !errors.Is(err, ErrDefenderNotActive) {
		t.Fatalf("elevated inactive status err = %v, want ErrDefenderNotActive", err)
	}

	// 4. Elevated: excluded, partial, not-excluded (including case-insensitive + scalar JSON).
	cases := []struct {
		name    string
		payload any
		want    string
	}{
		{
			name: "excluded all targets",
			payload: map[string]any{
				"paths":     []string{strings.ToUpper(cli), ui + `\`},
				"processes": []string{cli, strings.ToLower(ui)},
			},
			want: DefenderStateExcluded,
		},
		{
			name: "partial paths only",
			payload: map[string]any{
				"paths":     []string{cli, ui},
				"processes": []string{},
			},
			want: DefenderStatePartial,
		},
		{
			name: "partial single scalar string",
			payload: map[string]any{
				"paths":     cli,
				"processes": nil,
			},
			want: DefenderStatePartial,
		},
		{
			name: "not-excluded",
			payload: map[string]any{
				"paths":     []string{`C:\Other\other.exe`},
				"processes": []string{},
			},
			want: DefenderStateNotExcluded,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.payload)
			if err != nil {
				t.Fatal(err)
			}
			runDirectPowerShell = func(script string) (string, int, error) {
				if !strings.Contains(script, "Get-MpPreference") {
					t.Fatalf("expected elevated status script, got: %s", script)
				}
				return string(raw), 0, nil
			}
			got, err := QueryDefenderStatus(targets)
			if err != nil {
				t.Fatalf("QueryDefenderStatus failed: %v", err)
			}
			if got.State != tc.want {
				t.Fatalf("state = %q, want %q (got=%+v)", got.State, tc.want, got)
			}
		})
	}
	if uacCalls != 0 {
		t.Fatalf("QueryDefenderStatus invoked UAC %d times", uacCalls)
	}
}

func TestDefenderApplyAndRemoveFlows(t *testing.T) {
	sb := newTestDefenderSandbox(t)
	cli := writeFakeExe(t, filepath.Join(sb.installDir, "doc-html-translate.exe"))
	ui := writeFakeExe(t, filepath.Join(sb.installDir, "doc-html-ui.exe"))
	targets := DefenderTargets{
		Paths:     []string{cli, ui},
		Processes: []string{cli, ui},
	}

	origElev := isProcessElevated
	origDirect := runDirectPowerShell
	origRunElev := runElevatedPowerShell
	defer func() {
		isProcessElevated = origElev
		runDirectPowerShell = origDirect
		runElevatedPowerShell = origRunElev
	}()

	// 1. Non-elevated with allowElevationPrompt=false and active Defender -> ErrDefenderNeedsAdmin, zero UAC.
	isProcessElevated = func() bool { return false }
	directCalls := 0
	uacCalls := 0
	runDirectPowerShell = func(string) (string, int, error) {
		directCalls++
		return "", 0, nil
	}
	runElevatedPowerShell = func(string) (int, error) {
		uacCalls++
		return 0, nil
	}

	if _, err := ApplyDefenderExclusions(targets, false); !errors.Is(err, ErrDefenderNeedsAdmin) {
		t.Fatalf("non-elevated apply err = %v, want ErrDefenderNeedsAdmin", err)
	}
	if _, err := RemoveDefenderExclusions(targets, false); !errors.Is(err, ErrDefenderNeedsAdmin) {
		t.Fatalf("non-elevated remove err = %v, want ErrDefenderNeedsAdmin", err)
	}
	if uacCalls != 0 || directCalls != 2 {
		t.Fatalf("expected 2 active checks and 0 UAC calls, got direct=%d uac=%d", directCalls, uacCalls)
	}

	// 2. Non-elevated with allowElevationPrompt=false and inactive Defender -> ErrDefenderNotActive, zero UAC.
	runDirectPowerShell = func(string) (string, int, error) {
		return "", defenderExitNotActive, nil
	}
	if _, err := ApplyDefenderExclusions(targets, false); !errors.Is(err, ErrDefenderNotActive) {
		t.Fatalf("non-elevated inactive apply err = %v, want ErrDefenderNotActive", err)
	}
	if _, err := RemoveDefenderExclusions(targets, false); !errors.Is(err, ErrDefenderNotActive) {
		t.Fatalf("non-elevated inactive remove err = %v, want ErrDefenderNotActive", err)
	}
	if uacCalls != 0 {
		t.Fatalf("expected 0 UAC calls when allowElevationPrompt=false, got %d", uacCalls)
	}

	// 3. Elevated runs directly without UAC for both apply and remove.
	isProcessElevated = func() bool { return true }
	var lastScript string
	runDirectPowerShell = func(script string) (string, int, error) {
		lastScript = script
		return "", 0, nil
	}

	st, err := ApplyDefenderExclusions(targets, false)
	if err != nil || st.State != DefenderStateExcluded {
		t.Fatalf("elevated apply = (%+v, %v), want state=%q", st, err, DefenderStateExcluded)
	}
	if !strings.Contains(lastScript, "Add-MpPreference") {
		t.Fatalf("elevated apply did not pass add script: %s", lastScript)
	}

	st, err = RemoveDefenderExclusions(targets, false)
	if err != nil || st.State != DefenderStateNotExcluded {
		t.Fatalf("elevated remove = (%+v, %v), want state=%q", st, err, DefenderStateNotExcluded)
	}
	if !strings.Contains(lastScript, "Remove-MpPreference") {
		t.Fatalf("elevated remove did not pass remove script: %s", lastScript)
	}
	if uacCalls != 0 {
		t.Fatalf("elevated caller must never invoke UAC, got %d", uacCalls)
	}

	// 4. Read-back verification failure -> ErrDefenderVerifyFailed.
	runDirectPowerShell = func(string) (string, int, error) {
		return "", defenderExitVerifyFailed, nil
	}
	if _, err := ApplyDefenderExclusions(targets, false); !errors.Is(err, ErrDefenderVerifyFailed) {
		t.Fatalf("apply read-back mismatch err = %v, want ErrDefenderVerifyFailed", err)
	}
	if _, err := RemoveDefenderExclusions(targets, false); !errors.Is(err, ErrDefenderVerifyFailed) {
		t.Fatalf("remove read-back mismatch err = %v, want ErrDefenderVerifyFailed", err)
	}

	// 5. Non-elevated with allowElevationPrompt=true uses ShellExecuteExW runner (UAC):
	// success, inactive Defender, read-back failure, and UAC cancel.
	isProcessElevated = func() bool { return false }
	runElevatedPowerShell = func(script string) (int, error) {
		uacCalls++
		lastScript = script
		return 0, nil
	}
	st, err = ApplyDefenderExclusions(targets, true)
	if err != nil || st.State != DefenderStateExcluded || uacCalls != 1 {
		t.Fatalf("UAC apply = (%+v, %v, uac=%d)", st, err, uacCalls)
	}
	st, err = RemoveDefenderExclusions(targets, true)
	if err != nil || st.State != DefenderStateNotExcluded || uacCalls != 2 {
		t.Fatalf("UAC remove = (%+v, %v, uac=%d)", st, err, uacCalls)
	}

	runElevatedPowerShell = func(string) (int, error) { return defenderExitNotActive, nil }
	if _, err := ApplyDefenderExclusions(targets, true); !errors.Is(err, ErrDefenderNotActive) {
		t.Fatalf("UAC inactive err = %v, want ErrDefenderNotActive", err)
	}

	runElevatedPowerShell = func(string) (int, error) { return defenderExitVerifyFailed, nil }
	if _, err := RemoveDefenderExclusions(targets, true); !errors.Is(err, ErrDefenderVerifyFailed) {
		t.Fatalf("UAC verify fail err = %v, want ErrDefenderVerifyFailed", err)
	}

	runElevatedPowerShell = func(string) (int, error) { return 0, ErrDefenderCancelled }
	if _, err := ApplyDefenderExclusions(targets, true); !errors.Is(err, ErrDefenderCancelled) {
		t.Fatalf("UAC cancel apply err = %v, want ErrDefenderCancelled", err)
	}
	if _, err := RemoveDefenderExclusions(targets, true); !errors.Is(err, ErrDefenderCancelled) {
		t.Fatalf("UAC cancel remove err = %v, want ErrDefenderCancelled", err)
	}
}

func TestDefenderAddExclusionsFlow(t *testing.T) {
	sb := newTestDefenderSandbox(t)

	origElev := isProcessElevated
	origRunElev := runElevatedPowerShell
	defer func() {
		isProcessElevated = origElev
		runElevatedPowerShell = origRunElev
	}()

	isProcessElevated = func() bool { return false }

	// 1. Empty input fails before invoking elevation.
	calls := 0
	runElevatedPowerShell = func(string) (int, error) {
		calls++
		return 0, nil
	}
	if _, err := AddDefenderExclusions([]string{"", "   "}); err == nil || calls != 0 {
		t.Fatalf("expected error without calling elevation, got err=%v calls=%d", err, calls)
	}

	// 2. Unsafe paths fail whole batch before invoking elevation.
	var gotScript string
	runElevatedPowerShell = func(script string) (int, error) {
		calls++
		gotScript = script
		return 0, nil
	}
	ui := writeFakeExe(t, filepath.Join(sb.installDir, "doc-html-ui.exe"))
	cli := writeFakeExe(t, filepath.Join(sb.installDir, "doc-html-translate.exe"))
	folder := filepath.Join(sb.installDir, "filedo.exe")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	for _, unsafePath := range []string{
		`C:\`, sb.installDir, folder, "doc-html-ui.exe", filepath.Join(sb.installDir, "other.exe"),
		filepath.Join(sb.installDir, "*", "doc-html-ui.exe"), filepath.Join(sb.installDir, "%TEMP%", "doc-html-ui.exe"),
		filepath.Join(sb.installDir, "missing", "filedo.exe"), ui + ":filedo.exe",
		writeFakeExe(t, filepath.Join(sb.userProfile, "Downloads", "doc-html-ui.exe")),
	} {
		if _, err := AddDefenderExclusions([]string{ui, unsafePath}); err == nil || calls != 0 {
			t.Fatalf("unsafe batch with %q: err=%v calls=%d", unsafePath, err, calls)
		}
	}

	// 3. Success deduplicates case-insensitively and passes readable -Command script.
	got, err := AddDefenderExclusions([]string{" " + ui + " ", strings.ToUpper(ui), cli})
	if err != nil || calls != 1 || len(got) != 2 || got[0] != ui || got[1] != cli {
		t.Fatalf("normalized paths = %#v, err=%v calls=%d", got, err, calls)
	}
	for _, path := range got {
		if !strings.Contains(gotScript, "'"+strings.ReplaceAll(path, "'", "''")+"'") {
			t.Fatalf("missing path %q in script:\n%s", path, gotScript)
		}
	}

	// 4. Cancellation propagates ErrDefenderCancelled.
	runElevatedPowerShell = func(string) (int, error) {
		return 0, ErrDefenderCancelled
	}
	if _, err := AddDefenderExclusions([]string{ui}); !errors.Is(err, ErrDefenderCancelled) {
		t.Fatalf("expected ErrDefenderCancelled, got %v", err)
	}

	// 5. Execution failure propagates error.
	boom := errors.New("Windows Defender command exited with code 1")
	runElevatedPowerShell = func(string) (int, error) {
		return 1, boom
	}
	if _, err := AddDefenderExclusions([]string{ui}); !errors.Is(err, boom) {
		t.Fatalf("expected %v, got %v", boom, err)
	}
}
