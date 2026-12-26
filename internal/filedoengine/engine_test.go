package filedoengine

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// TestEngineclientSHA256 verifies the vendored internal/engineclient snapshot
// matches internal/engineclient/engineclient.sha256 with no missing or extra .go files.
func TestEngineclientSHA256(t *testing.T) {
	dir := filepath.Join("..", "engineclient")
	raw, err := os.ReadFile(filepath.Join(dir, "engineclient.sha256"))
	if err != nil {
		t.Fatalf("read engineclient.sha256: %v", err)
	}
	expected := make(map[string]string)
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" {
			continue
		}
		parts := strings.Fields(line)
		if len(parts) != 2 {
			t.Fatalf("malformed checksum line: %q", line)
		}
		expected[parts[1]] = strings.ToLower(parts[0])
	}
	if len(expected) == 0 {
		t.Fatal("engineclient.sha256 is empty")
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir %s: %v", dir, err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") {
			continue
		}
		want, ok := expected[e.Name()]
		if !ok {
			t.Errorf("unlisted vendored .go file: %s", e.Name())
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatalf("read %s: %v", e.Name(), err)
		}
		sum := sha256.Sum256(data)
		got := hex.EncodeToString(sum[:])
		if got != want {
			t.Errorf("sha256 mismatch for %s: got %s, want %s", e.Name(), got, want)
		}
		delete(expected, e.Name())
	}
	if len(expected) > 0 {
		missing := make([]string, 0, len(expected))
		for k := range expected {
			missing = append(missing, k)
		}
		sort.Strings(missing)
		t.Errorf("missing vendored .go files: %v", missing)
	}
}

func TestStateDirIsolation(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("LOCALAPPDATA", tmp)
	want := filepath.Join(tmp, "doc-html-translate", "filedo-state")
	if got := StateDir(); got != want {
		t.Fatalf("StateDir() = %q, want %q", got, want)
	}
	if got := StateEnvEntry(); got != "FILEDO_STATE_DIR="+want {
		t.Fatalf("StateEnvEntry() = %q, want %q", got, "FILEDO_STATE_DIR="+want)
	}
}

func TestIsDisabled(t *testing.T) {
	for val, want := range map[string]bool{
		"":      false,
		"0":     false,
		"false": false,
		"no":    false,
		"1":     true,
		"true":  true,
		"TRUE":  true,
		" 1 ":   true,
	} {
		t.Setenv(DisableEnv, val)
		if got := IsDisabled(); got != want {
			t.Errorf("IsDisabled(%q) = %v, want %v", val, got, want)
		}
	}
}

func TestMapOpCause(t *testing.T) {
	cases := []struct {
		exit    int
		reason  string
		stopped bool
		want    OpCause
	}{
		{2, "file-in-use", false, CauseFileInUse},
		{2, "locked", false, CauseFileInUse},
		{16, "cancelled", false, CauseCancelled},
		{0, "", true, CauseCancelled},
		{12, "access-denied", false, CauseAccessDenied},
		{12, "protected-target", false, CauseProtectedTarget},
		{11, "target-missing", false, CauseTargetMissing},
		{13, "volume-full", false, CauseVolumeFull},
		{10, "exists", false, CauseExists},
		{1, "defect", false, CauseFailed},
		{11, "", false, CauseTargetMissing},
		{12, "", false, CauseAccessDenied},
		{13, "", false, CauseVolumeFull},
		{10, "", false, CauseExists},
	}
	for _, c := range cases {
		if got := MapOpCause(c.exit, c.reason, c.stopped); got != c.want {
			t.Errorf("MapOpCause(%d, %q, %v) = %q, want %q", c.exit, c.reason, c.stopped, got, c.want)
		}
	}
}
