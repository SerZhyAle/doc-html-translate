package pipeline

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"doc-html-translate/internal/config"
	"doc-html-translate/internal/logging"
	"doc-html-translate/internal/resultviewer"
)

const (
	pipelineViewerModeEnv = "PIPELINE_RESULTVIEWER_FAKE_MODE"
	pipelineViewerLogEnv  = "PIPELINE_RESULTVIEWER_FAKE_LOG"
)

func runFakeResultViewerIfAsked() {
	mode := os.Getenv(pipelineViewerModeEnv)
	if mode == "" {
		return
	}
	if logPath := os.Getenv(pipelineViewerLogEnv); logPath != "" {
		if f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
			_, _ = fmt.Fprintln(f, strings.Join(os.Args[1:], "\t"))
			_ = f.Close()
		}
	}
	args := os.Args[1:]
	if len(args) >= 2 && args[0] == "commands" && args[1] == "--json" {
		if mode == "too-old" {
			fmt.Println(`{"cliVersion":"1.8","commands":[{"name":"commands"}]}`)
		} else {
			fmt.Println(`{"cliVersion":"1.9","commands":[{"name":"commands"},{"name":"page status"},{"name":"page open"}]}`)
		}
		os.Exit(0)
	}
	if len(args) >= 3 && args[0] == "page" && args[1] == "status" && args[2] == "--json" {
		if mode == "off" {
			fmt.Println(`{"status":"done","data":{"available":false,"reason":"off","recordSchema":1}}`)
		} else {
			fmt.Println(`{"status":"done","data":{"available":true,"recordSchema":1}}`)
		}
		os.Exit(0)
	}
	if len(args) >= 2 && args[0] == "page" && args[1] == "open" {
		if mode == "busy" {
			fmt.Fprintln(os.Stderr, "Viewer is busy")
			os.Exit(11)
		}
		fmt.Println(`{"status":"done","data":{"shown":true}}`)
		os.Exit(0)
	}
	os.Exit(10)
}

func runWithViewerCapture(t *testing.T, s *pipelineSandbox, cfg config.Config) (code int, log string, browserTargets []string, err error) {
	t.Helper()
	orig := openResultFn
	openResultFn = func(ctx context.Context, outputDir, indexPath string, opts resultviewer.OpenOptions) (resultviewer.OpenOutcome, error) {
		opts.BrowserOpen = func(target string) error {
			browserTargets = append(browserTargets, target)
			return nil
		}
		return orig(ctx, outputDir, indexPath, opts)
	}
	t.Cleanup(func() { openResultFn = orig })

	var buf bytes.Buffer
	logging.StartRunLog(&buf)
	defer logging.StopRunLog()

	r := s.runner(cfg)
	r.cfg.NoOpen = cfg.NoOpen
	code, err = r.Run()
	return code, buf.String(), browserTargets, err
}

func TestPipelineOpensNewAndReusedResultInViewer(t *testing.T) {
	s := newPipelineSandbox(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(t.TempDir(), "viewer.log")
	t.Setenv(pipelineViewerModeEnv, "ready")
	t.Setenv(pipelineViewerLogEnv, logPath)

	in := s.input("book.txt", "First paragraph.\n\nSecond paragraph.\n")
	cfg := s.config(in)
	cfg.NoOpen = false
	cfg.OpenWith = config.OpenWithViewer
	cfg.ViewerPath = exe

	// New conversion opens in viewer.
	code, logText, browserTargets, runErr := runWithViewerCapture(t, s, cfg)
	if code != ExitOK || runErr != nil {
		t.Fatalf("new run: code=%d err=%v\nlog:\n%s", code, runErr, logText)
	}
	if len(browserTargets) != 0 {
		t.Fatalf("browser opened unexpectedly on new run: %v", browserTargets)
	}

	// Reused conversion also opens in viewer.
	code, logText, browserTargets, runErr = runWithViewerCapture(t, s, cfg)
	if code != ExitOK || runErr != nil {
		t.Fatalf("reused run: code=%d err=%v\nlog:\n%s", code, runErr, logText)
	}
	if len(browserTargets) != 0 {
		t.Fatalf("browser opened unexpectedly on reused run: %v", browserTargets)
	}

	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	wantOpen := "page\topen\t--in\t" + s.outputDir(in)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	openCount := 0
	for _, l := range lines {
		if l == wantOpen {
			openCount++
		}
	}
	if openCount != 2 {
		t.Fatalf("expected 2 page open invocations for %q, got %d (%q)", wantOpen, openCount, lines)
	}
}

func TestPipelineNoOpenWinsOverOpenWithViewer(t *testing.T) {
	s := newPipelineSandbox(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(t.TempDir(), "viewer.log")
	t.Setenv(pipelineViewerModeEnv, "ready")
	t.Setenv(pipelineViewerLogEnv, logPath)

	in := s.input("book.txt", "Hello world.\n")
	cfg := s.config(in)
	cfg.NoOpen = true
	cfg.OpenWith = config.OpenWithViewer
	cfg.ViewerPath = exe

	code, logText, browserTargets, runErr := runWithViewerCapture(t, s, cfg)
	if code != ExitOK || runErr != nil {
		t.Fatalf("code=%d err=%v\nlog:\n%s", code, runErr, logText)
	}
	if len(browserTargets) != 0 {
		t.Errorf("browser called under -noopen: %v", browserTargets)
	}
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Errorf("viewer invoked under -noopen")
	}
}

func TestPipelineViewerFallbackOpensBrowserAndLogsSentence(t *testing.T) {
	s := newPipelineSandbox(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(pipelineViewerModeEnv, "off")

	in := s.input("book.txt", "Hello world.\n")
	cfg := s.config(in)
	cfg.NoOpen = false
	cfg.OpenWith = config.OpenWithViewer
	cfg.ViewerPath = exe

	code, logText, browserTargets, runErr := runWithViewerCapture(t, s, cfg)
	if code != ExitOK || runErr != nil {
		t.Fatalf("code=%d err=%v\nlog:\n%s", code, runErr, logText)
	}
	wantIndex := filepath.Join(s.outputDir(in), "index.html")
	if len(browserTargets) != 1 || browserTargets[0] != wantIndex {
		t.Fatalf("browserTargets=%v, want [%s]", browserTargets, wantIndex)
	}
	if !strings.Contains(logText, "opened in the browser instead") {
		t.Errorf("run log missing fallback explanation sentence:\n%s", logText)
	}
}

// Done Criterion 4 & OCR-INVOCATION 1.3 Part 2 rule 2.2:
// A command line without -open-with opens the browser whatever is saved in the GUI launcher's ui-settings.json.
func TestImageCallWithoutOpenWithFlagOpensBrowserDespiteSavedLauncherSetting(t *testing.T) {
	s := newPipelineSandbox(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(t.TempDir(), "viewer.log")
	t.Setenv(pipelineViewerModeEnv, "ready")
	t.Setenv(pipelineViewerLogEnv, logPath)

	// Write a launcher ui-settings.json selecting the viewer in the sandboxed LOCALAPPDATA.
	settingsDir := filepath.Join(os.Getenv("LOCALAPPDATA"), "doc-html-translate")
	if err := os.MkdirAll(settingsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	settingsJSON := fmt.Sprintf(`{"openWith":"viewer","viewerPath":%q}`, exe)
	if err := os.WriteFile(filepath.Join(settingsDir, "ui-settings.json"), []byte(settingsJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	// Create a minimal PNG and invoke the OCR-INVOCATION section 1 image call without -open-with.
	imgPath := filepath.Join(s.dir, "photo.png")
	im := image.NewRGBA(image.Rect(0, 0, 2, 2))
	im.Set(0, 0, color.White)
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, im); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(imgPath, pngBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.ParseArgs([]string{"-ocr-lang", "eng", imgPath})
	if err != nil {
		t.Fatalf("ParseArgs: %v", err)
	}
	if cfg.OpenWith != config.OpenWithBrowser {
		t.Fatalf("OpenWith = %q, want browser", cfg.OpenWith)
	}

	code, logText, browserTargets, runErr := runWithViewerCapture(t, s, cfg)
	if code != ExitOK || runErr != nil {
		t.Fatalf("code=%d err=%v\nlog:\n%s", code, runErr, logText)
	}
	wantIndex := filepath.Join(s.outputDir(imgPath), "index.html")
	if len(browserTargets) != 1 || browserTargets[0] != wantIndex {
		t.Fatalf("browserTargets=%v, want [%s]", browserTargets, wantIndex)
	}
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Errorf("viewer was invoked despite omitting -open-with")
	}
}
