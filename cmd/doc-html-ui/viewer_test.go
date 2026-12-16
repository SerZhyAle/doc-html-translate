package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"doc-html-translate/internal/config"
	"doc-html-translate/internal/outputpath"
	"doc-html-translate/internal/resultviewer"
	"doc-html-translate/internal/windowsreg"
)

const (
	uiFakeViewerModeEnv = "UI_RESULTVIEWER_FAKE_MODE"
	uiFakeViewerLogEnv  = "UI_RESULTVIEWER_FAKE_LOG"
)

func runFakeViewerIfAsked() {
	mode := os.Getenv(uiFakeViewerModeEnv)
	if mode == "" {
		return
	}
	if logPath := os.Getenv(uiFakeViewerLogEnv); logPath != "" {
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
		switch mode {
		case "busy":
			fmt.Fprintln(os.Stderr, "Viewer is busy")
			os.Exit(11)
		case "exit2":
			os.Exit(2)
		default:
			fmt.Println(`{"status":"done","data":{"shown":true}}`)
			os.Exit(0)
		}
	}
	os.Exit(10)
}

func TestAssembleArgsViewerFlags(t *testing.T) {
	base := runRequest{
		Input:          `C:\books\book.epub`,
		SrcLang:        "en",
		DstLang:        "ru",
		SinglePage:     true,
		OllamaModel:    "gemma3:12b",
		OllamaParallel: "1",
		OllamaCtx:      "8192",
	}

	// Default and browser must emit neither -open-with nor -viewer-path.
	for _, ow := range []string{"", "browser"} {
		req := base
		req.OpenWith = ow
		req.ViewerPath = `C:\Apps\FastMediaSorter_LITE.exe`
		args := assembleArgs(req)
		joined := strings.Join(args, " ")
		if strings.Contains(joined, "-open-with") || strings.Contains(joined, "-viewer-path") {
			t.Errorf("openWith=%q emitted viewer flags: %v", ow, args)
		}
	}

	req := base
	req.OpenWith = config.OpenWithViewer
	req.ViewerPath = ` C:\Apps\FastMediaSorter_LITE.exe `
	args := assembleArgs(req)
	cfg, err := config.ParseArgs(args)
	if err != nil {
		t.Fatalf("ParseArgs(%v): %v", args, err)
	}
	if cfg.OpenWith != config.OpenWithViewer || cfg.ViewerPath != `C:\Apps\FastMediaSorter_LITE.exe` {
		t.Fatalf("parsed OpenWith=%q ViewerPath=%q", cfg.OpenWith, cfg.ViewerPath)
	}
}

func TestHandleViewerStatusWithStandIn(t *testing.T) {
	t.Cleanup(resultviewer.SetRegistryReaderForTest(func() (string, bool) { return "", false }))
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "missing.exe")

	cases := []struct {
		name      string
		path      string
		mode      string
		wantAvail bool
		wantWhy   resultviewer.Reason
	}{
		{"ready", exe, "ready", true, resultviewer.ReasonNone},
		{"off", exe, "off", false, resultviewer.ReasonOff},
		{"too-old", exe, "too-old", false, resultviewer.ReasonTooOld},
		{"missing", missing, "", false, resultviewer.ReasonNotFound},
		{"not-absolute", "FastMediaSorter_LITE.exe", "", false, resultviewer.ReasonNotAbsolute},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(uiFakeViewerModeEnv, tc.mode)
			body, _ := json.Marshal(map[string]string{"viewerPath": tc.path})
			req := httptest.NewRequest(http.MethodPost, "/api/viewer-status", strings.NewReader(string(body)))
			rec := httptest.NewRecorder()
			handleViewerStatus(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			var st resultviewer.Status
			if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if st.Available != tc.wantAvail || st.Reason != tc.wantWhy {
				t.Errorf("got Available=%v Reason=%q, want %v %q", st.Available, st.Reason, tc.wantAvail, tc.wantWhy)
			}
		})
	}
}

func TestOpenOutputWithViewerAndFallback(t *testing.T) {
	t.Cleanup(resultviewer.SetRegistryReaderForTest(func() (string, bool) { return "", false }))
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	in := filepath.Join(dir, "book.pdf")
	outDir := filepath.Join(dir, "book")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(outDir, "index.html")
	if err := os.WriteFile(index, []byte("<html></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := outputpath.WriteMarker(outDir, in); err != nil {
		t.Fatal(err)
	}

	var browserCalls []string
	prev := openTarget
	openTarget = func(target string) error {
		browserCalls = append(browserCalls, target)
		return nil
	}
	t.Cleanup(func() { openTarget = prev })

	// Ready viewer opens outputDir via stand-in and skips browser.
	logPath := filepath.Join(t.TempDir(), "calls.log")
	t.Setenv(uiFakeViewerModeEnv, "ready")
	t.Setenv(uiFakeViewerLogEnv, logPath)
	body, _ := json.Marshal(map[string]any{
		"input": in, "folder": false, "openWith": "viewer", "viewerPath": exe, "uiLang": "en",
	})
	rec := httptest.NewRecorder()
	handleOpenOutput(rec, httptest.NewRequest(http.MethodPost, "/api/open-output", strings.NewReader(string(body))))
	var okResp struct {
		OK              bool   `json:"ok"`
		Used            string `json:"used"`
		FallbackReason  string `json:"fallbackReason"`
		FallbackMessage string `json:"fallbackMessage"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &okResp); err != nil {
		t.Fatal(err)
	}
	if !okResp.OK || okResp.Used != "viewer" || okResp.FallbackMessage != "" {
		t.Fatalf("ready open-output = %+v", okResp)
	}
	if len(browserCalls) != 0 {
		t.Fatalf("browser called on ready viewer: %v", browserCalls)
	}

	// Folder button still opens folder in OS shell even when viewer is selected.
	folderBody, _ := json.Marshal(map[string]any{
		"input": in, "folder": true, "openWith": "viewer", "viewerPath": exe,
	})
	rec = httptest.NewRecorder()
	handleOpenOutput(rec, httptest.NewRequest(http.MethodPost, "/api/open-output", strings.NewReader(string(folderBody))))
	if len(browserCalls) != 1 || browserCalls[0] != outDir {
		t.Fatalf("folder open called %v, want [%s]", browserCalls, outDir)
	}

	// Fallback cases: missing, too-old, busy, off, exit 2.
	for _, tc := range []struct {
		name string
		path string
		mode string
		want string
	}{
		{"missing", filepath.Join(dir, "missing.exe"), "", "not-found"},
		{"too-old", exe, "too-old", "too-old"},
		{"busy", exe, "busy", "busy"},
		{"off", exe, "off", "off"},
		{"timeout", exe, "exit2", "timeout"},
	} {
		t.Run("fallback-"+tc.name, func(t *testing.T) {
			browserCalls = nil
			t.Setenv(uiFakeViewerModeEnv, tc.mode)
			fbBody, _ := json.Marshal(map[string]any{
				"input": in, "folder": false, "openWith": "viewer", "viewerPath": tc.path, "uiLang": "en",
			})
			rec := httptest.NewRecorder()
			handleOpenOutput(rec, httptest.NewRequest(http.MethodPost, "/api/open-output", strings.NewReader(string(fbBody))))
			var resp struct {
				OK              bool   `json:"ok"`
				Used            string `json:"used"`
				FallbackReason  string `json:"fallbackReason"`
				FallbackMessage string `json:"fallbackMessage"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}
			if !resp.OK || resp.Used != "browser" || resp.FallbackReason != tc.want || resp.FallbackMessage == "" {
				t.Fatalf("got %+v, want browser fallback %q with message", resp, tc.want)
			}
			if len(browserCalls) != 1 || browserCalls[0] != index {
				t.Fatalf("browserCalls=%v, want [%s]", browserCalls, index)
			}
		})
	}
}

func TestViewerChoiceDoesNotModifyWindowsAssociations(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	beforeHandler := windowsreg.HandlerStatus()
	beforeShell := windowsreg.ReadShellStatus()

	saveBody := `{"openWith":"viewer","viewerPath":"C:\\Apps\\FastMediaSorter_LITE.exe"}`
	rec := httptest.NewRecorder()
	handleSettings(rec, httptest.NewRequest(http.MethodPost, "/api/settings", strings.NewReader(saveBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/settings = %d", rec.Code)
	}

	probeBody := `{"viewerPath":"C:\\missing\\FastMediaSorter_LITE.exe"}`
	rec = httptest.NewRecorder()
	handleViewerStatus(rec, httptest.NewRequest(http.MethodPost, "/api/viewer-status", strings.NewReader(probeBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/viewer-status = %d", rec.Code)
	}

	afterHandler := windowsreg.HandlerStatus()
	afterShell := windowsreg.ReadShellStatus()
	if !reflect.DeepEqual(beforeHandler, afterHandler) || !reflect.DeepEqual(beforeShell, afterShell) {
		t.Fatalf("Windows associations changed: before=(%+v, %+v) after=(%+v, %+v)",
			beforeHandler, beforeShell, afterHandler, afterShell)
	}
}
