package ocr

import (
	"crypto/sha256"
	"encoding/hex"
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

func setupFakeOCREngine(t *testing.T, mode string) (tmp, logPath string) {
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

func TestOCRFileDOAndDisableParity(t *testing.T) {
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
				tmp, logPath = setupFakeOCREngine(t, "ok")
			}
			user, bundled := dataDirs(t)
			for _, d := range []string{user, bundled} {
				if err := os.MkdirAll(d, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			payload := []byte("fake rus traineddata bytes")
			sum := sha256.Sum256(payload)
			digest := packDigest{size: int64(len(payload)), sha256: hex.EncodeToString(sum[:])}

			rusPath := langFile(user, "rus")
			if err := os.WriteFile(rusPath, payload, 0o644); err != nil {
				t.Fatal(err)
			}
			engSrc := langFile(bundled, "eng")
			if err := os.WriteFile(engSrc, []byte("eng bytes"), 0o644); err != nil {
				t.Fatal(err)
			}

			// verifyPack match + mismatch
			if err := verifyPack(rusPath, digest); err != nil {
				t.Fatalf("verifyPack match: %v", err)
			}
			bad := digest
			bad.sha256 = strings.Repeat("a", 64)
			if err := verifyPack(rusPath, bad); !errors.Is(err, ErrPackMismatch) {
				t.Fatalf("verifyPack mismatch = %v, want ErrPackMismatch", err)
			}

			// copyInto / DataDirFor staging
			dir, err := DataDirFor("rus+eng")
			if err != nil || dir != user {
				t.Fatalf("DataDirFor = (%q, %v), want (%q, nil)", dir, err, user)
			}
			if _, err := os.Stat(langFile(user, "eng")); err != nil {
				t.Fatalf("staged eng pack missing: %v", err)
			}

			// Remove downloaded pack
			if err := Remove("rus"); err != nil {
				t.Fatalf("Remove(rus): %v", err)
			}
			if _, err := os.Stat(rusPath); !os.IsNotExist(err) {
				t.Fatalf("rus pack should be removed, err=%v", err)
			}

			if !disable {
				data, err := os.ReadFile(logPath)
				if err != nil {
					t.Fatalf("fake FileDO was not invoked: %v", err)
				}
				text := string(data)
				for _, want := range []string{"hash ", "copy ", "delete ", "nohist", "state=" + filepath.Join(tmp, "doc-html-translate", "filedo-state")} {
					if !strings.Contains(text, want) {
						t.Errorf("expected %q in log:\n%s", want, text)
					}
				}
			}
		})
	}
}

func TestOCRFileDONoFallbackOnOperationalError(t *testing.T) {
	for _, tc := range []struct {
		mode  string
		cause filedoengine.OpCause
	}{
		{"file-in-use", filedoengine.CauseFileInUse},
		{"cancelled", filedoengine.CauseCancelled},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			setupFakeOCREngine(t, tc.mode)
			user, bundled := dataDirs(t)
			for _, d := range []string{user, bundled} {
				if err := os.MkdirAll(d, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			payload := []byte("rus payload")
			sum := sha256.Sum256(payload)
			digest := packDigest{size: int64(len(payload)), sha256: hex.EncodeToString(sum[:])}
			rusPath := langFile(user, "rus")
			if err := os.WriteFile(rusPath, payload, 0o644); err != nil {
				t.Fatal(err)
			}
			engSrc := langFile(bundled, "eng")
			if err := os.WriteFile(engSrc, []byte("eng bytes"), 0o644); err != nil {
				t.Fatal(err)
			}

			var opErr *filedoengine.OperationalErr
			// Remove must not fall back
			rerr := Remove("rus")
			if !errors.As(rerr, &opErr) || opErr.Cause != tc.cause {
				t.Fatalf("Remove err = %T %v, want *OperationalErr(%s)", rerr, rerr, tc.cause)
			}
			if txt := ErrorText(rerr, "en"); strings.Contains(txt, filedoenginetest.RawProse) || txt == "" {
				t.Errorf("bad localized en text: %q", txt)
			}
			if txt := ErrorText(rerr, "ru"); strings.Contains(txt, filedoenginetest.RawProse) || txt == "" {
				t.Errorf("bad localized ru text: %q", txt)
			}
			if _, statErr := os.Stat(rusPath); statErr != nil {
				t.Errorf("rus pack must NOT be deleted by fallback on %s: %v", tc.mode, statErr)
			}

			// verifyPack must not fall back
			verr := verifyPack(rusPath, digest)
			if !errors.As(verr, &opErr) || opErr.Cause != tc.cause {
				t.Fatalf("verifyPack err = %T %v, want *OperationalErr(%s)", verr, verr, tc.cause)
			}
			if strings.Contains(verr.Error(), filedoenginetest.RawProse) {
				t.Errorf("raw FileDO prose leaked from verifyPack: %q", verr.Error())
			}

			// copyInto must not fall back
			cerr := copyInto(user, engSrc)
			if !errors.As(cerr, &opErr) || opErr.Cause != tc.cause {
				t.Fatalf("copyInto err = %T %v, want *OperationalErr(%s)", cerr, cerr, tc.cause)
			}
			if strings.Contains(cerr.Error(), filedoenginetest.RawProse) {
				t.Errorf("raw FileDO prose leaked from copyInto: %q", cerr.Error())
			}
			if _, statErr := os.Stat(langFile(user, "eng")); !os.IsNotExist(statErr) {
				t.Errorf("eng pack must NOT be copied by fallback on %s: err=%v", tc.mode, statErr)
			}
		})
	}
}
