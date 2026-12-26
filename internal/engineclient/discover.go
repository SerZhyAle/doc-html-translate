package engineclient

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	exeFileName           = "filedo.exe"
	siblingRecordKeyPath  = `Software\SZA\Programs\SerZhyAle.FileDO`
	applicationsCmdSubKey = `Software\Classes\Applications\filedo.exe\shell\open\command`
	setupInstallKeyPath   = `Software\FileDO`
)

type regHive int

const (
	regHKCU regHive = iota
	regHKLM
)

// discoveryDeps isolates OS, registry, and probing calls so E2 discovery tests
// run completely offline against temp directories and fake executables.
type discoveryDeps struct {
	getenv        func(key string) string
	appDir        func() (string, error)
	stat          func(path string) (os.FileInfo, error)
	lstat         func(path string) (os.FileInfo, error)
	evalSymlinks  func(path string) (string, error)
	sameFile      func(a, b string) bool
	readRegistry  func(hive regHive, keyPath, valueName string, wow64 bool) string
	probeManifest ManifestProber
	probeTimeout  time.Duration
}

type discoveryCandidate struct {
	exe         string
	source      CopySource
	versionHint string
}

// isAbsWindowsPath reports whether p is an absolute drive-letter (X:\...) or
// UNC (\\server\share\...) path. Relative paths like "filedo.exe",
// ".\filedo.exe", "\filedo.exe", and "C:rel.exe" return false.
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

// parseShellOpenCommand extracts an absolute executable path from a Windows
// shell\open\command string without executing a shell.
func parseShellOpenCommand(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	var exe string
	if s[0] == '"' {
		end := strings.IndexByte(s[1:], '"')
		if end <= 0 {
			return ""
		}
		exe = s[1 : 1+end]
	} else {
		lower := strings.ToLower(s)
		search := 0
		for {
			idx := strings.Index(lower[search:], ".exe")
			if idx < 0 {
				break
			}
			end := search + idx + 4
			if end == len(s) || s[end] == ' ' || s[end] == '\t' {
				exe = s[:end]
				break
			}
			search = end
		}
		if exe == "" {
			if sp := strings.IndexAny(s, " \t"); sp > 0 {
				exe = s[:sp]
			} else {
				exe = s
			}
		}
	}
	exe = strings.TrimSpace(exe)
	if !isAbsWindowsPath(exe) {
		return ""
	}
	return filepath.Clean(exe)
}

// hasCarriedMarker reports whether exe has a sibling `<stem>.carried` file
// (SIBLING-INVOCATION 0.6 rule 7). Its content is never read.
func hasCarriedMarker(exe string, fileExists func(string) bool) bool {
	if exe == "" || fileExists == nil {
		return false
	}
	marker := strings.TrimSuffix(exe, filepath.Ext(exe)) + ".carried"
	return fileExists(marker)
}

func isDisableSwitch(val string) bool {
	switch strings.ToLower(strings.TrimSpace(val)) {
	case "1", "true":
		return true
	default:
		return false
	}
}

func appEnvName(prefix, suffix string) string {
	p := strings.ToUpper(strings.TrimSpace(prefix))
	if p == "" {
		return ""
	}
	return p + "_" + suffix
}

func (d discoveryDeps) fileInfo(path string) (resolved string, info os.FileInfo, err error) {
	if !isAbsWindowsPath(path) {
		return "", nil, os.ErrNotExist
	}
	clean := filepath.Clean(path)
	lstatFn := d.lstat
	if lstatFn == nil {
		lstatFn = d.stat
	}
	li, err := lstatFn(clean)
	if err != nil {
		return "", nil, err
	}
	resolved = clean
	info = li
	if li.Mode()&os.ModeSymlink != 0 {
		if d.evalSymlinks != nil {
			if r, e := d.evalSymlinks(clean); e == nil && isAbsWindowsPath(r) {
				resolved = filepath.Clean(r)
			}
		}
		if d.stat != nil {
			si, e := d.stat(resolved)
			if e != nil {
				return "", nil, e
			}
			info = si
		}
	} else if d.evalSymlinks != nil {
		if r, e := d.evalSymlinks(clean); e == nil && isAbsWindowsPath(r) {
			resolved = filepath.Clean(r)
			if d.stat != nil {
				if si, se := d.stat(resolved); se == nil {
					info = si
				}
			}
		}
	}
	if info.IsDir() {
		return "", nil, os.ErrNotExist
	}
	return resolved, info, nil
}

func (d discoveryDeps) fileExists(path string) bool {
	_, _, err := d.fileInfo(path)
	return err == nil
}

func (d discoveryDeps) samePath(a, b string) bool {
	if strings.EqualFold(filepath.Clean(a), filepath.Clean(b)) {
		return true
	}
	if d.sameFile != nil {
		return d.sameFile(a, b)
	}
	return false
}

func failureRank(k FallbackKind) int {
	switch k {
	case FallbackBlockedOrQuarantined:
		return 5
	case FallbackStartFailed:
		return 4
	case FallbackInvalidOutput:
		return 3
	case FallbackMissingCarriedMarker:
		return 2
	case FallbackUnsupportedVerbOrOption:
		return 1
	case FallbackMissingExecutable:
		return 0
	default:
		return -1
	}
}

func recordFailure(bestKind *FallbackKind, bestDetail *string, kind FallbackKind, detail string) {
	if !kind.IsFallback() {
		return
	}
	if failureRank(kind) > failureRank(*bestKind) {
		*bestKind = kind
		*bestDetail = detail
	}
}

func probeCandidate(
	ctx context.Context,
	cand discoveryCandidate,
	carried bool,
	cfg Config,
	cache *ManifestCache,
	deps discoveryDeps,
	req ResolveRequest,
) (ResolvedCopy, FallbackKind, string) {
	resolvedExe, info, err := deps.fileInfo(cand.exe)
	if err != nil {
		kind := ClassifyStartError(err)
		if kind == FallbackNone {
			kind = FallbackMissingExecutable
		}
		return ResolvedCopy{}, kind, "missing"
	}

	probeCtx := ctx
	var cancel context.CancelFunc
	if deps.probeTimeout > 0 {
		probeCtx, cancel = context.WithTimeout(ctx, deps.probeTimeout)
		defer cancel()
	}

	m, _, err := cache.GetOrProbe(probeCtx, resolvedExe, info.ModTime().UTC(), cand.versionHint, deps.probeManifest)
	if err != nil {
		kind, ok := FallbackKindOf(err)
		if !ok {
			kind = ClassifyStartError(err)
		}
		return ResolvedCopy{}, kind, "probe-failed"
	}

	if ok, err := CLIVersionAtLeast(m.CLIVersion, cfg.MinCLIVersion); err != nil || !ok {
		return ResolvedCopy{}, FallbackUnsupportedVerbOrOption, "cliversion-too-old"
	}
	if !m.SupportsAll(req.Operation, req.RequiredOptions...) {
		return ResolvedCopy{}, FallbackUnsupportedVerbOrOption, "capability-missing"
	}

	return ResolvedCopy{
		Exe:        resolvedExe,
		Source:     cand.source,
		Carried:    carried,
		ModTimeUTC: info.ModTime().UTC(),
		Manifest:   m,
	}, FallbackNone, ""
}

func sharedCandidates(deps discoveryDeps) []discoveryCandidate {
	var out []discoveryCandidate
	add := func(exe string, src CopySource, hint string) {
		exe = strings.TrimSpace(strings.Trim(exe, `"`))
		if isAbsWindowsPath(exe) {
			out = append(out, discoveryCandidate{exe: filepath.Clean(exe), source: src, versionHint: hint})
		}
	}

	if deps.readRegistry != nil {
		// 3a. Per-user install record (SIBLING-INVOCATION 0.6 rule 1).
		regExe := deps.readRegistry(regHKCU, siblingRecordKeyPath, "Exe", false)
		regVer := deps.readRegistry(regHKCU, siblingRecordKeyPath, "ManifestVersion", false)
		add(regExe, SourceSharedRegistry, regVer)

		// 3b. Applications\filedo.exe\shell\open\command (HKCU then HKLM).
		for _, hive := range []regHive{regHKCU, regHKLM} {
			cmd := deps.readRegistry(hive, applicationsCmdSubKey, "", false)
			add(parseShellOpenCommand(cmd), SourceSharedAppCmd, "")
		}
	}

	// 3c. PATH (absolute entries only; never searches CWD).
	if deps.getenv != nil {
		for _, dir := range filepath.SplitList(deps.getenv("PATH")) {
			dir = strings.TrimSpace(strings.Trim(dir, `"`))
			if isAbsWindowsPath(dir) {
				add(filepath.Join(dir, exeFileName), SourceSharedPath, "")
			}
		}
	}

	// 3d. Setup folders.
	if deps.readRegistry != nil {
		if installDir := strings.TrimSpace(strings.Trim(deps.readRegistry(regHKLM, setupInstallKeyPath, "InstallPath", true), `"`)); isAbsWindowsPath(installDir) {
			add(filepath.Join(installDir, exeFileName), SourceSharedSetup, "")
		}
	}
	if deps.getenv != nil {
		if pf := strings.TrimSpace(deps.getenv("ProgramFiles")); isAbsWindowsPath(pf) {
			add(filepath.Join(pf, "FileDO", exeFileName), SourceSharedSetup, "")
		}
		if local := strings.TrimSpace(deps.getenv("LOCALAPPDATA")); isAbsWindowsPath(local) {
			add(filepath.Join(local, "Programs", "FileDO", exeFileName), SourceSharedSetup, "")
			// 3e. WinGet Links.
			add(filepath.Join(local, "Microsoft", "WinGet", "Links", exeFileName), SourceSharedWinGet, "")
			// 3f. WindowsApps execution alias.
			add(filepath.Join(local, "Microsoft", "WindowsApps", exeFileName), SourceSharedStore, "")
		}
	}

	return out
}

// resolve implements WINDOWS-FILE-ENGINE rule 4 and SIBLING-INVOCATION 0.6 (E2).
func resolve(ctx context.Context, cfg Config, cache *ManifestCache, deps discoveryDeps, req ResolveRequest) ResolvedCopy {
	if ctx == nil {
		ctx = context.Background()
	}

	// Step 1: <APP>_FILEDO_DISABLE=1|true forces immediate in-process fallback.
	if deps.getenv != nil {
		if disableEnv := appEnvName(cfg.AppEnvPrefix, "FILEDO_DISABLE"); disableEnv != "" {
			if isDisableSwitch(deps.getenv(disableEnv)) {
				return ResolvedCopy{
					Source:         SourceDisabled,
					Fallback:       FallbackMissingExecutable,
					FallbackDetail: "disabled",
				}
			}
		}
	}

	// Step 2: <APP>_FILEDO_EXE, then caller-configured legacy override aliases.
	if deps.getenv != nil {
		overrideEnvs := make([]struct {
			name string
			src  CopySource
		}, 0, 1+len(cfg.LegacyExeEnvNames))
		if primary := appEnvName(cfg.AppEnvPrefix, "FILEDO_EXE"); primary != "" {
			overrideEnvs = append(overrideEnvs, struct {
				name string
				src  CopySource
			}{primary, SourceEnvOverride})
		}
		for _, legacy := range cfg.LegacyExeEnvNames {
			if name := strings.TrimSpace(legacy); name != "" {
				overrideEnvs = append(overrideEnvs, struct {
					name string
					src  CopySource
				}{name, SourceLegacyOverride})
			}
		}
		for _, ov := range overrideEnvs {
			val := strings.TrimSpace(strings.Trim(deps.getenv(ov.name), `"`))
			if val == "" {
				continue
			}
			if !isAbsWindowsPath(val) {
				return ResolvedCopy{
					Source:         ov.src,
					Fallback:       FallbackMissingExecutable,
					FallbackDetail: "override-relative",
				}
			}
			rc, fb, detail := probeCandidate(ctx, discoveryCandidate{exe: val, source: ov.src}, false, cfg, cache, deps, req)
			if fb != FallbackNone {
				return ResolvedCopy{
					Source:         ov.src,
					Fallback:       fb,
					FallbackDetail: detail,
				}
			}
			return rc
		}
	}

	bestFail := FallbackMissingExecutable
	bestDetail := "none-found"

	// Step 3: Shared installed copies (skipping any copy carrying filedo.carried).
	var bestShared *ResolvedCopy
	var seenResolved []string
	for _, cand := range sharedCandidates(deps) {
		if hasCarriedMarker(cand.exe, deps.fileExists) {
			continue
		}
		resolvedExe, _, err := deps.fileInfo(cand.exe)
		if err != nil {
			if !os.IsNotExist(err) {
				recordFailure(&bestFail, &bestDetail, ClassifyStartError(err), "shared-access")
			}
			continue
		}
		if hasCarriedMarker(resolvedExe, deps.fileExists) {
			continue
		}
		dup := false
		for _, seen := range seenResolved {
			if deps.samePath(seen, resolvedExe) {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		seenResolved = append(seenResolved, resolvedExe)

		rc, fb, detail := probeCandidate(ctx, discoveryCandidate{
			exe:         resolvedExe,
			source:      cand.source,
			versionHint: cand.versionHint,
		}, false, cfg, cache, deps, req)
		if fb != FallbackNone {
			recordFailure(&bestFail, &bestDetail, fb, detail)
			continue
		}
		if bestShared == nil {
			copyRC := rc
			bestShared = &copyRC
			continue
		}
		if cmp, err := CompareCLIVersion(rc.Manifest.CLIVersion, bestShared.Manifest.CLIVersion); err == nil && cmp > 0 {
			copyRC := rc
			bestShared = &copyRC
		}
	}

	// Step 4: Private carried copy <realAppDir>\filedo\filedo.exe with filedo.carried marker.
	var carried *ResolvedCopy
	appDir := strings.TrimSpace(cfg.AppDir)
	if appDir == "" && deps.appDir != nil {
		if dir, err := deps.appDir(); err == nil {
			appDir = strings.TrimSpace(dir)
		}
	}
	if isAbsWindowsPath(appDir) {
		realAppDir := filepath.Clean(appDir)
		if deps.evalSymlinks != nil {
			if r, err := deps.evalSymlinks(realAppDir); err == nil && isAbsWindowsPath(r) {
				realAppDir = filepath.Clean(r)
			}
		}
		carriedExe := filepath.Join(realAppDir, "filedo", exeFileName)
		if deps.fileExists(carriedExe) {
			resolvedCarried, _, err := deps.fileInfo(carriedExe)
			if err != nil {
				recordFailure(&bestFail, &bestDetail, ClassifyStartError(err), "carried-access")
			} else if !hasCarriedMarker(carriedExe, deps.fileExists) && !hasCarriedMarker(resolvedCarried, deps.fileExists) {
				recordFailure(&bestFail, &bestDetail, FallbackMissingCarriedMarker, "missing-carried-marker")
			} else {
				rc, fb, detail := probeCandidate(ctx, discoveryCandidate{
					exe:    resolvedCarried,
					source: SourceCarried,
				}, true, cfg, cache, deps, req)
				if fb != FallbackNone {
					recordFailure(&bestFail, &bestDetail, fb, detail)
				} else {
					copyRC := rc
					carried = &copyRC
				}
			}
		}
	}

	// Step 5: Tie-break and fallback.
	switch {
	case bestShared != nil && carried != nil:
		// Prefer shared whenever shared.cliVersion >= carried.cliVersion (including ties).
		if cmp, err := CompareCLIVersion(bestShared.Manifest.CLIVersion, carried.Manifest.CLIVersion); err == nil && cmp < 0 {
			return *carried
		}
		return *bestShared
	case bestShared != nil:
		return *bestShared
	case carried != nil:
		return *carried
	default:
		return ResolvedCopy{
			Fallback:       bestFail,
			FallbackDetail: bestDetail,
		}
	}
}
