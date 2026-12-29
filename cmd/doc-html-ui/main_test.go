package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"doc-html-translate/internal/browser"
	"doc-html-translate/internal/config"
	"doc-html-translate/internal/i18n"
	"doc-html-translate/internal/ocr"
	"doc-html-translate/internal/outputpath"
	"doc-html-translate/internal/translator"
	"doc-html-translate/internal/windowsreg"
)

func TestAssembleArgsPassesExplicitSplitZero(t *testing.T) {
	args := assembleArgs(runRequest{
		Input:     `C:\books\story.epub`,
		SplitSize: "0",
		SrcLang:   "en",
		DstLang:   "ru",
	})

	if !slices.Contains(args, "-split") {
		t.Fatalf("expected -split to be passed when GUI explicitly sends 0, got %v", args)
	}

	for i := 0; i < len(args)-1; i++ {
		if args[i] == "-split" && args[i+1] == "0" {
			return
		}
	}
	t.Fatalf("expected -split 0 in args, got %v", args)
}

// The GUI does not parse its own command line - it builds one for the CLI, and the CLI's parser
// is free to change under it. This runs the assembled vector through the real parser and checks
// every setting arrived, so a parser change that quietly drops a flag fails here instead of in a
// user's conversion. It is the GUI's half of the argument-order fix (DEV/plan, P41).
func TestAssembledArgsSurviveTheCLIParser(t *testing.T) {
	// Every field the window fills in, including the ones it always sends - assembleArgs
	// forwards those whenever they differ from the default, so leaving them empty here would
	// build a command line the window never produces.
	args := assembleArgs(runRequest{
		Input:          `C:\books\My Story.epub`,
		Output:         `D:\out folder`,
		OllamaModel:    "llama3",
		OllamaParallel: "2",
		OllamaCtx:      "4096",
		SplitSize:      "0",
		TOCDepth:       "3",
		MaxCost:        "5",
		SrcLang:        "ru",
		DstLang:        "en",
		SinglePage:     false,
		Force:          true,
		Verbose:        true,
		OCR:            true,
		OCRLang:        "rus",
		Google:         true,
	})

	cfg, err := config.ParseArgs(args)
	if err != nil {
		t.Fatalf("the GUI's own command line no longer parses: %v (args: %v)", err, args)
	}
	if cfg.InputFile != `C:\books\My Story.epub` {
		t.Errorf("InputFile = %q", cfg.InputFile)
	}
	if cfg.OutputFolder != `D:\out folder` {
		t.Errorf("OutputFolder = %q", cfg.OutputFolder)
	}
	if cfg.SplitSize != 0 || cfg.TOCDepth != 3 || cfg.MaxCost != 5 {
		t.Errorf("numbers dropped: split=%d toc=%d maxCost=%v", cfg.SplitSize, cfg.TOCDepth, cfg.MaxCost)
	}
	// Google is the engine here, so the Ollama boxes must not reach the CLI at all.
	if cfg.OllamaModel != "gemma3:12b" || cfg.OllamaParallel != 1 || cfg.OllamaNumCtx != 8192 {
		t.Errorf("ollama settings leaked into a Google run: model=%q parallel=%d ctx=%d", cfg.OllamaModel, cfg.OllamaParallel, cfg.OllamaNumCtx)
	}
	if cfg.SourceLang != "ru" || cfg.TargetLang != "en" || cfg.OCRLang != "rus" {
		t.Errorf("languages dropped: src=%q dst=%q ocr=%q", cfg.SourceLang, cfg.TargetLang, cfg.OCRLang)
	}
	if !cfg.OCR || !cfg.Force || !cfg.Verbose || !cfg.UseGoogle || cfg.SinglePage {
		t.Errorf("switches dropped: ocr=%v force=%v verbose=%v google=%v singlePage=%v",
			cfg.OCR, cfg.Force, cfg.Verbose, cfg.UseGoogle, cfg.SinglePage)
	}
}

func assertFlagValue(t *testing.T, args []string, flag, val string) {
	t.Helper()
	for i := 0; i < len(args)-1; i++ {
		if args[i] == flag && args[i+1] == val {
			return
		}
	}
	t.Fatalf("expected %s %s in args, got %v", flag, val, args)
}

func TestAssembleArgsForwardsTOCDepthAndMaxCost(t *testing.T) {
	args := assembleArgs(runRequest{
		Input:    `C:\books\story.epub`,
		Google:   true,
		TOCDepth: "1",
		MaxCost:  "2",
		SrcLang:  "en",
		DstLang:  "ru",
	})
	assertFlagValue(t, args, "-toc-depth", "1")
	assertFlagValue(t, args, "-max-cost", "2")
}

// The OCR path is the GUI half of DEV/plan/2026-07-01_app-ocr-image-overlay.md criterion 4 ("GUI
// exposes the toggle + language buttons and drives the CLI"). It was a by-hand release check with
// no test behind it, so a silently dropped -ocr flag would have looked exactly like OCR being off.
func TestAssembleArgsForwardsOCRAndLanguage(t *testing.T) {
	args := assembleArgs(runRequest{
		Input:   `C:\books\comic.pdf`,
		OCR:     true,
		OCRLang: "rus",
		SrcLang: "en",
		DstLang: "ru",
	})
	if !slices.Contains(args, "-ocr") {
		t.Fatalf("expected -ocr to be forwarded, got %v", args)
	}
	assertFlagValue(t, args, "-ocr-lang", "rus")
}

func TestAssembleArgsOmitsOCRWhenToggleIsOff(t *testing.T) {
	args := assembleArgs(runRequest{
		Input:   `C:\books\comic.pdf`,
		OCRLang: "rus", // a remembered language must not enable the feature on its own
		SrcLang: "en",
		DstLang: "ru",
	})
	if slices.Contains(args, "-ocr") || slices.Contains(args, "-ocr-lang") {
		t.Fatalf("expected no OCR flags when the toggle is off, got %v", args)
	}
}

func TestHandleOCRLangsListsCatalogWithInstalledFlag(t *testing.T) {
	rec := httptest.NewRecorder()
	handleOCRLangs(rec, httptest.NewRequest(http.MethodGet, "/api/ocr-langs", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var rows []struct {
		Code      string `json:"code"`
		Name      string `json:"name"`
		Installed bool   `json:"installed"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &rows); err != nil {
		t.Fatalf("decode: %v (body %s)", err, rec.Body.String())
	}
	if len(rows) == 0 {
		t.Fatal("catalog is empty - the GUI language pickers would render blank")
	}
	// English is bundled with the app, so it must be offered whatever else is installed. The
	// installed flag itself depends on the machine's tessdata, so it is not asserted here.
	for _, r := range rows {
		if r.Code == "eng" {
			if r.Name == "" {
				t.Error(`the "eng" row has no display name`)
			}
			return
		}
	}
	t.Errorf(`no "eng" row in the OCR catalog: %s`, rec.Body.String())
}

func TestHandleOCRLangsCarriesTheISOAlias(t *testing.T) {
	// The GUI derives the OCR language from the -src language through this alias. Without it
	// the page would need its own copy of ocr.iso2tess, which is exactly how the two drift.
	rec := httptest.NewRecorder()
	handleOCRLangs(rec, httptest.NewRequest(http.MethodGet, "/api/ocr-langs", nil))
	var rows []struct {
		Code string `json:"code"`
		ISO  string `json:"iso"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &rows); err != nil {
		t.Fatalf("decode: %v (body %s)", err, rec.Body.String())
	}
	for _, r := range rows {
		if r.Code == "rus" {
			if r.ISO != "ru" {
				t.Errorf(`"rus" row carries iso %q, want "ru"`, r.ISO)
			}
			return
		}
	}
	t.Errorf(`no "rus" row in the OCR catalog: %s`, rec.Body.String())
}

func TestHandleOCRLangsIncludesPackSize(t *testing.T) {
	rec := httptest.NewRecorder()
	handleOCRLangs(rec, httptest.NewRequest(http.MethodGet, "/api/ocr-langs", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var rows []struct {
		Code string `json:"code"`
		Size int64  `json:"size"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &rows); err != nil {
		t.Fatalf("decode: %v (body %s)", err, rec.Body.String())
	}
	if len(rows) != len(ocr.Available) {
		t.Fatalf("got %d rows, want %d", len(rows), len(ocr.Available))
	}
	for _, r := range rows {
		want := ocr.PackSize(r.Code)
		if want <= 0 {
			t.Errorf("%q has no pinned pack size in ocr.PackSize", r.Code)
		}
		if r.Size != want {
			t.Errorf("%q row size = %d, want %d", r.Code, r.Size, want)
		}
	}
}

// Bundled and removable are what the installed-packs list is built from: a bundled pack is offered
// with a built-in note and never a Remove button, a downloaded one the per-user folder holds is
// removable. English must be bundled whatever this machine's tessdata holds.
func TestHandleOCRLangsMarksBundledAndRemovable(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", root)
	t.Setenv("LocalAppData", root)
	t.Setenv("HOME", root)
	if err := os.MkdirAll(filepath.Join(root, "doc-html-translate", "tessdata"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "doc-html-translate", "tessdata", "rus.traineddata"), []byte("rus"), 0o644); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	handleOCRLangs(rec, httptest.NewRequest(http.MethodGet, "/api/ocr-langs", nil))
	var rows []struct {
		Code      string `json:"code"`
		Bundled   bool   `json:"bundled"`
		Removable bool   `json:"removable"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &rows); err != nil {
		t.Fatalf("decode: %v (body %s)", err, rec.Body.String())
	}
	byCode := map[string]struct {
		Bundled   bool
		Removable bool
	}{}
	for _, r := range rows {
		byCode[r.Code] = struct {
			Bundled   bool
			Removable bool
		}{r.Bundled, r.Removable}
	}
	if !byCode["eng"].Bundled || byCode["eng"].Removable {
		t.Errorf(`eng bundled = %v removable = %v, want true, false`, byCode["eng"].Bundled, byCode["eng"].Removable)
	}
	if byCode["rus"].Bundled || !byCode["rus"].Removable {
		t.Errorf(`rus bundled = %v removable = %v, want false, true (the pack is in the per-user folder)`, byCode["rus"].Bundled, byCode["rus"].Removable)
	}
	if byCode["jpn"].Removable {
		t.Error("jpn is removable although nothing installed it")
	}
}

// The automatic entry is the GUI's default, and it must reach the CLI as no -ocr-lang at all: the
// CLI then derives the language from -src and runs the script check, which an explicit -ocr-lang
// switches off.
func TestAssembleArgsSendsNoOCRLangForTheAutomaticChoice(t *testing.T) {
	args := assembleArgs(runRequest{Input: `C:\books\comic.pdf`, OCR: true, OCRLang: "", SrcLang: "ru", DstLang: "en"})
	if !slices.Contains(args, "-ocr") || slices.Contains(args, "-ocr-lang") {
		t.Fatalf("want -ocr without -ocr-lang for the automatic choice, got %v", args)
	}
	cfg, err := config.ParseArgs(args)
	if err != nil || cfg.OCRLang != "" {
		t.Errorf("the CLI parsed OCRLang %q (%v), want empty so it derives from -src", cfg.OCRLang, err)
	}
}

func TestUIDefaultsTheOCRLanguageToAutomatic(t *testing.T) {
	// The select used to fall back to eng and the page copied the -src language into it, so every
	// GUI run - the Store entry point - sent an explicit -ocr-lang and never ran the script check.
	for _, snippet := range []string{
		"auto.value = ''",
		"return {ocrLangChoice: sel.value};", // the setting is the select's value once the catalog filled it
		"function applyOcrWant()",
	} {
		if !strings.Contains(uiHTML, snippet) {
			t.Errorf("ui.html is missing %q - the OCR language has no automatic default", snippet)
		}
	}
	for _, stale := range []string{"sel.value || 'eng'", "o.value = 'eng'", "sel.value = row.code"} {
		if strings.Contains(uiHTML, stale) {
			t.Errorf("ui.html still has %q, which turns the default into an explicit -ocr-lang", stale)
		}
	}
}

func TestUIFollowsTheSourceLanguageForOCR(t *testing.T) {
	// The automatic choice reads the -src language, so a -src whose data is missing must say so
	// and offer the download. Every path that changes the source must resync.
	for _, snippet := range []string{
		"function syncOcrLangToSource()",
		"document.getElementById('srcLang').addEventListener('change', syncOcrLangToSource)",
	} {
		if !strings.Contains(uiHTML, snippet) {
			t.Errorf("ui.html is missing %q - the OCR language would not follow -src", snippet)
		}
	}
	if strings.Count(uiHTML, "syncOcrLangToSource()") < 4 {
		t.Error("syncOcrLangToSource is not called from all of: definition, load, swap, settings-applied")
	}
}

func TestUIMarkupExposesOCRControls(t *testing.T) {
	// Guards the other half of criterion 4: the flags above are unreachable if the section that
	// sets them is not in the page.
	for _, id := range []string{`id="chkOCR"`, `id="ocrLang"`, `id="ocrDownloadSel"`, `id="btnOcrDownload"`} {
		if !strings.Contains(uiHTML, id) {
			t.Errorf("ui.html has no %s - the GUI cannot drive OCR without it", id)
		}
	}
}

// The batch queue (ticket 56) is unreachable if its section, its controls or its runner
// are missing: these ids and functions are the whole multi-file flow's anchors.
func TestUIMarkupExposesQueueControls(t *testing.T) {
	for _, id := range []string{
		`id="queueSection"`, `id="queueList"`, `id="queueProgress"`, `id="queueConcurrency"`,
		`id="queueNotice"`, `id="dropSub"`,
		`id="btnRetryFailed"`, `id="btnCancelQueue"`, `id="btnQueueClear"`,
	} {
		if !strings.Contains(uiHTML, id) {
			t.Errorf("ui.html has no %s - the batch queue cannot render", id)
		}
	}
	if qPos, rPos := strings.Index(uiHTML, `id="queueSection"`), strings.Index(uiHTML, `id="recentSection"`); qPos < 0 || rPos < 0 || qPos >= rPos {
		t.Error("ui.html must place #queueSection above #recentSection so an active batch stays visible above the fold")
	}
	for _, snippet := range []string{
		"function runQueue()",
		"function queueWorker(",
		"function cancelQueueRun(",
		"function addFilesToQueue(",
		"function prepareItem(",
		"function cancelPressed()",
		`onclick="runPressed()"`,
	} {
		if !strings.Contains(uiHTML, snippet) {
			t.Errorf("ui.html is missing %q - the queue runner is incomplete", snippet)
		}
	}
	// Several files at once are the queue's whole point; the old "only the first is used"
	// path must be gone, dictionary included.
	if strings.Contains(uiHTML, "dropFirstOnly") {
		t.Error("ui.html still references dropFirstOnly - the queue replaced the first-file-only drop")
	}
}

// Run the page's dialog and stream code against simulated parallel runs. This catches a
// finished queue item withdrawing or answering another item's cost question.
func TestUIRunQuestionOwnership(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Fatal("node is needed for the GUI page interaction test")
	}
	cmd := exec.Command("node", "--test", "ui_dialog_test.mjs")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("GUI page interaction test: %v\n%s", err, output)
	}
}

func TestUIQueuePreFlightLog(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Fatal("node is needed for the GUI queue log test")
	}
	cmd := exec.Command("node", "--test", "ui_queue_log_test.mjs")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("GUI queue log test: %v\n%s", err, output)
	}
}

func TestUIQueueVisibilityAndReadiness(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Fatal("node is needed for the GUI queue UX test")
	}
	cmd := exec.Command("node", "--test", "ui_queue_ux_test.mjs")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("GUI queue UX test: %v\n%s", err, output)
	}
}

func TestUIConvertRecentAndPostConvertCopy(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Fatal("node is needed for the GUI convert recent/status test")
	}
	cmd := exec.Command("node", "--test", "ui_convert_recent_test.mjs")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("GUI convert recent/status test: %v\n%s", err, output)
	}
}

// The queue-wide concurrency lives with every other persisted form value, and a saved
// value the page cannot reproduce must fall back to 1 rather than break the queue.
func TestUIQueueSettingsPersist(t *testing.T) {
	for _, snippet := range []string{
		"queueParallel:  el('queueConcurrency').value",
		"el('queueConcurrency').value = String(s.queueParallel)",
	} {
		if !strings.Contains(uiHTML, snippet) {
			t.Errorf("ui.html is missing %q - the queue concurrency is not persisted", snippet)
		}
	}
}

func TestAssembleArgsOmitsDefaultTOCDepthAndMaxCost(t *testing.T) {
	// 0 is the CLI default for both (unlimited TOC / no cost limit), so the GUI
	// should not clutter the command line with them.
	args := assembleArgs(runRequest{
		Input:    `C:\books\story.epub`,
		TOCDepth: "0",
		MaxCost:  "0",
		SrcLang:  "en",
		DstLang:  "ru",
	})
	if slices.Contains(args, "-toc-depth") {
		t.Fatalf("did not expect -toc-depth for default 0, got %v", args)
	}
	if slices.Contains(args, "-max-cost") {
		t.Fatalf("did not expect -max-cost for default 0, got %v", args)
	}
}

func TestSaveGoogleAPIKeyRoundTrip(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("LOCALAPPDATA", tmp)

	want := translator.GoogleAPIKeyPath()
	if got := writableGoogleKeyPath(); got != want {
		t.Fatalf("writableGoogleKeyPath() = %q, want %q", got, want)
	}

	if err := saveGoogleAPIKey("  AIzaSyTEST123  "); err != nil {
		t.Fatalf("saveGoogleAPIKey: %v", err)
	}

	data, err := os.ReadFile(want)
	if err != nil {
		t.Fatalf("read saved key: %v", err)
	}
	if runtime.GOOS == "windows" {
		if strings.Contains(string(data), "AIzaSyTEST123") {
			t.Fatal("saved file contains plaintext key")
		}
		if _, err := os.Stat(filepath.Join(tmp, "doc-html-translate", "google_api.key")); !os.IsNotExist(err) {
			t.Fatalf("plaintext key file remains: %v", err)
		}
	} else if string(data) != "AIzaSyTEST123" {
		t.Fatalf("saved key = %q, want trimmed key", string(data))
	}

	key, err := translator.LoadGoogleAPIKey()
	if err != nil {
		t.Fatalf("LoadGoogleAPIKey after save: %v", err)
	}
	if key != "AIzaSyTEST123" {
		t.Fatalf("LoadGoogleAPIKey = %q, want %q", key, "AIzaSyTEST123")
	}
}

func TestSaveGoogleAPIKeyRejectsEmpty(t *testing.T) {
	if err := saveGoogleAPIKey("   "); err == nil {
		t.Fatal("expected error for empty key, got nil")
	}
}

// The only thing between "open the result" and shell-executing an arbitrary path is the
// index.html check: the request carries an input and an output folder, both of which the
// page can set. Refusing a directory that holds no result is what keeps a stray (or
// crafted) Output value from steering the app into opening something unrelated.
func TestOpenOutputRefusesDirWithoutIndexHTML(t *testing.T) {
	dir := t.TempDir()
	body, err := json.Marshal(map[string]any{
		"input":  filepath.Join(dir, "book.pdf"),
		"output": "",
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/open-output", strings.NewReader(string(body)))
	rec := httptest.NewRecorder()
	handleOpenOutput(rec, req)

	var resp struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v (body %q)", err, rec.Body.String())
	}
	if resp.OK {
		t.Fatal("open-output accepted a directory with no index.html")
	}
	if resp.Error == "" {
		t.Error("refusal carried no reason")
	}
}

// A real result is opened, and "folder" decides whether that means the page or the
// directory holding it - the answer to "where did my conversion go?".
func TestOpenOutputOpensExistingResult(t *testing.T) {
	dir := t.TempDir()
	outDir := filepath.Join(dir, "book")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	index := filepath.Join(outDir, "index.html")
	if err := os.WriteFile(index, []byte("<html></html>"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	// Only an output the converter owns counts as a result.
	if err := outputpath.WriteMarker(outDir, filepath.Join(dir, "book.pdf")); err != nil {
		t.Fatalf("marker: %v", err)
	}

	var opened string
	prev := openTarget
	openTarget = func(target string) error { opened = target; return nil }
	t.Cleanup(func() { openTarget = prev })

	for _, tc := range []struct {
		folder bool
		want   string
	}{
		{false, index},
		{true, outDir},
	} {
		opened = ""
		// resolveOutputDir maps input "<dir>/book.pdf" with no explicit output folder
		// onto "<dir>/book" - the directory populated above.
		body, err := json.Marshal(map[string]any{
			"input":  filepath.Join(dir, "book.pdf"),
			"output": "",
			"folder": tc.folder,
		})
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/open-output", strings.NewReader(string(body)))
		rec := httptest.NewRecorder()
		handleOpenOutput(rec, req)

		var resp struct {
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode: %v (body %q)", err, rec.Body.String())
		}
		if !resp.OK {
			t.Fatalf("folder=%v: existing result refused: %s", tc.folder, resp.Error)
		}
		if opened != tc.want {
			t.Errorf("folder=%v: opened %q, want %q", tc.folder, opened, tc.want)
		}
	}
}

func TestOpenOutputReportsPathTooLongCause(t *testing.T) {
	dir := t.TempDir()
	outDir := filepath.Join(dir, "book")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(outDir, "index.html"), []byte("<html></html>"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := outputpath.WriteMarker(outDir, filepath.Join(dir, "book.txt")); err != nil {
		t.Fatalf("marker: %v", err)
	}

	prev := openTarget
	openTarget = func(string) error { return browser.ErrPathTooLong }
	t.Cleanup(func() { openTarget = prev })

	for _, folder := range []bool{false, true} {
		body, _ := json.Marshal(map[string]any{
			"input":  filepath.Join(dir, "book.txt"),
			"output": "",
			"folder": folder,
		})
		rec := httptest.NewRecorder()
		handleOpenOutput(rec, httptest.NewRequest(http.MethodPost, "/api/open-output", strings.NewReader(string(body))))

		var resp struct {
			OK    bool   `json:"ok"`
			Cause string `json:"cause"`
			Error string `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("folder=%v decode: %v", folder, err)
		}
		if resp.OK || resp.Cause != "pathTooLong" {
			t.Errorf("folder=%v resp = %+v, want ok=false cause=pathTooLong", folder, resp)
		}
	}
}

func TestDroppedFilesDirUsesLocalAppData(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("LOCALAPPDATA", tmp)
	want := filepath.Join(tmp, "doc-html-translate", "dropped")
	if got := droppedFilesDir(); got != want {
		t.Fatalf("droppedFilesDir() = %q, want %q", got, want)
	}
}

func TestHandleDropSavesUploadedFile(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("LOCALAPPDATA", tmp)

	// A non-ASCII name exercises the URL-encoded query path the GUI uses.
	req := httptest.NewRequest(http.MethodPost, "/api/drop?name=%D0%9A%D0%BD%D0%B8%D0%B3%D0%B0.epub", strings.NewReader("EPUB-BYTES"))
	rec := httptest.NewRecorder()
	handleDrop(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	root := filepath.Join(tmp, "doc-html-translate", "dropped")
	if filepath.Base(resp.Path) != "Книга.epub" || filepath.Dir(filepath.Dir(resp.Path)) != root {
		t.Fatalf("saved path = %q, want %s/<hash>/Книга.epub", resp.Path, root)
	}
	data, err := os.ReadFile(resp.Path)
	if err != nil {
		t.Fatalf("read saved file: %v", err)
	}
	if string(data) != "EPUB-BYTES" {
		t.Fatalf("saved bytes = %q, want %q", string(data), "EPUB-BYTES")
	}
}

func TestHandleDropStripsPathTraversal(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("LOCALAPPDATA", tmp)

	req := httptest.NewRequest(http.MethodPost, "/api/drop?name=..%2F..%2Fevil.epub", strings.NewReader("x"))
	rec := httptest.NewRecorder()
	handleDrop(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Path string `json:"path"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	root := filepath.Join(tmp, "doc-html-translate", "dropped")
	if filepath.Base(resp.Path) != "evil.epub" || filepath.Dir(filepath.Dir(resp.Path)) != root {
		t.Fatalf("path = %q, want %s/<hash>/evil.epub (traversal must be stripped to a base name)", resp.Path, root)
	}
}

func TestDecodeDialogPathRoundTripsCyrillic(t *testing.T) {
	want := `C:\Users\serzh\OneDrive\Документы\file.pdf`
	enc := base64.StdEncoding.EncodeToString([]byte(want))

	// The dialog scripts print base64 with a trailing newline; decodeDialogPath trims it.
	got, err := decodeDialogPath("  " + enc + "\r\n")
	if err != nil {
		t.Fatalf("decodeDialogPath: %v", err)
	}
	if got != want {
		t.Fatalf("decodeDialogPath = %q, want %q", got, want)
	}
}

func TestDecodeDialogPathEmptyMeansCancelled(t *testing.T) {
	got, err := decodeDialogPath("  \r\n")
	if err != nil || got != "" {
		t.Fatalf("decodeDialogPath(empty) = %q, %v; want \"\", nil", got, err)
	}
}

// The multi-select dialog answers one base64 path per line, in pick order; the queue
// lists them exactly in that order. Blank lines are separators, not paths.
func TestDecodeDialogPathsRoundTripsSeveral(t *testing.T) {
	want := []string{`C:\Users\serzh\OneDrive\Документы\first.pdf`, `D:\books\second.epub`}
	var lines []string
	for _, p := range want {
		lines = append(lines, base64.StdEncoding.EncodeToString([]byte(p)))
	}
	got, err := decodeDialogPaths(strings.Join(lines, "\r\n") + "\r\n")
	if err != nil {
		t.Fatalf("decodeDialogPaths: %v", err)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("decodeDialogPaths = %q, want %q", got, want)
	}
}

func TestDecodeDialogPathsEmptyMeansCancelled(t *testing.T) {
	got, err := decodeDialogPaths("  \r\n")
	if err != nil || got != nil {
		t.Fatalf("decodeDialogPaths(empty) = %q, %v; want nil, nil", got, err)
	}
}

// A half-answered queue is worse than an error the page can show, so one garbled line
// fails the whole answer instead of quietly dropping files the user did pick.
func TestDecodeDialogPathsRejectsGarbledLine(t *testing.T) {
	enc := base64.StdEncoding.EncodeToString([]byte(`C:\ok.epub`))
	if _, err := decodeDialogPaths(enc + "\n!!!not base64!!!\n"); err == nil {
		t.Fatal("a line that does not decode passed")
	}
}

func TestSettingsRoundTrip(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("LOCALAPPDATA", tmp)

	// No file yet → GET returns an empty object, not an error.
	rec := httptest.NewRecorder()
	handleSettings(rec, httptest.NewRequest(http.MethodGet, "/api/settings", nil))
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "{}" {
		t.Fatalf("initial GET = %d %q, want 200 {}", rec.Code, rec.Body.String())
	}

	// POST saves the blob.
	body := `{"engine":"google","srcLang":"en","dstLang":"ru"}`
	rec = httptest.NewRecorder()
	handleSettings(rec, httptest.NewRequest(http.MethodPost, "/api/settings", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST = %d, body %s", rec.Code, rec.Body.String())
	}

	// GET returns exactly what was saved.
	rec = httptest.NewRecorder()
	handleSettings(rec, httptest.NewRequest(http.MethodGet, "/api/settings", nil))
	if got := strings.TrimSpace(rec.Body.String()); got != body {
		t.Fatalf("GET after save = %q, want %q", got, body)
	}
}

func TestSettingsRejectsInvalidJSON(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	rec := httptest.NewRecorder()
	handleSettings(rec, httptest.NewRequest(http.MethodPost, "/api/settings", strings.NewReader("not json")))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("POST invalid = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

func TestSettingsPostReadOnlyReturnsPathAndCause(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	p := settingsPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(`{"lang":"en"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(p, 0o600) })

	envRec := httptest.NewRecorder()
	handleEnv(envRec, httptest.NewRequest(http.MethodGet, "/api/env", nil))
	var envResp map[string]any
	if err := json.Unmarshal(envRec.Body.Bytes(), &envResp); err != nil {
		t.Fatalf("decode /api/env: %v", err)
	}
	if envResp["settingsPath"] != p {
		t.Fatalf("/api/env settingsPath = %q, want %q", envResp["settingsPath"], p)
	}

	rec := httptest.NewRecorder()
	handleSettings(rec, httptest.NewRequest(http.MethodPost, "/api/settings", strings.NewReader(`{"lang":"ru"}`)))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("POST read-only = %d, body %s, want %d", rec.Code, rec.Body.String(), http.StatusInternalServerError)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("POST read-only Content-Type = %q, want application/json", ct)
	}
	var errResp struct {
		Error string `json:"error"`
		Path  string `json:"path"`
		Cause string `json:"cause"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &errResp); err != nil {
		t.Fatalf("decode POST error body %q: %v", rec.Body.String(), err)
	}
	if errResp.Path != p {
		t.Errorf("error path = %q, want %q", errResp.Path, p)
	}
	if errResp.Cause != "permission" {
		t.Errorf("error cause = %q, want %q", errResp.Cause, "permission")
	}
	if errResp.Error == "" {
		t.Error("error text is empty")
	}
	got, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"lang":"en"}` {
		t.Fatalf("read-only file changed to %q", got)
	}
}

func TestUISettingsSaveFailure(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Fatal("node is needed for the GUI settings save test")
	}
	cmd := exec.Command("node", "--test", "ui_settings_save_test.mjs")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("GUI settings save test: %v\n%s", err, output)
	}
}

func TestHandleDropRejectsMissingName(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/drop", strings.NewReader("x"))
	rec := httptest.NewRecorder()
	handleDrop(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

func TestAssembleArgsForwardsMultiOCRLangForImagesAndComicsWithoutOCRToggle(t *testing.T) {
	for _, path := range []string{`C:\pics\scan.png`, `C:\comics\issue.cbz`, `C:\pics\photo.JPG`} {
		args := assembleArgs(runRequest{
			Input:   path,
			OCR:     false,
			OCRLang: "eng+rus",
			SrcLang: "en",
			DstLang: "ru",
		})
		if slices.Contains(args, "-ocr") {
			t.Errorf("%s: unexpected -ocr flag when toggle is off: %v", path, args)
		}
		assertFlagValue(t, args, "-ocr-lang", "eng+rus")
	}
	// Non-image, non-comic inputs still omit -ocr-lang when OCR toggle is off.
	args := assembleArgs(runRequest{Input: `C:\books\book.pdf`, OCR: false, OCRLang: "eng+rus"})
	if slices.Contains(args, "-ocr-lang") {
		t.Fatalf("expected -ocr-lang omitted for .pdf when OCR is off, got %v", args)
	}
}

func TestHandleShellEntriesGranularLegacyPackagedAndFailure(t *testing.T) {
	origApply, origRead := applyShellConfig, readShellStatus
	origPkg, origCLIAvail := checkPackaged, checkCLIAvail
	origResolveCLI, origFindGUI := resolveCLI, findGUI
	t.Cleanup(func() {
		applyShellConfig, readShellStatus = origApply, origRead
		checkPackaged, checkCLIAvail = origPkg, origCLIAvail
		resolveCLI, findGUI = origResolveCLI, origFindGUI
	})

	checkPackaged = func() bool { return false }
	checkCLIAvail = func() bool { return true }
	resolveCLI = func() string { return `D:\app\doc-html-translate.exe` }
	findGUI = func() string { return `D:\app\doc-html-ui.exe` }

	var gotCfg windowsreg.ShellConfig
	var currentStatus windowsreg.ShellStatus
	readShellStatus = func() windowsreg.ShellStatus { return currentStatus }
	applyShellConfig = func(cfg windowsreg.ShellConfig, cliExe, guiExe string) (windowsreg.ShellStatus, error) {
		gotCfg = cfg
		currentStatus = windowsreg.ShellStatus{
			Enabled:           cfg.Effective().AnySelected(),
			ConvertDocuments:  cfg.Effective().ConvertDocuments,
			ConvertImages:     cfg.Effective().ConvertImages,
			ConvertInWindow:   cfg.ConvertInWindow,
			OpenWithDocuments: cfg.Effective().OpenWithDocuments,
			OpenWithImages:    cfg.Effective().OpenWithImages,
		}
		return currentStatus, nil
	}

	// 1. Legacy {"on":true} applies DefaultShellConfig.
	rec := httptest.NewRecorder()
	handleShellEntries(rec, httptest.NewRequest(http.MethodPost, "/api/shell-entries", strings.NewReader(`{"on":true}`)))
	if rec.Code != http.StatusOK || gotCfg != windowsreg.DefaultShellConfig() {
		t.Fatalf("legacy on: code=%d cfg=%+v", rec.Code, gotCfg)
	}

	// 2. Granular payload enables only image convert + image open-with.
	body := `{"enabled":true,"convertDocuments":false,"convertImages":true,"convertInWindow":true,"openWithDocuments":false,"openWithImages":true}`
	rec = httptest.NewRecorder()
	handleShellEntries(rec, httptest.NewRequest(http.MethodPost, "/api/shell-entries", strings.NewReader(body)))
	var resp struct {
		OK          bool                   `json:"ok"`
		Shell       bool                   `json:"shell"`
		ShellConfig windowsreg.ShellStatus `json:"shellConfig"`
		Error       string                 `json:"error"`
		Failed      []string               `json:"failed"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.OK || !resp.Shell || !resp.ShellConfig.ConvertImages || resp.ShellConfig.ConvertDocuments || !resp.ShellConfig.OpenWithImages {
		t.Fatalf("granular response unexpected: %+v", resp)
	}

	// 3. Failure reports ok=false, error, and failed list.
	applyShellConfig = func(_ windowsreg.ShellConfig, _, _ string) (windowsreg.ShellStatus, error) {
		return windowsreg.ShellStatus{Enabled: true, ConvertDocuments: true, Failed: []string{".png"}}, errors.New("access denied")
	}
	readShellStatus = func() windowsreg.ShellStatus { return windowsreg.ShellStatus{Enabled: true, ConvertDocuments: true} }
	rec = httptest.NewRecorder()
	handleShellEntries(rec, httptest.NewRequest(http.MethodPost, "/api/shell-entries", strings.NewReader(body)))
	resp = struct {
		OK          bool                   `json:"ok"`
		Shell       bool                   `json:"shell"`
		ShellConfig windowsreg.ShellStatus `json:"shellConfig"`
		Error       string                 `json:"error"`
		Failed      []string               `json:"failed"`
	}{}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.OK || resp.Error == "" || !slices.Equal(resp.Failed, []string{".png"}) {
		t.Fatalf("failure response unexpected: %+v", resp)
	}

	// 4. Packaged edition refuses cleanly.
	checkPackaged = func() bool { return true }
	rec = httptest.NewRecorder()
	handleShellEntries(rec, httptest.NewRequest(http.MethodPost, "/api/shell-entries", strings.NewReader(`{"on":true}`)))
	resp.OK = true
	resp.Error = ""
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.OK || resp.Error == "" {
		t.Fatalf("packaged refusal unexpected: %+v", resp)
	}
}

func TestHandleRegisterWritesOnlyHandlerAssociations(t *testing.T) {
	origResolveCLI := resolveCLI
	origRegister := registerHandlerFor
	origReadHandler := readHandlerStatus
	origApplyShell := applyShellConfig
	origReadShell := readShellStatus
	origPackaged := checkPackaged
	origCLIAvail := checkCLIAvail
	defer func() {
		resolveCLI = origResolveCLI
		registerHandlerFor = origRegister
		readHandlerStatus = origReadHandler
		applyShellConfig = origApplyShell
		readShellStatus = origReadShell
		checkPackaged = origPackaged
		checkCLIAvail = origCLIAvail
	}()

	const cliExe = `D:\app\doc-html-translate.exe`
	resolveCLI = func() string { return cliExe }
	checkPackaged = func() bool { return false }
	checkCLIAvail = func() bool { return true }

	shellCalls := 0
	applyShellConfig = func(windowsreg.ShellConfig, string, string) (windowsreg.ShellStatus, error) {
		shellCalls++
		return windowsreg.ShellStatus{}, nil
	}
	readShellStatus = func() windowsreg.ShellStatus {
		return windowsreg.ShellStatus{Enabled: false, ConvertInWindow: true}
	}

	var gotExe string
	var curHandler windowsreg.Status
	readHandlerStatus = func() windowsreg.Status { return curHandler }
	registerHandlerFor = func(exe string) (windowsreg.Registration, error) {
		gotExe = exe
		curHandler = windowsreg.Status{Default: append([]string(nil), windowsreg.SupportedExtensions...)}
		return windowsreg.Registration{Default: curHandler.Default}, nil
	}

	// 1. Success points associations at the CLI exe and leaves Explorer integration untouched.
	rec := httptest.NewRecorder()
	handleRegister(rec, httptest.NewRequest(http.MethodPost, "/api/register", nil))
	var resp struct {
		OK    bool   `json:"ok"`
		State string `json:"state"`
		Shell bool   `json:"shell"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.OK || resp.State != "default" || resp.Shell || resp.Error != "" {
		t.Fatalf("register response unexpected: %+v", resp)
	}
	if gotExe != cliExe {
		t.Fatalf("registerHandlerFor exe = %q, want %q", gotExe, cliExe)
	}
	if shellCalls != 0 {
		t.Fatalf("applyShellConfig called %d times during handleRegister, want 0", shellCalls)
	}

	// 2. Registry error reports ok=false with error text.
	registerHandlerFor = func(string) (windowsreg.Registration, error) {
		return windowsreg.Registration{}, errors.New("access denied")
	}
	rec = httptest.NewRecorder()
	handleRegister(rec, httptest.NewRequest(http.MethodPost, "/api/register", nil))
	resp = struct {
		OK    bool   `json:"ok"`
		State string `json:"state"`
		Shell bool   `json:"shell"`
		Error string `json:"error"`
	}{}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.OK || resp.Error == "" {
		t.Fatalf("error response unexpected: %+v", resp)
	}

	// 3. Missing converter refuses before touching the registry.
	regCalls := 0
	registerHandlerFor = func(string) (windowsreg.Registration, error) {
		regCalls++
		return windowsreg.Registration{}, nil
	}
	checkCLIAvail = func() bool { return false }
	rec = httptest.NewRecorder()
	handleRegister(rec, httptest.NewRequest(http.MethodPost, "/api/register", nil))
	resp.OK = true
	resp.Error = ""
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.OK || resp.Error == "" || regCalls != 0 {
		t.Fatalf("missing CLI refusal unexpected: resp=%+v regCalls=%d", resp, regCalls)
	}

	// 4. Packaged edition refuses cleanly without calling registerHandlerFor.
	checkCLIAvail = func() bool { return true }
	checkPackaged = func() bool { return true }
	rec = httptest.NewRecorder()
	handleRegister(rec, httptest.NewRequest(http.MethodPost, "/api/register", nil))
	resp.OK = true
	resp.Error = ""
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.OK || resp.Error == "" || regCalls != 0 {
		t.Fatalf("packaged refusal unexpected: resp=%+v regCalls=%d", resp, regCalls)
	}
}

func TestHandleDefenderRoutes(t *testing.T) {
	oldTargets, oldQuery, oldAdd, oldRemove, oldPackaged := defenderTargets, defenderQuery, defenderAdd, defenderRemove, checkPackaged
	t.Cleanup(func() {
		defenderTargets, defenderQuery, defenderAdd, defenderRemove, checkPackaged = oldTargets, oldQuery, oldAdd, oldRemove, oldPackaged
	})
	targets := windowsreg.DefenderTargets{Paths: []string{"program.exe"}, Processes: []string{"helper.exe"}}
	defenderTargets = func() windowsreg.DefenderTargets { return targets }
	var failure error
	var calls []string
	reply := func(action, state string, got windowsreg.DefenderTargets) (windowsreg.DefenderStatus, error) {
		if !slices.Equal(got.Paths, targets.Paths) || !slices.Equal(got.Processes, targets.Processes) {
			t.Fatalf("unexpected targets: %+v", got)
		}
		calls = append(calls, action)
		return windowsreg.DefenderStatus{State: state}, failure
	}
	defenderQuery = func(got windowsreg.DefenderTargets) (windowsreg.DefenderStatus, error) {
		return reply("status", windowsreg.DefenderStatePartial, got)
	}
	forAction := func(action, state string) func(windowsreg.DefenderTargets, bool) (windowsreg.DefenderStatus, error) {
		return func(got windowsreg.DefenderTargets, prompt bool) (windowsreg.DefenderStatus, error) {
			if !prompt {
				t.Fatal("confirmed interactive action must allow UAC")
			}
			return reply(action, state, got)
		}
	}
	defenderAdd = forAction("exclude", windowsreg.DefenderStateExcluded)
	defenderRemove = forAction("remove", windowsreg.DefenderStateNotExcluded)
	mux := newMux()
	type response struct {
		OK, Cancelled, NotActive bool
		State, Error, Preview    string
		Paths, Processes         []string
	}
	request := func(method, action, preview string, code int) response {
		t.Helper()
		req := httptest.NewRequest(method, "/api/defender-"+action, nil)
		req.Header.Set("X-Defender-Preview", preview)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != code {
			t.Fatalf("%s %s: %d %s", method, action, rec.Code, rec.Body.String())
		}
		var d response
		if code == http.StatusOK {
			if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil {
				t.Fatal(err)
			}
		}
		return d
	}
	request("POST", "status", "", 405)
	request("GET", "exclude", "", 405)
	request("GET", "remove", "", 405)
	for _, packaged := range []bool{false, true} {
		checkPackaged = func() bool { return packaged }
		calls = nil
		d := request("GET", "status", "", 200)
		if !d.OK || d.State != "partial" || d.Preview == "" || !slices.Equal(d.Paths, targets.Paths) || !slices.Equal(d.Processes, targets.Processes) {
			t.Fatalf("preview: %+v", d)
		}
		for action, want := range map[string]string{"exclude": "excluded", "remove": "not-excluded"} {
			got := request("POST", action, d.Preview, 200)
			if !got.OK || got.State != want || got.Error != "" || calls[len(calls)-1] != action {
				t.Fatalf("%s: %+v, calls %v", action, got, calls)
			}
		}
		if len(calls) != 3 || calls[0] != "status" {
			t.Fatalf("unexpected calls: %v", calls)
		}
		for _, failure = range []error{windowsreg.ErrDefenderCancelled, windowsreg.ErrDefenderNotActive, windowsreg.ErrDefenderVerifyFailed} {
			got := request("POST", "remove", d.Preview, 200)
			if got.OK || got.Error == "" || got.Cancelled != errors.Is(failure, windowsreg.ErrDefenderCancelled) || got.NotActive != errors.Is(failure, windowsreg.ErrDefenderNotActive) {
				t.Fatalf("%v: %+v", failure, got)
			}
		}
		failure = windowsreg.ErrDefenderNotActive
		if got := request("GET", "status", "", 200); got.OK || !got.NotActive {
			t.Fatalf("inactive: %+v", got)
		}
		failure = nil
		calls = nil
		targets.Processes = append(targets.Processes, "new.exe")
		if request("POST", "exclude", d.Preview, 200).OK || request("POST", "remove", "", 200).OK || len(calls) != 0 {
			t.Fatal("missing or stale confirmation reached a mutation")
		}
	}
}

func TestHandleUILangAndNotranslate(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("LOCALAPPDATA", tmp)
	t.Setenv("XDG_CONFIG_HOME", tmp)
	t.Setenv("HOME", tmp)

	origDetect := detectSystemLang
	detectSystemLang = func() string { return "ru" }
	t.Cleanup(func() { detectSystemLang = origDetect })

	// 1. First-run on ru OS (no settings file): serves lang="ru", translate="no", meta notranslate.
	rec := httptest.NewRecorder()
	handleUI(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	body := rec.Body.String()
	if got := rec.Header().Get("Content-Language"); got != "ru" {
		t.Errorf("first-run Content-Language = %q, want %q", got, "ru")
	}
	if !strings.Contains(body, `<html lang="ru" translate="no" data-uk-profile="compact">`) {
		t.Errorf("first-run HTML missing resolved ru lang and translate=\"no\"")
	}
	if !strings.Contains(body, `<meta name="google" content="notranslate">`) {
		t.Errorf("first-run HTML missing google notranslate meta tag")
	}

	// 2. Saved settings language overrides OS locale.
	sp := settingsPath()
	if err := os.MkdirAll(filepath.Dir(sp), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sp, []byte(`{"lang":"uk"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	handleUI(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if got := rec.Header().Get("Content-Language"); got != "uk" {
		t.Errorf("saved-lang Content-Language = %q, want %q", got, "uk")
	}
	if !strings.Contains(rec.Body.String(), `<html lang="uk" translate="no" data-uk-profile="compact">`) {
		t.Errorf("saved-lang HTML did not use saved uk lang")
	}

	// 3. Explicit ?lang= query overrides both saved and OS locale.
	rec = httptest.NewRecorder()
	handleUI(rec, httptest.NewRequest(http.MethodGet, "/?lang=de", nil))
	if got := rec.Header().Get("Content-Language"); got != "de" {
		t.Errorf("query-lang Content-Language = %q, want %q", got, "de")
	}
	if !strings.Contains(rec.Body.String(), `<html lang="de" translate="no" data-uk-profile="compact">`) {
		t.Errorf("query-lang HTML did not use query de lang")
	}

	// 4. Corrupt ui-settings.json falls back to OS locale without moving the corrupt file aside.
	if err := os.WriteFile(sp, []byte(`{not valid json`), 0o600); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	handleUI(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if got := rec.Header().Get("Content-Language"); got != "ru" {
		t.Errorf("corrupt-settings Content-Language = %q, want %q", got, "ru")
	}
	if _, err := os.Stat(sp); err != nil {
		t.Errorf("handleUI mutated corrupt settings file (should leave for /api/settings): %v", err)
	}
}

func TestBrowseFileFilterLocalized(t *testing.T) {
	wantPatterns := []string{
		"*.epub;*.mobi;*.azw3;*.fb2;*.pdf;*.txt;*.md;*.html;*.htm;*.rtf;*.png;*.jpg;*.jpeg;*.webp;*.gif;*.bmp;*.tif;*.tiff;*.jxl;*.cbz;*.cbr;*.cb7;*.cbt;*.fd-sec",
		"*.epub;*.mobi;*.azw3;*.fb2;*.pdf;*.txt;*.md;*.html;*.htm;*.rtf",
		"*.png;*.jpg;*.jpeg;*.webp;*.gif;*.bmp;*.tif;*.tiff;*.jxl",
		"*.cbz;*.cbr;*.cb7;*.cbt",
		"*.fd-sec",
		"*.*",
	}
	for _, code := range i18n.Codes {
		f := browseFileFilter(code)
		parts := strings.Split(f, "|")
		if len(parts) != len(wantPatterns)*2 {
			t.Fatalf("%s: filter has %d parts, want %d: %q", code, len(parts), len(wantPatterns)*2, f)
		}
		for i, wantPat := range wantPatterns {
			label, pat := parts[2*i], parts[2*i+1]
			if label == "" {
				t.Errorf("%s: empty filter label at pair %d", code, i)
			}
			if pat != wantPat {
				t.Errorf("%s: pattern[%d] = %q, want %q", code, i, pat, wantPat)
			}
		}
		if code != "en" {
			if parts[0] == "Documents, images & comics" {
				t.Errorf("%s: primary filter label stayed in English", code)
			}
			if parts[10] == "All files" {
				t.Errorf("%s: All files label stayed in English", code)
			}
		}
	}
	ruParts := strings.Split(browseFileFilter("ru"), "|")
	wantRuLabels := []string{
		"Документы, изображения и комиксы",
		"Документы",
		"Изображения",
		"Комиксы",
		"Секретные файлы FileDO",
		"Все файлы",
	}
	for i, want := range wantRuLabels {
		if got := ruParts[2*i]; got != want {
			t.Errorf("ru label[%d] = %q, want %q", i, got, want)
		}
	}
	if got, want := browseFileFilter("xx"), browseFileFilter("en"); got != want {
		t.Errorf("unknown lang fallback = %q, want English %q", got, want)
	}
}

func TestBrowseViewerFilterLocalized(t *testing.T) {
	wantPatterns := []string{"FastMediaSorter_LITE.exe", "*.exe", "*.*"}
	for _, code := range i18n.Codes {
		f := browseViewerFilter(code)
		parts := strings.Split(f, "|")
		if len(parts) != len(wantPatterns)*2 {
			t.Fatalf("%s: viewer filter has %d parts, want %d: %q", code, len(parts), len(wantPatterns)*2, f)
		}
		for i, wantPat := range wantPatterns {
			if parts[2*i] == "" {
				t.Errorf("%s: empty viewer filter label at pair %d", code, i)
			}
			if parts[2*i+1] != wantPat {
				t.Errorf("%s: viewer pattern[%d] = %q, want %q", code, i, parts[2*i+1], wantPat)
			}
		}
		if code != "en" && parts[4] == "All files" {
			t.Errorf("%s: viewer All files label stayed in English", code)
		}
	}
	ruParts := strings.Split(browseViewerFilter("ru"), "|")
	if ruParts[2] != "Программы (*.exe)" || ruParts[4] != "Все файлы" {
		t.Errorf("ru viewer filter labels unexpected: %q", ruParts)
	}
}
