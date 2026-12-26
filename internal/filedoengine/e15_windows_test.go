//go:build windows

package filedoengine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"doc-html-translate/internal/engineclient"
)

// E15: Verify blocked/quarantined, corrupt/incompatible, missing (MSIX/x86),
// and missing-marker carried copies always yield *FallbackErr so hosts run
// their in-process fallback with zero reach loss.
func TestE15_BlockedCorruptAndMissingExeFallback(t *testing.T) {
	t.Run("blocked_start_error_classification", func(t *testing.T) {
		cases := []struct {
			errno uintptr
			want  engineclient.FallbackKind
		}{
			{2, engineclient.FallbackMissingExecutable},       // ERROR_FILE_NOT_FOUND
			{3, engineclient.FallbackMissingExecutable},       // ERROR_PATH_NOT_FOUND
			{5, engineclient.FallbackBlockedOrQuarantined},    // ERROR_ACCESS_DENIED
			{225, engineclient.FallbackBlockedOrQuarantined},  // ERROR_VIRUS_INFECTED
			{226, engineclient.FallbackBlockedOrQuarantined},  // ERROR_VIRUS_DELETED
			{740, engineclient.FallbackBlockedOrQuarantined},  // ERROR_ELEVATION_REQUIRED
			{786, engineclient.FallbackBlockedOrQuarantined},  // ERROR_ACCESS_DISABLED_NO_SAFER_UI_BY_POLICY
			{1260, engineclient.FallbackBlockedOrQuarantined}, // ERROR_ACCESS_DISABLED_BY_POLICY
			{193, engineclient.FallbackStartFailed},           // ERROR_BAD_EXE_FORMAT
		}
		for _, tc := range cases {
			got := engineclient.ClassifyStartError(syscall.Errno(tc.errno))
			if got != tc.want {
				t.Errorf("ClassifyStartError(errno %d) = %q, want %q", tc.errno, got, tc.want)
			}
			if !engineclient.ShouldFallback(got) {
				t.Errorf("ShouldFallback(%q) = false, want true", got)
			}
		}
	})

	assertAllReturnFallback := func(t *testing.T, workDir string) {
		t.Helper()
		ctx := context.Background()
		sample := filepath.Join(workDir, "sample.txt")
		dst := filepath.Join(workDir, "sample-copy.txt")
		if err := os.WriteFile(sample, []byte("keep-me"), 0o644); err != nil {
			t.Fatal(err)
		}

		calls := []struct {
			name string
			err  error
		}{
			{"Recycle", Recycle(ctx, sample)},
			{"DeleteFiles", DeleteFiles(ctx, []string{sample})},
			{"ListFiles", func() error { _, _, e := ListFiles(ctx, workDir); return e }()},
			{"DirSizes", func() error { _, e := DirSizes(ctx, workDir); return e }()},
			{"VerifySHA256", VerifySHA256(ctx, sample, "0000000000000000000000000000000000000000000000000000000000000000")},
			{"CopyFile", CopyFile(ctx, sample, dst)},
		}
		for _, call := range calls {
			var fbErr *FallbackErr
			var opErr *OperationalErr
			if errors.As(call.err, &opErr) {
				t.Errorf("%s returned *OperationalErr (%v), want *FallbackErr", call.name, opErr)
			}
			if !errors.As(call.err, &fbErr) {
				t.Errorf("%s returned %T (%v), want *FallbackErr", call.name, call.err, call.err)
			}
		}
		if _, err := os.Stat(sample); err != nil {
			t.Errorf("sample file must remain untouched on fallback errors: %v", err)
		}
	}

	t.Run("corrupt_or_incompatible_exe", func(t *testing.T) {
		tmp := isolateDiscoveryEnv(t)
		appDir := filepath.Join(tmp, "app")
		if err := os.MkdirAll(appDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(appDir, ExeName), []byte("not-a-windows-pe"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeMarker(t, appDir)

		restoreExe := SetExecutableForTest(func() (string, error) { return filepath.Join(appDir, "app.exe"), nil })
		t.Cleanup(restoreExe)
		restoreShared := SetSharedLookupForTest("")
		t.Cleanup(restoreShared)

		rc := ResolveFor(context.Background(), "delete", "--yes", "--json")
		if rc.Available() {
			t.Fatalf("corrupt exe must not resolve as available: %+v", rc)
		}
		if !engineclient.ShouldFallback(rc.Fallback) {
			t.Fatalf("corrupt exe fallback kind %q must permit fallback", rc.Fallback)
		}
		if CanRecycle(context.Background()) {
			t.Fatal("CanRecycle must be false for corrupt exe")
		}
		workDir := filepath.Join(tmp, "work")
		if err := os.MkdirAll(workDir, 0o755); err != nil {
			t.Fatal(err)
		}
		assertAllReturnFallback(t, workDir)
	})

	t.Run("msix_without_carried_or_shared", func(t *testing.T) {
		tmp := isolateDiscoveryEnv(t)
		appDir := filepath.Join(tmp, "msix-app")
		workDir := filepath.Join(tmp, "work")
		if err := os.MkdirAll(appDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(workDir, 0o755); err != nil {
			t.Fatal(err)
		}
		restoreExe := SetExecutableForTest(func() (string, error) { return filepath.Join(appDir, "app.exe"), nil })
		t.Cleanup(restoreExe)
		restoreShared := SetSharedLookupForTest("")
		t.Cleanup(restoreShared)

		rc := ResolveFor(context.Background(), "delete", "--yes", "--json")
		if rc.Available() || rc.Fallback != engineclient.FallbackMissingExecutable {
			t.Fatalf("empty app dir: got available=%v fallback=%q, want MissingExecutable", rc.Available(), rc.Fallback)
		}
		if CanRecycle(context.Background()) {
			t.Fatal("CanRecycle must be false without carried or shared FileDO")
		}
		assertAllReturnFallback(t, workDir)
	})

	t.Run("carried_without_marker", func(t *testing.T) {
		tmp := isolateDiscoveryEnv(t)
		appDir := filepath.Join(tmp, "unmarked-app")
		workDir := filepath.Join(tmp, "work")
		if err := os.MkdirAll(workDir, 0o755); err != nil {
			t.Fatal(err)
		}
		copySelf(t, filepath.Join(appDir, ExeName), "1.2")

		restoreExe := SetExecutableForTest(func() (string, error) { return filepath.Join(appDir, "app.exe"), nil })
		t.Cleanup(restoreExe)
		restoreShared := SetSharedLookupForTest("")
		t.Cleanup(restoreShared)

		rc := ResolveFor(context.Background(), "delete", "--yes", "--json")
		if rc.Available() || rc.Fallback != engineclient.FallbackMissingCarriedMarker {
			t.Fatalf("unmarked carried exe: got available=%v fallback=%q, want MissingCarriedMarker", rc.Available(), rc.Fallback)
		}
		if CanRecycle(context.Background()) {
			t.Fatal("CanRecycle must be false without filedo.carried marker")
		}
		sample := filepath.Join(workDir, "sample.txt")
		if err := os.WriteFile(sample, []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}
		err := Recycle(context.Background(), sample)
		var fbErr *FallbackErr
		if !errors.As(err, &fbErr) || fbErr.Kind != string(engineclient.FallbackMissingCarriedMarker) {
			t.Fatalf("Recycle without marker: got %T %v, want *FallbackErr(MissingCarriedMarker)", err, err)
		}
	})
}
