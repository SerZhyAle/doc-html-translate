package assets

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

func setupFakeAssetsEngine(t *testing.T, mode, tierB string) (tmp, logPath string) {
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
	t.Setenv(filedoenginetest.TierBEnv, tierB)
	t.Setenv(filedoenginetest.LogEnv, logPath)
	t.Setenv(filedoenginetest.NoHistEnv, "1")
	return tmp, logPath
}

func TestCopyFileTierBReuseAndDisableParity(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("engineclient is Windows only")
	}
	for _, tc := range []struct {
		name    string
		disable bool
		tierB   string
	}{
		{"fake-tierb", false, "1"},
		{"disabled-fallback", true, "0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var tmp, logPath string
			if tc.disable {
				filedoengine.ResetCache()
				t.Cleanup(filedoengine.ResetCache)
				tmp = t.TempDir()
				t.Setenv("LOCALAPPDATA", tmp)
				t.Setenv(filedoengine.DisableEnv, "1")
				t.Setenv(filedoengine.ExeOverrideEnv, os.Args[0])
			} else {
				tmp, logPath = setupFakeAssetsEngine(t, "ok", tc.tierB)
			}
			src, out := filepath.Join(tmp, "src"), filepath.Join(tmp, "out")
			if err := os.MkdirAll(src, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(out, 0o755); err != nil {
				t.Fatal(err)
			}
			for name, body := range map[string]string{"a.png": "AAA", "b.png": "BBB"} {
				if err := os.WriteFile(filepath.Join(src, name), []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
				if err := copyFile(filepath.Join(src, name), filepath.Join(out, name)); err != nil {
					t.Fatalf("copyFile(%s): %v", name, err)
				}
				got, err := os.ReadFile(filepath.Join(out, name))
				if err != nil || string(got) != body {
					t.Fatalf("copied %s = %q (%v), want %q", name, got, err, body)
				}
			}
			if !tc.disable {
				data, err := os.ReadFile(logPath)
				if err != nil {
					t.Fatalf("fake FileDO was not invoked: %v", err)
				}
				lines := strings.Split(strings.TrimSpace(string(data)), "\n")
				if len(lines) != 2 {
					t.Fatalf("expected 2 copy lines, got %d:\n%s", len(lines), data)
				}
				pids := map[string]bool{}
				for _, l := range lines {
					if !strings.HasPrefix(l, "tierb|") {
						t.Errorf("expected Tier B call, got %s", l)
					}
					for _, part := range strings.Split(l, "|") {
						if strings.HasPrefix(part, "pid=") {
							pids[part] = true
						}
					}
					if !strings.Contains(l, "nohist") {
						t.Errorf("expected nohist in %s", l)
					}
				}
				if len(pids) != 1 {
					t.Errorf("expected single reused Tier B process, got pids=%v", pids)
				}
			}
		})
	}
}

func TestCopyFileNoFallbackOnOperationalError(t *testing.T) {
	for _, tc := range []struct {
		mode  string
		cause filedoengine.OpCause
	}{
		{"file-in-use", filedoengine.CauseFileInUse},
		{"cancelled", filedoengine.CauseCancelled},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			tmp, _ := setupFakeAssetsEngine(t, tc.mode, "0")
			src := filepath.Join(tmp, "a.png")
			dst := filepath.Join(tmp, "b.png")
			if err := os.WriteFile(src, []byte("PNG"), 0o644); err != nil {
				t.Fatal(err)
			}
			err := copyFile(src, dst)
			var opErr *filedoengine.OperationalErr
			if !errors.As(err, &opErr) || opErr.Cause != tc.cause {
				t.Fatalf("copyFile err = %T %v, want *OperationalErr(%s)", err, err, tc.cause)
			}
			if strings.Contains(err.Error(), filedoenginetest.RawProse) {
				t.Errorf("raw FileDO prose leaked: %q", err.Error())
			}
			if _, statErr := os.Stat(dst); !os.IsNotExist(statErr) {
				t.Errorf("destination must NOT be written by fallback on %s: err=%v", tc.mode, statErr)
			}
		})
	}
}
