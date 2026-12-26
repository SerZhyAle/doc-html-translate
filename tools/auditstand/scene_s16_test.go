package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"doc-html-translate/internal/outputpath"
)

// runS16MemberAgainstStub runs one member function against the stub CLI and judges it with the scene's own
// judgement, so a wiring or assertion defect fails here and not on the first live run.
func runS16MemberAgainstStub(t *testing.T, mode string, run func(*runEnv, *record, string) (*injectionResult, error)) outcomeCheck {
	t.Helper()
	t.Setenv("AUDITSTAND_STUB_CLI", "1")
	t.Setenv("AUDITSTAND_STUB_MODE", mode)
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	env := &runEnv{
		artifactsDir: filepath.Join(root, "artifacts"),
		fixturesDir:  filepath.Join(root, "fixtures"),
		appPath:      bin,
		isolation:    "B-env",
		sceneRunID:   "RUN",
	}
	if err := os.MkdirAll(env.fixturesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(env.fixturesDir, "epub-ocr-halfimage.epub"), []byte("not read by the stub"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := genMobiProbe(env.fixturesDir); err != nil {
		t.Fatal(err)
	}
	app, err := env.resolveApp()
	if err != nil {
		t.Fatal(err)
	}
	rec := &record{Canary: "dht-audit-canary-test", Binaries: map[string]binaryID{"app": app}}
	runDir := filepath.Join(env.runDir("RUN"), "c1")
	inj, err := run(env, rec, runDir)
	if err != nil {
		t.Fatalf("member: %v", err)
	}
	return judgeInjection("member", inj, rec.Canary)
}

func TestS16OcrImageFailureHoldsWhenTheBookContinues(t *testing.T) {
	oc := runS16MemberAgainstStub(t, "", runOcrImageFailure)
	if !oc.NamedOutcome || !oc.BoundaryLogFound || oc.CanaryHits != 0 {
		t.Fatalf("a best-effort OCR run that continued must pass: %+v", oc)
	}
	if !strings.Contains(oc.Detail, "image(s) overlaid around the failed one") {
		t.Errorf("the continuation proof is missing from the detail: %q", oc.Detail)
	}
}

func TestS16OcrImageFailureAbortingTheBookIsAViolation(t *testing.T) {
	oc := runS16MemberAgainstStub(t, "ocr-aborts", runOcrImageFailure)
	if oc.NamedOutcome {
		t.Fatalf("exit 3 for a single failed image breaks the best-effort decision: %+v", oc)
	}
}

func TestS16OcrSilentFailureIsNotAcceptedAsNamed(t *testing.T) {
	oc := runS16MemberAgainstStub(t, "ocr-silent", runOcrImageFailure)
	if oc.BoundaryLogFound {
		t.Fatalf("a run that never names the failed image must not satisfy the boundary: %+v", oc)
	}
}

func TestS16MissingFileDOIsNamedAndAsksNoPassword(t *testing.T) {
	oc := runS16MemberAgainstStub(t, "", runMissingFileDO)
	if !oc.NamedOutcome || !oc.BoundaryLogFound || !oc.StateConsistent {
		t.Fatalf("missing FileDO must end in a named, consistent outcome: %+v", oc)
	}
	if oc.ExitCode == 0 {
		t.Errorf("exit code 0 for a missing helper reads as success")
	}
}

func TestS16FileDOQuestionBeforeLookupIsCaught(t *testing.T) {
	oc := runS16MemberAgainstStub(t, "filedo-asks-password", runMissingFileDO)
	if oc.BoundaryLogFound {
		t.Fatalf("a message that does not promise 'no password was asked' must fail the boundary: %+v", oc)
	}
}

func TestOverlaySummaryRegexpReadsTheRealLineShapes(t *testing.T) {
	for line, want := range map[string][2]string{
		"  OCR overlay: 2 image(s) overlaid, 1 failed":                       {"2", "1"},
		"  OCR overlay: 3 image(s) overlaid, 2 with no text found, 1 failed": {"3", "1"},
		"[21:41:48]   OCR overlay: 0 image(s) overlaid, 5 failed":            {"0", "5"},
	} {
		m := overlaidRe.FindStringSubmatch(line)
		if m == nil || m[1] != want[0] || m[2] != want[1] {
			t.Errorf("%q -> %v, want %v", line, m, want)
		}
	}
	// The pipeline builds the line from these fragments; a rewording must fail here.
	b, err := os.ReadFile(filepath.Join("..", "..", "internal", "pipeline", "ocrstep.go"))
	if err != nil {
		t.Skip("input absent:", err)
	}
	src := string(b)
	for _, frag := range []string{`"%d image(s) overlaid"`, `", %d with no text found"`, `", %d failed"`, `"  WARNING: OCR failed on %s: %v\n"`} {
		if !strings.Contains(src, frag) {
			t.Errorf("ocrstep.go no longer contains %s; update scene_s16.go's overlaidRe and boundary", frag)
		}
	}
}

// A failed run legitimately owns its folder (the ownership record exists from the moment the
// folder is claimed); what it must not carry is the record's "complete" section.
func TestNoCompletionRecordOnFailureTellsOwnershipFromCompletion(t *testing.T) {
	out := t.TempDir()
	book := filepath.Join(out, "book")
	if err := os.MkdirAll(book, 0o755); err != nil {
		t.Fatal(err)
	}
	failed := &injectionResult{res: &execResult{ExitCode: 3}, outDir: out}

	if err := os.WriteFile(filepath.Join(book, outputpath.MarkerName), []byte(`{"tool":"doc-html-translate","source":"x"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if !noCompletionRecordOnFailure(failed) {
		t.Error("an ownership record without a completion section is the normal state of a failed run")
	}

	src := filepath.Join(out, "book.epub")
	if err := os.WriteFile(src, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := outputpath.MarkComplete(book, src, outputpath.Completion{Translation: "none"}); err != nil {
		t.Fatal(err)
	}
	if noCompletionRecordOnFailure(failed) {
		t.Error("a failed run that left a completion record would let the output reopen as finished")
	}
}

func TestS16ExplicitEnglishLocaleOnRussianOS(t *testing.T) {
	oc := runS16MemberAgainstStub(t, "os-ru", runMissingFileDO)
	if !oc.NamedOutcome || !oc.BoundaryLogFound || !oc.StateConsistent {
		t.Fatalf("missing FileDO on Russian OS must pass with explicit -ui-lang en: %+v", oc)
	}
}

func TestS16DiskFullPassesAndDetectsBadStates(t *testing.T) {
	volDir := filepath.Join(t.TempDir(), "vol")
	orig := newDiskFullVolume
	newDiskFullVolume = func(string) (*diskFullVolume, error) {
		if err := os.MkdirAll(volDir, 0o755); err != nil {
			return nil, err
		}
		return &diskFullVolume{OutDir: volDir, Close: func() error { return nil }}, nil
	}
	t.Cleanup(func() { newDiskFullVolume = orig })

	oc := runS16MemberAgainstStub(t, "disk-full", runDiskFull)
	if !oc.NamedOutcome || !oc.BoundaryLogFound || !oc.StateConsistent || oc.CanaryHits != 0 {
		t.Fatalf("disk-full must pass H8 checks: %+v", oc)
	}

	ocExit0 := runS16MemberAgainstStub(t, "disk-full-exit0", runDiskFull)
	if ocExit0.NamedOutcome {
		t.Fatalf("disk-full returning exit 0 must fail NamedOutcome: %+v", ocExit0)
	}

	ocComplete := runS16MemberAgainstStub(t, "disk-full-claims-complete", runDiskFull)
	if ocComplete.StateConsistent {
		t.Fatalf("disk-full leaving a completion record must fail StateConsistent: %+v", ocComplete)
	}
}

func TestS16NetworkDeadPassesAndCatchesPartialOrUpdateLeak(t *testing.T) {
	origBlock := newNetworkBlock
	newNetworkBlock = func(string, []string) (func() error, error) {
		return func() error { return nil }, nil
	}
	t.Cleanup(func() { newNetworkBlock = origBlock })

	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	runWithMode := func(mode string) outcomeCheck {
		t.Helper()
		t.Setenv("AUDITSTAND_STUB_CLI", "1")
		t.Setenv("AUDITSTAND_STUB_UI", "1")
		t.Setenv("AUDITSTAND_STUB_MODE", mode)
		root := t.TempDir()
		env := &runEnv{
			artifactsDir: filepath.Join(root, "artifacts"),
			fixturesDir:  filepath.Join(root, "fixtures"),
			appPath:      bin,
			uiPath:       bin,
			isolation:    "B-env",
			sceneRunID:   "RUN",
		}
		if err := os.MkdirAll(env.fixturesDir, 0o755); err != nil {
			t.Fatal(err)
		}
		appBin, err := env.resolveApp()
		if err != nil {
			t.Fatal(err)
		}
		rec := &record{Canary: "dht-audit-canary-net", Binaries: map[string]binaryID{"app": appBin}}
		runDir := filepath.Join(env.runDir("RUN"), "c1")
		inj, err := runNetworkDead(env, rec, runDir)
		if err != nil {
			t.Fatalf("runNetworkDead(%q): %v", mode, err)
		}
		return judgeInjection("network-dead", inj, rec.Canary)
	}

	oc := runWithMode("network-dead")
	if !oc.NamedOutcome || !oc.BoundaryLogFound || !oc.StateConsistent || oc.CanaryHits != 0 {
		t.Fatalf("network-dead must pass when tessdata and update-check fail cleanly: %+v", oc)
	}

	ocTmp := runWithMode("network-dead-leaves-tmp")
	if !ocTmp.NamedOutcome || ocTmp.BoundaryLogFound || !strings.Contains(ocTmp.Detail, "tessdata folder retained") {
		t.Fatalf("network-dead leaving partial tessdata temp file must fail on tessdata residue: %+v", ocTmp)
	}

	ocNewer := runWithMode("network-dead-update-check-returns-newer")
	if !ocNewer.NamedOutcome || ocNewer.BoundaryLogFound || !strings.Contains(ocNewer.Detail, "update-check failed:") {
		t.Fatalf("network-dead returning non-unavailable update status must fail on update-check: %+v", ocNewer)
	}
}

func TestDiskpartScriptsKeepSingleBackslashes(t *testing.T) {
	vhd := `C:\ExchangeLab\run\diskfull.vhd`
	mount := diskpartMountScript(vhd, "Z")
	if !strings.Contains(mount, `file="C:\ExchangeLab\run\diskfull.vhd"`) {
		t.Fatalf("mount script lost literal Windows path: %s", mount)
	}
	if strings.Contains(mount, `\\`) {
		t.Fatalf("mount script must not double-escape backslashes: %s", mount)
	}
	detach := diskpartDetachScript(vhd)
	if !strings.Contains(detach, `file="C:\ExchangeLab\run\diskfull.vhd"`) || strings.Contains(detach, `\\`) {
		t.Fatalf("detach script invalid: %s", detach)
	}
}

func TestS16MissingCalibreReportsNativeMobiError(t *testing.T) {
	oc := runS16MemberAgainstStub(t, "", runMissingHelperMobi)
	if !oc.NamedOutcome || !oc.BoundaryLogFound || !oc.StateConsistent || oc.CanaryHits != 0 {
		t.Fatalf("native MOBI error without Calibre must pass S16: %+v", oc)
	}
	if oc.ExitCode == 0 {
		t.Errorf("exit code 0 for invalid mobi-probe reads as success")
	}
	if !strings.Contains(oc.Detail, "without demanding Calibre") {
		t.Errorf("expected detail noting native error without demanding Calibre, got %q", oc.Detail)
	}
}

func TestS16MissingCalibreAcceptsOptionalFallbackWhenInstalled(t *testing.T) {
	oc := runS16MemberAgainstStub(t, "mobi-calibre-fallback", runMissingHelperMobi)
	if !oc.NamedOutcome || !oc.BoundaryLogFound || !oc.StateConsistent || oc.CanaryHits != 0 {
		t.Fatalf("native MOBI error with optional Calibre fallback must pass S16: %+v", oc)
	}
	if !strings.Contains(oc.Detail, "optional Calibre fallback") {
		t.Errorf("expected detail noting optional Calibre fallback, got %q", oc.Detail)
	}
}

func TestS16MissingCalibreRejectsOldHelperDemandAndExit0(t *testing.T) {
	ocDemand := runS16MemberAgainstStub(t, "mobi-demands-calibre", runMissingHelperMobi)
	if ocDemand.BoundaryLogFound {
		t.Fatalf("old missing-Calibre error must fail S16 boundary: %+v", ocDemand)
	}

	ocMention := runS16MemberAgainstStub(t, "mobi-native-mentions-calibre", runMissingHelperMobi)
	if ocMention.BoundaryLogFound || !strings.Contains(ocMention.Detail, "outside optional fallback") {
		t.Fatalf("native error mentioning Calibre outside optional fallback must fail S16 boundary: %+v", ocMention)
	}

	ocExit0 := runS16MemberAgainstStub(t, "mobi-exit0", runMissingHelperMobi)
	if ocExit0.NamedOutcome {
		t.Fatalf("exit 0 for invalid mobi-probe must fail NamedOutcome: %+v", ocExit0)
	}
}

func TestS16MobiBoundaryPhrasesMatchInternalMobi(t *testing.T) {
	pdbBytes, err := os.ReadFile(filepath.Join("..", "..", "internal", "mobi", "pdb.go"))
	if err != nil {
		t.Skip("input absent:", err)
	}
	if !strings.Contains(string(pdbBytes), mobiInvalidBoundary) {
		t.Errorf("internal/mobi/pdb.go no longer contains %q; update scene_s16.go's mobiInvalidBoundary", mobiInvalidBoundary)
	}
	extractBytes, err := os.ReadFile(filepath.Join("..", "..", "internal", "mobi", "extract.go"))
	if err != nil {
		t.Skip("input absent:", err)
	}
	if !strings.Contains(string(extractBytes), mobiCalibreFallbackNote) {
		t.Errorf("internal/mobi/extract.go no longer contains %q; update scene_s16.go's mobiCalibreFallbackNote", mobiCalibreFallbackNote)
	}
}
