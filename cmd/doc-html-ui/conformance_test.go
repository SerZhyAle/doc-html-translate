package main

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"doc-html-translate/internal/i18n"
	"doc-html-translate/internal/iconart"
	"doc-html-translate/internal/pipeline"
)

// Static gates of the second WINDOWS-UI / APP-SETTINGS / APP-BEHAVIOUR conformance pass over the
// launcher page, one per rule, in the style of contract_test.go (which holds ticket 93's gates).
// They live in their own file to keep each under the size budget.

// cssRule returns the declarations of the stylesheet rule whose selector is exactly sel.
func cssRule(t *testing.T, sel string) string {
	t.Helper()
	style := uiStyle(t)
	start := strings.Index(style, "\n"+sel+" {")
	if start < 0 {
		t.Fatalf("the stylesheet has no %q rule", sel)
	}
	body := style[start+len(sel)+3:]
	return body[:strings.Index(body, "}")]
}

// divByID returns the markup of the <div> with the given id, through its matching </div>.
func divByID(t *testing.T, id string) string {
	t.Helper()
	start := strings.Index(uiHTML, `<div id="`+id+`"`)
	if start < 0 {
		t.Fatalf("ui.html has no <div id=%q>", id)
	}
	depth := 0
	for _, loc := range regexp.MustCompile(`<div\b|</div>`).FindAllStringIndex(uiHTML[start:], -1) {
		if uiHTML[start+loc[0]+1] == '/' {
			depth--
		} else {
			depth++
		}
		if depth == 0 {
			return uiHTML[start : start+loc[1]]
		}
	}
	t.Fatalf("<div id=%q> never closes", id)
	return ""
}

// roleOf reads the palette role a declaration paints with: "color: var(--accent)" -> "accent".
func roleOf(t *testing.T, decls, property string) string {
	t.Helper()
	m := regexp.MustCompile(`(?:^|[;\s])` + property + `:\s*var\(--([a-z-]+)\)`).FindStringSubmatch(decls)
	if m == nil {
		t.Fatalf("no %s: var(--role) in %q", property, decls)
	}
	return m[1]
}

// WINDOWS-UI section 2.3 / SETTINGS-NAVIGATION 4.1: every page starts with its title and one short, muted
// purpose line, in the same page shell.
func TestPaneStartsWithTitleAndPurpose(t *testing.T) {
	if n := strings.Count(uiHTML, `<section class="page" id="page-`); n != 7 {
		t.Fatalf("found %d pages, want 7 (convert, ollama, ocr, windows, interface, advanced, about)", n)
	}
	for _, id := range []string{"convert", "ollama", "ocr", "windows", "interface", "advanced", "about"} {
		start := strings.Index(uiHTML, `id="page-`+id+`"`)
		head := uiHTML[start:min(start+1500, len(uiHTML))]
		if !regexp.MustCompile(`<h2[^>]*data-i18n="page[A-Za-z]+"[^>]*>[^<]+</h2>\s*(?:<!--[^>]*-->\s*)?<p class="hint purpose uk-purpose" data-i18n="[A-Za-z]+">[^<]+</p>`).MatchString(head) {
			t.Errorf("page %s does not start with its title and a muted, translated purpose line", id)
		}
	}
	if !strings.Contains(cssRule(t, ".purpose"), "margin-top:") {
		t.Error("the purpose line lost its place under the title")
	}
}

// APP-SETTINGS rule 3 / WINDOWS-UI section 4: each setting row this pass covered has its muted
// hint right below it - what the setting does, what it costs, what zero or empty means.
func TestSettingsRowsCarryAMutedHint(t *testing.T) {
	for _, id := range []string{"outputFolder", "srcLang", "ollamaModel", "ollamaParallel", "ollamaCtx", "splitSize", "maxCost"} {
		pos := strings.Index(uiHTML, `id="`+id+`"`)
		if pos < 0 {
			t.Errorf("setting %s is gone from the markup", id)
			continue
		}
		rest := uiHTML[pos:]
		next := strings.TrimSpace(rest[strings.Index(rest, "</div>")+len("</div>"):])
		for {
			if strings.HasPrefix(next, "<!--") {
				next = strings.TrimSpace(next[strings.Index(next, "-->")+3:])
				continue
			}
			// Skip optional inline field-error element (e.g. #maxCostErr) placed before the muted hint.
			if strings.HasPrefix(next, `<div class="uk-row-desc field-error"`) {
				if end := strings.Index(next, "</div>"); end >= 0 {
					next = strings.TrimSpace(next[end+len("</div>"):])
					continue
				}
			}
			break
		}
		if !strings.HasPrefix(next, `<div class="uk-row-desc hint" data-i18n`) {
			t.Errorf("setting %s has no muted hint below its row: %.60q", id, next)
		}
	}
}

// APP-BEHAVIOUR rule 5: clearing the recent list cannot be undone, so it is confirmed before
// anything is forgotten, and every destructive confirmation leaves the safe answer focused.
func TestDestructiveActionsAreConfirmedSafely(t *testing.T) {
	handler := uiHTML[strings.Index(uiHTML, "el('btnRecentClear').addEventListener"):]
	handler = handler[:strings.Index(handler, "\n});")]
	confirm := strings.Index(handler, "await confirmDialog(t('confirmRecentClear'")
	if confirm < 0 || strings.Index(handler, "recentDocs = [];") < confirm {
		t.Error("Recent \"Clear all\" forgets the list without a confirmation first")
	}
	calls := regexp.MustCompile(`confirmDialog\([^\n]*'danger'[^\n]*\)`).FindAllString(uiHTML, -1)
	if len(calls) < 4 {
		t.Fatalf("found %d destructive confirmations; the scan is wrong", len(calls))
	}
	for _, call := range calls {
		if !strings.Contains(call, "'danger', true)") {
			t.Errorf("a destructive confirmation focuses the acting button: %s", call)
		}
	}
}

// APP-BEHAVIOUR rule 3, no second start: the run's in-flight flag and the disabled button are
// set before runConvert's first await, every entry point checks the flag, and the flag is
// cleared only in the run's own finally (ui_dialog_test.mjs drives the double press).
func TestRunCannotStartTwice(t *testing.T) {
	for _, want := range []string{
		"let runInFlight = false;",
		"if (queueBusy || runAbort || runInFlight) return;",
		"if (runInFlight || queueBusy) return;\n    runInFlight = true;\n    const btn = el('btnRun');\n    btn.disabled = true;\n    try {",
		"} finally {\n        runInFlight = false;",
		"el('btnRun').disabled = queueBusy || runInFlight;",
		"if (queueBusy || runAbort || runInFlight || queue.length < 2) return;",
	} {
		if !strings.Contains(uiHTML, want) {
			t.Errorf("ui.html lost %q - a second Convert can start while the first is preparing", want)
		}
	}
}

// WINDOWS-UI section 2.5: technical values keep their data's direction in a right-to-left
// window, and the log lets each line find its own base direction.
func TestTechnicalValuesKeepTheirDirection(t *testing.T) {
	for _, id := range []string{"cmdLine", "logArea", "prevResultDir", "outputFolder", "ollamaModel", "googleKey"} {
		tag := regexp.MustCompile(`<[a-z]+\b[^>]*\bid="` + id + `"[^>]*>`).FindString(uiHTML)
		if tag == "" {
			t.Errorf("#%s is gone from the markup", id)
			continue
		}
		if !strings.Contains(tag, `dir="ltr"`) {
			t.Errorf("#%s is a technical value without dir=\"ltr\": %s", id, tag)
		}
	}
	if !strings.Contains(cssRule(t, ".log"), "unicode-bidi: plaintext;") {
		t.Error(".log lacks unicode-bidi: plaintext - a mixed-direction line reads out of order")
	}
}

// WINDOWS-UI section 6.5: under forced colors a mask-drawn glyph keeps a visible system colour.
// Forced colors repaint its background with Canvas, so every rule that draws through a mask
// needs a forced-colors twin that opts out and paints CanvasText or ButtonText.
func TestMaskGlyphsSurviveForcedColors(t *testing.T) {
	style := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(uiStyle(t), "")
	var forced strings.Builder
	const media = "@media (forced-colors: active) {"
	for rest := style; ; {
		i := strings.Index(rest, media)
		if i < 0 {
			break
		}
		block := rest[i+len(media):]
		end := strings.Index(block, "\n}")
		forced.WriteString(block[:end])
		rest = block[end:]
	}
	maskDecl := regexp.MustCompile(`(?:^|[;\s])(?:-webkit-)?mask(?:-image)?\s*:`)
	seen := map[string]bool{}
	for _, m := range regexp.MustCompile(`([^{}]+)\{([^{}]*)\}`).FindAllStringSubmatch(style, -1) {
		if !maskDecl.MatchString(m[2]) {
			continue
		}
		// An [open] variant swaps the mask image on the same element; its twin is the base rule's.
		sel := strings.TrimSpace(strings.ReplaceAll(m[1], "[open]", ""))
		if seen[sel] {
			continue
		}
		seen[sel] = true
		twin := regexp.MustCompile(regexp.QuoteMeta(sel) + `\s*\{([^}]*)\}`).FindStringSubmatch(forced.String())
		if twin == nil {
			t.Errorf("mask glyph %q has no forced-colors rule", sel)
			continue
		}
		if !strings.Contains(twin[1], "forced-color-adjust: none") ||
			(!strings.Contains(twin[1], "CanvasText") && !strings.Contains(twin[1], "ButtonText")) {
			t.Errorf("mask glyph %q under forced colors: %q, want forced-color-adjust: none and a system text colour", sel, twin[1])
		}
	}
	if len(seen) == 0 {
		t.Fatal("no mask-drawn glyph found - the disclosure chevron should be one; the scan is wrong")
	}
}

// WINDOWS-UI section 6.4: a list row's text clears 4.5:1 on the fill it actually sits on in
// every state - resting, hovered, selected, and selected while hovered - in both themes. The
// roles are read from the rules themselves, so a restyle is measured, not assumed.
func TestListRowStatesMeetWCAGAA(t *testing.T) {
	themes := paletteThemes(t)
	// The two lists share one rule, so they rest on one surface by construction.
	rest := roleOf(t, cssRule(t, "#queueList, #recentList"), "background")
	text := roleOf(t, cssRule(t, ".qsel"), "color")
	hover := roleOf(t, cssRule(t, ".qsel:hover"), "background")
	sel := cssRule(t, ".qsel.selected")
	selected := roleOf(t, sel, "color")
	selectedBG := roleOf(t, sel, "background")
	selHoverBG, selHoverFG := hover, selected
	if strings.Contains(uiStyle(t), "\n.qsel.selected:hover {") {
		sh := cssRule(t, ".qsel.selected:hover")
		selHoverBG, selHoverFG = roleOf(t, sh, "background"), roleOf(t, sh, "color")
	}
	pairs := [][3]string{
		{"resting", text, rest},
		{"hovered", text, hover},
		{"selected", selected, selectedBG},
		{"selected and hovered", selHoverFG, selHoverBG},
	}
	for i, theme := range []string{"light", "dark"} {
		for _, p := range pairs {
			fg, okF := themes[i][p[1]]
			bg, okB := themes[i][p[2]]
			if !okF || !okB {
				t.Fatalf("%s: --%s or --%s is not a hex light-dark() pair", theme, p[1], p[2])
			}
			if r := iconart.Contrast(fg, bg); r < 4.5 {
				t.Errorf("%s, %s row: --%s on --%s is %.2f:1, want >= 4.5", theme, p[0], p[1], p[2], r)
			}
		}
	}
}

// WINDOWS-UI section 6.1: accent identifies interaction, so a static section heading is not
// painted like the clickable group headers, and its ink clears 4.5:1 on the window in both themes.
func TestStaticHeadingsDoNotWearTheAccent(t *testing.T) {
	role := roleOf(t, cssRule(t, ".stitle"), "color")
	if strings.HasPrefix(role, "accent") || role == "link" {
		t.Fatalf(".stitle is painted --%s - a static heading would read as a control", role)
	}
	themes := paletteThemes(t)
	for i, theme := range []string{"light", "dark"} {
		if r := iconart.Contrast(themes[i][role], themes[i]["surface-window"]); r < 4.5 {
			t.Errorf("%s: .stitle --%s on --surface-window is %.2f:1, want >= 4.5", theme, role, r)
		}
	}
}

// WINDOWS-UI section 7: an unknown log count is reported as unknown - never folded into zero by
// the page, and never answered with "nothing to clear".
func TestUnknownLogCountIsNotZero(t *testing.T) {
	for _, want := range []string{
		"aboutFacts.logs = d.logs || null;",
		"aboutFacts.logs = env.logs || null;",
		"logs.textContent = t('aboutLogsUnknown');",
		"if (!aboutFacts.logs) { setStatus('sendLogsMsg', 'logsUnknownClear', null, 'fail'); return; }",
	} {
		if !strings.Contains(uiHTML, want) {
			t.Errorf("ui.html lost %q - an unreadable log store would read as empty", want)
		}
	}
	if strings.Contains(uiHTML, "logs || {count: 0") {
		t.Error("ui.html folds a missing log count into zero")
	}
}

// APP-BEHAVIOUR rule 6: a failed run names its cause. Every exit code the CLI publishes maps to a
// localized cause, an unknown code keeps its number and points at the logs, and the failure
// dialog keeps its three actions.
func TestFailuresNameTheirCause(t *testing.T) {
	m := regexp.MustCompile(`const RUN_FAILURE_CAUSES = \{([^}]*)\};`).FindStringSubmatch(uiHTML)
	if m == nil {
		t.Fatal("ui.html has no RUN_FAILURE_CAUSES table")
	}
	causes := map[int]string{}
	for _, e := range regexp.MustCompile(`(\d+): '([A-Za-z]+)'`).FindAllStringSubmatch(m[1], -1) {
		code, _ := strconv.Atoi(e[1])
		causes[code] = e[2]
	}
	en := guiLangObjects(t)["en"]
	for _, code := range []int{pipeline.ExitArgsError, pipeline.ExitIOError, pipeline.ExitParse, pipeline.ExitAPI, pipeline.ExitInterrupted} {
		key, ok := causes[code]
		if !ok {
			t.Errorf("exit code %d has no named cause", code)
			continue
		}
		if !en[key] {
			t.Errorf("exit code %d maps to %q, which the dictionary does not define", code, key)
		}
	}
	for _, want := range []string{
		"t(RUN_FAILURE_CAUSES[end.code] || 'runCauseUnknown', {code: end.code})",
		// WINDOWS-UI 0.4 section 11: the failure dialog's answers carry their glyphs - send is a
		// neutral command, retry the affirmative, close the dismissing answer with the focus.
		// BUTTONS 2.0 section 4 rule 4: Cancel (Close) first, the helping action, then the final affirmative.
		// Close draws nav.close, the glyph of its own name (ICON-SET rule 2).
		"buttons: [{id: 'close', key: 'dlgClose', glyph: 'nav.close', focus: true},\n            {id: 'send', key: 'btnSendLogs', glyph: 'action.email'},\n            {id: 'retry', key: 'btnRetry', kind: 'ok', ans: 'ans-ok', glyph: 'action.retry'}],",
	} {
		if !strings.Contains(uiHTML, want) {
			t.Errorf("ui.html lost %q", want)
		}
	}
	unknown := regexp.MustCompile(`(?m)^ {8}runCauseUnknown: "(.*)",\r?$`).FindAllStringSubmatch(uiI18nJS, -1)
	if len(unknown) != len(i18n.Codes) {
		t.Fatalf("runCauseUnknown declared %d times, want %d", len(unknown), len(i18n.Codes))
	}
	for _, u := range unknown {
		if !strings.Contains(u[1], "{code}") {
			t.Errorf("runCauseUnknown drops the exit code: %q", u[1])
		}
	}
}

// APP-BEHAVIOUR rule 11: what the packaged build hides is hidden whole - the update hint goes
// with the controls it describes.
func TestHiddenControlsTakeTheirHintAlong(t *testing.T) {
	block := divByID(t, "updateControls")
	for _, want := range []string{`id="btnUpdateCheck"`, `id="chkAutoUpdates"`, `data-i18n="hintAutoUpdate"`} {
		if !strings.Contains(block, want) {
			t.Errorf("#updateControls lacks %s - the packaged build would leave it half-hidden", want)
		}
	}
	if !strings.Contains(uiHTML, "document.getElementById('updateControls').style.display = aboutFacts.packaged ? 'none' : '';") {
		t.Error("the packaged build no longer hides #updateControls")
	}
}

// APP-BEHAVIOUR rule 3: cancelled is an outcome of its own; only a failure takes the failure
// style in the queue's log.
func TestCancelledIsNotStyledAsAFailure(t *testing.T) {
	if !strings.Contains(uiHTML, "log(itemStateText(it) + '\\n', it.state === 'failed' ? 'end failed' : 'end');") {
		t.Error("the queue no longer styles its end line by failure alone")
	}
	if strings.Contains(uiHTML, "it.state === 'done' ? 'end' : 'end failed'") {
		t.Error("a cancelled queue item is logged in the failure style")
	}
}

// ICON-SET rule 3 / WCAG 2.5.3: a button with visible text is named by that text. An
// aria-label override replaced the visible word with another sentence - in Russian with the
// word of a different action; the description stays in the title.
func TestTextButtonsAreNamedByTheirText(t *testing.T) {
	tags := regexp.MustCompile(`<[^>]*>`)
	letter := regexp.MustCompile(`\pL`)
	text := 0
	for _, m := range regexp.MustCompile(`(?s)<button([^>]*)>(.*?)</button>`).FindAllStringSubmatch(uiHTML, -1) {
		if !letter.MatchString(tags.ReplaceAllString(m[2], "")) && !strings.Contains(m[1], "data-i18n=") {
			continue
		}
		text++
		if strings.Contains(m[1], "aria-label=") || strings.Contains(m[1], "data-i18n-aria=") {
			t.Errorf("text button carries an accessible-name override: %.120s", strings.TrimSpace(m[0]))
		}
	}
	if text < 15 {
		t.Fatalf("found %d text buttons; the scan is wrong", text)
	}
	// The queue's per-row Remove adds the file to its name, after the visible word.
	if !strings.Contains(uiHTML, "del.setAttribute('aria-label', t('queueRemoveItem') + ': ' + it.name);") {
		t.Error("the queue row's Remove button is not named by its visible word")
	}
}

// APP-BEHAVIOUR rule 7: one formatting pass, and a missing argument renders a blank
// (ui_dialog_test.mjs drives the cases).
func TestFormattingRendersAMissingArgumentBlank(t *testing.T) {
	fn := uiHTML[strings.Index(uiHTML, "function t(key, params) {"):]
	fn = fn[:strings.Index(fn, "\n}")]
	if !strings.Contains(fn, `.replace(/\{(\w+)\}/g, (m, k) => params && params[k] != null ? String(params[k]) : '')`) {
		t.Errorf("t() is not the single regex pass: %s", fn)
	}
	if strings.Contains(fn, ".split(") {
		t.Error("t() still splits per parameter - an absent key leaves {name} on screen")
	}
}

// APP-SETTINGS rule 10 / INPUT-PARITY rule 2: the focus ring is never switched off, and the
// pane gives it room so the pane's own clipping cannot hide it on a full-width field.
func TestFocusRingIsNeverSuppressed(t *testing.T) {
	style := uiStyle(t)
	if m := regexp.MustCompile(`outline:\s*(none|0)\b`).FindString(style); m != "" {
		t.Errorf("the stylesheet suppresses the focus ring: %q", m)
	}
	if !strings.Contains(style, ":focus-visible { outline: 2px solid var(--accent); outline-offset: 2px; }") {
		t.Error("the shared :focus-visible ring is gone")
	}
	pane := cssRule(t, ".pane")
	if !strings.Contains(pane, "padding: 4px;") || !strings.Contains(pane, "margin: -4px;") {
		t.Errorf(".pane clips the ring of its edge controls: %q", pane)
	}
}

// APP-STYLE section 4: warning ("this may not do what you expect") and danger (a failure or a
// refusal) are different roles. Only the caveats below are painted warning; everything else
// that went wrong is a failure.
func TestWarningAndDangerAreDistinct(t *testing.T) {
	if got := roleOf(t, cssRule(t, ".hint.warn"), "color"); got != "warning-ink" {
		t.Errorf(".hint.warn is --%s, want --warning-ink", got)
	}
	if got := roleOf(t, cssRule(t, ".hint.fail"), "color"); got != "danger-ink" {
		t.Errorf(".hint.fail is --%s, want --danger-ink", got)
	}
	caveats := []string{"googleKeyNone", "googleKeySavedUnverified", "registerBlocked", "registerUnknown", "registerPartial", "unregisterStill"}
	script := uiHTML[strings.Index(uiHTML, "<script>"):]
	warned := 0
	for _, re := range []string{`setStatus\('[^']+', '([A-Za-z]+)'[^;\n]*'warn'\)`, `\['([A-Za-z]+)'[^\]\n]*'warn'\]`} {
		for _, m := range regexp.MustCompile(re).FindAllStringSubmatch(script, -1) {
			warned++
			if !slices.Contains(caveats, m[1]) {
				t.Errorf("%s is painted warning; a failure or refusal takes 'fail' (danger)", m[1])
			}
		}
	}
	if warned == 0 || !strings.Contains(script, "'fail')") {
		t.Fatal("found no warning or no failure status; the scan is wrong")
	}
	if !strings.Contains(uiHTML, `<div class="uk-notice uk-notice-error" id="cliWarn"`) {
		t.Error("the missing-converter notice says Convert cannot work; it is a failure, not a caveat")
	}
}

// TestInputParityNonHoverHintsAndQueueReason verifies INPUT-PARITY 0.9 rule 1:
// GUI shortcut hints are visible inline without pointer hover, and blocked queue row reasons
// appear inline (with aria-describedby) rather than relying on hover-only .qstate tooltips.
func TestInputParityNonHoverHintsAndQueueReason(t *testing.T) {
	for _, want := range []string{
		`<kbd class="kbd-hint" dir="ltr">Ctrl+Shift+F</kbd>`,
		`<kbd class="kbd-hint" dir="ltr">Ctrl+Enter</kbd>`,
		`<kbd class="kbd-hint" dir="ltr">Esc</kbd>`,
		`txt.id = 'qnote-' + it.id;`,
		`name.setAttribute('aria-describedby', 'qnote-' + it.id);`,
	} {
		if !strings.Contains(uiHTML, want) {
			t.Errorf("ui.html missing %q (INPUT-PARITY 0.9 rule 1)", want)
		}
	}
	if strings.Contains(uiHTML, `st.title = readinessIssueText`) {
		t.Error("ui.html still attaches hover-only st.title for blocked queue row reason")
	}
}

// TestConvertPageLayoutFixes guards the four Convert-page CSS fixes from D2HTML-0326:
// downward .uk-select caret (LTR + RTL), vertical gap above #readiness, wrapped .log lines,
// and top-row alignment for .preset-row > .uk-row-caption.
func TestConvertPageLayoutFixes(t *testing.T) {
	sel := cssRule(t, ".uk-select")
	for _, want := range []string{
		"linear-gradient(45deg, transparent 49%, currentColor 50%)",
		"linear-gradient(135deg, currentColor 50%, transparent 51%)",
		"background-size: var(--uk-m-sp2) var(--uk-m-sp2), var(--uk-m-sp2) var(--uk-m-sp2);",
		"right calc(var(--uk-m-control-height) / 2) center",
		"right calc(var(--uk-m-control-height) / 2 - var(--uk-m-sp2)) center",
	} {
		if !strings.Contains(sel, want) {
			t.Errorf(".uk-select rule missing %q", want)
		}
	}

	selRTL := cssRule(t, `:root[dir="rtl"] .uk-select`)
	for _, want := range []string{
		"left calc(var(--uk-m-control-height) / 2 - var(--uk-m-sp2)) center",
		"left calc(var(--uk-m-control-height) / 2) center",
	} {
		if !strings.Contains(selRTL, want) {
			t.Errorf(`:root[dir="rtl"] .uk-select rule missing %q`, want)
		}
	}

	readiness := cssRule(t, "#readiness.uk-notice")
	if !strings.Contains(readiness, "margin-top: var(--gap);") {
		t.Errorf("#readiness.uk-notice lacks margin-top: var(--gap); got %q", readiness)
	}

	logRule := cssRule(t, ".log")
	for _, want := range []string{"white-space: pre-wrap;", "overflow-wrap: anywhere;"} {
		if !strings.Contains(logRule, want) {
			t.Errorf(".log rule missing %q", want)
		}
	}
	if strings.Contains(logRule, "white-space: pre;") {
		t.Error(".log still uses non-wrapping white-space: pre;")
	}

	presetCap := cssRule(t, ".preset-row > .uk-row-caption")
	for _, want := range []string{"align-self: start;", "min-height: var(--tgt);", "display: flex;", "align-items: center;"} {
		if !strings.Contains(presetCap, want) {
			t.Errorf(".preset-row > .uk-row-caption missing %q", want)
		}
	}
}

// TestAdvancedPageAlignmentAndPresetSummaryScope guards Advanced-page subgrid column alignment,
// preservation of uk-row-desc on status re-renders, and preset summary scoping to stored fields.
func TestAdvancedPageAlignmentAndPresetSummaryScope(t *testing.T) {
	advStart := strings.Index(uiHTML, `<section class="page" id="page-advanced"`)
	advEnd := strings.Index(uiHTML, `<section class="page" id="page-about"`)
	if advStart < 0 || advEnd <= advStart {
		t.Fatal("Advanced page section not found")
	}
	adv := uiHTML[advStart:advEnd]
	gridOpen := strings.Index(adv, `<div class="field-grid">`)
	if gridOpen < 0 {
		t.Fatal("#page-advanced missing .field-grid wrapper")
	}
	for _, id := range []string{`id="splitSize"`, `id="tocDepth"`, `id="maxCost"`, `id="openWith"`, `id="viewerPath"`} {
		idx := strings.Index(adv, id)
		if idx < gridOpen {
			t.Errorf("#page-advanced control %s is not inside .field-grid", id)
		}
	}

	fg := cssRule(t, ".field-grid")
	if !strings.Contains(fg, "display: grid;") {
		t.Errorf(".field-grid missing display: grid; got %q", fg)
	}
	fgRow := cssRule(t, ".field-grid > .uk-row.field")
	for _, want := range []string{"grid-column: 1 / -1;", "grid-template-columns: subgrid;"} {
		if !strings.Contains(fgRow, want) {
			t.Errorf(".field-grid > .uk-row.field missing %q", want)
		}
	}
	if !strings.Contains(uiHTML, ".field-grid, .field-grid > .uk-row.field, .uk-row.field, #page-convert .uk-row.field { grid-template-columns: minmax(0, 1fr); }") {
		t.Error("@container pane narrow rule does not collapse .field-grid")
	}

	rsStart := strings.Index(uiHTML, "function renderStatus(elId) {")
	rsEnd := strings.Index(uiHTML[rsStart:], "\n}\n")
	if rsStart < 0 || rsEnd < 0 {
		t.Fatal("renderStatus function not found")
	}
	rsBody := uiHTML[rsStart : rsStart+rsEnd]
	if !strings.Contains(rsBody, "uk-row-desc") {
		t.Error("renderStatus does not preserve uk-row-desc layout role")
	}

	psStart := strings.Index(uiHTML, "function presetSummaryText() {")
	psEnd := strings.Index(uiHTML[psStart:], "function renderPresetSummary()")
	if psStart < 0 || psEnd < 0 {
		t.Fatal("presetSummaryText function not found")
	}
	psBody := uiHTML[psStart : psStart+psEnd]
	for _, want := range []string{"presetSumSplit", "presetSumTocDepth"} {
		if !strings.Contains(psBody, want) {
			t.Errorf("presetSummaryText missing %q", want)
		}
	}
	for _, bad := range []string{"outputFolder", "presetSumOutputDir", "presetSumOutputNext"} {
		if strings.Contains(psBody, bad) {
			t.Errorf("presetSummaryText must not reference %q", bad)
		}
	}
	for _, dead := range []string{"presetSumOutputDir", "presetSumOutputNext"} {
		if strings.Contains(uiI18nJS, dead) {
			t.Errorf("i18n.js still contains dead key %q", dead)
		}
	}
}

// TestLargeTouchLayoutAndClippingFixes guards disabled checkbox hit-target paint suppression,
// Interface-page subgrid alignment, and content-sized dropdowns (non-Convert and #presetSelect).
func TestLargeTouchLayoutAndClippingFixes(t *testing.T) {
	dis := cssRule(t, ".opt-box:disabled")
	// No outline: none here - the focus ring is never switched off (TestFocusRingIsNeverSuppressed);
	// a disabled box takes no focus, so it has no ring to suppress.
	for _, want := range []string{"background: none;", "border: 0;", "cursor: not-allowed;"} {
		if !strings.Contains(dis, want) {
			t.Errorf(".opt-box:disabled missing %q; got %q", want, dis)
		}
	}

	ifStart := strings.Index(uiHTML, `<section class="page" id="page-interface"`)
	ifEnd := strings.Index(uiHTML, `<section class="page" id="page-advanced"`)
	if ifStart < 0 || ifEnd <= ifStart {
		t.Fatal("Interface page section not found")
	}
	iface := uiHTML[ifStart:ifEnd]
	gridOpen := strings.Index(iface, `<div class="field-grid">`)
	gridClose := strings.LastIndex(iface, `</div>`)
	if gridOpen < 0 || gridClose <= gridOpen {
		t.Fatal("#page-interface missing .field-grid wrapper")
	}
	for _, id := range []string{`id="themeSwitch"`, `id="langSwitch"`, `id="uiSize"`, `id="textSize"`, `id="inputProfile"`} {
		idx := strings.Index(iface, id)
		if idx < gridOpen || idx > gridClose {
			t.Errorf("#page-interface control %s is not inside .field-grid", id)
		}
	}

	nonConvertSel := cssRule(t, ".page:not(#page-convert) .uk-row-editor > .uk-select")
	for _, want := range []string{"flex: 0 1 auto;", "min-width: min(var(--uk-m-editor-max-width), 100%);", "max-width: 100%;"} {
		if !strings.Contains(nonConvertSel, want) {
			t.Errorf(".page:not(#page-convert) .uk-row-editor > .uk-select missing %q; got %q", want, nonConvertSel)
		}
	}
	if strings.Contains(nonConvertSel, "flex: 0 1 var(--uk-m-editor-max-width)") {
		t.Errorf(".page:not(#page-convert) .uk-row-editor > .uk-select still caps flex-basis at --uk-m-editor-max-width: %q", nonConvertSel)
	}

	presetSel := cssRule(t, ".uk-row-editor.preset-editor > .uk-select")
	for _, want := range []string{"flex: 1 1 auto;", "min-width: min(max(var(--uk-m-editor-max-width), 24em), 100%);", "max-width: 100%;"} {
		if !strings.Contains(presetSel, want) {
			t.Errorf(".uk-row-editor.preset-editor > .uk-select missing %q; got %q", want, presetSel)
		}
	}
	if strings.Contains(uiHTML, ".preset-editor select {") {
		t.Error("dead low-specificity .preset-editor select rule survived")
	}
}

// TestInterfaceLabelsHeaderWrapAndRTLPolish guards the five GUI polish fixes:
// Interface trailing colons across all 13 locales, high-contrast .uk-row-caption ink, collapsed
// header .head-meta wrap without an orphan Help row, reserveStacks() minWidth reset, .cmdline
// token-boundary wrapping, centered .drop.has-file with plaintext bidi filename, and RTL
// .uk-path-row direction so Browse buttons keep their icon and dots on the reading ends.
func TestInterfaceLabelsHeaderWrapAndRTLPolish(t *testing.T) {
	// 1. All 13 locales end titleTheme and titleUiLang with a colon (ASCII ':' or fullwidth '：').
	for _, key := range []string{"titleTheme", "titleUiLang"} {
		re := regexp.MustCompile(`(?m)^ {8}` + key + `: "(.*)",\r?$`)
		matches := re.FindAllStringSubmatch(uiI18nJS, -1)
		if len(matches) != len(i18n.Codes) {
			t.Fatalf("%s declared %d times, want %d", key, len(matches), len(i18n.Codes))
		}
		for _, m := range matches {
			if !strings.HasSuffix(m[1], ":") && !strings.HasSuffix(m[1], "：") {
				t.Errorf("%s value %q lacks a trailing colon", key, m[1])
			}
		}
	}

	// 2. Setting captions use primary ink (matching Sza.UiKit) and clear 4.5:1 in both themes.
	capRule := cssRule(t, ".uk-row-caption")
	for _, want := range []string{"font-size: var(--fs);", "color: var(--text-primary);"} {
		if !strings.Contains(capRule, want) {
			t.Errorf(".uk-row-caption missing %q; got %q", want, capRule)
		}
	}
	capRole := roleOf(t, capRule, "color")
	themes := paletteThemes(t)
	for i, theme := range []string{"light", "dark"} {
		if r := iconart.Contrast(themes[i][capRole], themes[i]["surface-window"]); r < 4.5 {
			t.Errorf("%s: .uk-row-caption --%s on --surface-window is %.2f:1, want >= 4.5", theme, capRole, r)
		}
	}

	// 3. Collapsed header keeps Pages, title, and Help on row 1 by moving .head-meta to row 2.
	if !strings.Contains(uiHTML, `<span class="head-meta">`) {
		t.Error(".head is missing .head-meta wrapper around version and byline")
	}
	if !strings.Contains(cssRule(t, ".head-meta"), "display: inline-flex;") {
		t.Error(".head-meta lacks inline-flex layout for wide header")
	}
	if !strings.Contains(uiHTML, ".head .head-meta { order: 1; flex: 1 0 100%; }") {
		t.Error("@container win collapsed rule does not move .head-meta onto its own compact row")
	}

	// 4. reserveStacks() resets stack.style.minWidth before measuring so Convert can shrink back.
	rsStart := strings.Index(uiHTML, "function reserveStacks() {")
	rsEnd := strings.Index(uiHTML[rsStart:], "\n}\n")
	if rsStart < 0 || rsEnd < 0 {
		t.Fatal("reserveStacks() not found in ui.html")
	}
	rsBody := uiHTML[rsStart : rsStart+rsEnd]
	clearIdx := strings.Index(rsBody, "stack.style.minWidth = '';")
	measIdx := strings.Index(rsBody, "k.getBoundingClientRect().width")
	if clearIdx < 0 || measIdx < 0 || clearIdx >= measIdx {
		t.Error("reserveStacks() must clear stack.style.minWidth before measuring child widths")
	}

	// 5. Command-line preview wraps at token boundaries before breaking long tokens.
	cmdRule := cssRule(t, ".cmdline")
	if !strings.Contains(cmdRule, "overflow-wrap: anywhere;") {
		t.Errorf(".cmdline missing overflow-wrap: anywhere; got %q", cmdRule)
	}
	if strings.Contains(cmdRule, "word-break: break-all;") {
		t.Errorf(".cmdline still uses word-break: break-all; got %q", cmdRule)
	}

	// 6. RTL drop box stays centered with plaintext filename bidi, and path rows mirror in RTL.
	dropHasFile := cssRule(t, ".drop.has-file")
	if strings.Contains(dropHasFile, "text-align: start;") {
		t.Errorf(".drop.has-file still overrides centering with text-align: start: %q", dropHasFile)
	}
	dropFname := cssRule(t, ".drop .fname")
	for _, want := range []string{"overflow-wrap: anywhere;", "unicode-bidi: plaintext;"} {
		if !strings.Contains(dropFname, want) {
			t.Errorf(".drop .fname missing %q; got %q", want, dropFname)
		}
	}
	rtlPathRow := cssRule(t, `:root[dir="rtl"] .uk-path-row`)
	if !strings.Contains(rtlPathRow, "direction: rtl;") {
		t.Errorf(`:root[dir="rtl"] .uk-path-row missing direction: rtl; got %q`, rtlPathRow)
	}
}

// TestTranslationControlsPolish guards translation-control clarity and layout: Google key section
// placed directly under the translation engine toggle, normal placeholder/revealed letter-spacing
// on .uk-password, non-wrapping "Saved in:" label, non-"quietly/silently" confirmNoKey copy across
// 13 locales, and concise phGoogleKey placeholder wording.
func TestTranslationControlsPolish(t *testing.T) {
	// 1. #googleKeySection sits immediately after #engine and before #langsRow.
	engIdx := strings.Index(uiHTML, `id="engine"`)
	keyIdx := strings.Index(uiHTML, `id="googleKeySection"`)
	langsIdx := strings.Index(uiHTML, `id="langsRow"`)
	if engIdx < 0 || keyIdx <= engIdx || langsIdx <= keyIdx {
		t.Errorf("Convert page order must be #engine < #googleKeySection < #langsRow (got %d, %d, %d)", engIdx, keyIdx, langsIdx)
	}

	// 2. .uk-password::placeholder and revealed .uk-password[type="text"] reset letter-spacing.
	pwPh := cssRule(t, ".uk-password::placeholder")
	if !strings.Contains(pwPh, "letter-spacing: normal;") {
		t.Errorf(".uk-password::placeholder missing letter-spacing: normal; got %q", pwPh)
	}
	pwText := cssRule(t, `.uk-password[type="text"]`)
	if !strings.Contains(pwText, "letter-spacing: normal;") {
		t.Errorf(`.uk-password[type="text"] missing letter-spacing: normal; got %q`, pwText)
	}

	// 3. .prev-dir > span keeps the "Saved in:" label on one line.
	prevLabel := cssRule(t, ".prev-dir > span")
	for _, want := range []string{"flex: 0 0 auto;", "white-space: nowrap;"} {
		if !strings.Contains(prevLabel, want) {
			t.Errorf(".prev-dir > span missing %q; got %q", want, prevLabel)
		}
	}

	// 4. confirmNoKey in all 13 locales drops "quietly/silently" wording.
	confirmRe := regexp.MustCompile(`(?m)^ {8}confirmNoKey: "(.*)",\r?$`)
	confirms := confirmRe.FindAllStringSubmatch(uiI18nJS, -1)
	if len(confirms) != len(i18n.Codes) {
		t.Fatalf("confirmNoKey declared %d times, want %d", len(confirms), len(i18n.Codes))
	}
	forbiddenSilent := []string{
		"quietly", "silently", "тихо", "stillschweigend", "in silenzio", "en silencio",
		"discrètement", "em silêncio", "चुपचाप", "নীরবে", "静默", "بصمت", "خاموشی",
	}
	for _, m := range confirms {
		low := strings.ToLower(m[1])
		for _, bad := range forbiddenSilent {
			if strings.Contains(low, bad) {
				t.Errorf("confirmNoKey %q still contains %q", m[1], bad)
			}
		}
	}

	// 5. phGoogleKey in all 13 locales is concise (omits verbose "Cloud Translation").
	phRe := regexp.MustCompile(`(?m)^ {8}phGoogleKey: "(.*)",\r?$`)
	phs := phRe.FindAllStringSubmatch(uiI18nJS, -1)
	if len(phs) != len(i18n.Codes) {
		t.Fatalf("phGoogleKey declared %d times, want %d", len(phs), len(i18n.Codes))
	}
	for _, m := range phs {
		if strings.Contains(m[1], "Cloud Translation") {
			t.Errorf("phGoogleKey %q still contains verbose Cloud Translation wording", m[1])
		}
	}
}
