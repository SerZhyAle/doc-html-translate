// Package resultviewer locates, probes, and launches Fast Media Sorter & Sharing
// as an optional viewer for converted HTML output folders (OCR-INVOCATION 1.3 Part 2).
package resultviewer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"doc-html-translate/internal/browser"
	"doc-html-translate/internal/config"
	"doc-html-translate/internal/i18n"
	"doc-html-translate/internal/outputpath"
	"doc-html-translate/internal/procrun"
)

// Reason identifies why Fast Media Sorter & Sharing could not be offered or used.
type Reason string

const (
	ReasonNone           Reason = ""
	ReasonNotFound       Reason = "not-found"
	ReasonNotAbsolute    Reason = "not-absolute"
	ReasonTooOld         Reason = "too-old"
	ReasonOff            Reason = "off"
	ReasonRuntimeMissing Reason = "runtime-missing"
	ReasonUnsupported    Reason = "unsupported"
	ReasonUnavailable    Reason = "unavailable"
	ReasonBusy           Reason = "busy"
	ReasonTimeout        Reason = "timeout"
	ReasonRefused        Reason = "refused"
	ReasonFailed         Reason = "failed"
)

// Status describes the result of locating and probing the viewer.
type Status struct {
	Found        bool   `json:"found"`
	HasVerbs     bool   `json:"hasVerbs"`
	Available    bool   `json:"available"`
	Path         string `json:"path,omitempty"`
	Source       string `json:"source,omitempty"`
	Reason       Reason `json:"reason,omitempty"`
	RecordSchema int    `json:"recordSchema,omitempty"`
}

// OpenOptions configures OpenResult.
type OpenOptions struct {
	OpenWith    string
	ViewerPath  string
	Lang        string
	BrowserOpen func(string) error
}

// OpenOutcome reports which program opened the result and any browser fallback reason.
type OpenOutcome struct {
	Used            string `json:"used"`
	ViewerPath      string `json:"viewerPath,omitempty"`
	FallbackReason  Reason `json:"fallbackReason,omitempty"`
	FallbackMessage string `json:"fallbackMessage,omitempty"`
}

var (
	probeTimeout = 5 * time.Second
	openTimeout  = 60 * time.Second
	runOneshot   = defaultRunOneshot
	runPageOpen  = defaultRunPageOpen
)

// SetRegistryReaderForTest overrides the HKCU viewer command lookup for tests and returns a restore function.
func SetRegistryReaderForTest(fn func() (string, bool)) func() {
	orig := readRegistryCommand
	readRegistryCommand = fn
	return func() { readRegistryCommand = orig }
}

func defaultRunOneshot(ctx context.Context, exePath string, args []string, timeout time.Duration) ([]byte, bool, error) {
	res, err := procrun.Run(ctx, procrun.Cmd{
		Tool:      "FastMediaSorter_LITE",
		Path:      exePath,
		Args:      args,
		Timeout:   timeout,
		MaxStdout: 2 << 20,
		MaxStderr: 64 << 10,
	})
	if err != nil {
		return res.Stdout, errors.Is(err, procrun.ErrTimeout), err
	}
	return res.Stdout, false, nil
}

// defaultRunPageOpen starts `page open --in <folder>` without attaching a
// KILL_ON_JOB_CLOSE job object so a cold-started viewer window survives exit.
func defaultRunPageOpen(ctx context.Context, exePath, outputDir string, timeout time.Duration) (exitCode int, outText string, timedOut bool, startErr error) {
	runCtx := ctx
	if timeout > 0 {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	cmd := exec.CommandContext(runCtx, exePath, "page", "open", "--in", outputDir)
	cmd.WaitDelay = 3 * time.Second
	stdout := &boundedBuffer{limit: 64 << 10}
	stderr := &boundedBuffer{limit: 64 << 10}
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	err := cmd.Run()
	combined := strings.TrimSpace(string(stdout.buf) + "\n" + string(stderr.buf))
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		return -1, combined, true, nil
	}
	if err == nil || errors.Is(err, exec.ErrWaitDelay) {
		return 0, combined, false, nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), combined, false, nil
	}
	return -1, combined, false, err
}

type boundedBuffer struct {
	buf   []byte
	limit int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	room := b.limit - len(b.buf)
	if room > 0 {
		if len(p) <= room {
			b.buf = append(b.buf, p...)
		} else {
			b.buf = append(b.buf, p[:room]...)
		}
	}
	return len(p), nil
}

// Locate resolves an absolute path to FastMediaSorter_LITE.exe in contract order:
// user-supplied path first, then HKCU\Software\Classes\Applications\FastMediaSorter_LITE.exe\shell\open\command.
func Locate(userPath string) (path, source string, reason Reason) {
	userPath = strings.TrimSpace(userPath)
	if userPath != "" {
		if !isAbsoluteExePath(userPath) {
			return "", "", ReasonNotAbsolute
		}
		if isRegularFile(userPath) {
			return filepath.Clean(userPath), "custom", ReasonNone
		}
	}

	if cmdLine, ok := readRegistryCommand(); ok {
		if exe := extractExeFromCommand(cmdLine); exe != "" && isAbsoluteExePath(exe) && isRegularFile(exe) {
			return filepath.Clean(exe), "registry", ReasonNone
		}
	}
	return "", "", ReasonNotFound
}

func isRegularFile(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}

// extractExeFromCommand extracts the executable path from a Windows shell\open\command value.
func extractExeFromCommand(cmd string) string {
	s := strings.TrimSpace(cmd)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, `"`) {
		if end := strings.IndexByte(s[1:], '"'); end >= 0 {
			return strings.TrimSpace(s[1 : 1+end])
		}
		return ""
	}
	lower := strings.ToLower(s)
	searchFrom := 0
	for {
		idx := strings.Index(lower[searchFrom:], ".exe")
		if idx < 0 {
			break
		}
		end := searchFrom + idx + len(".exe")
		if end == len(s) || s[end] == ' ' || s[end] == '\t' {
			return strings.TrimSpace(s[:end])
		}
		searchFrom = end
	}
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

// Probe locates Fast Media Sorter & Sharing and queries `commands --json` and `page status --json`.
func Probe(ctx context.Context, userPath string) Status {
	exePath, source, reason := Locate(userPath)
	if exePath == "" {
		return Status{Reason: reason}
	}

	manifestOut, timedOut, err := runOneshot(ctx, exePath, []string{"commands", "--json"}, probeTimeout)
	if timedOut {
		return Status{Found: true, Path: exePath, Source: source, Reason: ReasonTimeout}
	}
	if err != nil || !hasViewerVerbs(manifestOut) {
		return Status{Found: true, Path: exePath, Source: source, Reason: ReasonTooOld}
	}

	statusOut, timedOut, err := runOneshot(ctx, exePath, []string{"page", "status", "--json"}, probeTimeout)
	if timedOut {
		return Status{Found: true, HasVerbs: true, Path: exePath, Source: source, Reason: ReasonTimeout}
	}
	if err != nil {
		return Status{Found: true, HasVerbs: true, Path: exePath, Source: source, Reason: ReasonUnavailable}
	}

	ps, ok := parsePageStatus(statusOut)
	if !ok {
		return Status{Found: true, HasVerbs: true, Path: exePath, Source: source, Reason: ReasonUnavailable}
	}
	if !ps.Available {
		return Status{
			Found:        true,
			HasVerbs:     true,
			Available:    false,
			Path:         exePath,
			Source:       source,
			Reason:       mapStatusReason(ps.Reason),
			RecordSchema: ps.RecordSchema,
		}
	}
	if ps.RecordSchema > 0 && ps.RecordSchema < outputpath.MarkerSchema {
		return Status{
			Found:        true,
			HasVerbs:     true,
			Available:    false,
			Path:         exePath,
			Source:       source,
			Reason:       ReasonTooOld,
			RecordSchema: ps.RecordSchema,
		}
	}
	return Status{
		Found:        true,
		HasVerbs:     true,
		Available:    true,
		Path:         exePath,
		Source:       source,
		Reason:       ReasonNone,
		RecordSchema: ps.RecordSchema,
	}
}

func trimBOM(b []byte) []byte {
	b = bytes.TrimSpace(b)
	return bytes.TrimPrefix(b, []byte{0xEF, 0xBB, 0xBF})
}

func hasViewerVerbs(raw []byte) bool {
	var manifest struct {
		Commands []struct {
			Name string `json:"name"`
		} `json:"commands"`
	}
	if err := json.Unmarshal(trimBOM(raw), &manifest); err != nil {
		return false
	}
	var hasStatus, hasOpen bool
	for _, c := range manifest.Commands {
		switch c.Name {
		case "page status":
			hasStatus = true
		case "page open":
			hasOpen = true
		}
	}
	return hasStatus && hasOpen
}

type pageStatusPayload struct {
	Available    bool
	Reason       string
	RecordSchema int
}

func parsePageStatus(raw []byte) (pageStatusPayload, bool) {
	type fields struct {
		Available    *bool  `json:"available"`
		Reason       string `json:"reason"`
		RecordSchema int    `json:"recordSchema"`
	}
	var doc struct {
		fields
		Data *fields `json:"data"`
	}
	if err := json.Unmarshal(trimBOM(raw), &doc); err != nil {
		return pageStatusPayload{}, false
	}
	src := &doc.fields
	if doc.Data != nil && doc.Data.Available != nil {
		src = doc.Data
	}
	if src.Available == nil {
		return pageStatusPayload{}, false
	}
	return pageStatusPayload{
		Available:    *src.Available,
		Reason:       strings.TrimSpace(src.Reason),
		RecordSchema: src.RecordSchema,
	}, true
}

func mapStatusReason(r string) Reason {
	switch strings.ToLower(strings.TrimSpace(r)) {
	case "off":
		return ReasonOff
	case "runtime-missing":
		return ReasonRuntimeMissing
	case "unsupported":
		return ReasonUnsupported
	default:
		return ReasonUnavailable
	}
}

// OpenResult opens outputDir in Fast Media Sorter & Sharing when opts.OpenWith is "viewer"
// and the viewer is ready; otherwise it opens indexPath in the system browser and explains why.
func OpenResult(ctx context.Context, outputDir, indexPath string, opts OpenOptions) (OpenOutcome, error) {
	openBrowser := opts.BrowserOpen
	if openBrowser == nil {
		openBrowser = browser.Open
	}
	if opts.OpenWith != config.OpenWithViewer {
		err := openBrowser(indexPath)
		return OpenOutcome{Used: config.OpenWithBrowser}, err
	}

	st := Probe(ctx, opts.ViewerPath)
	if !st.Available {
		return fallbackToBrowser(openBrowser, indexPath, opts.Lang, st.Reason)
	}

	exitCode, outText, timedOut, startErr := runPageOpen(ctx, st.Path, outputDir, openTimeout)
	if startErr == nil && !timedOut && exitCode == 0 {
		return OpenOutcome{Used: config.OpenWithViewer, ViewerPath: st.Path}, nil
	}
	return fallbackToBrowser(openBrowser, indexPath, opts.Lang, classifyOpenFailure(exitCode, outText, timedOut, startErr))
}

func classifyOpenFailure(exitCode int, outText string, timedOut bool, startErr error) Reason {
	if timedOut || exitCode == 2 {
		return ReasonTimeout
	}
	if exitCode == 11 {
		lower := strings.ToLower(outText)
		switch {
		case strings.Contains(lower, "busy") || strings.Contains(lower, "занят") || strings.Contains(lower, "зайнят"):
			return ReasonBusy
		case strings.Contains(lower, "off") || strings.Contains(lower, "disabled") || strings.Contains(lower, "выключен") || strings.Contains(lower, "вимкнен"):
			return ReasonOff
		default:
			return ReasonRefused
		}
	}
	if exitCode == 10 {
		return ReasonRefused
	}
	if errors.Is(startErr, os.ErrNotExist) {
		return ReasonNotFound
	}
	return ReasonFailed
}

func fallbackToBrowser(openBrowser func(string) error, indexPath, lang string, reason Reason) (OpenOutcome, error) {
	err := openBrowser(indexPath)
	return OpenOutcome{
		Used:            config.OpenWithBrowser,
		FallbackReason:  reason,
		FallbackMessage: FallbackMessage(lang, reason),
	}, err
}

// FallbackMessage returns one localized sentence explaining why the system browser opened instead of the viewer.
func FallbackMessage(lang string, reason Reason) string {
	if lang == "" {
		lang = i18n.Language()
	}
	var key string
	switch reason {
	case ReasonNotFound:
		key = "Fast Media Sorter & Sharing was not found; opened in the browser instead."
	case ReasonNotAbsolute:
		key = "Fast Media Sorter & Sharing path must be a full path; opened in the browser instead."
	case ReasonTooOld:
		key = "Fast Media Sorter & Sharing is too old to show converted pages; opened in the browser instead."
	case ReasonOff:
		key = "Page view is turned off in Fast Media Sorter & Sharing; opened in the browser instead."
	case ReasonRuntimeMissing:
		key = "WebView2 runtime is missing for Fast Media Sorter & Sharing; opened in the browser instead."
	case ReasonUnsupported:
		key = "Fast Media Sorter & Sharing cannot show converted pages on this system; opened in the browser instead."
	case ReasonBusy:
		key = "Fast Media Sorter & Sharing is busy; opened in the browser instead."
	case ReasonTimeout:
		key = "Fast Media Sorter & Sharing did not answer in time; opened in the browser instead."
	default:
		key = "Fast Media Sorter & Sharing could not show the result; opened in the browser instead."
	}
	return i18n.T(lang, key)
}
