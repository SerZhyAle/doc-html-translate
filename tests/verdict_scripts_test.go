package tests

// Drives scripts/check.ps1 and scripts/parity-check.ps1 to every outcome they document and reads
// the result the way a caller does: the exit code and the last line (CHECK-VERDICT section 7,
// rung 1). A documented code that no test reaches is how "exit 2" silently became "exit 1" in the
// contract's reference incident.

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var ansiEscape = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// runScript runs a PowerShell script in dir and returns its exit code, its last non-empty line and
// the whole output.
func runScript(t *testing.T, pwsh, dir, script string, args ...string) (int, string, string) {
	t.Helper()
	cmd := exec.Command(pwsh, append([]string{"-NoProfile", "-NonInteractive", "-File", script}, args...)...)
	cmd.Dir = dir
	outBytes, err := cmd.CombinedOutput()
	code := 0
	if err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("run %s: %v", script, err)
		}
		code = ee.ExitCode()
	}
	out := ansiEscape.ReplaceAllString(strings.ReplaceAll(string(outBytes), "\r\n", "\n"), "")
	lines := strings.Split(strings.TrimRight(out, "\n "), "\n")
	return code, strings.TrimSpace(lines[len(lines)-1]), out
}

func findPwsh(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("pwsh (PowerShell 7) not on PATH - the gate scripts cannot be driven here")
	}
	return p
}

func repoPath(t *testing.T, parts ...string) string {
	t.Helper()
	p, err := filepath.Abs(filepath.Join(append([]string{".."}, parts...)...))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCheckAggregatorOutcomes(t *testing.T) {
	t.Parallel()
	pwsh := findPwsh(t)
	check := repoPath(t, "scripts", "check.ps1")
	// check.ps1 writes temp/logs relative to its working directory, so it runs in a scratch
	// directory - never over the repository's own gate evidence.
	dir := t.TempDir()
	child := func(name string, code int, line string) string {
		p := filepath.Join(dir, name+".ps1")
		body := ""
		if line != "" {
			body = "Write-Host '" + line + "'\n"
		}
		writeFile(t, p, body+"exit "+string(rune('0'+code))+"\n")
		return p
	}
	pass := child("okay", 0, "okay: PASS")
	adv := child("drift", 3, "drift: PASS WITH ADVISORIES (1: x)")
	cnv := child("notool", 2, "notool: COULD NOT VERIFY (tool absent)")
	fail := child("broken", 1, "broken: FAIL (1)")
	mute := child("mute", 7, "")
	// Exit 4 is "not looked at yet" (CHECK-VERDICT 2.1), never a verdict: an aggregator that does not
	// queue answers it as a 2.
	busy := child("busy", 4, "")
	// NOT APPLICABLE travels with exit 0 and counts as skipped (10A); the exit code wins over the word.
	dry := child("dryrun", 0, "dryrun: NOT APPLICABLE (--dry-run)")
	off := child("off", 0, "off: NOT APPLICABLE")
	liar := child("liar", 1, "liar: NOT APPLICABLE")

	cases := []struct {
		name     string
		plan     []string
		code     int
		lastLine string
		quoted   string // a summary line the aggregator must print for a child
	}{
		{"all pass", []string{pass, pass}, 0, "check: PASS", ""},
		{"an advisory colours a clean run", []string{pass, adv}, 3, "check: PASS WITH ADVISORIES (1: drift)", ""},
		{"could-not-verify is never a pass", []string{pass, adv, cnv}, 2, "check: COULD NOT VERIFY (1: notool)", ""},
		{"a failure outranks everything", []string{fail, cnv, adv, pass}, 1, "check: FAIL (1: broken)", ""},
		{"an unknown code without a line is a failure", []string{pass, mute}, 1, "check: FAIL (1: mute)", ""},
		{"exit 4 is answered as could-not-verify", []string{pass, busy}, 2, "check: COULD NOT VERIFY (1: busy)", "[2] busy: (no verdict line; exit 4)"},
		{"exit 4 does not outrank a failure", []string{busy, fail}, 1, "check: FAIL (1: broken)", ""},
		{"a not-applicable child is skipped, not passed", []string{pass, dry}, 0, "check: PASS (1 skipped: dryrun)", "[0] dryrun: NOT APPLICABLE (--dry-run)"},
		{"every child not applicable", []string{dry, off}, 0, "check: NOT APPLICABLE (2 skipped: dryrun, off)", ""},
		{"not applicable never hides an unverified child", []string{dry, cnv}, 2, "check: COULD NOT VERIFY (1: notool)", ""},
		{"not applicable never hides an advisory", []string{off, adv}, 3, "check: PASS WITH ADVISORIES (1: drift)", ""},
		{"the exit code wins over the not-applicable word", []string{dry, liar}, 1, "check: FAIL (1: liar)", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, last, out := runScript(t, pwsh, dir, check, "-Plan", strings.Join(c.plan, ","))
			if code != c.code || last != c.lastLine {
				t.Fatalf("exit %d, last line %q; want exit %d, %q\n%s", code, last, c.code, c.lastLine, out)
			}
			if c.quoted != "" && !strings.Contains(out, c.quoted) {
				t.Errorf("the summary does not quote %q:\n%s", c.quoted, out)
			}
			// Rule 9: every child ran, whatever the ones before it returned.
			for _, p := range c.plan {
				name := strings.TrimSuffix(filepath.Base(p), ".ps1")
				if !strings.Contains(out, "== "+name+" ==") {
					t.Errorf("child %s did not run:\n%s", name, out)
				}
			}
		})
	}
}

// TestTestScriptNeverPassesAZeroTestRun: `go test` exits 0 over a module without a test file and
// over a run whose tests all skipped, so scripts/test.ps1 counts executed tests itself and answers 2
// when there are none (CHECK-VERDICT 2.13). The control case keeps the guard honest: a real
// passing test is still a pass with its count.
func TestTestScriptNeverPassesAZeroTestRun(t *testing.T) {
	t.Parallel()
	pwsh := findPwsh(t)
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH - scripts/test.ps1 cannot be driven here")
	}
	// test.ps1 writes temp/logs and runs `go test ./...` in its working directory, so it runs in a
	// scratch module - never over the repository's own logs or packages.
	dir, _ := scratchRepo(t, "test.ps1", "lib/verdict.ps1", "lib/gobuildtags.ps1")
	script := filepath.Join(dir, "scripts", "test.ps1")
	writeFile(t, filepath.Join(dir, "go.mod"), "module zerotest\n\ngo 1.21\n")
	writeFile(t, filepath.Join(dir, "main.go"), "package main\n\nfunc main() {}\n")

	run := func(what string, wantCode int, wantLast string) {
		t.Helper()
		code, last, out := runScript(t, pwsh, dir, script)
		if code != wantCode || last != wantLast {
			t.Fatalf("%s: exit %d, last line %q; want exit %d, %q\n%s", what, code, last, wantCode, wantLast, out)
		}
	}

	run("a module without a test file", 2, "test: COULD NOT VERIFY (no test ran)")

	writeFile(t, filepath.Join(dir, "main_test.go"), "package main\n\nimport \"testing\"\n\nfunc TestSkipped(t *testing.T) { t.Skip(\"no tool here\") }\n")
	run("a run in which every test skipped", 2, "test: COULD NOT VERIFY (no test ran)")

	writeFile(t, filepath.Join(dir, "main_test.go"), "package main\n\nimport \"testing\"\n\nfunc TestRan(t *testing.T) {}\n\nfunc TestSkipped(t *testing.T) { t.Skip(\"no tool here\") }\n")
	run("one test ran, one skipped", 0, "test: PASS (run=1 skipped=1)")
}

// TestTestScriptRunsTheCorpusLast: where tests/ exists, scripts/test.ps1 converts the corpus in a second pass of
// its own (D2HTML-0278): a failed first pass ends the run without it, and a tests/ folder that lost the corpus test
// is not a pass.
func TestTestScriptRunsTheCorpusLast(t *testing.T) {
	t.Parallel()
	pwsh := findPwsh(t)
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH - scripts/test.ps1 cannot be driven here")
	}
	const corpus = "func TestConvertTestDoc(t *testing.T) {}"
	for _, c := range []struct {
		name, quick, corpus string
		code                int
		last                string
		corpusRuns          bool
	}{
		{"green", "", corpus, 0, "test: PASS (run=2 skipped=0)", true},
		{"a red first pass holds the corpus", `t.Error("x")`, corpus, 1, "test: FAIL (1)", false},
		{"the corpus test is gone", "", "func TestOther(t *testing.T) {}", 2, "test: COULD NOT VERIFY (1)", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir, _ := scratchRepo(t, "test.ps1", "lib/verdict.ps1", "lib/gobuildtags.ps1")
			writeFile(t, filepath.Join(dir, "go.mod"), "module corpuslast\n\ngo 1.21\n")
			writeFile(t, filepath.Join(dir, "main.go"), "package main\n\nfunc main() {}\n")
			writeFile(t, filepath.Join(dir, "main_test.go"), "package main\n\nimport \"testing\"\n\nfunc TestQuick(t *testing.T) { "+c.quick+" }\n")
			writeFile(t, filepath.Join(dir, "tests", "c_test.go"), "package tests\n\nimport \"testing\"\n\n"+c.corpus+"\n")
			code, last, out := runScript(t, pwsh, dir, filepath.Join(dir, "scripts", "test.ps1"))
			if code != c.code || last != c.last {
				t.Fatalf("exit %d, last line %q; want exit %d, %q\n%s", code, last, c.code, c.last, out)
			}
			ran := strings.Contains(readScratch(t, dir, "temp/logs/test.json"), `"Test":"TestConvertTestDoc"`)
			if ran != c.corpusRuns {
				t.Errorf("the corpus test ran: %v, want %v\n%s", ran, c.corpusRuns, out)
			}
		})
	}
}

// TestTestExtensionScriptCountsExecutedTests: Node's `tests` total includes the skipped tests, so
// scripts/test-extension.ps1 prints run = tests - skipped - todo, names each skipped test above the
// verdict line, and refuses a run in which nothing executed (CHECK-VERDICT 2.13).
func TestTestExtensionScriptCountsExecutedTests(t *testing.T) {
	pwsh := findPwsh(t)
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not on PATH - scripts/test-extension.ps1 cannot be driven here")
	}
	dir, _ := scratchRepo(t, "test-extension.ps1", "lib/verdict.ps1")
	script := filepath.Join(dir, "scripts", "test-extension.ps1")
	// The script only checks that the dependency folder exists; the scratch tests import nothing.
	if err := os.MkdirAll(filepath.Join(dir, "extension", "node_modules"), 0o755); err != nil {
		t.Fatal(err)
	}
	spec := filepath.Join(dir, "extension", "test", "scratch.test.mjs")

	run := func(what string, wantCode int, wantLast string, wantInOutput ...string) {
		t.Helper()
		code, last, out := runScript(t, pwsh, dir, script)
		if code != wantCode || last != wantLast {
			t.Fatalf("%s: exit %d, last line %q; want exit %d, %q\n%s", what, code, last, wantCode, wantLast, out)
		}
		for _, frag := range wantInOutput {
			if !strings.Contains(out, frag) {
				t.Errorf("%s: the output does not contain %q\n%s", what, frag, out)
			}
		}
	}

	writeFile(t, spec, "import test from 'node:test';\ntest('ran', () => {});\ntest('needs a tool', { skip: 'no tool here' }, () => {});\n")
	run("one test ran, one skipped", 0, "test-extension: PASS (run=1 skipped=1)", "needs a tool")

	writeFile(t, spec, "import test from 'node:test';\ntest('needs a tool', { skip: 'no tool here' }, () => {});\n")
	run("every test skipped", 2, "test-extension: COULD NOT VERIFY (no test ran)", "needs a tool")
}

func TestParityCheckOutcomes(t *testing.T) {
	t.Parallel()
	pwsh := findPwsh(t)

	// Non-git scratch directory: -Files must run without git and enable advisory exit 3 (CHECK-VERDICT 0.16 rule 8).
	noGitDir := t.TempDir()
	writeFile(t, filepath.Join(noGitDir, "scripts", "parity-check.ps1"), readRepoFile(t, "scripts", "parity-check.ps1"))
	writeFile(t, filepath.Join(noGitDir, "scripts", "lib", "verdict.ps1"), readRepoFile(t, "scripts", "lib", "verdict.ps1"))
	writeFile(t, filepath.Join(noGitDir, "configs", "parity-map.json"),
		`{"pairs":[{"name":"PDF","go":["internal/pdf/"],"js":["extension/src/reflow.js"]}],"acknowledge":["docs/PARITY.md"]}`)
	noGitScript := filepath.Join(noGitDir, "scripts", "parity-check.ps1")
	expectNoGit := func(what string, wantCode int, wantPrefix string, args ...string) {
		t.Helper()
		code, last, out := runScript(t, pwsh, noGitDir, noGitScript, args...)
		if code != wantCode || !strings.HasPrefix(last, wantPrefix) {
			t.Fatalf("no-git %s: exit %d, last line %q; want exit %d, prefix %q\n%s", what, code, last, wantCode, wantPrefix, out)
		}
	}
	expectNoGit("empty -Files", 0, "parity-check: PASS (0 file(s) inspected", "-Files", "")
	expectNoGit("one-sided -Files advisory", 3, "parity-check: PASS WITH ADVISORIES (1: PDF)", "-Files", "internal/pdf/a.go")
	expectNoGit("one-sided -Files strict", 1, "parity-check: FAIL (1: PDF)", "-Files", "internal/pdf/a.go", "-Strict")
	expectNoGit("both sides via -Files", 0, "parity-check: PASS (2 file(s) inspected", "-Files", "internal/pdf/a.go,extension/src/reflow.js")
	expectNoGit("acknowledged via -Files", 0, "parity-check: PASS", "-Files", "internal/pdf/a.go,docs/PARITY.md")
	expectNoGit("conflicting -Files and -Range", 2, "parity-check: COULD NOT VERIFY", "-Files", "internal/pdf/a.go", "-Range", "HEAD")

	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "core.autocrlf=false"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	writeFile(t, filepath.Join(dir, "scripts", "parity-check.ps1"), readRepoFile(t, "scripts", "parity-check.ps1"))
	writeFile(t, filepath.Join(dir, "scripts", "lib", "verdict.ps1"), readRepoFile(t, "scripts", "lib", "verdict.ps1"))
	writeFile(t, filepath.Join(dir, "configs", "parity-map.json"),
		`{"pairs":[{"name":"PDF","go":["internal/pdf/"],"js":["extension/src/reflow.js"]}],"acknowledge":["docs/PARITY.md"]}`)
	writeFile(t, filepath.Join(dir, "internal", "pdf", "a.go"), "package pdf\n")
	writeFile(t, filepath.Join(dir, "extension", "src", "reflow.js"), "// js\n")
	writeFile(t, filepath.Join(dir, "docs", "PARITY.md"), "# parity\n")
	git("init", "-q")
	git("add", "-A")
	git("commit", "-q", "-m", "init")
	script := filepath.Join(dir, "scripts", "parity-check.ps1")

	run := func(args ...string) (int, string, string) { return runScript(t, pwsh, dir, script, args...) }
	expect := func(what string, wantCode int, wantPrefix string, args ...string) {
		t.Helper()
		code, last, out := run(args...)
		if code != wantCode || !strings.HasPrefix(last, wantPrefix) {
			t.Fatalf("%s: exit %d, last line %q; want exit %d, prefix %q\n%s", what, code, last, wantCode, wantPrefix, out)
		}
	}

	expect("empty change set", 0, "parity-check: PASS (0 file(s) inspected")
	expect("an undeterminable change set", 2, "parity-check: COULD NOT VERIFY", "-Range", "no-such-ref..HEAD")

	// CHECK-VERDICT 0.16 rule 8 & 10B: self-derived drift without -Files is fatal (exit 1).
	writeFile(t, filepath.Join(dir, "internal", "pdf", "a.go"), "package pdf\n\n// changed\n")
	expect("one-sided change without -Files", 1, "parity-check: FAIL (1: PDF)")
	expect("one-sided change, strict", 1, "parity-check: FAIL (1: PDF)", "-Strict")

	writeFile(t, filepath.Join(dir, "docs", "PARITY.md"), "# parity\n\nrecorded\n")
	expect("acknowledged in PARITY.md", 0, "parity-check: PASS")

	git("checkout", "-q", "--", "docs/PARITY.md")
	writeFile(t, filepath.Join(dir, "extension", "src", "reflow.js"), "// js changed\n")
	expect("both sides moved", 0, "parity-check: PASS (2 file(s) inspected")
}

// gateLine returns the "gate evidence" line of scripts/release.ps1's checklist header.
func gateLine(t *testing.T, out string) string {
	t.Helper()
	for _, l := range strings.Split(out, "\n") {
		if s := strings.TrimSpace(l); strings.HasPrefix(s, "gate evidence") {
			return s
		}
	}
	t.Fatalf("release.ps1 printed no gate evidence line:\n%s", out)
	return ""
}

// TestGateEvidenceBindsTheRelease drives scripts/check.ps1 and scripts/release.ps1 together over a
// scratch repository whose gate children are stubs, and reads the release checklist's gate line:
// only the full default plan, every child passing, on HEAD's tree unlocks the tag step (ticket 36,
// R1-R3). The contract gate is not copied, so release.ps1 always exits 1 here - the line is the
// verdict under test, not the exit code.
func TestGateEvidenceBindsTheRelease(t *testing.T) {
	t.Parallel()
	pwsh := findPwsh(t)
	dir, git := scratchRepo(t, "check.ps1", "release.ps1", "lib/verdict.ps1", "lib/gate-inputs.ps1")
	w := func(rel, content string) { writeFile(t, filepath.Join(dir, filepath.FromSlash(rel)), content) }
	placement := readRepoFile(t, "configs", "check-placement.jsonl")
	w("configs/check-placement.jsonl", placement)
	w(".gitignore", "temp/\n")
	w("dev/COMMIT_LOG.md", "# COMMIT LOG\n")
	w("src.txt", "one\n")

	// A passing stub for every gate child the placement record names, at the path check.ps1 runs.
	var gate []string
	for _, l := range strings.Split(placement, "\n") {
		var r struct{ Check, Class, Runner string }
		if strings.TrimSpace(l) == "" {
			continue
		}
		if err := json.Unmarshal([]byte(l), &r); err != nil {
			t.Fatalf("configs/check-placement.jsonl: %v", err)
		}
		if r.Class == "gate" && r.Runner == "scripts/check.ps1" {
			name := strings.TrimSuffix(filepath.Base(r.Check), ".ps1")
			w(r.Check, "Write-Host '"+name+": PASS'\nexit 0\n")
			gate = append(gate, r.Check)
		}
	}
	if len(gate) < 2 {
		t.Fatalf("configs/check-placement.jsonl names %d gate check(s); the subset case needs two", len(gate))
	}
	// A child that edits a tracked file while the gate runs.
	w("scripts/editor.ps1", "Add-Content -LiteralPath src.txt -Value 'edited'\nWrite-Host 'editor: PASS'\nexit 0\n")
	git("add", "-A")
	git("commit", "-q", "-m", "init")

	check := filepath.Join(dir, "scripts", "check.ps1")
	release := func(what, wantPrefix string) {
		t.Helper()
		_, _, out := runScript(t, pwsh, dir, filepath.Join(dir, "scripts", "release.ps1"))
		if line := gateLine(t, out); !strings.HasPrefix(line, "gate evidence   : "+wantPrefix) {
			t.Fatalf("%s: %q; want prefix %q\n%s", what, line, wantPrefix, out)
		}
	}

	if code, last, out := runScript(t, pwsh, dir, check); code != 0 || last != "check: PASS" {
		t.Fatalf("full plan: exit %d, %q\n%s", code, last, out)
	}
	release("the full plan on HEAD's tree", "check: PASS on tree")

	// R1: one child passing is not the gate passing.
	if code, last, out := runScript(t, pwsh, dir, check, "-Plan", gate[0]); code != 0 || last != "check: PASS" {
		t.Fatalf("subset plan: exit %d, %q\n%s", code, last, out)
	}
	release("a -Plan subset", "BLOCKED - the last gate ran a partial plan")

	// R3: an edit landing while the gate runs voids the evidence, whatever the children said.
	code, last, out := runScript(t, pwsh, dir, check, "-Plan", strings.Join(append(append([]string{}, gate...), "scripts/editor.ps1"), ","))
	if code != 2 || last != "check: COULD NOT VERIFY (the working tree changed during the run)" {
		t.Fatalf("edit during the run: exit %d, %q\n%s", code, last, out)
	}
	release("an edit during the run", "BLOCKED - the last gate did not pass")
	git("checkout", "-q", "--", "src.txt")

	// R2: the build log build-local appends after its commit is the one path allowed to differ.
	if code, last, out := runScript(t, pwsh, dir, check); code != 0 || last != "check: PASS" {
		t.Fatalf("full plan again: exit %d, %q\n%s", code, last, out)
	}
	w("dev/COMMIT_LOG.md", "# COMMIT LOG\n\n| entry |\n")
	git("commit", "-q", "-am", "log")
	release("only dev/COMMIT_LOG.md moved after the gate", "check: PASS on tree")
	w("src.txt", "two\n")
	git("commit", "-q", "-am", "ungated")
	release("a commit the gate never read", "BLOCKED - the last passing gate ran on tree")
}

// TestGateRerunCombinedEvidence drives scripts/check.ps1 -Rerun and scripts/release.ps1 together
// (D2HTML-0279): after a red full run, fixing an unrelated file and rerunning with -Rerun reuses
// passing children whose conservative input hash is unchanged (never executing them again), records
// timing in temp/logs/gate-history.jsonl, unlocks scripts/release.ps1 on the combined record, and
// blocks if a reused child's input hash does not match HEAD.
func TestGateRerunCombinedEvidence(t *testing.T) {
	t.Parallel()
	pwsh := findPwsh(t)
	dir, git := scratchRepo(t, "check.ps1", "release.ps1", "lib/verdict.ps1", "lib/gate-inputs.ps1")
	w := func(rel, content string) { writeFile(t, filepath.Join(dir, filepath.FromSlash(rel)), content) }
	placement := readRepoFile(t, "configs", "check-placement.jsonl")
	w("configs/check-placement.jsonl", placement)
	w(".gitignore", "temp/\n")
	w("main.go", "package main\n// BAD\n")
	w("extension/src/app.js", "export const x = 1;\n")

	// Stub every gate child: lint fails while main.go contains BAD; test-extension increments a
	// counter file on every real invocation so the test can prove reuse did not execute it again.
	for _, l := range strings.Split(placement, "\n") {
		var r struct{ Check, Class, Runner string }
		if strings.TrimSpace(l) == "" {
			continue
		}
		if err := json.Unmarshal([]byte(l), &r); err != nil {
			t.Fatalf("configs/check-placement.jsonl: %v", err)
		}
		if r.Class != "gate" || r.Runner != "scripts/check.ps1" {
			continue
		}
		name := strings.TrimSuffix(filepath.Base(r.Check), ".ps1")
		switch r.Check {
		case "scripts/lint.ps1":
			w(r.Check, "if ((Get-Content -LiteralPath 'main.go' -Raw) -match 'BAD') { Write-Host 'lint: FAIL (1)'; exit 1 }\nWrite-Host 'lint: PASS'\nexit 0\n")
		case "scripts/test-extension.ps1":
			w(r.Check, "Add-Content -LiteralPath 'temp/ext-runs.txt' -Value 'run'\nWrite-Host 'test-extension: PASS (run=1 skipped=0)'\nexit 0\n")
		default:
			w(r.Check, "Write-Host '"+name+": PASS'\nexit 0\n")
		}
	}
	git("add", "-A")
	git("commit", "-q", "-m", "init")

	check := filepath.Join(dir, "scripts", "check.ps1")
	relScript := filepath.Join(dir, "scripts", "release.ps1")

	// Conflicting flags are refused with exit 2.
	if code, _, out := runScript(t, pwsh, dir, check, "-Fast", "-Rerun"); code != 2 {
		t.Fatalf("-Fast -Rerun: exit %d, want 2\n%s", code, out)
	}
	if code, _, out := runScript(t, pwsh, dir, check, "-Rerun", "-Plan", "scripts/lint.ps1"); code != 2 {
		t.Fatalf("-Rerun -Plan: exit %d, want 2\n%s", code, out)
	}

	// 1. Full run: lint fails, test-extension passes once.
	if code, last, out := runScript(t, pwsh, dir, check); code != 1 || last != "check: FAIL (1: lint)" {
		t.Fatalf("initial full run: exit %d, %q\n%s", code, last, out)
	}
	extRuns := strings.Fields(readScratch(t, dir, "temp/ext-runs.txt"))
	if len(extRuns) != 1 {
		t.Fatalf("after full run: test-extension ran %d time(s), want 1", len(extRuns))
	}

	// 2. Fix main.go (extension/ untouched) and run -Rerun: lint re-runs and passes, test-extension is reused.
	w("main.go", "package main\n// OK\n")
	if code, last, out := runScript(t, pwsh, dir, check, "-Rerun"); code != 0 || last != "check: PASS" {
		t.Fatalf("rerun after fix: exit %d, %q\n%s", code, last, out)
	}
	extRuns = strings.Fields(readScratch(t, dir, "temp/ext-runs.txt"))
	if len(extRuns) != 1 {
		t.Fatalf("after -Rerun: test-extension ran %d time(s), want 1 (reused)", len(extRuns))
	}

	// Timing history records both runs.
	histLines := strings.Split(strings.TrimSpace(readScratch(t, dir, "temp/logs/gate-history.jsonl")), "\n")
	if len(histLines) != 2 {
		t.Fatalf("gate-history.jsonl has %d row(s), want 2", len(histLines))
	}

	// 3. Commit the fixed tree; release.ps1 independently verifies reused hashes and unlocks.
	git("add", "-A")
	git("commit", "-q", "-m", "fix lint")
	_, _, relOut := runScript(t, pwsh, dir, relScript)
	if line := gateLine(t, relOut); !strings.HasPrefix(line, "gate evidence   : check: PASS on tree") || !strings.Contains(line, "combined:") {
		t.Fatalf("combined release unlock: %q\n%s", line, relOut)
	}

	// 4. Tamper with the reused child's inputHash: release.ps1 must block.
	evPath := filepath.Join(dir, "temp", "logs", "gate-evidence.json")
	var ev map[string]any
	if err := json.Unmarshal([]byte(readScratch(t, dir, "temp/logs/gate-evidence.json")), &ev); err != nil {
		t.Fatal(err)
	}
	for _, item := range ev["children"].([]any) {
		m := item.(map[string]any)
		if m["name"] == "test-extension" {
			m["inputHash"] = "0000000000000000000000000000000000000000000000000000000000000000"
		}
	}
	tampered, err := json.MarshalIndent(ev, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, evPath, string(tampered))
	_, _, tamperedOut := runScript(t, pwsh, dir, relScript)
	if line := gateLine(t, tamperedOut); !strings.Contains(line, "BLOCKED - reused child 'test-extension' input hash differs from HEAD") {
		t.Fatalf("tampered inputHash should block: %q\n%s", line, tamperedOut)
	}
}

// TestIdleSlowCheckOutcomes drives scripts/idle-slow-check.ps1 over stub checks in a scratch repo
// (D2HTML-0279): passing state on disk without touching gate-evidence.json, -OncePerDay skip,
// Draft ticket filing and open-ticket deduplication on red, no ticket on a moving tree, and the
// informational early-warning line in scripts/release.ps1.
func TestIdleSlowCheckOutcomes(t *testing.T) {
	t.Parallel()
	pwsh := findPwsh(t)
	dir, git := scratchRepo(t, "idle-slow-check.ps1", "release.ps1", "lib/verdict.ps1", "lib/gate-inputs.ps1")
	w := func(rel, content string) { writeFile(t, filepath.Join(dir, filepath.FromSlash(rel)), content) }
	w(".gitignore", "temp/\nPLAN/\n")
	w("configs/check-placement.jsonl", `{"check":"scripts/okay.ps1","class":"gate","runner":"scripts/check.ps1","decided":"2026-12-16","basis":"judged","reason":"stub","tier":"release"}`+"\n")
	w("scripts/okay.ps1", "Add-Content -LiteralPath 'temp/okay-runs.txt' -Value 'run'\nWrite-Host 'okay: PASS'\nexit 0\n")
	w("scripts/broken.ps1", "Write-Host 'some failure line'\nWrite-Host 'broken: FAIL (1)'\nexit 1\n")
	w("scripts/mover.ps1", "Add-Content -LiteralPath 'tracked.txt' -Value 'moved'\nWrite-Host 'mover: FAIL (1)'\nexit 1\n")
	w("tracked.txt", "init\n")
	w("scripts/stub-draft.ps1", "param([string]$Slug,[string]$TextFile,[int]$Priority,[string]$Complexity,[switch]$AllowClosedDuplicate)\nAdd-Content -LiteralPath 'temp/draft-calls.txt' -Value $Slug\nWrite-Host 'D2HTML-9999'\nexit 0\n")
	git("add", "-A")
	git("commit", "-q", "-m", "init")

	idle := filepath.Join(dir, "scripts", "idle-slow-check.ps1")
	drafter := filepath.Join(dir, "scripts", "stub-draft.ps1")

	// 1. Passing run: writes idle-check-latest.json, leaves gate-evidence.json absent.
	if code, last, out := runScript(t, pwsh, dir, idle, "-Checks", "scripts/okay.ps1", "-OncePerDay", "-Quiet"); code != 0 || last != "idle-slow-check: PASS" {
		t.Fatalf("passing idle run: exit %d, %q\n%s", code, last, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "temp", "logs", "gate-evidence.json")); err == nil {
		t.Fatal("idle-slow-check.ps1 must never write temp/logs/gate-evidence.json")
	}
	// release.ps1 shows the informational early-warning line.
	_, _, relOut := runScript(t, pwsh, dir, filepath.Join(dir, "scripts", "release.ps1"))
	if !strings.Contains(relOut, "early warning   : idle-slow-check: PASS") {
		t.Fatalf("release.ps1 did not display early warning line:\n%s", relOut)
	}

	// 2. -OncePerDay on the same day skips without running the child again.
	if code, last, out := runScript(t, pwsh, dir, idle, "-Checks", "scripts/okay.ps1", "-OncePerDay", "-Quiet"); code != 0 || !strings.HasPrefix(last, "idle-slow-check: NOT APPLICABLE (already ran today") {
		t.Fatalf("once-per-day skip: exit %d, %q\n%s", code, last, out)
	}
	if runs := strings.Fields(readScratch(t, dir, "temp/okay-runs.txt")); len(runs) != 1 {
		t.Fatalf("okay.ps1 ran %d time(s), want 1", len(runs))
	}

	// 3. Failing run files one ticket and records its id.
	if code, last, out := runScript(t, pwsh, dir, idle, "-Checks", "scripts/broken.ps1", "-Force", "-TicketDrafter", drafter, "-Quiet"); code != 1 || last != "idle-slow-check: FAIL (1: broken)" {
		t.Fatalf("failing idle run: exit %d, %q\n%s", code, last, out)
	}
	if calls := strings.Fields(readScratch(t, dir, "temp/draft-calls.txt")); len(calls) != 1 {
		t.Fatalf("drafter called %d time(s), want 1", len(calls))
	}
	if latest := readScratch(t, dir, "temp/logs/idle-check-latest.json"); !strings.Contains(latest, `"ticketId": "D2HTML-9999"`) {
		t.Fatalf("idle-check-latest.json missing ticketId:\n%s", latest)
	}

	// 4. Open early-red ticket in PLAN/spec-catalog.jsonl prevents duplicate filing.
	w("PLAN/spec-catalog.jsonl", `{"id":"D2HTML-9999","slug":"early-red-broken-20261216","status":"Draft"}`+"\n")
	if code, last, out := runScript(t, pwsh, dir, idle, "-Checks", "scripts/broken.ps1", "-Force", "-TicketDrafter", drafter, "-Quiet"); code != 1 || last != "idle-slow-check: FAIL (1: broken)" {
		t.Fatalf("dedup failing run: exit %d, %q\n%s", code, last, out)
	}
	if calls := strings.Fields(readScratch(t, dir, "temp/draft-calls.txt")); len(calls) != 1 {
		t.Fatalf("drafter called %d time(s) after open ticket existed, want 1", len(calls))
	}

	// 5. A tree that moved during the run must not file a ticket.
	if code, _, out := runScript(t, pwsh, dir, idle, "-Checks", "scripts/mover.ps1", "-Force", "-TicketDrafter", drafter, "-Quiet"); code != 1 {
		t.Fatalf("moving tree failing run: exit %d, want 1\n%s", code, out)
	}
	if calls := strings.Fields(readScratch(t, dir, "temp/draft-calls.txt")); len(calls) != 1 {
		t.Fatalf("moving tree should not file a ticket; drafter called %d time(s)", len(calls))
	}
}

// TestTestScriptReuseCorpusFlag verifies scripts/test.ps1 -ReuseCorpus skips TestConvertTestDoc
// and records corpusReused=true in temp/logs/test-state.json (D2HTML-0279).
func TestTestScriptReuseCorpusFlag(t *testing.T) {
	t.Parallel()
	pwsh := findPwsh(t)
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}
	dir, _ := scratchRepo(t, "test.ps1", "lib/verdict.ps1", "lib/gobuildtags.ps1")
	writeFile(t, filepath.Join(dir, "go.mod"), "module reusecorpus\n\ngo 1.21\n")
	writeFile(t, filepath.Join(dir, "main.go"), "package main\n\nfunc main() {}\n")
	writeFile(t, filepath.Join(dir, "main_test.go"), "package main\n\nimport \"testing\"\n\nfunc TestQuick(t *testing.T) {}\n")
	writeFile(t, filepath.Join(dir, "tests", "c_test.go"), "package tests\n\nimport \"testing\"\n\nfunc TestConvertTestDoc(t *testing.T) { t.Fatal(\"should not run\") }\n")
	code, last, out := runScript(t, pwsh, dir, filepath.Join(dir, "scripts", "test.ps1"), "-ReuseCorpus")
	if code != 0 || last != "test: PASS (run=1 skipped=0)" {
		t.Fatalf("-ReuseCorpus: exit %d, %q\n%s", code, last, out)
	}
	state := readScratch(t, dir, "temp/logs/test-state.json")
	if !strings.Contains(state, `"corpusReused": true`) || !strings.Contains(state, `"corpusPassed": true`) {
		t.Fatalf("test-state.json unexpected:\n%s", state)
	}
}
