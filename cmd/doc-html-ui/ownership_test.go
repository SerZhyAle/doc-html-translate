package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"doc-html-translate/internal/config"
	"doc-html-translate/internal/filedoengine"
	"doc-html-translate/internal/filedoengine/filedoenginetest"
	"doc-html-translate/internal/outputpath"
)

const (
	fakeUIFileDOEnv    = "DOCHT_UI_FAKE_FILEDO"
	fakeUIFileDOLogEnv = "DOCHT_UI_FAKE_FILEDO_LOG"
)

func runFakeFileDOIfAsked() {
	filedoenginetest.RunIfFake()
	if len(os.Args) >= 3 && os.Args[1] == "commands" && os.Args[2] == "--json" {
		if os.Getenv(fakeUIFileDOEnv) != "" {
			fmt.Println(`{"schemaVersion":1,"product":"FileDO","exe":"filedo.exe","cliVersion":"1.2","families":[{"name":"target-first","exe":"filedo.exe","operations":[{"name":"delete","options":["--yes","--json","nohist"],"supportsJson":true,"exitCodes":[0,1,2,10,11,12,13,14,15,16]}]}]}`)
			os.Exit(0)
		}
		return
	}
	mode := os.Getenv(fakeUIFileDOEnv)
	if mode == "" {
		return
	}
	if len(os.Args) < 3 || os.Args[1] != "delete" {
		os.Exit(10)
	}
	if logPath := os.Getenv(fakeUIFileDOLogEnv); logPath != "" {
		_ = os.WriteFile(logPath, []byte(fmt.Sprintf("state=%s|args=%s", os.Getenv("FILEDO_STATE_DIR"), strings.Join(os.Args[1:], " "))), 0o600)
	}
	if mode == "ok" {
		if err := os.RemoveAll(os.Args[2]); err != nil {
			os.Exit(12)
		}
		fmt.Println(`{"schemaVersion":1,"command":"delete","status":"done","verdict":"Done","exitCode":0,"reason":""}`)
		os.Exit(0)
	}
	os.Exit(10)
}

func postJSON(t *testing.T, h http.HandlerFunc, body map[string]any) map[string]any {
	t.Helper()
	data, _ := json.Marshal(body)
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(data))))
	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v (body %q)", err, rec.Body.String())
	}
	return resp
}

// A folder that merely shares the book's name and holds an index.html (a saved website,
// the user's own notes) used to be deleted by "delete previous result" with one confirm.
func TestDeleteOutputRefusesFolderItDoesNotOwn(t *testing.T) {
	dir := t.TempDir()
	site := filepath.Join(dir, "book")
	if err := os.MkdirAll(site, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(site, "index.html"), []byte("<html>my site</html>"), 0o644); err != nil {
		t.Fatal(err)
	}

	resp := postJSON(t, handleDeleteOutput, map[string]any{"input": filepath.Join(dir, "book.pdf"), "output": ""})
	if resp["ok"] == true {
		t.Fatal("delete-output removed a folder the converter does not own")
	}
	if _, err := os.Stat(filepath.Join(site, "index.html")); err != nil {
		t.Fatalf("foreign folder damaged: %v", err)
	}
}

func TestDeleteOutputRemovesOwnResult(t *testing.T) {
	t.Setenv(filedoengine.DisableEnv, "1")
	dir := t.TempDir()
	input := filepath.Join(dir, "book.pdf")
	out := filepath.Join(dir, "book")
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "index.html"), []byte("<html></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := outputpath.WriteMarker(out, input); err != nil {
		t.Fatal(err)
	}

	if resp := postJSON(t, handleDeleteOutput, map[string]any{"input": input, "output": ""}); resp["ok"] != true {
		t.Fatalf("own result not deleted: %v", resp)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("output still present: %v", err)
	}
}

// The window's delete goes to the Recycle Bin through filedo/engineclient, and
// falls back to os.RemoveAll ONLY on the 7 engine/transport FallbackErr kinds (rule 16).
func TestRemoveResultFallsBack(t *testing.T) {
	old := recycleResult
	t.Cleanup(func() { recycleResult = old })
	fallbackKinds := []string{
		"MissingExecutable",
		"MissingCarriedMarker",
		"BlockedOrQuarantined",
		"StartFailed",
		"UnsupportedVerbOrOption",
		"InvalidOutput",
		"EngineCrashBeforeMutation",
	}
	for _, kind := range fallbackKinds {
		recycleResult = func(context.Context, string) error {
			return &filedoengine.FallbackErr{Kind: kind, Summary: "verb=delete fallback=" + kind}
		}
		dir := filepath.Join(t.TempDir(), "book")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := removeResult(context.Background(), dir); err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("%s: the folder is still there", kind)
		}
	}
	recycled := false
	recycleResult = func(context.Context, string) error { recycled = true; return nil }
	kept := t.TempDir()
	if err := removeResult(context.Background(), kept); err != nil || !recycled {
		t.Fatalf("recycle not used: %v", err)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Fatal("the folder was deleted here although FileDO took it")
	}
}

// E3: Structured operational failures MUST NOT fall back to os.RemoveAll, and
// handleDeleteOutput must return a safe localized cause with zero raw FileDO prose.
func TestRemoveResultNeverFallsBackOnOperationalFailure(t *testing.T) {
	old := recycleResult
	t.Cleanup(func() { recycleResult = old })
	cases := []struct {
		cause     filedoengine.OpCause
		exit      int
		reason    string
		wantCause string
	}{
		{filedoengine.CauseTargetMissing, 11, "target-missing", "missing"},
		{filedoengine.CauseFileInUse, 2, "file-in-use", "busy"},
		{filedoengine.CauseVolumeFull, 13, "volume-full", "full"},
		{filedoengine.CauseAccessDenied, 12, "access-denied", "denied"},
		{filedoengine.CauseProtectedTarget, 12, "protected-target", "denied"},
		{filedoengine.CauseExists, 10, "exists", "failed"},
		{filedoengine.CauseCancelled, 16, "cancelled", "cancelled"},
	}
	for _, tc := range cases {
		t.Run(string(tc.cause), func(t *testing.T) {
			recycleResult = func(context.Context, string) error {
				return &filedoengine.OperationalErr{
					Cause:    tc.cause,
					ExitCode: tc.exit,
					Reason:   tc.reason,
					Summary:  "verb=delete reason=" + tc.reason,
				}
			}
			dir := t.TempDir()
			input := filepath.Join(dir, "book.pdf")
			out := filepath.Join(dir, "book")
			if err := os.MkdirAll(out, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(out, "index.html"), []byte("<html></html>"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := outputpath.WriteMarker(out, input); err != nil {
				t.Fatal(err)
			}
			resp := postJSON(t, handleDeleteOutput, map[string]any{"input": input, "output": ""})
			if resp["ok"] == true {
				t.Fatalf("expected ok=false for %s, got %v", tc.cause, resp)
			}
			if resp["cause"] != tc.wantCause {
				t.Errorf("cause = %v, want %q", resp["cause"], tc.wantCause)
			}
			if errStr, _ := resp["error"].(string); strings.Contains(errStr, "RAW_FILEDO_ENGLISH_MESSAGE") {
				t.Errorf("raw FileDO message leaked: %q", errStr)
			}
			if _, err := os.Stat(out); err != nil {
				t.Fatalf("output must NOT be deleted by fallback on %s: %v", tc.cause, err)
			}
		})
	}
}

// E4: GUI recycle runs through filedo/engineclient with isolated FILEDO_STATE_DIR
// and nohist when advertised, and handleOutputStatus reflects availability.
func TestRecycleViaEngineClientStateIsolationAndNohist(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("engineclient recycle is Windows only")
	}
	filedoengine.ResetCache()
	tmp := t.TempDir()
	logPath := filepath.Join(tmp, "ui-filedo.log")
	t.Setenv("LOCALAPPDATA", tmp)
	t.Setenv(filedoengine.DisableEnv, "")
	t.Setenv(filedoengine.ExeOverrideEnv, os.Args[0])
	t.Setenv(fakeUIFileDOEnv, "ok")
	t.Setenv(fakeUIFileDOLogEnv, logPath)

	dir := t.TempDir()
	input := filepath.Join(dir, "book.pdf")
	out := filepath.Join(dir, "book")
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "index.html"), []byte("<html></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := outputpath.WriteMarker(out, input); err != nil {
		t.Fatal(err)
	}

	status := postJSON(t, handleOutputStatus, map[string]any{"input": input, "output": ""})
	if status["recycle"] != true {
		t.Fatalf("expected recycle=true with fake FileDO override, got %v", status)
	}
	resp := postJSON(t, handleDeleteOutput, map[string]any{"input": input, "output": ""})
	if resp["ok"] != true {
		t.Fatalf("delete-output failed: %v", resp)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("output still present: %v", err)
	}
	logBytes, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("fake FileDO was not invoked: %v", err)
	}
	logText := string(logBytes)
	wantState := filepath.Join(tmp, "doc-html-translate", "filedo-state")
	if !strings.Contains(logText, "state="+wantState) {
		t.Errorf("expected isolated FILEDO_STATE_DIR %q in %q", wantState, logText)
	}
	if !strings.Contains(logText, "nohist") {
		t.Errorf("expected nohist passed in %q", logText)
	}
}

// E14: With DOCHT_FILEDO_DISABLE=1, handleOutputStatus reports recycle=false
// and handleDeleteOutput succeeds via in-process fallback.
func TestDeleteOutputDisableSwitchParity(t *testing.T) {
	t.Setenv(filedoengine.DisableEnv, "1")
	t.Setenv(filedoengine.ExeOverrideEnv, os.Args[0])
	dir := t.TempDir()
	input := filepath.Join(dir, "book.pdf")
	out := filepath.Join(dir, "book")
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "index.html"), []byte("<html></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := outputpath.WriteMarker(out, input); err != nil {
		t.Fatal(err)
	}
	status := postJSON(t, handleOutputStatus, map[string]any{"input": input, "output": ""})
	if status["recycle"] != false {
		t.Fatalf("expected recycle=false when DOCHT_FILEDO_DISABLE=1, got %v", status)
	}
	resp := postJSON(t, handleDeleteOutput, map[string]any{"input": input, "output": ""})
	if resp["ok"] != true {
		t.Fatalf("delete-output failed with disable switch: %v", resp)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("output still present: %v", err)
	}
}

func TestDeleteOutputKeepsUserFiles(t *testing.T) {
	old := recycleResult
	t.Cleanup(func() { recycleResult = old })
	recycleCalled := false
	recycleResult = func(context.Context, string) error { recycleCalled = true; return nil }

	dir := t.TempDir()
	input := filepath.Join(dir, "book.pdf")
	out := filepath.Join(dir, "book")
	if err := os.MkdirAll(filepath.Join(out, "saved"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "index.html"), []byte("<html></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "my notes.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "saved", "page.html"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := outputpath.WriteMarker(out, input); err != nil {
		t.Fatal(err)
	}
	if err := outputpath.WriteManifest(out, []string{"index.html"}); err != nil {
		t.Fatal(err)
	}

	status := postJSON(t, handleOutputStatus, map[string]any{"input": input, "output": ""})
	if status["manifestKnown"] != true || status["extraFiles"] != float64(2) {
		t.Fatalf("unexpected output status: %v", status)
	}
	if resp := postJSON(t, handleDeleteOutput, map[string]any{"input": input, "output": ""}); resp["ok"] != true {
		t.Fatalf("delete-output failed: %v", resp)
	}
	if recycleCalled {
		t.Fatal("recycleResult should not delete the whole folder when user files are present")
	}
	for _, gone := range []string{"index.html", outputpath.MarkerName, outputpath.ManifestName} {
		if _, err := os.Stat(filepath.Join(out, gone)); !os.IsNotExist(err) {
			t.Errorf("%s should be removed (err=%v)", gone, err)
		}
	}
	for _, stay := range []string{"my notes.txt", "saved/page.html"} {
		if _, err := os.Stat(filepath.Join(out, stay)); err != nil {
			t.Errorf("%s should survive: %v", stay, err)
		}
	}
}

// The same result must not be reported for a different document that shares its name.
func TestOutputStatusIgnoresOtherDocumentsResult(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "book")
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "index.html"), []byte("<html></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := outputpath.WriteMarker(out, filepath.Join(dir, "book.epub")); err != nil {
		t.Fatal(err)
	}

	resp := postJSON(t, handleOutputStatus, map[string]any{"input": filepath.Join(dir, "book.pdf")})
	if resp["exists"] == true {
		t.Fatalf("book.pdf reported book.epub's result: %v", resp)
	}
}

func dropBytes(t *testing.T, name, content string) string {
	t.Helper()
	rec := httptest.NewRecorder()
	handleDrop(rec, httptest.NewRequest(http.MethodPost, "/api/drop?name="+name, strings.NewReader(content)))
	if rec.Code != http.StatusOK {
		t.Fatalf("drop status %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Path string `json:"path"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	return resp.Path
}

// Two different downloads both called "download.pdf" used to overwrite each other, and
// the second then reopened the first one's conversion.
func TestHandleDropKeepsSameNamedFilesApart(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())

	a := dropBytes(t, "download.pdf", "book A")
	b := dropBytes(t, "download.pdf", "book B")
	if a == b {
		t.Fatalf("different content saved to one path %q", a)
	}
	if data, _ := os.ReadFile(a); string(data) != "book A" {
		t.Fatalf("first drop overwritten: %q", data)
	}
	if again := dropBytes(t, "download.pdf", "book A"); again != a {
		t.Fatalf("re-dropping the same file moved it: %q vs %q", again, a)
	}
	parts, _ := filepath.Glob(filepath.Join(droppedFilesDir(), "*.part"))
	if len(parts) != 0 {
		t.Fatalf("temporary upload files left behind: %v", parts)
	}
}

func TestHandleDropRejectsDotDot(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	rec := httptest.NewRecorder()
	handleDrop(rec, httptest.NewRequest(http.MethodPost, "/api/drop?name=..", strings.NewReader("x")))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

// The GUI asks the output's own completion record, which the CLI wrote, whether the result was
// built with the settings now selected - not a history file of its own that a command-line run
// never updated.
func TestOutputStatusReadsCompletionRecord(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "book.epub")
	if err := os.WriteFile(input, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "book")
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "index.html"), []byte("<html></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := outputpath.WriteMarker(out, input); err != nil {
		t.Fatal(err)
	}
	req := map[string]any{
		"input": input, "noTranslate": true, "singlePage": true, "srcLang": "en", "dstLang": "ru",
		"ollamaModel": "gemma3:12b", "ollamaParallel": "1", "ollamaCtx": "8192",
	}
	// Unfinished: the CLI rebuilds it on its own, so the GUI does not ask.
	if resp := postJSON(t, handleOutputStatus, req); resp["exists"] != true || resp["paramsChanged"] != false {
		t.Fatalf("incomplete output: %v", resp)
	}

	cfg, err := config.ParseArgs(assembleArgs(runRequestFrom(t, req)))
	if err != nil {
		t.Fatal(err)
	}
	if err := outputpath.MarkComplete(out, input, outputpath.Completion{
		Options: outputpath.OptionsFor(cfg), Translation: outputpath.TranslationNone,
	}); err != nil {
		t.Fatal(err)
	}
	if resp := postJSON(t, handleOutputStatus, req); resp["paramsChanged"] != false {
		t.Fatalf("same settings reported as changed: %v", resp)
	}
	req["singlePage"] = false
	if resp := postJSON(t, handleOutputStatus, req); resp["paramsChanged"] != true {
		t.Fatalf("multipage after a single-page build not reported: %v", resp)
	}
}

func runRequestFrom(t *testing.T, m map[string]any) runRequest {
	t.Helper()
	data, _ := json.Marshal(m)
	var r runRequest
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatal(err)
	}
	return r
}
