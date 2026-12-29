package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"doc-html-translate/internal/filedoengine"
	"doc-html-translate/internal/filedoengine/filedoenginetest"
	"doc-html-translate/internal/report"
)

// seedLog puts one run log in the store so a report has something to carry.
func seedLog(t *testing.T) {
	t.Helper()
	if err := os.MkdirAll(report.LogsDir(), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	p := report.RunLogPath(time.Date(2026, 8, 11, 14, 0, 0, 0, time.UTC), 1)
	if err := os.WriteFile(p, []byte("[14:00:00] doc-html-translate test\n"), 0o600); err != nil {
		t.Fatalf("write log: %v", err)
	}
}

func decodeResp(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	return got
}

func TestHandleReportWritesArchive(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	seedLog(t)

	rec := httptest.NewRecorder()
	handleReport(rec, httptest.NewRequest(http.MethodPost, "/api/report", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/report = %d, body %s", rec.Code, rec.Body.String())
	}

	got := decodeResp(t, rec)
	if got["ok"] != true {
		t.Fatalf("ok = %v, error = %v", got["ok"], got["error"])
	}
	path, _ := got["path"].(string)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("archive %q not written: %v", path, err)
	}
	if got["bytes"] != float64(info.Size()) || got["name"] != filepath.Base(path) || got["canMail"] != true {
		t.Errorf("review = %v, want the actual archive name and size with mail enabled", got)
	}
	if _, ok := got["dropped"]; !ok {
		t.Error("response carries no dropped count")
	}
	if entries, ok := got["entries"].([]any); !ok || len(entries) != 3 {
		t.Errorf("entries = %v, want environment, summary and one log", got["entries"])
	}

	body := `{"path":` + jsonString(path) + `,"action":"cancel"}`
	rec = httptest.NewRecorder()
	handleReportReview(rec, httptest.NewRequest(http.MethodPost, "/api/report-review", strings.NewReader(body)))
	if got := decodeResp(t, rec); got["result"] != "cancelled" {
		t.Fatalf("cancel = %v", got)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("archive still exists after cancel: %v", err)
	}
	rec = httptest.NewRecorder()
	handleReportReview(rec, httptest.NewRequest(http.MethodPost, "/api/report-review", strings.NewReader(body)))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("second cancel = %d, want 404", rec.Code)
	}
}

func TestHandleReportRejectsGET(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())

	rec := httptest.NewRecorder()
	handleReport(rec, httptest.NewRequest(http.MethodGet, "/api/report", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /api/report = %d, want 405", rec.Code)
	}
}

func TestHandleReportRevealRefusesPathOutsideReportDir(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())

	outside := filepath.Join(t.TempDir(), "elsewhere.zip")
	revealed := ""
	saved := revealInExplorer
	revealInExplorer = func(path string) error {
		revealed = path
		return nil
	}
	t.Cleanup(func() { revealInExplorer = saved })

	body := `{"path":` + jsonString(outside) + `}`
	rec := httptest.NewRecorder()
	handleReportReveal(rec, httptest.NewRequest(http.MethodPost, "/api/report-reveal", strings.NewReader(body)))

	got := decodeResp(t, rec)
	if got["ok"] != false {
		t.Fatalf("ok = %v, want false for a path outside the report folder", got["ok"])
	}
	if revealed != "" {
		t.Fatalf("a process was started for %q", revealed)
	}

	// The same handler accepts a path the app itself wrote.
	inside := filepath.Join(report.Dir(), "reports", "report.zip")
	rec = httptest.NewRecorder()
	handleReportReveal(rec, httptest.NewRequest(http.MethodPost, "/api/report-reveal", strings.NewReader(`{"path":`+jsonString(inside)+`}`)))
	if got := decodeResp(t, rec); got["ok"] != true {
		t.Fatalf("ok = %v for a path inside the report folder, error = %v", got["ok"], got["error"])
	}
	if revealed != inside {
		t.Fatalf("revealed %q, want %q", revealed, inside)
	}
}

func TestHandleLogsClearEmptiesTheStore(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	seedLog(t)

	rec := httptest.NewRecorder()
	handleLogsClear(rec, httptest.NewRequest(http.MethodPost, "/api/logs-clear", nil))
	got := decodeResp(t, rec)
	if got["ok"] != true {
		t.Fatalf("ok = %v, error = %v", got["ok"], got["error"])
	}
	if got["cleared"] != float64(1) {
		t.Errorf("cleared = %v, want 1", got["cleared"])
	}
	left, err := os.ReadDir(report.LogsDir())
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(left) != 0 {
		t.Fatalf("%d logs left after /api/logs-clear, want 0", len(left))
	}
}

// APP-BEHAVIOUR rule 5: nothing to clear is reported as such, not as a success.
func TestHandleLogsClearOnAnEmptyStoreSaysSo(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	rec := httptest.NewRecorder()
	handleLogsClear(rec, httptest.NewRequest(http.MethodPost, "/api/logs-clear", nil))
	if got := decodeResp(t, rec); got["ok"] != true || got["cleared"] != float64(0) {
		t.Errorf("response = %v, want ok with cleared 0", got)
	}
}

// WINDOWS-UI section 7: a store that cannot be read is unknown, not empty - About must not say
// "0 logs" and Clear must not say "nothing to clear". The read failure is made real per
// platform: Windows reports a file in the folder's place as "path not found" (which IS
// not-exist), so there an invalid path character stands in; elsewhere the file gives ENOTDIR.
func TestUnreadableLogStoreIsUnknownNotZero(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Setenv("LOCALAPPDATA", filepath.Join(t.TempDir(), "bad|name"))
	} else {
		t.Setenv("LOCALAPPDATA", t.TempDir())
		if err := os.MkdirAll(filepath.Dir(report.LogsDir()), 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if err := os.WriteFile(report.LogsDir(), []byte("not a folder"), 0o600); err != nil {
			t.Fatalf("write blocker: %v", err)
		}
	}
	if _, _, err := logStoreSize(); err == nil || os.IsNotExist(err) {
		t.Fatalf("logStoreSize error = %v, want a read failure that is not \"not exist\"", err)
	}

	rec := httptest.NewRecorder()
	handleEnv(rec, httptest.NewRequest(http.MethodGet, "/api/env", nil))
	env := decodeResp(t, rec)
	if logs, present := env["logs"]; !present || logs != nil {
		t.Errorf("env logs = %v (present %v), want null", logs, present)
	}
	if env["logsReason"] != "unreadable" {
		t.Errorf("env logsReason = %v, want \"unreadable\"", env["logsReason"])
	}

	rec = httptest.NewRecorder()
	handleLogsClear(rec, httptest.NewRequest(http.MethodPost, "/api/logs-clear", nil))
	if got := decodeResp(t, rec); got["ok"] != false {
		t.Errorf("logs-clear on an unreadable store = %v, want ok false", got)
	}
}

// A store not created yet is empty, which is a fact, not an unknown.
func TestMissingLogStoreIsEmpty(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	count, bytes, err := logStoreSize()
	if err != nil || count != 0 || bytes != 0 {
		t.Fatalf("logStoreSize = %d, %d, %v; want 0, 0, nil", count, bytes, err)
	}
}

// APP-BEHAVIOUR rule 6: the raw error of a failed action lands in the run-log store, where "Send
// logs to the author" finds it - under the %LOCALAPPDATA% in force when it happens.
func TestLogFailureWritesToTheLogStore(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	logFailure("test action", errors.New("raw detail"))
	entries, err := os.ReadDir(report.LogsDir())
	if err != nil || len(entries) != 1 {
		t.Fatalf("log store = %v, %v; want one GUI log", entries, err)
	}
	data, _ := os.ReadFile(filepath.Join(report.LogsDir(), entries[0].Name()))
	if !strings.Contains(string(data), "test action: raw detail") {
		t.Errorf("GUI log = %q", data)
	}
}

// DIAGNOSTIC-REPORT rule 3: the GUI log is redacted when it is written, not only when it is packed.
func TestLogFailureRedactsBeforeTheDisk(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	logFailure("test action", errors.New(`token=Zk93mQ password="hunter two 9x" read C:\Users\jdoe\list.m3u`))
	entries, err := os.ReadDir(report.LogsDir())
	if err != nil || len(entries) != 1 {
		t.Fatalf("log store = %v, %v; want one GUI log", entries, err)
	}
	data, _ := os.ReadFile(filepath.Join(report.LogsDir(), entries[0].Name()))
	for _, secret := range []string{"Zk93mQ", "two 9x", "jdoe"} {
		if strings.Contains(string(data), secret) {
			t.Errorf("%q reached the GUI log: %q", secret, data)
		}
	}
	if !strings.HasSuffix(string(data), "\n") {
		t.Errorf("GUI log line lost its end: %q", data)
	}
}

// APP-BEHAVIOUR 0.13 rule 4, condition 4: an action a standing consent licenses is logged as taken
// under that setting, in the same store.
func TestLogConsentActionNamesItsSetting(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	logConsentAction("automatic update check (GitHub Releases)", "autoUpdates")
	entries, err := os.ReadDir(report.LogsDir())
	if err != nil || len(entries) != 1 {
		t.Fatalf("log store = %v, %v; want one GUI log", entries, err)
	}
	data, _ := os.ReadFile(filepath.Join(report.LogsDir(), entries[0].Name()))
	if !strings.Contains(string(data), `automatic update check (GitHub Releases), under the setting "autoUpdates"`) {
		t.Errorf("GUI log = %q", data)
	}
}

// jsonString quotes a Windows path so it survives as a JSON string literal.
func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestLogStoreSizeFileDOAndDisableParity(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("engineclient is Windows only")
	}
	for _, disable := range []bool{false, true} {
		name := "fake-filedo"
		if disable {
			name = "disabled-fallback"
		}
		t.Run(name, func(t *testing.T) {
			filedoengine.ResetCache()
			t.Cleanup(filedoengine.ResetCache)
			tmp := t.TempDir()
			logPath := filepath.Join(tmp, "filedo.log")
			t.Setenv("LOCALAPPDATA", tmp)
			t.Setenv(filedoengine.ExeOverrideEnv, os.Args[0])
			if disable {
				t.Setenv(filedoengine.DisableEnv, "1")
			} else {
				t.Setenv(filedoengine.DisableEnv, "")
				t.Setenv(filedoenginetest.ModeEnv, "ok")
				t.Setenv(filedoenginetest.LogEnv, logPath)
				t.Setenv(filedoenginetest.NoHistEnv, "1")
			}
			seedLog(t)
			count, total, err := logStoreSize()
			if err != nil || count != 1 || total <= 0 {
				t.Fatalf("logStoreSize = (%d, %d, %v), want (1, >0, nil)", count, total, err)
			}
			if !disable {
				data, rerr := os.ReadFile(logPath)
				if rerr != nil {
					t.Fatalf("fake FileDO was not invoked: %v", rerr)
				}
				if !strings.Contains(string(data), "sizes ") || !strings.Contains(string(data), "nohist") {
					t.Errorf("expected sizes + nohist in %s", data)
				}
			}
		})
	}
}

func TestHandleLogsClearOperationalCauses(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("engineclient is Windows only")
	}
	for _, tc := range []struct {
		mode      string
		wantCause string
	}{
		{"file-in-use", "busy"},
		{"cancelled", "cancelled"},
		{"access-denied", "denied"},
		{"volume-full", "full"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			filedoengine.ResetCache()
			t.Cleanup(filedoengine.ResetCache)
			tmp := t.TempDir()
			t.Setenv("LOCALAPPDATA", tmp)
			t.Setenv(filedoengine.DisableEnv, "")
			t.Setenv(filedoengine.ExeOverrideEnv, os.Args[0])
			t.Setenv(filedoenginetest.ModeEnv, "ok")
			seedLog(t)
			t.Setenv(filedoenginetest.ModeEnv, tc.mode)

			oldSizes := dirSizes
			dirSizes = func(_ context.Context, _ string) (filedoengine.DirSize, error) {
				return filedoengine.DirSize{Files: 1, Bytes: 32}, nil
			}
			t.Cleanup(func() { dirSizes = oldSizes })

			rec := httptest.NewRecorder()
			handleLogsClear(rec, httptest.NewRequest(http.MethodPost, "/api/logs-clear", nil))
			got := decodeResp(t, rec)
			if got["ok"] == true {
				t.Fatalf("expected ok=false for %s, got %v", tc.mode, got)
			}
			if got["cause"] != tc.wantCause {
				t.Errorf("cause = %v, want %q", got["cause"], tc.wantCause)
			}
			if errStr, _ := got["error"].(string); strings.Contains(errStr, filedoenginetest.RawProse) {
				t.Errorf("raw FileDO prose leaked: %q", errStr)
			}
			seedPath := filepath.Join(report.LogsDir(), "run-20260811-140000-1.log")
			if _, statErr := os.Stat(seedPath); statErr != nil {
				t.Fatalf("seeded log must NOT be deleted by fallback on %s: %v", tc.mode, statErr)
			}
			left, err := os.ReadDir(report.LogsDir())
			if err != nil {
				t.Fatalf("ReadDir after %s: %v", tc.mode, err)
			}
			for _, e := range left {
				if data, rerr := os.ReadFile(filepath.Join(report.LogsDir(), e.Name())); rerr == nil {
					if strings.Contains(string(data), filedoenginetest.RawProse) {
						t.Errorf("raw FileDO prose leaked into log %s: %q", e.Name(), string(data))
					}
				}
			}
		})
	}
}
