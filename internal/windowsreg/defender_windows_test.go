//go:build windows

package windowsreg

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"runtime"
	"strings"
	"testing"
	"unicode/utf16"
	"unsafe"
)

func decodePowerShellUTF16LE(t *testing.T, encoded string) string {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatalf("base64 decode: %v", err)
	}
	if len(raw)%2 != 0 {
		t.Fatalf("utf16le byte length %d is odd", len(raw))
	}
	units := make([]uint16, len(raw)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(raw[i*2:])
	}
	return string(utf16.Decode(units))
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

func TestDefenderScriptEscapesSpecialChars(t *testing.T) {
	paths := []string{
		`C:\Users\O'Brien\Apps\$test\doc-html-ui.exe`,
		`C:\Users\Тест\doc-html-translate.exe`,
	}
	script := buildDefenderExclusionScript(paths)
	encoded := encodePowerShellUTF16LE(script)
	decoded := decodePowerShellUTF16LE(t, encoded)

	if decoded != script {
		t.Fatalf("round-trip mismatch:\ngot:  %q\nwant: %q", decoded, script)
	}
	if !strings.Contains(decoded, `'C:\Users\O''Brien\Apps\$test\doc-html-ui.exe'`) {
		t.Fatalf("single quote not escaped in script:\n%s", decoded)
	}
	if !strings.Contains(decoded, "Add-MpPreference -ExclusionPath $paths") {
		t.Fatalf("missing Add-MpPreference call:\n%s", decoded)
	}
}

func TestDefenderAddExclusionsFlow(t *testing.T) {
	orig := runElevatedPowerShell
	defer func() { runElevatedPowerShell = orig }()

	// 1. Empty input fails before invoking elevation.
	calls := 0
	runElevatedPowerShell = func(string) error {
		calls++
		return nil
	}
	if _, err := AddDefenderExclusions([]string{"", "   "}); err == nil || calls != 0 {
		t.Fatalf("expected error without calling elevation, got err=%v calls=%d", err, calls)
	}

	// 2. Success deduplicates case-insensitively and passes encoded script.
	var gotEncoded string
	runElevatedPowerShell = func(encoded string) error {
		calls++
		gotEncoded = encoded
		return nil
	}
	got, err := AddDefenderExclusions([]string{
		` C:\App\doc-html-ui.exe `,
		`c:\app\doc-html-ui.exe`,
		`C:\App\doc-html-translate.exe`,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 2 || got[0] != `C:\App\doc-html-ui.exe` || got[1] != `C:\App\doc-html-translate.exe` {
		t.Fatalf("normalized paths = %#v", got)
	}
	decoded := decodePowerShellUTF16LE(t, gotEncoded)
	if !strings.Contains(decoded, `'C:\App\doc-html-ui.exe'`) || !strings.Contains(decoded, `'C:\App\doc-html-translate.exe'`) {
		t.Fatalf("script missing expected paths:\n%s", decoded)
	}

	// 3. Cancellation propagates ErrDefenderCancelled.
	runElevatedPowerShell = func(string) error {
		return ErrDefenderCancelled
	}
	if _, err := AddDefenderExclusions([]string{`C:\App\doc-html-ui.exe`}); !errors.Is(err, ErrDefenderCancelled) {
		t.Fatalf("expected ErrDefenderCancelled, got %v", err)
	}

	// 4. Execution failure propagates error.
	boom := errors.New("Windows Defender command exited with code 1")
	runElevatedPowerShell = func(string) error {
		return boom
	}
	if _, err := AddDefenderExclusions([]string{`C:\App\doc-html-ui.exe`}); !errors.Is(err, boom) {
		t.Fatalf("expected %v, got %v", boom, err)
	}
}
