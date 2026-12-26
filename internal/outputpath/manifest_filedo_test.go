package outputpath

import (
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

func TestManifestFileDOAndDisableParity(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("engineclient is Windows only")
	}
	for _, tc := range []struct {
		name    string
		disable bool
	}{
		{"fake-filedo", false},
		{"disabled-fallback", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var tmp, logPath string
			if tc.disable {
				filedoengine.ResetCache()
				t.Cleanup(filedoengine.ResetCache)
				tmp = t.TempDir()
				t.Setenv(filedoengine.DisableEnv, "1")
				t.Setenv(filedoengine.ExeOverrideEnv, os.Args[0])
			} else {
				tmp, logPath = setupFakeEngine(t, "ok")
			}
			dir := filepath.Join(tmp, "book")
			write(t, filepath.Join(dir, MarkerName), `{"tool":"doc-html-translate"}`)
			write(t, filepath.Join(dir, LockName), "1\n")
			write(t, filepath.Join(dir, "index.html"), "gen")
			write(t, filepath.Join(dir, "sub", "page_001.html"), "p1")
			write(t, filepath.Join(dir, "notes.txt"), "keep")
			if err := WriteManifest(dir, []string{"index.html", "sub/page_001.html", "missing.html"}); err != nil {
				t.Fatal(err)
			}
			if err := RemoveOwned(dir); err != nil {
				t.Fatalf("RemoveOwned: %v", err)
			}
			for _, gone := range []string{"index.html", "sub/page_001.html", "sub", MarkerName, ManifestName, LockName} {
				if _, err := os.Stat(filepath.Join(dir, gone)); !os.IsNotExist(err) {
					t.Errorf("%s should be removed, err=%v", gone, err)
				}
			}
			if _, err := os.Stat(filepath.Join(dir, "notes.txt")); err != nil {
				t.Errorf("user file notes.txt removed: %v", err)
			}
			if !tc.disable {
				data, err := os.ReadFile(logPath)
				if err != nil {
					t.Fatalf("fake FileDO was not invoked: %v", err)
				}
				text := string(data)
				wantState := filepath.Join(tmp, "doc-html-translate", "filedo-state")
				if !strings.Contains(text, "state="+wantState) {
					t.Errorf("expected isolated state %q in %s", wantState, text)
				}
				if !strings.Contains(text, "nohist") {
					t.Errorf("expected nohist in %s", text)
				}
			}
		})
	}
}

func TestManifestFileDONoFallbackOnOperationalError(t *testing.T) {
	for _, tc := range []struct {
		mode  string
		cause filedoengine.OpCause
	}{
		{"file-in-use", filedoengine.CauseFileInUse},
		{"cancelled", filedoengine.CauseCancelled},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			tmp, _ := setupFakeEngine(t, tc.mode)
			dir := filepath.Join(tmp, "book")
			write(t, filepath.Join(dir, MarkerName), `{"tool":"doc-html-translate"}`)
			write(t, filepath.Join(dir, "index.html"), "gen")
			if err := WriteManifest(dir, []string{"index.html"}); err != nil {
				t.Fatal(err)
			}
			err := RemoveOwned(dir)
			var opErr *filedoengine.OperationalErr
			if !errors.As(err, &opErr) || opErr.Cause != tc.cause {
				t.Fatalf("RemoveOwned err = %T %v, want *OperationalErr(%s)", err, err, tc.cause)
			}
			if strings.Contains(err.Error(), filedoenginetest.RawProse) {
				t.Errorf("raw FileDO prose leaked: %q", err.Error())
			}
			if _, statErr := os.Stat(filepath.Join(dir, "index.html")); statErr != nil {
				t.Errorf("owned file must NOT be removed by fallback on %s: %v", tc.mode, statErr)
			}
			if _, statErr := os.Stat(filepath.Join(dir, MarkerName)); statErr != nil {
				t.Errorf("marker must NOT be removed by fallback on %s: %v", tc.mode, statErr)
			}
		})
	}
}
