package resultviewer

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"doc-html-translate/internal/config"
)

const (
	fakeModeEnv = "RESULTVIEWER_FAKE_MODE"
	fakeLogEnv  = "RESULTVIEWER_FAKE_LOG"
)

func TestMain(m *testing.M) {
	if mode := os.Getenv(fakeModeEnv); mode != "" {
		os.Exit(runFakeViewer(mode, os.Args[1:]))
	}
	os.Exit(m.Run())
}

func runFakeViewer(mode string, args []string) int {
	if logPath := os.Getenv(fakeLogEnv); logPath != "" {
		f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err == nil {
			_, _ = fmt.Fprintln(f, strings.Join(args, "\t"))
			_ = f.Close()
		}
	}

	if len(args) >= 2 && args[0] == "commands" && args[1] == "--json" {
		fmt.Println(`{"cliVersion":"1.9","commands":[{"name":"commands"},{"name":"page status"},{"name":"page open"}]}`)
		return 0
	}

	if len(args) >= 3 && args[0] == "page" && args[1] == "status" && args[2] == "--json" {
		switch mode {
		case "ready-flat":
			fmt.Println(`{"available":true,"recordSchema":1}`)
			return 0
		default:
			fmt.Println(`{"schemaVersion":1,"status":"done","exitCode":0,"data":{"available":true,"recordSchema":1}}`)
			return 0
		}
	}

	if len(args) >= 2 && args[0] == "page" && args[1] == "open" {
		fmt.Println(`{"status":"done","data":{"shown":true}}`)
		return 0
	}

	return 10
}

func stubNoRegistry(t *testing.T) {
	t.Helper()
	orig := readRegistryCommand
	readRegistryCommand = func() (string, bool) { return "", false }
	t.Cleanup(func() { readRegistryCommand = orig })
}

func standInViewerPath(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return exe
}

func TestLocateOrderAndAbsoluteOnly(t *testing.T) {
	origReg := readRegistryCommand
	t.Cleanup(func() { readRegistryCommand = origReg })

	tmp := t.TempDir()
	customExe := filepath.Join(tmp, "custom", "FastMediaSorter_LITE.exe")
	regExe := filepath.Join(tmp, "reg dir", "FastMediaSorter_LITE.exe")
	for _, p := range []string{customExe, regExe} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("exe"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	readRegistryCommand = func() (string, bool) {
		return `"` + regExe + `" "%1"`, true
	}

	// Custom path wins over registry.
	got, src, reason := Locate(customExe)
	if got != customExe || src != "custom" || reason != ReasonNone {
		t.Fatalf("Locate(custom) = (%q, %q, %q), want custom", got, src, reason)
	}

	// Empty custom path falls back to registry.
	got, src, reason = Locate("")
	if got != regExe || src != "registry" || reason != ReasonNone {
		t.Fatalf("Locate('') = (%q, %q, %q), want registry", got, src, reason)
	}

	// Bare and relative names are rejected even if registry has an entry.
	for _, bad := range []string{"FastMediaSorter_LITE.exe", `.\FastMediaSorter_LITE.exe`, `sub\FastMediaSorter_LITE.exe`} {
		got, src, reason = Locate(bad)
		if got != "" || src != "" || reason != ReasonNotAbsolute {
			t.Errorf("Locate(%q) = (%q, %q, %q), want ReasonNotAbsolute", bad, got, src, reason)
		}
	}
	if runtime.GOOS == "windows" {
		got, _, reason = Locate(`\FastMediaSorter_LITE.exe`)
		if got != "" || reason != ReasonNotAbsolute {
			t.Errorf("Locate(drive-relative) = (%q, %q), want ReasonNotAbsolute", got, reason)
		}
	}

	// Unquoted registry value with spaces.
	readRegistryCommand = func() (string, bool) {
		return regExe + ` %1`, true
	}
	got, src, reason = Locate("")
	if got != regExe || src != "registry" || reason != ReasonNone {
		t.Fatalf("Locate(unquoted registry) = (%q, %q, %q), want %q", got, src, reason, regExe)
	}

	// Neither custom nor registry present.
	readRegistryCommand = func() (string, bool) { return "", false }
	got, _, reason = Locate(filepath.Join(tmp, "missing.exe"))
	if got != "" || reason != ReasonNotFound {
		t.Fatalf("Locate(missing) = (%q, %q), want ReasonNotFound", got, reason)
	}
}

func TestOpenResultStandInViewerSuccessAndArgs(t *testing.T) {
	stubNoRegistry(t)
	origProbeTimeout := probeTimeout
	probeTimeout = 30 * time.Second
	t.Cleanup(func() { probeTimeout = origProbeTimeout })
	exe := standInViewerPath(t)
	outDir := filepath.Join(t.TempDir(), "My Book & Co")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	indexPath := filepath.Join(outDir, "index.html")
	logPath := filepath.Join(t.TempDir(), "calls.log")

	for _, mode := range []string{"ready", "ready-flat"} {
		t.Run(mode, func(t *testing.T) {
			_ = os.Remove(logPath)
			t.Setenv(fakeModeEnv, mode)
			t.Setenv(fakeLogEnv, logPath)

			browserCalled := false
			outcome, err := OpenResult(context.Background(), outDir, indexPath, OpenOptions{
				OpenWith:   config.OpenWithViewer,
				ViewerPath: exe,
				Lang:       "en",
				BrowserOpen: func(string) error {
					browserCalled = true
					return nil
				},
			})
			if err != nil {
				t.Fatalf("OpenResult: %v", err)
			}
			if browserCalled {
				t.Fatal("browser fallback was called on ready viewer")
			}
			if outcome.Used != config.OpenWithViewer || outcome.FallbackMessage != "" || outcome.FallbackReason != ReasonNone {
				t.Fatalf("unexpected outcome: %+v", outcome)
			}

			raw, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
			if len(lines) != 3 {
				t.Fatalf("got %d invocations (%q), want 3 (commands, page status, page open)", len(lines), lines)
			}
			wantOpen := "page\topen\t--in\t" + outDir
			if lines[2] != wantOpen {
				t.Fatalf("page open args = %q, want %q", lines[2], wantOpen)
			}
		})
	}
}

func TestOpenResultFallbackCases(t *testing.T) {
	stubNoRegistry(t)
	exe := standInViewerPath(t)
	outDir := t.TempDir()
	indexPath := filepath.Join(outDir, "index.html")

	cases := []struct {
		name       string
		viewerPath string
		mode       string
		wantReason Reason
		wantCalls  int
	}{
		{name: "missing", viewerPath: filepath.Join(outDir, "missing.exe"), wantReason: ReasonNotFound},
		{name: "too-old", viewerPath: exe, mode: "too-old", wantReason: ReasonTooOld, wantCalls: 1},
		{name: "bad-manifest", viewerPath: exe, mode: "bad-manifest", wantReason: ReasonTooOld, wantCalls: 1},
		{name: "off", viewerPath: exe, mode: "off", wantReason: ReasonOff, wantCalls: 2},
		{name: "runtime-missing", viewerPath: exe, mode: "runtime-missing", wantReason: ReasonRuntimeMissing, wantCalls: 2},
		{name: "unsupported", viewerPath: exe, mode: "unsupported", wantReason: ReasonUnsupported, wantCalls: 2},
		{name: "busy", viewerPath: exe, mode: "busy", wantReason: ReasonBusy, wantCalls: 3},
		{name: "open-off", viewerPath: exe, mode: "open-off", wantReason: ReasonOff, wantCalls: 3},
		{name: "refused", viewerPath: exe, mode: "refused", wantReason: ReasonRefused, wantCalls: 3},
		{name: "exit2-asks-once", viewerPath: exe, mode: "exit2", wantReason: ReasonTimeout, wantCalls: 3},
		{name: "probe-timeout", viewerPath: exe, mode: "slow-probe", wantReason: ReasonTimeout, wantCalls: 1},
		{name: "open-timeout", viewerPath: exe, mode: "slow-open", wantReason: ReasonTimeout, wantCalls: 3},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			origOneshot := runOneshot
			origPageOpen := runPageOpen
			t.Cleanup(func() {
				runOneshot = origOneshot
				runPageOpen = origPageOpen
			})

			runOneshot = func(_ context.Context, _ string, args []string, _ time.Duration) ([]byte, bool, error) {
				calls = append(calls, strings.Join(args, "\t"))
				if len(args) >= 2 && args[0] == "commands" && args[1] == "--json" {
					switch tc.mode {
					case "too-old":
						return []byte(`{"cliVersion":"1.8","commands":[{"name":"commands"},{"name":"open"}]}`), false, nil
					case "bad-manifest":
						return []byte(`not-json`), false, nil
					case "slow-probe":
						return nil, true, context.DeadlineExceeded
					default:
						return []byte(`{"cliVersion":"1.9","commands":[{"name":"commands"},{"name":"page status"},{"name":"page open"}]}`), false, nil
					}
				}
				if len(args) >= 3 && args[0] == "page" && args[1] == "status" && args[2] == "--json" {
					switch tc.mode {
					case "off":
						return []byte(`{"status":"done","data":{"available":false,"reason":"off","recordSchema":1}}`), false, nil
					case "runtime-missing":
						return []byte(`{"status":"done","data":{"available":false,"reason":"runtime-missing","recordSchema":1}}`), false, nil
					case "unsupported":
						return []byte(`{"status":"done","data":{"available":false,"reason":"unsupported","recordSchema":1}}`), false, nil
					default:
						return []byte(`{"status":"done","data":{"available":true,"recordSchema":1}}`), false, nil
					}
				}
				return nil, false, fmt.Errorf("unexpected oneshot args: %v", args)
			}

			runPageOpen = func(_ context.Context, _, outputDir string, _ time.Duration) (int, string, bool, error) {
				calls = append(calls, strings.Join([]string{"page", "open", "--in", outputDir}, "\t"))
				switch tc.mode {
				case "busy":
					return 11, "Viewer is busy", false, nil
				case "open-off":
					return 11, "Page view is off", false, nil
				case "refused":
					return 10, "invalid folder", false, nil
				case "exit2":
					return 2, "", false, nil
				case "slow-open":
					return -1, "", true, nil
				default:
					return 0, `{"status":"done","data":{"shown":true}}`, false, nil
				}
			}

			var opened string
			outcome, err := OpenResult(context.Background(), outDir, indexPath, OpenOptions{
				OpenWith:   config.OpenWithViewer,
				ViewerPath: tc.viewerPath,
				Lang:       "en",
				BrowserOpen: func(target string) error {
					opened = target
					return nil
				},
			})
			if err != nil {
				t.Fatalf("OpenResult: %v", err)
			}
			if opened != indexPath {
				t.Fatalf("browser opened %q, want %q", opened, indexPath)
			}
			if outcome.Used != config.OpenWithBrowser {
				t.Errorf("Used = %q, want browser", outcome.Used)
			}
			if outcome.FallbackReason != tc.wantReason {
				t.Errorf("FallbackReason = %q, want %q", outcome.FallbackReason, tc.wantReason)
			}
			if strings.TrimSpace(outcome.FallbackMessage) == "" {
				t.Error("expected non-empty one-sentence FallbackMessage")
			}
			if len(calls) != tc.wantCalls {
				t.Errorf("invocations = %d, want %d (%q)", len(calls), tc.wantCalls, calls)
			}
		})
	}
}
