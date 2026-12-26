//go:build windows

package filedoengine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"doc-html-translate/internal/engineclient"
	"golang.org/x/sys/windows"
)

const (
	recycleTimeout        = 10 * time.Minute
	listTimeout           = 30 * time.Second
	hashTimeout           = 2 * time.Minute
	copyTimeout           = 5 * time.Minute
	maxManifestProbeBytes = 2 * 1024 * 1024
	maxDeleteBatchPaths   = 64
	maxDeleteBatchBytes   = 8000
)

type clientCacheKey struct {
	appDir   string
	stateDir string
}

// sharedCache caches probed FileDO capability manifests across calls, keyed by
// (Exe, LastWriteTimeUtc, cliVersion).
var (
	sharedCache = engineclient.NewManifestCache()

	clientMu       sync.Mutex
	reusableClient *engineclient.Client
	reusableKey    clientCacheKey
)

// executable is replaceable by tests to simulate installed/carried layouts.
var executable = os.Executable

// resolvePrimary and resolveSharedOnly are replaceable by offline tests so
// discovery tests never depend on the host PC's live Windows registry.
var (
	resolvePrimary = func(ctx context.Context, op string, requiredOptions ...string) engineclient.ResolvedCopy {
		return NewClient().ResolveFor(ctx, op, requiredOptions...)
	}
	resolveSharedOnly = func(ctx context.Context, op string, requiredOptions ...string) engineclient.ResolvedCopy {
		return newSharedOnlyClient().ResolveFor(ctx, op, requiredOptions...)
	}
)

// SetSharedLookupForTest isolates offline discovery tests from the host PC's
// live HKCU registry and Program Files installs while keeping override vars
// (DOCHT_FILEDO_DISABLE, DOCHT_FILEDO_EXE, DOCHT_FILEDO), flat-carried probing,
// missing-marker detection, and rule 4 tie-breaking fully real.
func SetSharedLookupForTest(sharedExe string) func() {
	oldPrimary := resolvePrimary
	oldShared := resolveSharedOnly

	probeOne := func(ctx context.Context, exe, op string, requiredOptions ...string) engineclient.ResolvedCopy {
		exe = strings.TrimSpace(exe)
		if exe == "" {
			return engineclient.ResolvedCopy{
				Fallback:       engineclient.FallbackMissingExecutable,
				FallbackDetail: "none-found",
			}
		}
		st, err := os.Stat(exe)
		if err != nil || st.IsDir() {
			return engineclient.ResolvedCopy{
				Fallback:       engineclient.FallbackMissingExecutable,
				FallbackDetail: "missing",
			}
		}
		resolvedExe := exe
		if real, rerr := filepath.EvalSymlinks(exe); rerr == nil && isAbsWindowsPath(real) {
			resolvedExe = filepath.Clean(real)
			if rsi, serr := os.Stat(resolvedExe); serr == nil && !rsi.IsDir() {
				st = rsi
			}
		}
		m, _, perr := sharedCache.GetOrProbe(ctx, resolvedExe, st.ModTime().UTC(), "", probeManifestWindows)
		if perr != nil {
			kind, ok := engineclient.FallbackKindOf(perr)
			if !ok {
				kind = engineclient.ClassifyStartError(perr)
			}
			return engineclient.ResolvedCopy{
				Fallback:       kind,
				FallbackDetail: "probe-failed",
			}
		}
		if !m.SupportsAll(op, requiredOptions...) {
			return engineclient.ResolvedCopy{
				Fallback:       engineclient.FallbackUnsupportedVerbOrOption,
				FallbackDetail: "capability-missing",
			}
		}
		return engineclient.ResolvedCopy{
			Exe:        resolvedExe,
			Source:     engineclient.SourceSharedPath,
			Carried:    false,
			ModTimeUTC: st.ModTime().UTC(),
			Manifest:   m,
		}
	}

	resolvePrimary = func(ctx context.Context, op string, requiredOptions ...string) engineclient.ResolvedCopy {
		if IsDisabled() {
			return engineclient.ResolvedCopy{
				Source:         engineclient.SourceDisabled,
				Fallback:       engineclient.FallbackMissingExecutable,
				FallbackDetail: "disabled",
			}
		}
		if strings.TrimSpace(os.Getenv(ExeOverrideEnv)) != "" || strings.TrimSpace(os.Getenv(LegacyOverrideEnv)) != "" {
			return NewClient().ResolveFor(ctx, op, requiredOptions...)
		}
		return probeOne(ctx, sharedExe, op, requiredOptions...)
	}
	resolveSharedOnly = func(ctx context.Context, op string, requiredOptions ...string) engineclient.ResolvedCopy {
		if IsDisabled() {
			return engineclient.ResolvedCopy{
				Source:         engineclient.SourceDisabled,
				Fallback:       engineclient.FallbackMissingExecutable,
				FallbackDetail: "disabled",
			}
		}
		return probeOne(ctx, sharedExe, op, requiredOptions...)
	}
	return func() {
		resolvePrimary = oldPrimary
		resolveSharedOnly = oldShared
		_ = Close()
	}
}

// ResetCache clears the shared manifest cache (for tests) and closes any
// active Tier B session.
func ResetCache() {
	_ = Close()
	sharedCache.Clear()
}

// SetExecutableForTest replaces os.Executable for offline discovery tests and
// returns a restore function.
func SetExecutableForTest(fn func() (string, error)) func() {
	old := executable
	if fn == nil {
		executable = os.Executable
	} else {
		executable = fn
	}
	return func() {
		executable = old
		_ = Close()
	}
}

func resolvedAppDir() string {
	self, err := executable()
	if err != nil {
		return ""
	}
	if real, err := filepath.EvalSymlinks(self); err == nil {
		self = real
	}
	return filepath.Dir(self)
}

func isAbsWindowsPath(p string) bool {
	p = strings.TrimSpace(p)
	if len(p) >= 3 &&
		((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z')) &&
		p[1] == ':' &&
		(p[2] == '\\' || p[2] == '/') {
		return true
	}
	if len(p) >= 5 && p[0] == '\\' && p[1] == '\\' {
		rest := p[2:]
		sep := strings.IndexAny(rest, `\/`)
		if sep > 0 && sep+1 < len(rest) {
			return true
		}
	}
	return false
}

// NewClient constructs a configured engineclient.Client for this product.
func NewClient() *engineclient.Client {
	return engineclient.New(engineclient.Config{
		AppEnvPrefix:      AppEnvPrefix,
		LegacyExeEnvNames: []string{LegacyOverrideEnv},
		AppDir:            resolvedAppDir(),
		StateDir:          StateDir(),
		Cache:             sharedCache,
	})
}

// sharedClient returns a reusable Tier-B-capable engineclient.Client keyed by
// (resolvedAppDir, StateDir). If either changes, the old session is closed.
func sharedClient() *engineclient.Client {
	key := clientCacheKey{
		appDir:   strings.ToLower(resolvedAppDir()),
		stateDir: strings.ToLower(StateDir()),
	}
	clientMu.Lock()
	if reusableClient != nil && reusableKey == key {
		c := reusableClient
		clientMu.Unlock()
		return c
	}
	old := reusableClient
	c := NewClient()
	reusableClient = c
	reusableKey = key
	clientMu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	return c
}

// Close shuts down any active Tier B resident session cleanly.
func Close() error {
	clientMu.Lock()
	old := reusableClient
	reusableClient = nil
	reusableKey = clientCacheKey{}
	clientMu.Unlock()
	if old != nil {
		return old.Close()
	}
	return nil
}

func newSharedOnlyClient() *engineclient.Client {
	// Point AppDir at a nonexistent sentinel folder so engineclient skips its
	// carried-copy step and resolves strictly shared installs.
	sentinel := filepath.Join(os.TempDir(), "doc-html-translate-no-carried-sentinel")
	return engineclient.New(engineclient.Config{
		AppEnvPrefix:      AppEnvPrefix,
		LegacyExeEnvNames: []string{LegacyOverrideEnv},
		AppDir:            sentinel,
		StateDir:          StateDir(),
		Cache:             sharedCache,
	})
}

// probeManifestWindows invokes `<exe> commands --json` with CREATE_NO_WINDOW
// and null stdin, bounding stdout to 2 MiB.
func probeManifestWindows(ctx context.Context, exe string) ([]byte, error) {
	if !isAbsWindowsPath(exe) {
		return nil, &engineclient.FallbackError{
			Kind: engineclient.FallbackMissingExecutable,
			Verb: "commands",
			Code: "relative-path",
		}
	}
	probeCtx, cancel := context.WithTimeout(ctx, engineclient.DefaultProbeTimeout)
	defer cancel()

	cmd := exec.CommandContext(probeCtx, exe, "commands", "--json")
	cmd.Stdin = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NO_WINDOW,
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, &engineclient.FallbackError{
			Kind: engineclient.FallbackStartFailed,
			Verb: "commands",
			Code: "probe-pipe",
			Err:  err,
		}
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return nil, &engineclient.FallbackError{
			Kind: engineclient.ClassifyStartError(err),
			Verb: "commands",
			Code: "probe-start-failed",
			Err:  err,
		}
	}
	data, readErr := io.ReadAll(io.LimitReader(stdout, maxManifestProbeBytes+1))
	waitErr := cmd.Wait()
	if readErr != nil {
		return nil, &engineclient.FallbackError{
			Kind: engineclient.FallbackInvalidOutput,
			Verb: "commands",
			Code: "probe-read-failed",
			Err:  readErr,
		}
	}
	if len(data) > maxManifestProbeBytes {
		return nil, &engineclient.FallbackError{
			Kind: engineclient.FallbackInvalidOutput,
			Verb: "commands",
			Code: "manifest-too-large",
		}
	}
	trimmed := bytes.TrimSpace(data)
	if waitErr != nil && len(trimmed) == 0 {
		return nil, &engineclient.FallbackError{
			Kind: engineclient.FallbackInvalidOutput,
			Verb: "commands",
			Code: "probe-exit-nonzero",
			Err:  waitErr,
		}
	}
	if waitErr != nil {
		if _, parseErr := engineclient.ParseManifest(trimmed); parseErr != nil {
			return nil, &engineclient.FallbackError{
				Kind: engineclient.FallbackInvalidOutput,
				Verb: "commands",
				Code: "probe-exit-nonzero",
				Err:  waitErr,
			}
		}
	}
	return trimmed, nil
}

// resolveFlatCarried checks the D2HTML-0290 flat carried layout
// (<realAppDir>\filedo.exe + sibling <realAppDir>\filedo.carried) alongside
// engineclient's nested <realAppDir>\filedo\filedo.exe layout.
func resolveFlatCarried(ctx context.Context, op string, requiredOptions ...string) (engineclient.ResolvedCopy, bool) {
	dir := resolvedAppDir()
	if !isAbsWindowsPath(dir) {
		return engineclient.ResolvedCopy{}, false
	}
	exe := filepath.Join(dir, ExeName)
	st, err := os.Stat(exe)
	if err != nil || st.IsDir() {
		return engineclient.ResolvedCopy{}, false
	}
	marker := filepath.Join(dir, MarkerName)
	mst, merr := os.Stat(marker)
	if merr != nil || mst.IsDir() {
		return engineclient.ResolvedCopy{
			Fallback:       engineclient.FallbackMissingCarriedMarker,
			FallbackDetail: "missing-carried-marker",
		}, true
	}
	resolvedExe := exe
	if real, rerr := filepath.EvalSymlinks(exe); rerr == nil && isAbsWindowsPath(real) {
		resolvedExe = filepath.Clean(real)
		if rsi, serr := os.Stat(resolvedExe); serr == nil && !rsi.IsDir() {
			st = rsi
		}
	}
	m, _, perr := sharedCache.GetOrProbe(ctx, resolvedExe, st.ModTime().UTC(), "", probeManifestWindows)
	if perr != nil {
		kind, ok := engineclient.FallbackKindOf(perr)
		if !ok {
			kind = engineclient.ClassifyStartError(perr)
		}
		return engineclient.ResolvedCopy{
			Fallback:       kind,
			FallbackDetail: "probe-failed",
		}, true
	}
	if !m.SupportsAll(op, requiredOptions...) {
		return engineclient.ResolvedCopy{
			Fallback:       engineclient.FallbackUnsupportedVerbOrOption,
			FallbackDetail: "capability-missing",
		}, true
	}
	return engineclient.ResolvedCopy{
		Exe:        resolvedExe,
		Source:     engineclient.SourceCarried,
		Carried:    true,
		ModTimeUTC: st.ModTime().UTC(),
		Manifest:   m,
	}, true
}

// Resolve locates the best qualifying filedo.exe copy using the hybrid
// read-only discovery order (WINDOWS-FILE-ENGINE rule 4, E2).
func Resolve(ctx context.Context) engineclient.ResolvedCopy {
	return ResolveFor(ctx, "")
}

// ResolveFor locates the best qualifying filedo.exe copy advertising op and
// every option in requiredOptions, honoring both nested (<appDir>\filedo\filedo.exe)
// and D2HTML-0290 flat (<appDir>\filedo.exe) carried layouts with exact rule 4
// tie-breaking (shared wins ties and newer versions).
func ResolveFor(ctx context.Context, op string, requiredOptions ...string) engineclient.ResolvedCopy {
	if ctx == nil {
		ctx = context.Background()
	}
	rc := resolvePrimary(ctx, op, requiredOptions...)
	switch rc.Source {
	case engineclient.SourceDisabled,
		engineclient.SourceEnvOverride,
		engineclient.SourceLegacyOverride,
		engineclient.SourceCarried:
		return rc
	}
	flat, found := resolveFlatCarried(ctx, op, requiredOptions...)
	if !found {
		return rc
	}
	if !flat.Available() {
		if !rc.Available() {
			// Preserve an explicit missing-carried-marker finding over generic none-found.
			if flat.Fallback == engineclient.FallbackMissingCarriedMarker && rc.Fallback == engineclient.FallbackMissingExecutable {
				return flat
			}
			if rc.Fallback == engineclient.FallbackMissingExecutable && flat.Fallback != engineclient.FallbackNone {
				return flat
			}
		}
		return rc
	}
	if !rc.Available() {
		return flat
	}
	// Tie-break: prefer shared whenever shared.cliVersion >= carried.cliVersion.
	if cmp, err := engineclient.CompareCLIVersion(rc.Manifest.CLIVersion, flat.Manifest.CLIVersion); err == nil && cmp < 0 {
		return flat
	}
	return rc
}

// ResolveSharedFor resolves strictly shared (non-carried) filedo.exe installs
// advertising op and requiredOptions. Used by fdsec when a carried copy reports
// exit 22 (unsupported).
func ResolveSharedFor(ctx context.Context, op string, requiredOptions ...string) engineclient.ResolvedCopy {
	if ctx == nil {
		ctx = context.Background()
	}
	return resolveSharedOnly(ctx, op, requiredOptions...)
}

// CanRecycle reports whether a qualifying FileDO copy supporting `delete --yes --json`
// is available (and not disabled via DOCHT_FILEDO_DISABLE).
func CanRecycle(ctx context.Context) bool {
	return ResolveFor(ctx, "delete", "--yes", "--json").Available()
}

func runResolved(ctx context.Context, verb string, requiredOptions, args []string, timeout time.Duration, mutating, readOnly bool) (*engineclient.RunResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	rc := ResolveFor(ctx, verb, requiredOptions...)
	if !rc.Available() {
		kind := rc.Fallback
		if !kind.IsFallback() {
			kind = engineclient.FallbackMissingExecutable
		}
		detail := engineclient.SanitizeDiagnosticToken(rc.FallbackDetail)
		summary := "verb=" + verb + " fallback=" + string(kind)
		if detail != "" {
			summary += " reason=" + detail
		}
		return nil, &FallbackErr{Kind: string(kind), Summary: summary}
	}
	res, err := sharedClient().RunWithCopy(ctx, rc, engineclient.RunRequest{
		Verb:            verb,
		Args:            args,
		RequiredOptions: requiredOptions,
		StateDir:        StateDir(),
		Timeout:         timeout,
		Mutating:        mutating,
		ReadOnly:        readOnly,
	})
	if res != nil && res.Decision.AllowFallback {
		return nil, &FallbackErr{
			Kind:    string(res.Decision.Kind),
			Summary: res.SafeSummary(),
		}
	}
	if err != nil {
		if kind, ok := engineclient.FallbackKindOf(err); ok {
			summary := ""
			if res != nil {
				summary = res.SafeSummary()
			}
			if summary == "" {
				summary = err.Error()
			}
			return nil, &FallbackErr{Kind: string(kind), Summary: summary}
		}
		var opErr *OperationalErr
		if errors.As(err, &opErr) {
			return nil, opErr
		}
		return nil, &FallbackErr{
			Kind:    string(engineclient.FallbackStartFailed),
			Summary: "verb=" + verb + " fallback=StartFailed",
		}
	}
	if res == nil {
		return nil, &FallbackErr{
			Kind:    string(engineclient.FallbackInvalidOutput),
			Summary: "verb=" + verb + " fallback=InvalidOutput reason=empty-response",
		}
	}
	return res, nil
}

func opErrFromResult(res *engineclient.RunResult) *OperationalErr {
	return &OperationalErr{
		Cause:    MapOpCause(res.ExitCode, res.Outcome.Reason, res.Stopped),
		ExitCode: res.ExitCode,
		Reason:   engineclient.SanitizeDiagnosticToken(res.Outcome.Reason),
		Summary:  res.SafeSummary(),
	}
}

func invalidOutputErr(verb, reason string) *FallbackErr {
	return &FallbackErr{
		Kind:    string(engineclient.FallbackInvalidOutput),
		Summary: "verb=" + verb + " fallback=InvalidOutput reason=" + reason,
	}
}

func asInt64(v any) (int64, bool) {
	switch x := v.(type) {
	case json.Number:
		s := strings.TrimSpace(x.String())
		if s == "" || strings.ContainsAny(s, ".eE") {
			return 0, false
		}
		n, err := strconv.ParseInt(s, 10, 64)
		return n, err == nil
	case int:
		return int64(x), true
	case int64:
		return x, true
	case int32:
		return int64(x), true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || math.Trunc(x) != x {
			return 0, false
		}
		if x < float64(math.MinInt64) || x >= 9223372036854775808.0 {
			return 0, false
		}
		return int64(x), true
	default:
		return 0, false
	}
}

// Recycle moves path to the Windows Recycle Bin through filedo/engineclient
// with host-isolated FILEDO_STATE_DIR and nohist when advertised.
//
// Fallback boundary (WINDOWS-FILE-ENGINE rule 16):
//   - Returns *FallbackErr ONLY on engine unavailability or transport/protocol defects.
//   - Returns *OperationalErr on every valid structured operational failure or cancel;
//     callers MUST NOT retry *OperationalErr in-process.
func Recycle(ctx context.Context, path string) error {
	return DeleteFiles(ctx, []string{path})
}

// DeleteFiles moves paths to the Windows Recycle Bin in bounded batches through
// filedo/engineclient with host-isolated FILEDO_STATE_DIR and nohist when
// advertised.
func DeleteFiles(ctx context.Context, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	absPaths := make([]string, 0, len(paths))
	for _, p := range paths {
		abs, err := filepath.Abs(p)
		if err != nil {
			return &OperationalErr{
				Cause:   CauseFailed,
				Reason:  "bad-argument",
				Summary: "verb=delete cause=failed reason=bad-argument",
			}
		}
		absPaths = append(absPaths, abs)
	}
	for i := 0; i < len(absPaths); {
		var chunk []string
		bytesUsed := 0
		for i < len(absPaths) && len(chunk) < maxDeleteBatchPaths {
			next := absPaths[i]
			if len(chunk) > 0 && bytesUsed+len(next)+1 > maxDeleteBatchBytes {
				break
			}
			chunk = append(chunk, next)
			bytesUsed += len(next) + 1
			i++
		}
		args := make([]string, 0, len(chunk)+3)
		args = append(args, "delete")
		args = append(args, chunk...)
		args = append(args, "--yes", "--json")
		res, err := runResolved(ctx, "delete", []string{"--yes", "--json"}, args, recycleTimeout, true, false)
		if err != nil {
			return err
		}
		if res.Stopped || res.ExitCode != 0 || res.Decision.Operational {
			return opErrFromResult(res)
		}
		for _, target := range chunk {
			if _, statErr := os.Lstat(target); statErr == nil {
				return invalidOutputErr("delete", "target-still-present")
			}
		}
	}
	return nil
}

// ListFiles lists direct regular files in dir via `filedo list --depth 1 --type file --json`.
func ListFiles(ctx context.Context, dir string) ([]FileEntry, []string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, nil, &OperationalErr{
			Cause:   CauseFailed,
			Reason:  "bad-argument",
			Summary: "verb=list cause=failed reason=bad-argument",
		}
	}
	res, err := runResolved(ctx, "list", []string{"--depth", "--type", "--json"},
		[]string{"list", abs, "--depth", "1", "--type", "file", "--json"},
		listTimeout, false, true)
	if err != nil {
		return nil, nil, err
	}
	if res.Stopped || res.ExitCode != 0 || res.Decision.Operational {
		return nil, nil, opErrFromResult(res)
	}
	if res.Response == nil || res.Response.Data == nil {
		return nil, nil, invalidOutputErr("list", "missing-data")
	}
	data := res.Response.Data
	if tr, _ := data["truncated"].(bool); tr {
		return nil, nil, invalidOutputErr("list", "incomplete-listing")
	}
	if inc, _ := data["incomplete"].(bool); inc {
		return nil, nil, invalidOutputErr("list", "incomplete-listing")
	}
	rawFiles, ok := data["files"].([]any)
	if !ok {
		return nil, nil, invalidOutputErr("list", "missing-files")
	}
	files := make([]FileEntry, 0, len(rawFiles))
	for _, item := range rawFiles {
		m, ok := item.(map[string]any)
		if !ok {
			return nil, nil, invalidOutputErr("list", "invalid-file-entry")
		}
		rawPath, _ := m["path"].(string)
		norm := strings.TrimSpace(strings.ReplaceAll(rawPath, "\\", "/"))
		if norm == "" || strings.Contains(norm, "/") {
			continue
		}
		sz, ok := asInt64(m["sizeBytes"])
		if !ok || sz < 0 {
			return nil, nil, invalidOutputErr("list", "invalid-file-size")
		}
		files = append(files, FileEntry{Name: norm, Size: sz})
	}
	var unreadable []string
	if rawUnr, ok := data["unreadable"].([]any); ok {
		for _, item := range rawUnr {
			switch v := item.(type) {
			case string:
				if name := filepath.Base(strings.TrimSpace(v)); name != "" && name != "." {
					unreadable = append(unreadable, name)
				}
			case map[string]any:
				if p, ok := v["path"].(string); ok {
					if name := filepath.Base(strings.TrimSpace(p)); name != "" && name != "." {
						unreadable = append(unreadable, name)
					}
				}
			}
		}
	}
	return files, unreadable, nil
}

// DirSizes returns direct-file count and total bytes in dir via `filedo sizes --depth 1 --json`.
func DirSizes(ctx context.Context, dir string) (DirSize, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return DirSize{}, &OperationalErr{
			Cause:   CauseFailed,
			Reason:  "bad-argument",
			Summary: "verb=sizes cause=failed reason=bad-argument",
		}
	}
	res, err := runResolved(ctx, "sizes", []string{"--depth", "--json"},
		[]string{"sizes", abs, "--depth", "1", "--json"},
		listTimeout, false, true)
	if err != nil {
		return DirSize{}, err
	}
	if res.Stopped || res.ExitCode != 0 || res.Decision.Operational {
		return DirSize{}, opErrFromResult(res)
	}
	if res.Response == nil {
		return DirSize{}, invalidOutputErr("sizes", "missing-response")
	}
	if res.Response.Data != nil {
		if inc, _ := res.Response.Data["incomplete"].(bool); inc {
			return DirSize{}, invalidOutputErr("sizes", "incomplete-sizes")
		}
		if rf, ok := res.Response.Data["rootFiles"].(map[string]any); ok {
			cnt, cntOK := asInt64(rf["fileCount"])
			sz, szOK := asInt64(rf["sizeBytes"])
			if cntOK && szOK && cnt >= 0 && sz >= 0 {
				return DirSize{Files: int(cnt), Bytes: sz}, nil
			}
		}
	}
	if res.Response.Numbers != nil {
		cnt, cntOK := asInt64(res.Response.Numbers["rootFilesCount"])
		sz, szOK := asInt64(res.Response.Numbers["rootFilesBytes"])
		if cntOK && szOK && cnt >= 0 && sz >= 0 {
			return DirSize{Files: int(cnt), Bytes: sz}, nil
		}
	}
	return DirSize{}, invalidOutputErr("sizes", "missing-root-files")
}

// VerifySHA256 verifies path against expectedHex via `filedo hash --algo sha256 --expect --json`.
// Returns ErrChecksumMismatch on mismatch (never fallback-retried).
func VerifySHA256(ctx context.Context, path, expectedHex string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return &OperationalErr{
			Cause:   CauseFailed,
			Reason:  "bad-argument",
			Summary: "verb=hash cause=failed reason=bad-argument",
		}
	}
	want := strings.ToLower(strings.TrimSpace(expectedHex))
	res, err := runResolved(ctx, "hash", []string{"--algo", "--expect", "--json"},
		[]string{"hash", abs, "--algo", "sha256", "--expect", want, "--json"},
		hashTimeout, false, true)
	if err != nil {
		return err
	}
	if res.Stopped {
		return opErrFromResult(res)
	}
	if res.ExitCode == 1 || strings.EqualFold(res.Outcome.Reason, "checksum-mismatch") {
		return ErrChecksumMismatch
	}
	if res.ExitCode != 0 || res.Decision.Operational {
		return opErrFromResult(res)
	}
	if res.Response == nil || res.Response.Data == nil {
		return invalidOutputErr("hash", "missing-data")
	}
	data := res.Response.Data
	match, hasMatch := data["match"].(bool)
	hashVal, hasHash := data["hash"].(string)
	if hasHash {
		hashVal = strings.ToLower(strings.TrimSpace(hashVal))
	}
	if !hasMatch && (!hasHash || hashVal == "") {
		return invalidOutputErr("hash", "missing-digest")
	}
	if hasMatch && !match {
		return ErrChecksumMismatch
	}
	if hasHash && hashVal != "" && hashVal != want {
		return ErrChecksumMismatch
	}
	return nil
}

// CopyFile copies src to dst replacing any differing file via `filedo copy <src> <dst> replace --json`.
// Uses the shared Tier-B-capable client so consecutive copies reuse a resident engine session when advertised.
func CopyFile(ctx context.Context, src, dst string) error {
	absSrc, err := filepath.Abs(src)
	if err != nil {
		return &OperationalErr{
			Cause:   CauseFailed,
			Reason:  "bad-argument",
			Summary: "verb=copy cause=failed reason=bad-argument",
		}
	}
	absDst, err := filepath.Abs(dst)
	if err != nil {
		return &OperationalErr{
			Cause:   CauseFailed,
			Reason:  "bad-argument",
			Summary: "verb=copy cause=failed reason=bad-argument",
		}
	}
	res, err := runResolved(ctx, "copy", []string{"replace", "--json"},
		[]string{"copy", absSrc, absDst, "replace", "--json"},
		copyTimeout, true, false)
	if err != nil {
		return err
	}
	if res.Stopped || res.ExitCode != 0 || res.Decision.Operational {
		return opErrFromResult(res)
	}
	st, statErr := os.Stat(absDst)
	if statErr != nil || st.IsDir() {
		return invalidOutputErr("copy", "target-missing-after-copy")
	}
	return nil
}
