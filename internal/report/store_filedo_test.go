package report

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"doc-html-translate/internal/filedoengine"
	"doc-html-translate/internal/filedoengine/filedoenginetest"
)

func TestMain(m *testing.M) {
	filedoenginetest.RunIfFake()
	os.Exit(m.Run())
}

func setupFakeEngine(t *testing.T, mode string) (tmp, logPath string) {
	t.Helper()
	if runtime.GOOS != "windows" {
		t.Skip("engineclient is Windows only")
	}
	filedoengine.ResetCache()
	t.Cleanup(filedoengine.ResetCache)
	tmp = t.TempDir()
	logPath = filepath.Join(tmp, "filedo.log")
	t.Setenv("LOCALAPPDATA", tmp)
	t.Setenv(filedoengine.DisableEnv, "")
	t.Setenv(filedoengine.ExeOverrideEnv, os.Args[0])
	t.Setenv(filedoenginetest.ModeEnv, mode)
	t.Setenv(filedoenginetest.LogEnv, logPath)
	t.Setenv(filedoenginetest.NoHistEnv, "1")
	return tmp, logPath
}

func TestTrimAndClearLogsFileDOAndDisableParity(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("engineclient is Windows only")
	}
	for _, disable := range []bool{false, true} {
		name := "fake-filedo"
		if disable {
			name = "disabled-fallback"
		}
		t.Run(name, func(t *testing.T) {
			var tmp, logPath string
			if disable {
				filedoengine.ResetCache()
				t.Cleanup(filedoengine.ResetCache)
				tmp = t.TempDir()
				t.Setenv("LOCALAPPDATA", tmp)
				t.Setenv(filedoengine.DisableEnv, "1")
				t.Setenv(filedoengine.ExeOverrideEnv, os.Args[0])
			} else {
				tmp, logPath = setupFakeEngine(t, "ok")
			}
			names := writeLogs(t, 25, 16)
			removed, err := Trim()
			if err != nil || removed != 5 {
				t.Fatalf("Trim = (%d, %v), want (5, nil)", removed, err)
			}
			left, err := os.ReadDir(LogsDir())
			if err != nil || len(left) != MaxLogFiles {
				t.Fatalf("after Trim: %d left, err=%v", len(left), err)
			}
			for _, gone := range names[:5] {
				if _, err := os.Stat(filepath.Join(LogsDir(), gone)); !os.IsNotExist(err) {
					t.Errorf("oldest log %s survived", gone)
				}
			}
			if err := ClearLogs(); err != nil {
				t.Fatalf("ClearLogs: %v", err)
			}
			left, err = os.ReadDir(LogsDir())
			if err != nil || len(left) != 0 {
				t.Fatalf("after ClearLogs: %d left, err=%v", len(left), err)
			}
			if !disable {
				data, err := os.ReadFile(logPath)
				if err != nil {
					t.Fatalf("fake FileDO was not invoked: %v", err)
				}
				text := string(data)
				if !strings.Contains(text, "list ") || !strings.Contains(text, "delete ") {
					t.Errorf("expected list and delete calls in:\n%s", text)
				}
				wantState := filepath.Join(tmp, "doc-html-translate", "filedo-state")
				if !strings.Contains(text, "state="+wantState) {
					t.Errorf("expected isolated state %q in:\n%s", wantState, text)
				}
			}
		})
	}
}

func TestTrimAndClearLogsFileDONoFallbackOnOperationalError(t *testing.T) {
	for _, tc := range []struct {
		mode  string
		cause filedoengine.OpCause
	}{
		{"file-in-use", filedoengine.CauseFileInUse},
		{"cancelled", filedoengine.CauseCancelled},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			setupFakeEngine(t, "ok")
			writeLogs(t, 25, 16)
			t.Setenv(filedoenginetest.ModeEnv, tc.mode)

			_, _, lerr := listLogFiles()
			var opErr *filedoengine.OperationalErr
			if !errors.As(lerr, &opErr) || opErr.Cause != tc.cause {
				t.Fatalf("listLogFiles err = %T %v, want *OperationalErr(%s)", lerr, lerr, tc.cause)
			}
			if strings.Contains(lerr.Error(), filedoenginetest.RawProse) {
				t.Errorf("raw FileDO prose leaked from listLogFiles: %q", lerr.Error())
			}

			// Allow list via fallback-only override so delete hits operational failure directly.
			oldList := listDirFiles
			listDirFiles = func(_ context.Context, _ string) ([]filedoengine.FileEntry, []string, error) {
				return nil, nil, &filedoengine.FallbackErr{Kind: "MissingExecutable"}
			}
			t.Cleanup(func() { listDirFiles = oldList })

			removed, terr := Trim()
			if !errors.As(terr, &opErr) || opErr.Cause != tc.cause || removed != 0 {
				t.Fatalf("Trim = (%d, %v), want (0, *OperationalErr(%s))", removed, terr, tc.cause)
			}
			if strings.Contains(terr.Error(), filedoenginetest.RawProse) {
				t.Errorf("raw FileDO prose leaked from Trim: %q", terr.Error())
			}
			cerr := ClearLogs()
			if !errors.As(cerr, &opErr) || opErr.Cause != tc.cause {
				t.Fatalf("ClearLogs err = %T %v, want *OperationalErr(%s)", cerr, cerr, tc.cause)
			}
			if strings.Contains(cerr.Error(), filedoenginetest.RawProse) {
				t.Errorf("raw FileDO prose leaked from ClearLogs: %q", cerr.Error())
			}
			left, err := os.ReadDir(LogsDir())
			if err != nil || len(left) != 25 {
				t.Fatalf("logs must NOT be removed by fallback on %s: %d left (err=%v)", tc.mode, len(left), err)
			}
		})
	}
}
