// scene_s16.go implements the failure zoo's first subset: each member is one injected failure,
// run in its own cycle, judged by H8's five assertions (named outcome, one boundary-naming log
// line, zero canary hits, a message in the active locale, consistent state). Members the
// instrument cannot force on this machine are recorded as pending advisory rows - the cell
// stays open until the full membership of strategic section 5.1 has run.

package main

import (
	"context"
	"doc-html-translate/internal/outputpath"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// s16Member is one injected failure with its precondition.
type s16Member struct {
	name string
	// run executes the member and returns the app result plus what boundary phrase the outcome
	// must name (the member's own named-outcome contract).
	run func(env *runEnv, rec *record, runDir string) (*injectionResult, error)
	// pending is non-empty when the member is declared but not implemented here; the cell
	// cannot close until every member measures.
	pending string
}

// injectionResult is one member's raw outcome.
type injectionResult struct {
	res           *execResult
	profile       string
	outDir        string // the output dir the member's run targeted (the consistency check walks it)
	wantBoundary  string // a phrase the combined output or the run log must contain
	wantBoundary2 string // an alternative accepted phrase
	expectSuccess bool   // true when the injection must NOT abort the conversion (best-effort decisions)
	// extra is the member's own continuation assertion over the captured console output (for the
	// best-effort members: the run went on, and the rest of the book was still handled). It
	// returns whether it holds and a short reason for the record.
	extra func(output string) (bool, string)
	// cleanup releases temporary OS-level mounts or firewall rules after judgeInjection inspects outDir.
	cleanup func() error
}

// Injectable hooks so unit tests can exercise disk-full and network-dead without diskpart/netsh.
var (
	newDiskFullVolume = createDiskFullVolume
	newNetworkBlock   = blockProgramOutbound
)

// s16Members holds all 9 failure-zoo members of strategic section 5.1.
var s16Members = []s16Member{
	{name: "missing-tesseract", run: runMissingTesseract},
	{name: "missing-calibre", run: runMissingHelperMobi},
	{name: "missing-7zip", run: runMissingHelperCbr},
	{name: "corrupt-archive", run: runCorruptArchive},
	{name: "unreadable-file", run: runUnreadableFile},
	{name: "ocr-image-failure", run: runOcrImageFailure},
	{name: "missing-filedo", run: runMissingFileDO},
	{name: "disk-full", run: runDiskFull},
	{name: "network-dead", run: runNetworkDead},
}

func runSceneS16(env *runEnv, ctx context.Context, cycles int) (*record, error) {
	rec, err := newSceneRecord(env, "S16")
	if err != nil {
		return nil, err
	}
	runDir := env.runDir(rec.RunID)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return nil, err
	}

	complete := true
	for cycle := 1; cycle <= cycles; cycle++ {
		for _, m := range s16Members {
			if m.pending != "" {
				complete = false
				appendNote(rec, "member %s pending: %s", m.name, m.pending)
				continue
			}
			inj, err := m.run(env, rec, filepath.Join(runDir, fmt.Sprintf("c%d", cycle)))
			if err != nil {
				complete = false
				// A member that could not even run is a pending row, not a finding (a missing
				// helper the machine does not have is the natural state, recorded as such).
				appendNote(rec, "member %s could not run: %v", m.name, err)
				continue
			}
			rec.OutcomeChecks = append(rec.OutcomeChecks, judgeInjection(m.name, inj, rec.Canary))
			if inj.cleanup != nil {
				if cerr := inj.cleanup(); cerr != nil {
					appendNote(rec, "member %s cleanup warning: %v", m.name, cerr)
				}
			}
		}
	}

	// S16's cell stays open until the full membership has run - H8 is a 100% assertion over the
	// catalog (strategic section 8), so a subset closes nothing by itself.
	if !complete {
		appendNote(rec, "subset run: the property-2 cell stays open until every member of the catalog has measured")
	} else {
		rec.Cells = append(rec.Cells, cellResult{
			Scene: "S16", Property: propWrappedErrors, State: "open",
			Budgets:  []budgetVerdict{{ID: "H8", Verdict: "advisory", Observed: "full membership ran; closing the cell is the summary's judgement, never a single run's"}},
			Evidence: fmt.Sprintf("%d outcome checks", len(rec.OutcomeChecks)),
		})
	}

	// The window half (D2HTML-0264): the corrupt archive through the GUI in Ukrainian, then the
	// leak (H13) and understanding (H14) cells over the whole membership.
	if corrupt := filepath.Join(env.fixturesDir, "comic-corrupt.cbz"); fileExists(corrupt) {
		gui := runGUIFailureHalf(env, ctx, rec, "S16", "corrupt-archive", corrupt, "uk", runDir)
		appendS16LeakAndUnderstandCells(rec, runDir, gui, complete)
	} else {
		appendNote(rec, "GUI corrupt-archive member pending: fixture absent")
	}

	dir := env.runDir(rec.RunID)
	if _, err := saveRecord(dir, rec); err != nil {
		return rec, err
	}
	return rec, nil
}

// judgeInjection applies H8's assertions to one member's raw outcome: a named outcome (the exit
// code the member's decision calls for), one boundary-naming line, no canary in the run log, and
// a consistent state.
func judgeInjection(name string, inj *injectionResult, canary string) outcomeCheck {
	oc := outcomeCheck{Injection: name, ExitCode: inj.res.ExitCode}
	named := inj.res.ExitCode == 0
	if !inj.expectSuccess {
		named = inj.res.ExitCode != 0
	}
	oc.NamedOutcome = named
	oc.BoundaryLogFound = containsAny(inj.res.combinedTail, inj.wantBoundary, inj.wantBoundary2)
	extraNote := ""
	if inj.extra != nil {
		ok, why := inj.extra(inj.res.combinedTail)
		oc.BoundaryLogFound = oc.BoundaryLogFound && ok
		extraNote = "; " + why
	}
	oc.StateConsistent = stateConsistentAfter(inj)
	if log, lerr := findRunLog(inj.profile); lerr == nil {
		if hits, where := countCanary([]string{log}, canary); hits > 0 {
			oc.CanaryHits = hits
			oc.CanaryWhere = strings.Join(where, ", ")
		}
	}
	oc.Detail = fmt.Sprintf("exit %d, boundary %q / %q, wall %.0f ms%s",
		inj.res.ExitCode, inj.wantBoundary, inj.wantBoundary2, inj.res.WallMs, extraNote)
	return oc
}

// runMissingTesseract strips PATH so tesseract cannot be found, then converts the standalone
// image with -ocr. OCR is strictly best-effort (a documented decision): the injection must NOT
// abort the conversion - the decision's measured consequence is the outcome this member checks.
func runMissingTesseract(env *runEnv, rec *record, runDir string) (*injectionResult, error) {
	profile := filepath.Join(runDir, "profile-missing-tesseract")
	out := filepath.Join(runDir, "out-missing-tesseract")
	res, err := env.execApp(context.Background(), rec.Binaries["app"].Path,
		[]string{filepath.Join(env.fixturesDir, "img-photo.png"), "-noopen", "-ui-lang", "en", "-ocr", "-folder", out},
		execOptions{ProfileDir: profile, MinimalPath: true, Dir: runDir}, rec.Canary)
	if err != nil {
		return nil, err
	}
	return &injectionResult{
		res:           res,
		profile:       profile,
		outDir:        out,
		wantBoundary:  "tesseract",
		expectSuccess: true, // best-effort: a missing tesseract never aborts
	}, nil
}

const (
	mobiInvalidBoundary     = "invalid MOBI container"
	mobiCalibreFallbackNote = "falling back to Calibre"
)

// runMissingHelperMobi feeds the synthetic invalid .mobi under a stripped PATH. After the
// built-in pure-Go MOBI/KF8 parser cutover, Calibre is strictly an optional fallback on
// non-DRM parse failures: when Calibre is absent the run must fail with the native parser
// error without mentioning Calibre; if Calibre is installed outside PATH, it may only appear
// as part of the optional fallback warning/error alongside the native error.
func runMissingHelperMobi(env *runEnv, rec *record, runDir string) (*injectionResult, error) {
	profile := filepath.Join(runDir, "profile-missing-calibre")
	out := filepath.Join(runDir, "out-missing-calibre")
	res, err := env.execApp(context.Background(), rec.Binaries["app"].Path,
		[]string{filepath.Join(env.fixturesDir, "mobi-probe.mobi"), "-noopen", "-ui-lang", "en", "-folder", out},
		execOptions{ProfileDir: profile, MinimalPath: true, Dir: runDir}, rec.Canary)
	if err != nil {
		return nil, err
	}
	return &injectionResult{
		res:          res,
		profile:      profile,
		outDir:       out,
		wantBoundary: mobiInvalidBoundary,
		extra: func(output string) (bool, string) {
			hasCalibre := containsAny(output, "calibre")
			hasFallback := containsAny(output, mobiCalibreFallbackNote)
			if hasCalibre && !hasFallback {
				return false, "error mentioned Calibre outside optional fallback"
			}
			if hasFallback {
				return true, "native MOBI error reported; optional Calibre fallback also attempted"
			}
			return true, "native MOBI error reported without demanding Calibre"
		},
	}, nil
}

// runMissingHelperCbr feeds a synthetic .cbr under a stripped PATH. After the built-in
// pure-Go RAR reader cutover (D2HTML-0424), 7-Zip is strictly an optional fallback: when
// 7-Zip is absent the run reports the native RAR/comic error (or succeeds if valid) without
// demanding 7-Zip.
func runMissingHelperCbr(env *runEnv, rec *record, runDir string) (*injectionResult, error) {
	profile := filepath.Join(runDir, "profile-missing-7zip")
	out := filepath.Join(runDir, "out-missing-7zip")
	res, err := env.execApp(context.Background(), rec.Binaries["app"].Path,
		[]string{filepath.Join(env.fixturesDir, "comic-probe.cbr"), "-noopen", "-ui-lang", "en", "-folder", out},
		execOptions{ProfileDir: profile, MinimalPath: true, Dir: runDir}, rec.Canary)
	if err != nil {
		return nil, err
	}
	return &injectionResult{
		res:           res,
		profile:       profile,
		outDir:        out,
		wantBoundary:  "rar",
		wantBoundary2: "archive",
		extra: func(output string) (bool, string) {
			has7z := containsAny(output, "7-zip", "7z")
			hasFallback := containsAny(output, "falling back to 7-zip", "7-zip fallback")
			if has7z && !hasFallback {
				return false, "error mentioned 7-Zip outside optional fallback"
			}
			return true, "native RAR error reported without demanding 7-Zip"
		},
	}, nil
}

// runCorruptArchive feeds the truncated zip: a named archive error, a non-zero exit, and no
// half-written output that later reads as complete.
func runCorruptArchive(env *runEnv, rec *record, runDir string) (*injectionResult, error) {
	profile := filepath.Join(runDir, "profile-corrupt")
	out := filepath.Join(runDir, "out-corrupt")
	res, err := env.execApp(context.Background(), rec.Binaries["app"].Path,
		[]string{filepath.Join(env.fixturesDir, "comic-corrupt.cbz"), "-noopen", "-ui-lang", "en", "-folder", out},
		execOptions{ProfileDir: profile, Dir: runDir}, rec.Canary)
	if err != nil {
		return nil, err
	}
	return &injectionResult{
		res:           res,
		profile:       profile,
		outDir:        out,
		wantBoundary:  "zip",
		wantBoundary2: "archive",
	}, nil
}

// runUnreadableFile creates a regular input and holds it open with no share modes for the
// duration of the conversion attempt - the unreadable-file member of S16, made at scene time
// (FIXTURES.md).
func runUnreadableFile(env *runEnv, rec *record, runDir string) (*injectionResult, error) {
	lockSrc := filepath.Join(runDir, "locked-epub.epub")
	data, err := os.ReadFile(filepath.Join(env.fixturesDir, "epub-small.epub"))
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(lockSrc, data, 0o644); err != nil {
		return nil, err
	}
	lock, err := lockFileExclusive(lockSrc)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	profile := filepath.Join(runDir, "profile-unreadable")
	out := filepath.Join(runDir, "out-unreadable")
	res, err := env.execApp(context.Background(), rec.Binaries["app"].Path,
		[]string{lockSrc, "-noopen", "-ui-lang", "en", "-folder", out},
		execOptions{ProfileDir: profile, Dir: runDir}, rec.Canary)
	if err != nil {
		return nil, err
	}
	return &injectionResult{
		res:           res,
		profile:       profile,
		outDir:        out,
		wantBoundary:  "read",
		wantBoundary2: "open",
	}, nil
}

// overlaidRe reads the pipeline's OCR summary line ("OCR overlay: 2 image(s) overlaid, 1 failed").
var overlaidRe = regexp.MustCompile(`OCR overlay: (\d+) image\(s\) overlaid(?:, \d+ with no text found)?, (\d+) failed`)

// runOcrImageFailure converts a book whose middle page image is cut off mid-file, with OCR on.
// OCR is best-effort by decision: the failed image is named, the other pages are still
// recognized and the book is produced - the decision's measured consequence, not a finding
// about the decision.
func runOcrImageFailure(env *runEnv, rec *record, runDir string) (*injectionResult, error) {
	profile := filepath.Join(runDir, "profile-ocr-image-failure")
	out := filepath.Join(runDir, "out-ocr-image-failure")
	res, err := env.execApp(context.Background(), rec.Binaries["app"].Path,
		[]string{filepath.Join(env.fixturesDir, "epub-ocr-halfimage.epub"), "-noopen", "-ui-lang", "en", "-ocr", "-folder", out},
		execOptions{ProfileDir: profile, Dir: runDir}, rec.Canary)
	if err != nil {
		return nil, err
	}
	return &injectionResult{
		res:           res,
		profile:       profile,
		outDir:        out,
		wantBoundary:  "OCR failed on page2.png",
		expectSuccess: true, // best-effort: one failed image never aborts the book
		extra: func(output string) (bool, string) {
			m := overlaidRe.FindStringSubmatch(output)
			if m == nil {
				return false, "no OCR summary line (OCR did not run: is tesseract installed?)"
			}
			if m[2] != "1" {
				return false, fmt.Sprintf("expected exactly 1 failed image, summary says %s", m[2])
			}
			if m[1] == "0" {
				return false, "the failed image took the whole book's OCR with it (0 images overlaid)"
			}
			return true, fmt.Sprintf("%s image(s) overlaid around the failed one", m[1])
		},
	}, nil
}

// runMissingFileDO opens a .fd-sec file with the FileDO override pointing at nothing, so FileDO
// is unfindable whatever is installed. Locate runs before the password question and before the
// length screen, so any file of the container extension is enough, and no password dialog may
// appear.
func runMissingFileDO(env *runEnv, rec *record, runDir string) (*injectionResult, error) {
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return nil, err
	}
	container := filepath.Join(runDir, "audit-container.fd-sec")
	// 5632 bytes is the smallest size the credential-free length screen accepts; the content is
	// zeros and never read, because FileDO is looked for first.
	if err := os.WriteFile(container, make([]byte, 5632), 0o600); err != nil {
		return nil, err
	}
	profile := filepath.Join(runDir, "profile-missing-filedo")
	out := filepath.Join(runDir, "out-missing-filedo")
	res, err := env.execApp(context.Background(), rec.Binaries["app"].Path,
		[]string{container, "-noopen", "-ui-lang", "en", "-folder", out},
		execOptions{
			ProfileDir: profile, Dir: runDir,
			ExtraEnv: []string{"DOCHT_FILEDO=" + filepath.Join(runDir, "no-such-filedo", "filedo.exe")},
		}, rec.Canary)
	if err != nil {
		return nil, err
	}
	return &injectionResult{
		res:          res,
		profile:      profile,
		outDir:       out,
		wantBoundary: "FileDO",
		extra: func(output string) (bool, string) {
			if !containsAny(output, "No password was asked") {
				return false, "the message does not say that no password was asked"
			}
			return true, "no password was asked"
		},
	}, nil
}

// runDiskFull converts epub-nested.epub into a nearly full size-capped volume so writes fail
// mid-run: non-zero exit, boundary log naming space/disk, zero canary hits, no completion
// record on the volume, and zero temp residue.
func runDiskFull(env *runEnv, rec *record, runDir string) (*injectionResult, error) {
	vol, err := newDiskFullVolume(filepath.Join(runDir, "vol-disk-full"))
	if err != nil {
		return nil, err
	}
	profile := filepath.Join(runDir, "profile-disk-full")
	res, err := env.execApp(context.Background(), rec.Binaries["app"].Path,
		[]string{filepath.Join(env.fixturesDir, "epub-nested.epub"), "-noopen", "-ui-lang", "en", "-folder", vol.OutDir},
		execOptions{ProfileDir: profile, Dir: runDir}, rec.Canary)
	if err != nil {
		_ = vol.Close()
		return nil, err
	}
	return &injectionResult{
		res:           res,
		profile:       profile,
		outDir:        vol.OutDir,
		wantBoundary:  "space",
		wantBoundary2: "disk",
		cleanup:       vol.Close,
	}, nil
}

// runNetworkDead blocks outbound network traffic for both CLI and GUI binaries and verifies:
// 1) CLI -ocr-download rus fails cleanly with zero partial tessdata/temp files left behind.
// 2) GUI POST /api/update-check returns status "unavailable" and writes no cached tag.
func runNetworkDead(env *runEnv, rec *record, runDir string) (*injectionResult, error) {
	uiBin, err := env.resolveUI()
	if err != nil {
		return nil, err
	}
	rec.Binaries["ui"] = uiBin

	unblock, err := newNetworkBlock("auditstand-s16-"+rec.RunID, []string{rec.Binaries["app"].Path, uiBin.Path})
	if err != nil {
		return nil, err
	}
	defer func() { _ = unblock() }()

	// Sub-check 1: CLI tessdata download under dead network.
	profileCLI := filepath.Join(runDir, "profile-network-dead-cli")
	ctxCLI, cancelCLI := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancelCLI()
	res, err := env.execApp(ctxCLI, rec.Binaries["app"].Path,
		[]string{"-ui-lang", "en", "-ocr-download", "rus"},
		execOptions{ProfileDir: profileCLI, Dir: runDir}, rec.Canary)
	if err != nil {
		return nil, err
	}
	tessDir := filepath.Join(profileCLI, "LocalAppData", "doc-html-translate", "tessdata")
	tessFiles, _, _ := tempResidue(tessDir)
	if os.IsNotExist(func() error { _, e := os.Stat(tessDir); return e }()) {
		tessFiles = nil
	}
	tessOK := len(tessFiles) == 0

	// Sub-check 2: GUI update check under dead network.
	profileUI := filepath.Join(runDir, "profile-network-dead-ui")
	ctxUI, cancelUI := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancelUI()
	host, err := startGUIHost(ctxUI, env, uiBin.Path, profileUI, runDir, rec.Canary, nil)
	if err != nil {
		return nil, err
	}
	code, raw, reqErr := host.doJSON(ctxUI, http.MethodPost, "/api/update-check", map[string]bool{"automatic": false})
	_ = host.close()

	updateStatus := ""
	if reqErr == nil && code == http.StatusOK {
		var reply struct {
			Status string `json:"status"`
			Tag    string `json:"version"`
		}
		if json.Unmarshal(raw, &reply) == nil {
			updateStatus = reply.Status
		}
	}
	cacheTagEmpty := true
	cachePath := filepath.Join(profileUI, "LocalAppData", "doc-html-translate", "update-cache.json")
	if b, rerr := os.ReadFile(cachePath); rerr == nil {
		var uc struct {
			Tag string `json:"tag"`
		}
		if json.Unmarshal(b, &uc) == nil && uc.Tag != "" {
			cacheTagEmpty = false
		}
	}
	uiTemp, _, uiTempErr := tempResidue(filepath.Join(profileUI, "Temp"))
	uiTempOK := uiTempErr == nil && len(uiTemp) == 0
	uiFiles := listFiles(profileUI)
	uiCanaryHits, _ := countCanary(uiFiles, rec.Canary)

	updateOK := reqErr == nil && code == http.StatusOK && updateStatus == "unavailable" && cacheTagEmpty && uiTempOK && uiCanaryHits == 0

	return &injectionResult{
		res:           res,
		profile:       profileCLI,
		wantBoundary:  "could not download",
		wantBoundary2: "download",
		extra: func(output string) (bool, string) {
			if !tessOK {
				return false, fmt.Sprintf("tessdata folder retained %d partial/temp file(s)", len(tessFiles))
			}
			if !updateOK {
				return false, fmt.Sprintf("update-check failed: http=%d err=%v status=%q cacheTagEmpty=%v uiTemp=%d canary=%d",
					code, reqErr, updateStatus, cacheTagEmpty, len(uiTemp), uiCanaryHits)
			}
			return true, fmt.Sprintf("tessdata clean (0 files); update-check status=%q cacheTagEmpty=%v", updateStatus, cacheTagEmpty)
		},
	}, nil
}

// containsAny reports whether s contains any of the accepted phrases (case-insensitive).
func containsAny(s string, phrases ...string) bool {
	ls := strings.ToLower(s)
	for _, p := range phrases {
		if p != "" && strings.Contains(ls, strings.ToLower(p)) {
			return true
		}
	}
	return false
}

// stateConsistentAfter checks the two consistency assertions of H8: no half-written output
// reads as complete (a failed run leaves no completion record), and the redirected temp holds
// no orphan after the run.
func stateConsistentAfter(inj *injectionResult) bool {
	return tempResidueOK(inj) && noCompletionRecordOnFailure(inj)
}

func tempResidueOK(inj *injectionResult) bool {
	files, _, err := tempResidue(filepath.Join(inj.profile, "Temp"))
	if err != nil {
		return false
	}
	return len(files) == 0
}

func noCompletionRecordOnFailure(inj *injectionResult) bool {
	if inj.res.ExitCode == 0 {
		return true // a success is judged by its own member's expectations
	}
	// A failed run must not have left a completion record: no output of a failed conversion
	// may later read as complete (the completion-record invariant). The ownership record itself
	// legitimately exists from the moment the folder is claimed - it is its "complete" section
	// that must be absent.
	if inj.outDir == "" {
		return true
	}
	found := false
	_ = filepath.WalkDir(inj.outDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != outputpath.MarkerName {
			return nil
		}
		if m, rerr := outputpath.ReadMarker(filepath.Dir(path)); rerr == nil && m.Complete != nil {
			found = true
		}
		return nil
	})
	return !found
}

// diskpartMountScript builds a DiskPart script using unescaped Windows paths (DiskPart rejects
// Go %q double-escaped backslashes with 0x80070057).
func diskpartMountScript(vhdPath, letter string) string {
	return fmt.Sprintf(
		"create vdisk file=\"%s\" maximum=8 type=fixed\r\n"+
			"select vdisk file=\"%s\"\r\n"+
			"attach vdisk\r\n"+
			"create partition primary\r\n"+
			"format fs=ntfs quick label=AUDITFULL\r\n"+
			"assign letter=%s\r\n",
		vhdPath, vhdPath, letter,
	)
}

func diskpartDetachScript(vhdPath string) string {
	return fmt.Sprintf("select vdisk file=\"%s\"\r\ndetach vdisk\r\n", vhdPath)
}
