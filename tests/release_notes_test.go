package tests

// Drives scripts/release-notes.ps1 (ticket 103, SITE-STRUCTURE rules 2 and 14) to every outcome it
// documents, over a small scratch repository built here, and holds the real source and page of this
// repository to the same check. A rule no test turns red is a rule nobody knows still works.

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const scratchNotesPage = `<!doctype html>
<html lang="en"><body><main>
    <!-- release-notes:begin releases (rendered) -->
    <!-- release-notes:end releases -->
</main></body></html>
`

func scratchNotesRecord(version, date, en, ru, uk string) string {
	return fmt.Sprintf(`{"version":%q,"date":%q,"notes":{"en":[%q],"ru":[%q],"uk":[%q]}}`, version, date, en, ru, uk)
}

func scratchNotesSource(records ...string) string {
	return `{"schema":1,"link":{"en":"Downloads","ru":"Файлы","uk":"Файли"},"releases":[` + strings.Join(records, ",") + `]}`
}

func TestReleaseNotesOutcomes(t *testing.T) {
	t.Parallel()
	pwsh := findPwsh(t)
	dir, git := scratchRepo(t, "release-notes.ps1", "lib/verdict.ps1")
	w := func(rel, content string) { writeFile(t, filepath.Join(dir, filepath.FromSlash(rel)), content) }
	run := func(what string, code int, prefix, fragment string, args ...string) {
		expectRun(t, pwsh, dir, "release-notes.ps1", what, code, prefix, fragment, args...)
	}
	newer := scratchNotesRecord("26.0201.1000", "2026-02-01", "Newer.", "Новее.", "Новіше.")
	older := scratchNotesRecord("26.0101.0900", "2026-01-01", "Older.", "Старее.", "Старіше.")

	w("docs/release-notes.json", scratchNotesSource(newer, older))
	w("site/release-notes.html", scratchNotesPage)
	w(".sza-canon.json", `{"site":{"root":"site","pages":["release-notes.html"]}}`)
	git("add", "-A")
	git("commit", "-q", "-m", "x")
	run("a clone with no release tags", 2, "release-notes: COULD NOT VERIFY", "no app release tags")

	git("tag", "v26.0101.0900")
	git("tag", "v26.0201.1000")
	git("tag", "ext-cws-v26.0301.0000") // the extension's tags are not releases of the app
	run("the page is not rendered yet", 1, "release-notes: FAIL", "is not the render")
	run("-Render fills the block, then the check passes", 0, "release-notes: PASS", "", "-Render")
	page := readScratch(t, dir, "site/release-notes.html")
	for _, want := range []string{`id="v26-0201-1000"`, `<ul data-l="ua">`, `<li>Новіше.</li>`, `releases/tag/v26.0101.0900`, "Файли"} {
		if !strings.Contains(page, want) {
			t.Errorf("the render lacks %q:\n%s", want, page)
		}
	}
	if strings.Index(page, "26.0201.1000") > strings.Index(page, "26.0101.0900") {
		t.Error("the render does not keep the source order, newest first")
	}
	run("a clean second run", 0, "release-notes: PASS", "")
	if err := os.Remove(filepath.Join(dir, ".sza-canon.json")); err != nil {
		t.Fatal(err)
	}
	run("a clone without local-only .sza-canon.json discovers tracked pages", 0, "release-notes: PASS", "")
	w(".sza-canon.json", `{"site":{"root":"site","pages":["release-notes.html"]}}`)
	w("site/release-notes.html", strings.ReplaceAll(page, "\n", "\r\n"))
	run("a Windows CRLF checkout is the same render", 0, "release-notes: PASS", "")
	w("site/release-notes.html", strings.ReplaceAll(strings.Replace(page, "<li>Newer.</li>", "<li>Changed on Windows.</li>", 1), "\n", "\r\n"))
	run("CRLF does not hide a content edit", 1, "release-notes: FAIL", "is not the render")

	w("site/release-notes.html", strings.Replace(page, "<li>Newer.</li>", "<li>Newer, by hand.</li>", 1))
	run("a rendered block edited by hand", 1, "release-notes: FAIL", "is not the render")
	run("-Render restores it", 0, "release-notes: PASS", "", "-Render")

	git("tag", "v26.0215.1200")
	run("a tag with no notes", 1, "release-notes: FAIL", "tag v26.0215.1200 has no record")
	git("tag", "-d", "v26.0215.1200")

	run("the newest record is published with its tag", 0, "release-notes: PASS", "")
	git("tag", "-d", "v26.0201.1000")
	run("a page still renders an untagged newest record", 1, "release-notes: FAIL", "is not the render")
	run("-Render omits untagged newest record from pages", 0, "release-notes: PASS", "not rendered to pages", "-Render")
	if strings.Contains(readScratch(t, dir, "site/release-notes.html"), "26.0201.1000") {
		t.Fatalf("untagged newest record must not remain rendered on site/release-notes.html")
	}
	run("the newest record without its tag is only prep when not rendered", 0, "release-notes: PASS", "not rendered to pages")
	git("tag", "-d", "v26.0101.0900")
	git("tag", "v26.0201.1000")
	run("an older record without its tag", 1, "release-notes: FAIL", "26.0101.0900 has no tag v26.0101.0900")
	git("tag", "v26.0101.0900")
	run("-Render restores both tagged records", 0, "release-notes: PASS", "", "-Render")

	broken := func(what, source, fragment string) {
		w("docs/release-notes.json", source)
		run(what, 1, "release-notes: FAIL", fragment)
	}
	broken("a date that disagrees with the version",
		scratchNotesSource(newer, scratchNotesRecord("26.0101.0900", "2026-01-02", "Older.", "Старее.", "Старіше.")), "disagrees with the version")
	broken("a record out of order", scratchNotesSource(older, newer), "not strictly descending")
	broken("a record twice", scratchNotesSource(newer, newer, older), "not strictly descending")
	broken("a long dash in a bullet",
		scratchNotesSource(scratchNotesRecord("26.0201.1000", "2026-02-01", "Newer \u2014 and more.", "Новее.", "Новіше."), older), "long dash")
	broken("three dots in a bullet",
		scratchNotesSource(scratchNotesRecord("26.0201.1000", "2026-02-01", "Newer.", "Новее...", "Новіше."), older), "three dots")
	broken("a language with no notes",
		scratchNotesSource(strings.Replace(newer, `"uk":["Новіше."]`, `"uk":[]`, 1), older), "no uk notes")
	broken("a language that is not mirrored",
		scratchNotesSource(strings.Replace(newer, `"ru":["Новее."]`, `"ru":["Новее.","Ещё."]`, 1), older), "not mirrored")
	broken("a version of the wrong shape",
		scratchNotesSource(scratchNotesRecord("26.201.1000", "2026-02-01", "Newer.", "Новее.", "Новіше."), older), "not of the shape YY.MMDD.HHmm")
	w("docs/release-notes.json", strings.Replace(scratchNotesSource(newer, older), `"link":{"en":"Downloads","ru":"Файлы","uk":"Файли"},`, "", 1))
	run("no link label", 1, "release-notes: FAIL", "link.en")
	w("docs/release-notes.json", `{`)
	run("a source that is not JSON", 1, "release-notes: FAIL", "")

	// The label's {version}, the landing's block and the extension's version (ticket E0111, F29, F67, F15).
	w("docs/release-notes.json", strings.Replace(scratchNotesSource(newer, older), `"en":"Downloads"`, `"en":"Downloads for {version}"`, 1))
	run("-Render names the version in each link", 0, "release-notes: PASS", "", "-Render")
	if page := readScratch(t, dir, "site/release-notes.html"); !strings.Contains(page, "Downloads for 26.0201.1000") || !strings.Contains(page, "Downloads for 26.0101.0900") {
		t.Errorf("the link label does not name its record's version:\n%s", page)
	}
	notesWith := func(extra string) string {
		return strings.Replace(scratchNotesSource(newer, older), `"releases":`, extra+`"releases":`, 1)
	}
	w("docs/release-notes.json", scratchNotesSource(newer, older))
	run("-Render restores the page", 0, "release-notes: PASS", "", "-Render")
	w(".sza-canon.json", `{"site":{"root":"site","pages":["release-notes.html","landing.html"]}}`)
	landing := "<main>\n    <!-- release-notes:begin whatsnew -->\n    <!-- release-notes:end whatsnew -->\n<a>Chrome Web Store<span data-rf=\"extension\"></span></a>\n</main>\n"
	w("site/landing.html", landing)
	w("docs/release-notes.json", notesWith(`"whatsNew":{"en":"New in {version}","ru":"Новое в {version}","uk":"Нове в {version}"},`))
	run("a page shows the extension's version and the source records none", 1, "release-notes: FAIL", "no tagged extension release")
	full := notesWith(`"whatsNew":{"en":"New in {version}","ru":"Новое в {version}","uk":"Нове в {version}"},"extension":{"version":"26.1021.41"},`)
	w("docs/release-notes.json", full)
	run("an extension version without ext-cws-v / ext-edge-v tags fails", 1, "release-notes: FAIL", "missing extension release tag")
	git("tag", "ext-cws-v26.1021.41")
	run("an extension version without ext-edge-v tag still fails", 1, "release-notes: FAIL", "ext-edge-v26.1021.41")
	git("tag", "ext-edge-v26.1021.41")
	run("the landing is not rendered yet", 1, "release-notes: FAIL", "its release facts are not the render")
	run("-Render fills the landing", 0, "release-notes: PASS", "", "-Render")
	rendered := readScratch(t, dir, "site/landing.html")
	for _, want := range []string{`<span data-rf="extension"> v26.1021.41</span>`, `New in 26.0201.1000`, `<ul data-l="ua">`, `<li>Новіше.</li>`} {
		if !strings.Contains(rendered, want) {
			t.Errorf("the landing's render lacks %q:\n%s", want, rendered)
		}
	}
	if strings.Contains(rendered, "Older.") {
		t.Errorf("the landing's block holds an older record:\n%s", rendered)
	}
	run("a clean second run of the landing", 0, "release-notes: PASS", "")
	w("site/landing.html", strings.Replace(rendered, "v26.1021.41", "v9.9.9", 1))
	run("a version typed by hand beside a store button", 1, "release-notes: FAIL", "its release facts are not the render")
	w("site/landing.html", strings.Replace(rendered, "<li>Newer.</li>", "<li>Newer, by hand.</li>", 1))
	run("the landing's block edited by hand", 1, "release-notes: FAIL", "its release facts are not the render")
	w("site/landing.html", rendered)
	w("docs/release-notes.json", strings.Replace(full, "26.1021.41", "26.0702.1342", 1))
	run("an extension version the stores refuse", 1, "release-notes: FAIL", "integer shape")
	w("docs/release-notes.json", notesWith(`"extension":{"version":"26.1021.41"},`))
	w("site/landing.html", landing)
	run("a landing block with no heading in the source", 1, "release-notes: FAIL", "whatsNew.en")
	w(".sza-canon.json", `{"site":{"root":"site","pages":["release-notes.html"]}}`)
	if err := os.Remove(filepath.Join(dir, "site", "landing.html")); err != nil {
		t.Fatal(err)
	}

	w("docs/release-notes.json", scratchNotesSource(newer, older))
	w("site/release-notes.html", "<main></main>\n")
	run("a page with no markers", 1, "release-notes: FAIL", "must carry exactly one")
	if err := os.Remove(filepath.Join(dir, "site", "release-notes.html")); err != nil {
		t.Fatal(err)
	}
	run("no page", 2, "release-notes: COULD NOT VERIFY", "")

	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "scripts", "release-notes.ps1"), readRepoFile(t, "scripts", "release-notes.ps1"))
	writeFile(t, filepath.Join(outside, "scripts", "lib", "verdict.ps1"), readRepoFile(t, "scripts", "lib", "verdict.ps1"))
	expectRun(t, pwsh, outside, "release-notes.ps1", "not a git checkout", 2, "release-notes: COULD NOT VERIFY", "")
}

// publishedReleaseVersions returns the versions in docs/release-notes.json that are rendered to the
// site pages. Mirrors scripts/release-notes.ps1: when the newest record has no v<version> tag yet it
// is a release in preparation and is not rendered until its tag exists.
func publishedReleaseVersions(t *testing.T) []string {
	t.Helper()
	var src struct {
		Releases []struct {
			Version string `json:"version"`
		} `json:"releases"`
	}
	if err := json.Unmarshal([]byte(readRepoFile(t, "docs", "release-notes.json")), &src); err != nil {
		t.Fatal(err)
	}
	if len(src.Releases) == 0 {
		t.Fatal("docs/release-notes.json holds no release record")
	}
	versions := make([]string, len(src.Releases))
	for i, r := range src.Releases {
		versions[i] = r.Version
	}
	if len(versions) > 1 {
		cmd := exec.Command("git", "tag", "--list", "v"+versions[0])
		cmd.Dir = ".."
		if out, err := cmd.Output(); err == nil && strings.TrimSpace(string(out)) == "" {
			t.Logf("docs/release-notes.json %s has no tag v%s yet: treating as release in preparation", versions[0], versions[0])
			return versions[1:]
		}
	}
	return versions
}

// The page this repository serves is the render of the source it carries, and its source keeps the
// shape the page and the release flow rely on. The tag half of the check needs the clone's tags, so
// that half runs in scripts/check.ps1, not here.
func TestReleaseNotesPageMatchesSource(t *testing.T) {
	versions := publishedReleaseVersions(t)
	page := readSiteFile(t, "release-notes.html")
	for _, v := range versions {
		id := `id="v` + strings.ReplaceAll(v, ".", "-") + `"`
		if !strings.Contains(page, id) {
			t.Errorf("release-notes.html lacks the section %s of docs/release-notes.json; run scripts/release-notes.ps1 -Render", id)
		}
	}
	if got := strings.Count(page, `<section class="release"`); got != len(versions) {
		t.Errorf("release-notes.html has %d release sections, the source has %d published records; run scripts/release-notes.ps1 -Render", got, len(versions))
	}
}

func TestReleaseNotesExtensionPrep(t *testing.T) {
	t.Parallel()
	pwsh := findPwsh(t)
	dir, git := scratchRepo(t, "release-notes.ps1", "lib/verdict.ps1")
	w := func(rel, content string) { writeFile(t, filepath.Join(dir, filepath.FromSlash(rel)), content) }
	run := func(what string, code int, prefix, fragment string, args ...string) string {
		t.Helper()
		gotCode, last, out := runScript(t, pwsh, dir, filepath.Join(dir, "scripts", "release-notes.ps1"), args...)
		if gotCode != code || !strings.HasPrefix(last, prefix) {
			t.Fatalf("%s: exit %d, last line %q; want exit %d, prefix %q\n%s", what, gotCode, last, code, prefix, out)
		}
		if fragment != "" && !strings.Contains(out, fragment) {
			t.Fatalf("%s: the output does not name %q\n%s", what, fragment, out)
		}
		return out
	}

	rec := scratchNotesRecord("26.0201.1000", "2026-02-01", "Newer.", "Новее.", "Новіше.")
	notesWithExt := func(ver string) string {
		return fmt.Sprintf(`{"schema":1,"link":{"en":"Downloads","ru":"Файлы","uk":"Файли"},"whatsNew":{"en":"New in {version}","ru":"Новое в {version}","uk":"Нове в {version}"},"extension":{"version":%q},"releases":[%s]}`, ver, rec)
	}
	landing := "<main>\n    <!-- release-notes:begin whatsnew -->\n    <!-- release-notes:end whatsnew -->\n<a>Chrome Web Store<span data-rf=\"extension\"></span></a>\n</main>\n"

	w("docs/release-notes.json", notesWithExt("26.1021.41"))
	w("site/release-notes.html", scratchNotesPage)
	w("site/landing.html", landing)
	w(".sza-canon.json", `{"site":{"root":"site","pages":["release-notes.html","landing.html"]}}`)
	git("add", "-A")
	git("commit", "-q", "-m", "x")
	git("tag", "v26.0201.1000")
	// Include two prior releases whose lexicographic order ("26.926.2322" > "26.1021.41") disagrees with numeric tuple order.
	git("tag", "ext-cws-v26.926.2322")
	git("tag", "ext-edge-v26.926.2322")
	git("tag", "ext-cws-v26.1021.41")
	git("tag", "ext-edge-v26.1021.41")

	run("render baseline dual-tagged extension version", 0, "release-notes: PASS", "", "-Render")
	rendered := readScratch(t, dir, "site/landing.html")
	if !strings.Contains(rendered, `<span data-rf="extension"> v26.1021.41</span>`) {
		t.Fatalf("expected numeric max 26.1021.41 on landing, got:\n%s", rendered)
	}

	// 1. Untagged newer extension.version passes check as prep while keeping 26.1021.41 on site pages.
	w("docs/release-notes.json", notesWithExt("26.1216.1249"))
	out := run("untagged newer extension.version passes in preparation", 0, "release-notes: PASS", "extension release in preparation")
	if !strings.Contains(out, "keeping v26.1021.41") {
		t.Errorf("expected keeping v26.1021.41 in output, got:\n%s", out)
	}
	w("site/landing.html", strings.Replace(rendered, "v26.1021.41", "v26.1216.1249", 1))
	run("site page showing untagged extension version fails", 1, "release-notes: FAIL", "its release facts are not the render")
	run("-Render restores latest fully-tagged extension version on site page", 0, "release-notes: PASS", "", "-Render")
	restored := readScratch(t, dir, "site/landing.html")
	if strings.Contains(restored, "26.1216.1249") || !strings.Contains(restored, `<span data-rf="extension"> v26.1021.41</span>`) {
		t.Fatalf("untagged version must not remain rendered on site/landing.html:\n%s", restored)
	}

	// 2. Partial single-store tag still stays in preparation keeping prior dual-tagged version.
	git("tag", "ext-cws-v26.1216.1249")
	partialOut := run("single-store tagged extension.version stays in preparation", 0, "release-notes: PASS", "extension release in preparation")
	if !strings.Contains(partialOut, "ext-edge-v26.1216.1249") || !strings.Contains(partialOut, "keeping v26.1021.41") {
		t.Errorf("expected missing edge tag and keeping v26.1021.41, got:\n%s", partialOut)
	}

	// 3. Tagging the second store requires -Render and updates site pages to the new version.
	git("tag", "ext-edge-v26.1216.1249")
	run("dual-tagged extension.version before -Render fails site check", 1, "release-notes: FAIL", "its release facts are not the render")
	run("-Render updates site page once both tags exist", 0, "release-notes: PASS", "", "-Render")
	updated := readScratch(t, dir, "site/landing.html")
	if !strings.Contains(updated, `<span data-rf="extension"> v26.1216.1249</span>`) {
		t.Fatalf("expected updated v26.1216.1249 on landing after both tags, got:\n%s", updated)
	}

	// 4. Setting extension.version older than a tagged extension release fails.
	w("docs/release-notes.json", notesWithExt("26.1021.41"))
	run("extension.version older than tagged extension release fails", 1, "release-notes: FAIL", "older than tagged extension release")
	w("docs/release-notes.json", notesWithExt("26.1100.100"))
	run("untagged extension.version older than tagged extension release fails", 1, "release-notes: FAIL", "older than tagged extension release")
}

func TestReleaseNotesTaggedHead(t *testing.T) {
	t.Parallel()
	pwsh := findPwsh(t)
	dir, git := scratchRepo(t, "release-notes.ps1", "lib/verdict.ps1")
	w := func(rel, content string) { writeFile(t, filepath.Join(dir, filepath.FromSlash(rel)), content) }
	run := func(what string, code int, prefix, fragment string, args ...string) {
		t.Helper()
		expectRun(t, pwsh, dir, "release-notes.ps1", what, code, prefix, fragment, args...)
	}

	oldest := scratchNotesRecord("26.0101.0900", "2026-01-01", "Oldest.", "Самое старое.", "Найстаріше.")
	prev := scratchNotesRecord("26.0201.1000", "2026-02-01", "Prev.", "Предыдущее.", "Попереднє.")
	newest := scratchNotesRecord("26.0301.1100", "2026-03-01", "Newest.", "Новейшее.", "Найновіше.")
	source := func(extVer string, recs ...string) string {
		return fmt.Sprintf(`{"schema":1,"link":{"en":"Downloads","ru":"Файлы","uk":"Файли"},"whatsNew":{"en":"New in {version}","ru":"Новое в {version}","uk":"Нове в {version}"},"extension":{"version":%q},"releases":[%s]}`, extVer, strings.Join(recs, ","))
	}
	landing := "<main>\n    <!-- release-notes:begin whatsnew -->\n    <!-- release-notes:end whatsnew -->\n<a>Chrome Web Store<span data-rf=\"extension\"></span></a>\n</main>\n"

	// Commit baseline release 26.0201.1000 / ext 26.1021.41 and render site pages.
	w("docs/release-notes.json", source("26.1021.41", prev, oldest))
	w("site/release-notes.html", scratchNotesPage)
	w("site/landing.html", landing)
	w(".sza-canon.json", `{"site":{"root":"site","pages":["release-notes.html","landing.html"]}}`)
	git("add", "-A")
	git("commit", "-q", "-m", "baseline")
	git("tag", "v26.0101.0900")
	git("tag", "v26.0201.1000")
	git("tag", "ext-cws-v26.1021.41")
	git("tag", "ext-edge-v26.1021.41")
	run("render baseline", 0, "release-notes: PASS", "", "-Render")
	baselinePage := readScratch(t, dir, "site/release-notes.html")
	baselineLanding := readScratch(t, dir, "site/landing.html")
	git("add", "-A")
	git("commit", "-q", "-m", "render baseline")

	// Prepare release commit (adds 26.0301.1100 and ext 26.1226.1521 while site/ stays on baseline).
	w("docs/release-notes.json", source("26.1226.1521", newest, prev, oldest))
	git("add", "-A")
	git("commit", "-q", "-m", "release commit before tag")
	// Push tags pointing at the release commit itself (annotated app tag + lightweight ext tags).
	git("tag", "-a", "v26.0301.1100", "-m", "Release v26.0301.1100")
	git("tag", "ext-cws-v26.1226.1521")
	git("tag", "ext-edge-v26.1226.1521")

	run("default check on tagged HEAD still fails until rendered", 1, "release-notes: FAIL", "is not the render")
	run("-Render with -AllowTaggedHead is refused", 2, "release-notes: COULD NOT VERIFY", "conflicting flags", "-Render", "-AllowTaggedHead")
	run("-AllowTaggedHead passes on tagged HEAD against prior release", 0, "release-notes: PASS", "allowed as the release commit before post-tag render", "-AllowTaggedHead")

	// A real stale or hand-edited page still fails even with -AllowTaggedHead on tagged HEAD.
	w("site/landing.html", strings.Replace(baselineLanding, "v26.1021.41", "v26.900.1", 1))
	run("stale extension version fails even with -AllowTaggedHead", 1, "release-notes: FAIL", "its release facts are not the render", "-AllowTaggedHead")
	w("site/landing.html", baselineLanding)
	w("site/release-notes.html", strings.Replace(baselinePage, "<li>Prev.</li>", "<li>Edited.</li>", 1))
	run("hand-edited notes fail even with -AllowTaggedHead", 1, "release-notes: FAIL", "is not the render", "-AllowTaggedHead")
	w("site/release-notes.html", baselinePage)

	// An unrecorded tag on HEAD still fails even with -AllowTaggedHead.
	git("tag", "v26.0401.1200")
	run("unrecorded tag on HEAD fails even with -AllowTaggedHead", 1, "release-notes: FAIL", "tag v26.0401.1200 has no record", "-AllowTaggedHead")
	git("tag", "-d", "v26.0401.1200")

	// Once HEAD moves past the tagged release commit, unrendered pages fail even with -AllowTaggedHead.
	w("README.md", "post-tag commit\n")
	git("add", "README.md")
	git("commit", "-q", "-m", "post-tag unrendered commit")
	run("unrendered page after tag commit fails even with -AllowTaggedHead", 1, "release-notes: FAIL", "is not the render", "-AllowTaggedHead")

	// Rendering the newest published release passes cleanly.
	run("-Render updates pages to newest tagged release", 0, "release-notes: PASS", "", "-Render")
	renderedPage := readScratch(t, dir, "site/release-notes.html")
	renderedLanding := readScratch(t, dir, "site/landing.html")
	if !strings.Contains(renderedPage, "26.0301.1100") || !strings.Contains(renderedLanding, "v26.1226.1521") {
		t.Fatalf("expected rendered newest app and extension versions after -Render")
	}
	run("rendered post-tag commit passes with -AllowTaggedHead", 0, "release-notes: PASS", "", "-AllowTaggedHead")
}
