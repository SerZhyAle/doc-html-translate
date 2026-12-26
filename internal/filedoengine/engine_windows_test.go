//go:build windows

package filedoengine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"doc-html-translate/internal/engineclient"
	"doc-html-translate/internal/filedoengine/filedoenginetest"
)

const (
	fakeModeEnv    = "DOCHT_FAKE_ENGINE"
	fakeVersionEnv = "DOCHT_FAKE_ENGINE_VER"
	fakeNoHistEnv  = "DOCHT_FAKE_ENGINE_NOHIST"
	fakeLogEnv     = "DOCHT_FAKE_ENGINE_LOG"
)

func TestMain(m *testing.M) {
	filedoenginetest.RunIfFake()
	if len(os.Args) >= 3 && os.Args[1] == "commands" && os.Args[2] == "--json" {
		if logPath := os.Getenv(fakeLogEnv); logPath != "" {
			_ = appendLine(logPath, "commands:"+filepath.Base(os.Args[0]))
		}
		ver := os.Getenv(fakeVersionEnv)
		if ver == "" {
			ver = "1.2"
		}
		if vBytes, err := os.ReadFile(filepath.Join(filepath.Dir(os.Args[0]), "fake-cli-version.txt")); err == nil {
			if s := strings.TrimSpace(string(vBytes)); s != "" {
				ver = s
			}
		}
		opts := `["--yes","--json","nohist"]`
		if os.Getenv(fakeNoHistEnv) == "0" {
			opts = `["--yes","--json"]`
		}
		fmt.Printf(`{"schemaVersion":1,"product":"FileDO","exe":"filedo.exe","cliVersion":%q,"families":[{"name":"target-first","exe":"filedo.exe","operations":[{"name":"delete","options":%s,"supportsJson":true,"exitCodes":[0,1,2,10,11,12,13,14,15,16]}]}],"commands":[{"name":"window-only","exe":"filedo_win.exe"}]}`, ver, opts)
		fmt.Println()
		os.Exit(0)
	}
	if mode := os.Getenv(fakeModeEnv); mode != "" {
		runFakeDelete(mode, os.Args[1:])
	}
	os.Exit(m.Run())
}

func appendLine(path, line string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(line + "\n")
	return err
}

func runFakeDelete(mode string, args []string) {
	if len(args) < 2 || args[0] != "delete" {
		os.Exit(10)
	}
	stateDir := os.Getenv("FILEDO_STATE_DIR")
	if logPath := os.Getenv(fakeLogEnv); logPath != "" {
		_ = appendLine(logPath, fmt.Sprintf("delete|state=%s|args=%s", stateDir, strings.Join(args, " ")))
	}
	target := args[1]
	emit := func(code int, reason, msg string) {
		status := "done"
		verdict := "Done"
		if code == 16 {
			status = "stopped"
			verdict = "Stopped"
		} else if code != 0 {
			status = "failed"
			verdict = "Failed"
		}
		b, _ := json.Marshal(map[string]any{
			"schemaVersion": 1,
			"command":       "delete",
			"status":        status,
			"verdict":       verdict,
			"exitCode":      code,
			"reason":        reason,
			"message":       msg,
		})
		fmt.Println(string(b))
		os.Exit(code)
	}
	switch mode {
	case "ok":
		if stateDir == "" {
			emit(10, "bad-argument", "missing state dir")
		}
		if err := os.RemoveAll(target); err != nil {
			emit(12, "access-denied", "secret raw failure message")
		}
		emit(0, "", "")
	case "liar":
		emit(0, "", "")
	case "file-in-use":
		emit(2, "file-in-use", "RAW_FILEDO_ENGLISH_MESSAGE file busy")
	case "target-missing":
		emit(11, "target-missing", "RAW_FILEDO_ENGLISH_MESSAGE missing")
	case "volume-full":
		emit(13, "volume-full", "RAW_FILEDO_ENGLISH_MESSAGE full")
	case "access-denied":
		emit(12, "access-denied", "RAW_FILEDO_ENGLISH_MESSAGE denied")
	case "protected-target":
		emit(12, "protected-target", "RAW_FILEDO_ENGLISH_MESSAGE protected")
	case "exists":
		emit(10, "exists", "RAW_FILEDO_ENGLISH_MESSAGE exists")
	case "cancelled":
		emit(16, "cancelled", "RAW_FILEDO_ENGLISH_MESSAGE cancelled")
	case "invalid-json":
		fmt.Println("not-json")
		os.Exit(0)
	case "crash":
		os.Exit(99)
	}
	emit(10, "bad-argument", "unknown mode")
}

func copySelf(t *testing.T, dst, cliVer string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, body, 0o755); err != nil {
		t.Fatal(err)
	}
	if cliVer != "" {
		if err := os.WriteFile(filepath.Join(filepath.Dir(dst), "fake-cli-version.txt"), []byte(cliVer), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dst
}

func writeMarker(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, MarkerName), []byte("carried"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func isolateDiscoveryEnv(t *testing.T) string {
	t.Helper()
	ResetCache()
	tmp := t.TempDir()
	t.Setenv(DisableEnv, "")
	t.Setenv(ExeOverrideEnv, "")
	t.Setenv(LegacyOverrideEnv, "")
	t.Setenv("PATH", filepath.Join(tmp, "empty-path"))
	t.Setenv("ProgramFiles", filepath.Join(tmp, "empty-pf"))
	t.Setenv("LOCALAPPDATA", tmp)
	t.Setenv(fakeNoHistEnv, "1")
	t.Setenv(fakeVersionEnv, "1.2")
	return tmp
}

// E1: Manifest parsing indexes families[].operations[] only (ignores commands[]),
// caches by (Exe, LastWriteTimeUtc, cliVersion), and skips optional nohist when absent.
func TestE1_ManifestCacheAndOptionalNohist(t *testing.T) {
	tmp := isolateDiscoveryEnv(t)
	logPath := filepath.Join(tmp, "calls.log")
	t.Setenv(fakeLogEnv, logPath)
	t.Setenv(fakeModeEnv, "ok")
	t.Setenv(fakeNoHistEnv, "0")

	exe := copySelf(t, filepath.Join(tmp, "bin", ExeName), "1.2")
	t.Setenv(ExeOverrideEnv, exe)

	rc1 := ResolveFor(context.Background(), "delete", "--yes", "--json")
	if !rc1.Available() {
		t.Fatalf("expected available copy, got %+v", rc1)
	}
	if rc1.Manifest.HasOperation("window-only") {
		t.Fatal("commands[] entry window-only must not be indexed as an engine operation")
	}
	if rc1.Manifest.SupportsNohist("delete") {
		t.Fatal("expected SupportsNohist(delete)=false when not advertised")
	}
	// Second resolve hits cache without re-running commands --json.
	rc2 := ResolveFor(context.Background(), "delete", "--yes", "--json")
	if !rc2.Available() {
		t.Fatalf("expected cached copy available, got %+v", rc2)
	}
	target := filepath.Join(tmp, "book")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Recycle(context.Background(), target); err != nil {
		t.Fatalf("Recycle failed: %v", err)
	}
	data, _ := os.ReadFile(logPath)
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	commandsCount := 0
	deleteLine := ""
	for _, l := range lines {
		if strings.HasPrefix(l, "commands:") {
			commandsCount++
		}
		if strings.HasPrefix(l, "delete|") {
			deleteLine = l
		}
	}
	if commandsCount != 1 {
		t.Errorf("expected exactly 1 commands --json probe (cached on 2nd call), got %d (%v)", commandsCount, lines)
	}
	if strings.Contains(deleteLine, "nohist") {
		t.Errorf("nohist must be omitted when not advertised: %s", deleteLine)
	}
	wantState := filepath.Join(tmp, "doc-html-translate", "filedo-state")
	if !strings.Contains(deleteLine, "state="+wantState) {
		t.Errorf("expected isolated FILEDO_STATE_DIR %q in %s", wantState, deleteLine)
	}
}

// E2: Hybrid resolution order (disable > DOCHT_FILEDO_EXE > DOCHT_FILEDO >
// shared vs carried tie-break for both nested and flat carried layouts).
func TestE2_HybridResolutionOrderAndTieBreak(t *testing.T) {
	tmp := isolateDiscoveryEnv(t)
	appDir := filepath.Join(tmp, "app")
	restore := SetExecutableForTest(func() (string, error) { return filepath.Join(appDir, "app.exe"), nil })
	t.Cleanup(restore)

	// Isolate offline discovery from the host PC's live registry/Program Files.
	restoreShared := SetSharedLookupForTest("")
	t.Cleanup(restoreShared)

	// Flat carried without marker is rejected.
	flatExe := copySelf(t, filepath.Join(appDir, ExeName), "1.3")
	rc := ResolveFor(context.Background(), "delete", "--yes", "--json")
	if rc.Available() || rc.Fallback != engineclient.FallbackMissingCarriedMarker {
		t.Fatalf("flat filedo.exe without marker: got available=%v fallback=%q", rc.Available(), rc.Fallback)
	}

	// Adding filedo.carried enables flat carried.
	writeMarker(t, appDir)
	rc = ResolveFor(context.Background(), "delete", "--yes", "--json")
	if !rc.Available() || !rc.Carried || rc.Exe != flatExe {
		t.Fatalf("flat carried with marker: got %+v", rc)
	}

	// Shared with lower version (1.2) loses to flat carried (1.3).
	sharedDir := filepath.Join(tmp, "shared")
	sharedExe := copySelf(t, filepath.Join(sharedDir, ExeName), "1.2")
	t.Setenv("PATH", sharedDir)
	restoreSharedWithExe := SetSharedLookupForTest(sharedExe)
	t.Cleanup(restoreSharedWithExe)
	rc = ResolveFor(context.Background(), "delete", "--yes", "--json")
	if !rc.Available() || !rc.Carried || rc.Exe != flatExe {
		t.Fatalf("expected newer flat carried (1.3) over shared (1.2), got %+v", rc)
	}

	// Shared with equal version (1.3) wins tie over flat carried (1.3).
	if err := os.WriteFile(filepath.Join(sharedDir, "fake-cli-version.txt"), []byte("1.3"), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(sharedExe, now, now)
	ResetCache()
	rc = ResolveFor(context.Background(), "delete", "--yes", "--json")
	if !rc.Available() || rc.Carried || rc.Exe != sharedExe {
		t.Fatalf("expected shared (1.3) to win tie over carried (1.3), got %+v", rc)
	}

	// Legacy override beats shared and carried.
	legacyExe := copySelf(t, filepath.Join(tmp, "legacy", ExeName), "1.2")
	t.Setenv(LegacyOverrideEnv, legacyExe)
	rc = ResolveFor(context.Background(), "delete", "--yes", "--json")
	if !rc.Available() || rc.Source != engineclient.SourceLegacyOverride || rc.Exe != legacyExe {
		t.Fatalf("expected legacy override to win, got %+v", rc)
	}

	// Primary override beats legacy override.
	primaryExe := copySelf(t, filepath.Join(tmp, "primary", ExeName), "1.2")
	t.Setenv(ExeOverrideEnv, primaryExe)
	rc = ResolveFor(context.Background(), "delete", "--yes", "--json")
	if !rc.Available() || rc.Source != engineclient.SourceEnvOverride || rc.Exe != primaryExe {
		t.Fatalf("expected primary override to win, got %+v", rc)
	}

	// Disable switch short-circuits everything (E14).
	t.Setenv(DisableEnv, "1")
	rc = ResolveFor(context.Background(), "delete", "--yes", "--json")
	if rc.Available() || rc.Source != engineclient.SourceDisabled {
		t.Fatalf("expected disabled source, got %+v", rc)
	}
	if CanRecycle(context.Background()) {
		t.Fatal("CanRecycle must be false when DOCHT_FILEDO_DISABLE=1")
	}
}

// E3: Exact fallback boundary matrix - engine/transport defects yield *FallbackErr,
// structured operational outcomes yield *OperationalErr with zero raw prose leaked.
func TestE3_FallbackBoundaryMatrix(t *testing.T) {
	tmp := isolateDiscoveryEnv(t)
	exe := copySelf(t, filepath.Join(tmp, "bin", ExeName), "1.2")
	t.Setenv(ExeOverrideEnv, exe)

	opCases := []struct {
		mode  string
		cause OpCause
	}{
		{"target-missing", CauseTargetMissing},
		{"file-in-use", CauseFileInUse},
		{"volume-full", CauseVolumeFull},
		{"access-denied", CauseAccessDenied},
		{"protected-target", CauseProtectedTarget},
		{"exists", CauseExists},
		{"cancelled", CauseCancelled},
	}
	for _, tc := range opCases {
		t.Run("op/"+tc.mode, func(t *testing.T) {
			t.Setenv(fakeModeEnv, tc.mode)
			target := filepath.Join(tmp, "op-"+tc.mode)
			if err := os.Mkdir(target, 0o755); err != nil {
				t.Fatal(err)
			}
			err := Recycle(context.Background(), target)
			var opErr *OperationalErr
			if !errors.As(err, &opErr) {
				t.Fatalf("expected *OperationalErr, got %T: %v", err, err)
			}
			if opErr.Cause != tc.cause {
				t.Errorf("cause = %q, want %q", opErr.Cause, tc.cause)
			}
			if strings.Contains(opErr.Error(), "RAW_FILEDO_ENGLISH_MESSAGE") {
				t.Errorf("raw FileDO message leaked: %q", opErr.Error())
			}
			if _, statErr := os.Stat(target); statErr != nil {
				t.Errorf("target should remain untouched on operational failure: %v", statErr)
			}
		})
	}

	for _, mode := range []string{"liar", "invalid-json", "crash"} {
		t.Run("fallback/"+mode, func(t *testing.T) {
			t.Setenv(fakeModeEnv, mode)
			target := filepath.Join(tmp, "fb-"+mode)
			if err := os.Mkdir(target, 0o755); err != nil {
				t.Fatal(err)
			}
			err := Recycle(context.Background(), target)
			var fbErr *FallbackErr
			if !errors.As(err, &fbErr) {
				t.Fatalf("expected *FallbackErr, got %T: %v", err, err)
			}
		})
	}

	// E14: DOCHT_FILEDO_DISABLE=1 returns *FallbackErr.
	t.Setenv(DisableEnv, "1")
	err := Recycle(context.Background(), filepath.Join(tmp, "disabled"))
	var fbErr *FallbackErr
	if !errors.As(err, &fbErr) || fbErr.Kind != string(engineclient.FallbackMissingExecutable) {
		t.Fatalf("disabled Recycle: got %T %v, want *FallbackErr(MissingExecutable)", err, err)
	}
}

// E4: Recycle passes isolated FILEDO_STATE_DIR and nohist when advertised.
func TestE4_RecycleStateIsolationAndNohist(t *testing.T) {
	tmp := isolateDiscoveryEnv(t)
	logPath := filepath.Join(tmp, "e4.log")
	t.Setenv(fakeLogEnv, logPath)
	t.Setenv(fakeModeEnv, "ok")
	t.Setenv(fakeNoHistEnv, "1")
	exe := copySelf(t, filepath.Join(tmp, "bin", ExeName), "1.2")
	t.Setenv(ExeOverrideEnv, exe)

	target := filepath.Join(tmp, "book")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Recycle(context.Background(), target); err != nil {
		t.Fatalf("Recycle failed: %v", err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("expected target deleted by fake FileDO, err=%v", err)
	}
	data, _ := os.ReadFile(logPath)
	logText := string(data)
	wantState := filepath.Join(tmp, "doc-html-translate", "filedo-state")
	if !strings.Contains(logText, "state="+wantState) {
		t.Errorf("expected isolated state %q in log:\n%s", wantState, logText)
	}
	if !strings.Contains(logText, "nohist") {
		t.Errorf("expected nohist passed when advertised:\n%s", logText)
	}
}

// Verify ValidateArgsHygiene permits Windows P:\ and p:/ absolute drive paths
// while still rejecting non-empty p:<secret> credentials on argv.
func TestPDrivePathAllowedInValidateArgsHygiene(t *testing.T) {
	for _, args := range [][]string{
		{"delete", `P:\DevCaches\temp\book`, "--yes", "--json"},
		{"delete", `p:/work/book`, "--yes", "--json"},
		{"--no-history", `P:\docs\secret.fd-sec`, "unsecure", "to", `P:\out`, "pe:DOCHT_FDSEC_SECRET", "-y"},
	} {
		if err := engineclient.ValidateArgsHygiene(args, nil); err != nil {
			t.Errorf("ValidateArgsHygiene(%v) unexpectedly rejected drive P: path: %v", args, err)
		}
	}
	if err := engineclient.ValidateArgsHygiene([]string{"unsecure", "p:hunter2"}, nil); !errors.Is(err, engineclient.ErrCredentialOnCommandLine) {
		t.Errorf("ValidateArgsHygiene(p:hunter2) = %v, want ErrCredentialOnCommandLine", err)
	}
}

func TestBulkOpsAndTierBReuse(t *testing.T) {
	tmp := isolateDiscoveryEnv(t)
	logPath := filepath.Join(tmp, "bulk.log")
	t.Setenv(ExeOverrideEnv, os.Args[0])
	t.Setenv(filedoenginetest.ModeEnv, "ok")
	t.Setenv(filedoenginetest.TierBEnv, "1")
	t.Setenv(filedoenginetest.NoHistEnv, "1")
	t.Setenv(filedoenginetest.LogEnv, logPath)
	t.Cleanup(ResetCache)

	srcDir := filepath.Join(tmp, "src")
	dstDir := filepath.Join(tmp, "dst")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		t.Fatal(err)
	}
	a := filepath.Join(srcDir, "a.txt")
	b := filepath.Join(srcDir, "b.txt")
	if err := os.WriteFile(a, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b, []byte("world!"), 0o644); err != nil {
		t.Fatal(err)
	}

	files, _, err := ListFiles(context.Background(), srcDir)
	if err != nil || len(files) != 2 {
		t.Fatalf("ListFiles = (%v, %v), want 2 files", files, err)
	}
	sz, err := DirSizes(context.Background(), srcDir)
	if err != nil || sz.Files != 2 || sz.Bytes != 11 {
		t.Fatalf("DirSizes = (%+v, %v), want {Files:2 Bytes:11}", sz, err)
	}
	if err := VerifySHA256(context.Background(), a, "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"); err != nil {
		t.Fatalf("VerifySHA256 match failed: %v", err)
	}
	if err := VerifySHA256(context.Background(), a, strings.Repeat("0", 64)); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("VerifySHA256 mismatch = %v, want ErrChecksumMismatch", err)
	}
	dstA := filepath.Join(dstDir, "a.txt")
	dstB := filepath.Join(dstDir, "b.txt")
	if err := CopyFile(context.Background(), a, dstA); err != nil {
		t.Fatalf("CopyFile a: %v", err)
	}
	if err := CopyFile(context.Background(), b, dstB); err != nil {
		t.Fatalf("CopyFile b: %v", err)
	}
	if err := DeleteFiles(context.Background(), []string{dstA, dstB}); err != nil {
		t.Fatalf("DeleteFiles: %v", err)
	}
	for _, p := range []string{dstA, dstB} {
		if _, statErr := os.Stat(p); !os.IsNotExist(statErr) {
			t.Errorf("%s should be deleted, err=%v", p, statErr)
		}
	}

	rawLog, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	pids := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(rawLog)), "\n") {
		if !strings.HasPrefix(line, "tierb|") {
			t.Errorf("expected tierb call, got %s", line)
		}
		for _, part := range strings.Split(line, "|") {
			if strings.HasPrefix(part, "pid=") {
				pids[part] = true
			}
		}
	}
	if len(pids) != 1 {
		t.Errorf("expected single Tier B process reused across bulk ops, got %v", pids)
	}
}

func TestBulkOpsFallbackAndLocalizedErrors(t *testing.T) {
	tmp := isolateDiscoveryEnv(t)
	t.Setenv(ExeOverrideEnv, os.Args[0])
	t.Setenv(filedoenginetest.TierBEnv, "0")
	t.Cleanup(ResetCache)

	f := filepath.Join(tmp, "f.txt")
	if err := os.WriteFile(f, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, mode := range []string{"liar", "invalid-json", "crash"} {
		t.Run("fallback/"+mode, func(t *testing.T) {
			ResetCache()
			t.Setenv(filedoenginetest.ModeEnv, mode)
			var fb *FallbackErr
			if mode == "liar" {
				if err := CopyFile(context.Background(), f, filepath.Join(tmp, "missing-dst.txt")); !errors.As(err, &fb) {
					t.Errorf("CopyFile(%s) = %T %v, want *FallbackErr", mode, err, err)
				}
				return
			}
			if _, _, err := ListFiles(context.Background(), tmp); !errors.As(err, &fb) {
				t.Errorf("ListFiles(%s) = %T %v, want *FallbackErr", mode, err, err)
			}
		})
	}

	ResetCache()
	t.Setenv(filedoenginetest.ModeEnv, "incomplete")
	var fb *FallbackErr
	if _, _, err := ListFiles(context.Background(), tmp); !errors.As(err, &fb) {
		t.Errorf("ListFiles(incomplete) = %T %v, want *FallbackErr", err, err)
	}
	if _, err := DirSizes(context.Background(), tmp); !errors.As(err, &fb) {
		t.Errorf("DirSizes(incomplete) = %T %v, want *FallbackErr", err, err)
	}

	t.Setenv(filedoenginetest.ModeEnv, "file-in-use")
	err := LocalizeOpErr(&OperationalErr{Cause: CauseFileInUse, ExitCode: 2, Reason: "file-in-use", Summary: "verb=delete reason=file-in-use"})
	var opErr *OperationalErr
	if !errors.As(err, &opErr) || opErr.Cause != CauseFileInUse {
		t.Fatalf("LocalizeOpErr lost *OperationalErr: %T %v", err, err)
	}
	if got := opErr.Localized("en"); !strings.Contains(got, "another program") {
		t.Errorf("en localized = %q", got)
	}
	if got := opErr.Localized("ru"); !strings.Contains(got, "другой программе") {
		t.Errorf("ru localized = %q", got)
	}
}
