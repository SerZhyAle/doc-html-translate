package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"doc-html-translate/internal/filedoengine"
	"doc-html-translate/internal/report"
)

// Only archives awaiting review in this launcher can be handed off or discarded.
var pendingReports sync.Map

func handleReport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// A settings blob that cannot be read costs the report one section, not the report.
	settings, settingsErr := os.ReadFile(settingsPath())
	if settingsErr != nil {
		settings = nil
	}
	var review report.ArchiveReview

	path, dropped, err := report.Build(report.BuildOptions{
		AppVersion:   Version,
		Packaged:     isPackaged(),
		SettingsJSON: settings,
		At:           time.Now(),
		Review:       &review,
	})
	if err != nil {
		logFailure("build report", err)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
		return
	}
	info, err := os.Stat(path)
	if err != nil || r.Context().Err() != nil {
		discardReport(path)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false})
		return
	}
	if settingsErr != nil && !errors.Is(settingsErr, os.ErrNotExist) {
		review.Entries = append(review.Entries, report.ReviewEntry{Name: "settings.json", Status: "unreadable"})
	}
	pendingReports.Store(path, struct{}{})
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":      true,
		"path":    path,
		"name":    filepath.Base(path),
		"dropped": dropped,
		"bytes":   info.Size(),
		"entries": review.Entries,
		"canMail": info.Size() <= report.MaxArchiveBytes,
	})
}

func discardReport(path string) bool {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		logFailure("discard pending report", err)
		return false
	}
	return true
}

func discardPendingReports() {
	pendingReports.Range(func(key, _ any) bool {
		if _, ok := pendingReports.LoadAndDelete(key); ok {
			discardReport(key.(string))
		}
		return true
	})
}

func handleReportReview(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path   string
		Action string
		Body   string
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if req.Action != "cancel" && req.Action != "save" && req.Action != "mail" {
		http.Error(w, "bad report action", http.StatusBadRequest)
		return
	}
	if _, ok := pendingReports.LoadAndDelete(req.Path); !ok {
		http.Error(w, "no pending report", http.StatusNotFound)
		return
	}
	path := req.Path
	result := "saved"
	switch req.Action {
	case "cancel":
		result = "cancelled"
		if !discardReport(path) {
			result = "cleanupFailed"
		}
	case "save":
		_ = revealInExplorer(path)
	case "mail":
		info, err := os.Stat(path)
		if err != nil {
			result = "missing"
		} else if info.Size() > report.MaxArchiveBytes {
			_ = revealInExplorer(path)
		} else {
			result = handoffReport(path, "doc-html-translate "+Version+" - log report", req.Body)
		}
	}
	_ = json.NewEncoder(w).Encode(map[string]string{"result": result})
}

func handoffReport(path, subject, body string) string {
	switch composeReportMail(path, authorEmail, subject, body) {
	case mailCompleted:
		return "completed"
	case mailCancelled:
		if !discardReport(path) {
			return "cleanupFailed"
		}
		return "cancelled"
	}
	copied := copyReportFile(path)
	_ = revealInExplorer(path)
	if mailHandlerRegistered() {
		params := url.Values{"subject": {subject}, "body": {body}}
		mailto := (&url.URL{Scheme: "mailto", Opaque: authorEmail, RawQuery: strings.ReplaceAll(params.Encode(), "+", "%20")}).String()
		if openTarget(mailto) == nil {
			if copied {
				return "attach"
			}
			return "attachFromFolder"
		}
	}
	return "saved"
}

// revealInExplorer selects a file in a new Explorer window. Indirected so the containment
// guard can be tested without a test run opening file-manager windows.
var revealInExplorer = func(path string) error {
	// Explorer reports a non-zero exit code even when it did open the window, so the only
	// honest signal available is whether the process started at all.
	return startDetached(exec.Command("explorer.exe", "/select,"+path))
}

// insideReportDir reports whether path is a file the app itself wrote under report.Dir().
// The page sends back a path the server handed it, but a handler that opens or reveals an
// arbitrary path on request is a file-manager for the whole disk, so the claim is re-checked
// here rather than trusted.
func insideReportDir(path string) bool {
	abs, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	root, err := filepath.Abs(report.Dir())
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// pathRequest decodes the shared {"path":".."} body and applies the containment check,
// answering the caller itself when either fails.
func pathRequest(w http.ResponseWriter, r *http.Request) (string, bool) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return "", false
	}
	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return "", false
	}
	if !insideReportDir(req.Path) {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "outside the report folder"})
		return "", false
	}
	return req.Path, true
}

// handleReportReveal opens the archive's folder with the file selected, so attaching it is
// one drag. The app never attaches it - see the ticket's ADR-3.
func handleReportReveal(w http.ResponseWriter, r *http.Request) {
	path, ok := pathRequest(w, r)
	if !ok {
		return
	}
	if err := revealInExplorer(path); err != nil {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
}

// handleReportOpen opens the archive itself, so the user can see what they are about to send
// before they send it.
func handleReportOpen(w http.ResponseWriter, r *http.Request) {
	path, ok := pathRequest(w, r)
	if !ok {
		return
	}
	if err := openTarget(path); err != nil {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
}

// handleLogsClear empties the run-log store for a user who would rather not keep a history.
// The page confirms first (APP-BEHAVIOUR rule 5); "cleared" says how many logs there were, so an
// empty store is reported as nothing to clear rather than as a success. A store that cannot be
// read is a failure, never "nothing to clear" (WINDOWS-UI section 7).
//
//	POST → {"ok":true,"cleared":N} | {"ok":false,"error":".."}
func handleLogsClear(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	count, _, err := logStoreSize()
	if err != nil {
		logFailure("measure log store", err)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "the log store could not be read"})
		return
	}
	if count == 0 {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "cleared": 0})
		return
	}
	if err := report.ClearLogsContext(context.WithoutCancel(r.Context())); err != nil {
		var opErr *filedoengine.OperationalErr
		if errors.As(err, &opErr) {
			logFailure("clear logs", errors.New(opErr.Summary))
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "cause": deleteCause(opErr), "error": opErr.Summary})
			return
		}
		logFailure("clear logs", err)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "cleared": count})
}
