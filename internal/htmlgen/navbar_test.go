package htmlgen

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"doc-html-translate/internal/epub"
	"doc-html-translate/internal/i18n"

	gohtml "golang.org/x/net/html"
)

func TestRelativePath(t *testing.T) {
	tests := []struct {
		from, target, want string
	}{
		{"OEBPS", "OEBPS/ch01.xhtml", "ch01.xhtml"},
		{"OEBPS", "OEBPS/ch02.xhtml", "ch02.xhtml"},
		{"OEBPS", "index.html", "../index.html"},
		{"OEBPS/sub", "OEBPS/ch01.xhtml", "../ch01.xhtml"},
		{".", "index.html", "index.html"},
		{"", "index.html", "index.html"},
	}

	for _, tt := range tests {
		got := relativePath(tt.from, tt.target)
		if got != tt.want {
			t.Errorf("relativePath(%q, %q) = %q, want %q", tt.from, tt.target, got, tt.want)
		}
	}
}

func TestBuildNavBarHTML(t *testing.T) {
	nav := NavInfo{
		PrevHref:  "ch01.xhtml",
		NextHref:  "ch03.xhtml",
		IndexHref: "../index.html",
		Title:     "Test Book",
		Current:   2,
		Total:     5,
	}

	html := buildNavBarHTML(nav)

	// Must contain prev/next links and TOC link
	if !strings.Contains(html, "ch01.xhtml") {
		t.Error("expected prev link to ch01.xhtml")
	}
	if !strings.Contains(html, "ch03.xhtml") {
		t.Error("expected next link to ch03.xhtml")
	}
	if !strings.Contains(html, "../index.html") {
		t.Error("expected TOC link to ../index.html")
	}
	if !strings.Contains(html, "2 / 5") {
		t.Error("expected page counter 2 / 5")
	}
	if !strings.Contains(html, "dht-zoom-sync") {
		t.Error("expected zoom sync script marker")
	}
}

func TestBuildNavBarHTML_FirstPage(t *testing.T) {
	nav := NavInfo{
		PrevHref:  "",
		NextHref:  "ch02.xhtml",
		IndexHref: "../index.html",
		Current:   1,
		Total:     3,
	}

	html := buildNavBarHTML(nav)

	// Prev should be disabled
	if !strings.Contains(html, `class="disabled"`) {
		t.Error("expected disabled class for first page prev link")
	}
	if !strings.Contains(html, "ch02.xhtml") {
		t.Error("expected next link")
	}
}

// The navbar's aspect guard writes an inline width on every image it watches, and an inline width
// beats the overlay's own .ocr-fig>img{width:100%}. When that happened the picture fell back to
// its natural width while the plate container kept the column's, so every plate sat off the text
// by the ratio between them - measured on a 640 px scene in a 1216 px column, a plate moved from
// x=48 to x=91 and grew from 405 px wide to 770. The guard must therefore leave overlaid images
// alone, at both entry points: the per-image call and the MutationObserver it installs.
func TestImageAspectGuardSkipsOCROverlay(t *testing.T) {
	if !strings.Contains(navBarScript, `img.closest(".ocr-fig")`) {
		t.Error("the aspect guard has no .ocr-fig exemption - overlay plates will drift off their text")
	}
	guardCalls := strings.Count(navBarScript, "hasOCROverlay(img)")
	if guardCalls < 3 {
		t.Errorf("hasOCROverlay is consulted %d time(s); expected the definition plus both entry points "+
			"(preserveImageProportion and installImageAspectGuards)", guardCalls)
	}
}

func TestInjectNavBars(t *testing.T) {
	tmpDir := t.TempDir()

	// Create OEBPS directory
	oebpsDir := filepath.Join(tmpDir, "OEBPS")
	if err := os.MkdirAll(oebpsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Create 3 simple HTML files
	pages := []string{"ch01.xhtml", "ch02.xhtml", "ch03.xhtml"}
	for _, p := range pages {
		content := `<!DOCTYPE html>
<html><head><title>Test</title></head>
<body><p>Hello World</p></body></html>`
		if err := os.WriteFile(filepath.Join(oebpsDir, p), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	book := &epub.Book{
		Title:    "Test Book",
		BasePath: "OEBPS",
		Manifest: []epub.ManifestItem{
			{ID: "ch01", Href: "ch01.xhtml", MediaType: "application/xhtml+xml"},
			{ID: "ch02", Href: "ch02.xhtml", MediaType: "application/xhtml+xml"},
			{ID: "ch03", Href: "ch03.xhtml", MediaType: "application/xhtml+xml"},
		},
		Spine: []epub.SpineItem{
			{IDRef: "ch01"},
			{IDRef: "ch02"},
			{IDRef: "ch03"},
		},
	}

	if err := InjectNavBars(book, tmpDir, "Test Book.epub"); err != nil {
		t.Fatal(err)
	}

	// The source file name must appear on the left of the bar.
	if dataF, _ := os.ReadFile(filepath.Join(oebpsDir, "ch01.xhtml")); !strings.Contains(string(dataF), "Test Book.epub") {
		t.Error("ch01: expected source file name in navbar")
	}

	// Check first page: no prev, has next
	data1, _ := os.ReadFile(filepath.Join(oebpsDir, "ch01.xhtml"))
	s1 := string(data1)
	if !strings.Contains(s1, "dht-navbar") {
		t.Error("ch01: expected navbar class")
	}
	if !strings.Contains(s1, "dht-nav") {
		t.Error("ch01: expected navbar CSS")
	}
	if !strings.Contains(s1, "dht-zoom-sync") {
		t.Error("ch01: expected zoom sync script")
	}
	// Reading themes [12] + reading-position controller [14].
	if !strings.Contains(s1, "dht-theme-sel") {
		t.Error("ch01: expected theme dropdown")
	}
	if !strings.Contains(s1, "dht-font-inc") {
		t.Error("ch01: expected text-size controls")
	}
	if !strings.Contains(s1, "dht-progress") {
		t.Error("ch01: expected reading-progress bar")
	}
	if !strings.Contains(s1, "dht-reader") {
		t.Error("ch01: expected reader controller script")
	}
	if !strings.Contains(s1, "dht-next") {
		t.Error("ch01: expected next link to carry dht-next class for auto-nav")
	}
	if !strings.Contains(s1, "ch02.xhtml") {
		t.Error("ch01: expected next link to ch02")
	}
	// Prev should be disabled on first page
	if !strings.Contains(s1, `class="disabled"`) {
		t.Error("ch01: expected disabled prev link")
	}

	// Check middle page: has prev and next
	data2, _ := os.ReadFile(filepath.Join(oebpsDir, "ch02.xhtml"))
	s2 := string(data2)
	if !strings.Contains(s2, "ch01.xhtml") {
		t.Error("ch02: expected prev link to ch01")
	}
	if !strings.Contains(s2, "ch03.xhtml") {
		t.Error("ch02: expected next link to ch03")
	}
	if !strings.Contains(s2, "../index.html") {
		t.Error("ch02: expected TOC link to ../index.html")
	}

	// Check last page: has prev, no next
	data3, _ := os.ReadFile(filepath.Join(oebpsDir, "ch03.xhtml"))
	s3 := string(data3)
	if !strings.Contains(s3, "ch02.xhtml") {
		t.Error("ch03: expected prev link to ch02")
	}
	// Count disabled links - last page should have disabled "next"
	// The string "disabled" should appear for the next link
	if strings.Count(s3, `class="disabled"`) < 1 {
		t.Error("ch03: expected at least one disabled link (next)")
	}
}

// TestReaderChromeAccessibilityFloor pins the injected chrome to the floor the 2026-09-29
// accessibility pass (ticket 57) established, as ticket 119 (slice R1) re-based it on UI-SIZING 1.1
// and BUTTONS 2.0: the 28 / 44 floors of ticket 57 are superseded for the covered buttons by the
// ordinary 32 (fine pointer) and 48 (coarse pointer) targets, so the pins below are the tokens, not
// the old literals. docs/PARITY.md "Reader chrome accessibility floor" holds the extension edition
// to the same list. A control under its token, a chrome without a theme-accent focus ring, or white
// ink on an accent button regresses here first.
func TestReaderChromeAccessibilityFloor(t *testing.T) {
	css := navBarCSS + readerCSS + searchCSS
	for _, want := range []string{
		"flex-wrap: wrap",            // the bar reflows at 200% zoom instead of clipping
		".dht-navbar :focus-visible", // the chrome carries a theme-accent focus ring
		"outline: 2px solid var(--dht-accent)",
		"--dht-tgt: calc(32px * var(--dht-s))", // UI-SIZING 2 rule 4: the ordinary pointer target
		"--dht-tgt: calc(48px * var(--dht-s))", // ... and the touch target
		"@media (pointer: coarse)",             // the profile is the primary pointer, chosen once
		"min-width: var(--dht-tgt); min-height: var(--dht-tgt)",
		"--dht-s: clamp(0.875, var(--dht-ui), 2)", // an unknown scale cannot give a zero-size target
		"--dht-radius: calc(4px * var(--dht-s))",  // BUTTONS 3: rectangular, radius 4
		"--dht-gap: calc(8px * var(--dht-s))",
		`.dht-navbar[dir="rtl"] .nav-turn .dht-glyph { transform: scaleX(-1); }`,
		"inset-inline-end: 8px", // RTL mirrors through logical properties
		"color: var(--dht-bg)",  // accent buttons take theme ink, never white
		"align-items: stretch",  // one visual line, one height (BUTTONS 3 rule 4)
		"@media (forced-colors: active)",
		`.dht-btn[aria-pressed="true"], .dht-btn[aria-expanded="true"]:not(#dht-bar-collapse) { forced-color-adjust: none; background: Highlight; color: HighlightText; border-color: Highlight; }`,
		`.dht-toolbar a.dht-continue { forced-color-adjust: none; background: Highlight; color: HighlightText; border-color: Highlight; }`,
		`.dht-progress { forced-color-adjust: none; background: Highlight; }`,
		`.dht-navbar a.nav-version::after { forced-color-adjust: none; background-color: LinkText; }`,
		"box-shadow: inset 0 calc(-3px * var(--dht-s)) 0 currentColor", // a selected state that is not colour alone
	} {
		if !strings.Contains(css, want) {
			t.Errorf("injected reader chrome lost %q - the accessibility floor regressed", want)
		}
	}
	// BUTTONS 4 rule 2: spare space stays empty - no group is pinned to the far end of the bar, and
	// the old 28 / 44 literals and the pill-adjacent radius 6 are gone from the covered buttons.
	for _, banned := range []string{"margin-inline-start: auto", "margin-inline-start:auto", "min-height:28px", "min-height:44px", "border-radius:6px"} {
		if strings.Contains(css, banned) {
			t.Errorf("injected reader chrome still carries %q", banned)
		}
	}
}

// TestReaderChromeButtonMarkup pins what the markup owes BUTTONS 2.0 section 2: every command button
// is a real <button> with a stable id, glyph-only ones carry the square class and a name, the
// disclosure buttons expose aria-expanded, the disabled paging ends say so, the glyph comes before the
// caption on both paging links, the Search button draws action.search and names its chord, and the
// controls travel in groups rather than one long row.
func TestReaderChromeButtonMarkup(t *testing.T) {
	defer i18n.SetLanguage(i18n.Language())
	i18n.SetLanguage("en")
	bar := buildNavBarHTML(NavInfo{IndexHref: "index.html", NextHref: "ch02.xhtml", Current: 1, Total: 3})
	if strings.Count(bar, `aria-disabled="true"`) != 1 || !strings.Contains(bar, `<a class="disabled" aria-disabled="true">`+glyphSVG("media.previous")) {
		t.Errorf("the disabled previous link is not announced as disabled with its glyph first: %s", anchorByClass(t, bar, "disabled"))
	}
	if !strings.Contains(bar, `class="dht-nav-link dht-next" href="ch02.xhtml">`+glyphSVG("media.next")+" Next page</a>") {
		t.Error("the next link does not lead with its glyph (BUTTONS 2.0 section 2 rule 4)")
	}
	if n := strings.Count(bar, `<div class="dht-group">`); n != 4 {
		t.Errorf("the controls travel in %d groups, want 4 (text size, toggles, selects, search)", n)
	}
	search := regexp.MustCompile(`(?s)<button id="dht-search-button"[^>]*>.*?</button>`).FindString(bar)
	for _, want := range []string{`aria-expanded="false"`, `title="Search (Ctrl+F)"`, `d="` + Glyphs["action.search"] + `"`, "Search</button>"} {
		if !strings.Contains(search, want) {
			t.Errorf("the Search button lacks %q: %s", want, search)
		}
	}
	for _, id := range []string{"dht-font-dec", "dht-font-inc", "dht-size-reset", "dht-night-toggle"} {
		btn := regexp.MustCompile(`(?s)<button id="` + id + `"[^>]*>`).FindString(bar)
		if !strings.Contains(btn, `class="dht-btn dht-ico"`) || !strings.Contains(btn, "aria-label=") || !strings.Contains(btn, "title=") {
			t.Errorf("%s is not a named glyph-only button: %s", id, btn)
		}
	}
	ocrBtn := regexp.MustCompile(`(?s)<button id="dht-ocr-toggle"[^>]*>.*?</button>`).FindString(bar)
	for _, want := range []string{`class="dht-btn"`, `title="Hide text"`, `aria-label="Hide text"`, `data-reserve="Show text"`, `>Hide text</span>`} {
		if !strings.Contains(ocrBtn, want) {
			t.Errorf("dht-ocr-toggle lacks %q: %s", want, ocrBtn)
		}
	}
	if strings.Contains(ocrBtn, "dht-ico") || strings.Contains(ocrBtn, "aria-pressed") {
		t.Errorf("dht-ocr-toggle must not use dht-ico or aria-pressed: %s", ocrBtn)
	}
	if !strings.Contains(chromeUICSS, `.dht-cap[data-reserve]::after`) {
		t.Error("chromeUICSS missing .dht-cap width-reserve rule")
	}
	// The version link is an external destination; its marker is a CSS mask of nav.open-external.
	if !strings.Contains(chromeUICSS, `a.nav-version::after`) || !strings.Contains(chromeUICSS, "mask:") {
		t.Error("the version link lost its external-navigation marker")
	}
	if !strings.Contains(searchControlsHTML(), `id="dht-search-close"`) {
		t.Error("the search panel lost its Close button")
	}
}

// TestReaderComfortControls pins the reading-comfort additions of ticket 59 to the chrome of
// both output modes: the chapter navbar and the single-page header carry the same controls,
// the progress bar is readable as a number as well as a bar, and the keyboard handler owns
// page turning with the focus guard the ticket's boundary demands.
func TestReaderComfortControls(t *testing.T) {
	navHTML := buildNavBarHTML(NavInfo{PrevHref: "ch01.xhtml", NextHref: "ch03.xhtml", IndexHref: "../index.html", Current: 2, Total: 5})
	singleHTML := buildSinglePageHeader("book.epub", "Test", 3, true)
	for name, html := range map[string]string{"navbar": navHTML, "single page": singleHTML} {
		for _, want := range []string{
			`id="dht-size-reset"`,                     // text-size reset
			`id="dht-night-toggle"`,                   // day/night quick toggle
			`aria-pressed="false" title="Night mode"`, // pressed state carried in markup
			`id="dht-leading-sel"`,                    // line spacing select
			`id="dht-width-sel"`,                      // column width select
			`value="36em"`, `value="46em"`, `value="64em"`, `value="none"`,
			`id="dht-fitw-toggle"`,  // fit width, hidden until image pages
			`role="progressbar"`,    // progress readable as a number
			`id="dht-progress-tip"`, // the hover/focus readout
		} {
			if !strings.Contains(html, want) {
				t.Errorf("%s header lost %q", name, want)
			}
		}
	}

	for _, want := range []string{
		// Keyboard page turning: the arrows and the space bar at the edges, next to the
		// PageUp/PageDown behavior, with the focused-control guard.
		`e.key === "ArrowDown"`, `e.key === "ArrowRight"`,
		`e.key === "ArrowUp"`, `e.key === "ArrowLeft"`,
		`e.key === " "`, `e.shiftKey`,
		`t !== document.body`, // never fight a focused control or an in-book link
		// INPUT-PARITY: a Shift-modified arrow or PageUp/PageDown extends the selection and is
		// the browser's; only Shift+Space turns a page back.
		`if (e.shiftKey && e.key !== " ") return;`,
		// Fit width: per-session, applied as a class + width.
		`"dht_fitw"`, `classList.toggle("dht-fitw"`, `--dht-fitw`,
	} {
		if !strings.Contains(navBarScript, want) {
			t.Errorf("zoom/edge-nav script lost %q", want)
		}
	}
	for _, want := range []string{
		`"dht_leading"`, `"dht_width"`, // appearance scope: localStorage, like the theme
		`dht-night-toggle`, `lastFamilyTheme`, // the toggle remembers each family's last theme
		`applySize(DEFSZ, true)`, // the reset returns the shipped size, persisted
		`aria-valuenow`,          // the number form of the bar
		`var OCR_ON_D = `, `OCR_OFF_D = `,
		`var OCR_HIDE = `, `OCR_SHOW = `,
		`var ocrOn = getOCR();`,
		`ocrBtn.setAttribute("title", label)`,
		`ocrBtn.setAttribute("aria-label", label)`,
		`ocrCap.setAttribute("data-reserve", on ? OCR_SHOW : OCR_HIDE)`,
		Glyphs["view.text-layer--off"],
		`ocrPath.setAttribute("d", on ? OCR_ON_D : OCR_OFF_D)`,
	} {
		if !strings.Contains(readerScript("k", "c01.xhtml", 1, 3), want) {
			t.Errorf("reader script lost %q", want)
		}
	}

	// The comfort CSS gates on the reader's own choices - nothing applied before one is made.
	for _, want := range []string{
		"html[data-dht-leading] body",
		"html[data-dht-width] body { max-width:none; }",
		"html[data-dht-width] main.dht-single,",
		"html[data-dht-width] section.dht-page { max-width:var(--dht-width); margin-inline:auto; }",
		"html[data-dht-width] body > :where(:not(.dht-navbar, .dht-bar-expand, .dht-contents, .dht-toolbar, .pdf-page-scan, main.dht-single, section.dht-page, script, style)) { max-width:var(--dht-width-col, var(--dht-width)); margin-inline:auto; }",
		".dht-progress::before { content:\"\"; position:absolute; inset-inline:0; top:-4px; bottom:-6px; }",
		"top:calc(100% + 6px); inset-inline-start:8px;",
		"pointer-events:none;",
		"html.dht-fitw .pdf-page-scan", "#dht-progress:hover .dht-progress-tip",
	} {
		if !strings.Contains(readerCSS, want) {
			t.Errorf("reader CSS lost %q", want)
		}
	}
	// Regression guard (D2HTML-0327): body must never be capped to --dht-width (collapses sticky
	// .dht-navbar flush-left), and the progress tooltip must not sit above the bottom edge over
	// #dht-search-button.
	for _, banned := range []string{
		"html[data-dht-width] body, html[data-dht-width] main.dht-single",
		".dht-progress-tip { display:none; position:absolute; bottom:8px;",
	} {
		if strings.Contains(readerCSS, banned) {
			t.Errorf("reader CSS still contains regressed rule %q", banned)
		}
	}
	script := readerScript("k", "c01.xhtml", 1, 3)
	for _, want := range []string{
		`setProperty("--dht-reader-scale", String(n / 100))`,
		`setProperty("--dht-width-col"`,
		`removeProperty("--dht-width-col")`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("reader script missing %q", want)
		}
	}
}

// The groups and the version link are wrappers inside the bar, not new chrome roots: the translation step
// leaves a subtree out by the root's class (IsReaderChrome, chromeRootClasses), so a wrapper that sat outside
// the bar would send the chrome's words to the paid engine. Every group of both bars must be inside a root.
func TestChromeGroupsStayInsideTheTranslationExclusion(t *testing.T) {
	bars := map[string]string{
		"chapter bar":        buildNavBarHTML(NavInfo{PrevHref: "a.xhtml", NextHref: "b.xhtml", IndexHref: "index.html", Current: 2, Total: 3}),
		"single-page header": buildSinglePageHeader("book.epub", "Book", 3, true),
	}
	for name, markup := range bars {
		doc, err := gohtml.Parse(strings.NewReader(markup))
		if err != nil {
			t.Fatal(err)
		}
		groups := 0
		var walk func(n *gohtml.Node, inside bool)
		walk = func(n *gohtml.Node, inside bool) {
			if IsReaderChrome(n) {
				inside = true
			}
			if n.Type == gohtml.ElementNode && (nodeHasClass(n, "dht-group") || nodeHasClass(n, "nav-turn") || nodeHasClass(n, "nav-actions")) {
				groups++
				if !inside {
					t.Errorf("%s: a %q wrapper sits outside every chrome root", name, nodeAttr(n, "class"))
				}
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c, inside)
			}
		}
		walk(doc, false)
		if groups == 0 {
			t.Errorf("%s: no group wrapper found - the scan is stale", name)
		}
	}
}

func TestScriptFreeControlsHiddenAndLinksPreserved(t *testing.T) {
	if !strings.Contains(chromeUICSS, `.dht-js-only { display: none !important; }`) {
		t.Error("chromeUICSS missing .dht-js-only hiding rule")
	}
	if !strings.Contains(singleContentsCSS, `.dht-contents { display: none; }`) ||
		!strings.Contains(singleContentsCSS, `html.dht-js .dht-contents:not([hidden]) { display: block; }`) {
		t.Error("singleContentsCSS must hide .dht-contents unless html.dht-js is active")
	}

	navHTML := buildNavBarHTML(NavInfo{PrevHref: "ch01.xhtml", NextHref: "ch03.xhtml", IndexHref: "../index.html", Current: 2, Total: 5})
	singleHTML := buildSinglePageHeader("book.epub", "Book", 3, true)

	checkFragment := func(name, markup string, jsIDs, keepIDs []string) {
		doc, err := gohtml.Parse(strings.NewReader("<!DOCTYPE html><html><body>" + markup + "</body></html>"))
		if err != nil {
			t.Fatalf("%s parse: %v", name, err)
		}
		foundJS := map[string]bool{}
		foundKeep := map[string]bool{}
		var walk func(*gohtml.Node, bool)
		walk = func(n *gohtml.Node, inTemplate bool) {
			if n.Type == gohtml.ElementNode && n.Data == "template" && n.Parent != nil && nodeHasClass(n.Parent, "dht-js-only") {
				inTemplate = true
			}
			if n.Type == gohtml.ElementNode {
				id := nodeAttr(n, "id")
				for _, want := range jsIDs {
					if id == want {
						foundJS[want] = true
						if !inTemplate {
							t.Errorf("%s: script-only control %q sits outside .dht-js-only>template", name, want)
						}
					}
				}
				for _, keep := range keepIDs {
					if strings.Contains(" "+nodeAttr(n, "class")+" ", " "+keep+" ") {
						foundKeep[keep] = true
						if inTemplate {
							t.Errorf("%s: static link %q must not sit inside .dht-js-only>template", name, keep)
						}
					}
				}
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c, inTemplate)
			}
		}
		walk(doc, false)
		for _, want := range jsIDs {
			if !foundJS[want] {
				t.Errorf("%s: missing script-only control %q", name, want)
			}
		}
		for _, keep := range keepIDs {
			if !foundKeep[keep] {
				t.Errorf("%s: missing static link %q", name, keep)
			}
		}
		// Verify round-trip through gohtml.Render (used by OCR overlay and translation) preserves <template>.
		var buf bytes.Buffer
		if err := gohtml.Render(&buf, doc); err != nil {
			t.Fatalf("%s render: %v", name, err)
		}
		out := buf.String()
		if !strings.Contains(out, `<div class="dht-js-only" hidden=""><template>`) &&
			!strings.Contains(out, `<div class="dht-js-only" hidden><template>`) {
			t.Errorf("%s: gohtml round-trip lost .dht-js-only>template", name)
		}
	}

	checkFragment("navbar", navHTML,
		[]string{"dht-font-dec", "dht-theme-sel", "dht-search-button", "dht-progress"},
		[]string{"dht-prev", "dht-next", "dht-nav-link"})
	checkFragment("singlepage", singleHTML,
		[]string{"dht-contents-button", "dht-page-sel", "dht-font-dec", "dht-theme-sel", "dht-search-button", "dht-progress"},
		nil)

	// Index toolbar
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.html"), []byte("<html><body><p>One.</p></body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.html"), []byte("<html><body><p>Two.</p></body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	book := &epub.Book{
		Title:    "TOC",
		Manifest: []epub.ManifestItem{{ID: "a", Href: "a.html"}, {ID: "b", Href: "b.html"}},
		Spine:    []epub.SpineItem{{IDRef: "a"}, {IDRef: "b"}},
	}
	idxPath, err := GenerateIndex(book, dir)
	if err != nil {
		t.Fatal(err)
	}
	idxHTML := readFile(t, idxPath)
	if !strings.Contains(idxHTML, `class="dht-toolbar dht-js-only"`) || !strings.Contains(idxHTML, `<template>`) {
		t.Error("index.html toolbar is not wrapped in .dht-js-only>template")
	}
	if !strings.Contains(idxHTML, `id="dht-js-reveal"`) {
		t.Error("index.html missing jsRevealScript")
	}
}

// TestReaderBarTitlesExpandWithoutHover verifies INPUT-PARITY 0.9 rule 1: truncated file names
// and book titles in the reader bar are keyboard-focusable and expand in place without relying
// on hover-only title tooltips.
func TestReaderBarTitlesExpandWithoutHover(t *testing.T) {
	for _, want := range []string{
		".dht-navbar .nav-file:focus-visible",
		".dht-navbar .nav-title:focus-visible",
		"max-width: 100%",
		"white-space: normal",
		"overflow: visible",
		"text-overflow: clip",
	} {
		if !strings.Contains(navBarCSS, want) {
			t.Errorf("navBarCSS missing %q for non-hover title expansion", want)
		}
	}

	navHTML := buildNavBarHTML(NavInfo{
		PrevHref:   "ch01.xhtml",
		NextHref:   "ch03.xhtml",
		IndexHref:  "../index.html",
		Title:      "Very Long Book Title That Truncates",
		SourceName: "very-long-source-filename.epub",
		Current:    2,
		Total:      5,
	})
	singleHTML := buildSinglePageHeader("very-long-source-filename.epub", "Very Long Book Title That Truncates", 0, false)

	for _, sample := range []struct {
		name, html string
	}{
		{"navbar", navHTML},
		{"singlepage", singleHTML},
	} {
		for _, want := range []string{
			`<span class="nav-file" tabindex="0">very-long-source-filename.epub</span>`,
			`<span class="nav-title" tabindex="0">Very Long Book Title That Truncates</span>`,
		} {
			if !strings.Contains(sample.html, want) {
				t.Errorf("%s header missing focusable title span %q", sample.name, want)
			}
		}
		if strings.Contains(sample.html, `<span class="nav-file" title=`) || strings.Contains(sample.html, `<span class="nav-title" title=`) {
			t.Errorf("%s header still relies on hover-only title attribute on nav-file/nav-title", sample.name)
		}
	}
}

func TestCollapsibleToolbar(t *testing.T) {
	navHTML := buildNavBarHTML(NavInfo{
		PrevHref:   "ch1.html",
		NextHref:   "ch3.html",
		IndexHref:  "index.html",
		Title:      "Test Book",
		SourceName: "test.epub",
		Current:    2,
		Total:      3,
	})
	singleHTML := buildSinglePageHeader("test.epub", "Test Book", 0, false)

	for _, sample := range []struct {
		name, html string
	}{
		{"navbar", navHTML},
		{"singlepage", singleHTML},
	} {
		for _, want := range []string{
			`id="dht-bar-collapse"`,
			`id="dht-bar-expand"`,
			`aria-expanded="true"`,
			`aria-expanded="false"`,
		} {
			if !strings.Contains(sample.html, want) {
				t.Errorf("%s header missing %q", sample.name, want)
			}
		}
	}

	for _, want := range []string{
		`html.dht-bar-collapsed .dht-navbar { display: none; }`,
		`html.dht-bar-collapsed .dht-bar-expand { display: inline-flex; }`,
		`@media print { .dht-bar-expand { display: none !important; } }`,
	} {
		if !strings.Contains(navBarCSS, want) {
			t.Errorf("navBarCSS missing %q", want)
		}
	}

	script := readerScript("book-key", "ch1.html", 1, 2)
	for _, want := range []string{
		`dht_bar_collapsed`,
		`dht-bar-collapsed`,
		`dht-bar-collapse`,
		`dht-bar-expand`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("readerScript missing %q", want)
		}
	}
}

func TestReaderComfortDropdownLabels(t *testing.T) {
	origLang := i18n.Language()
	t.Cleanup(func() { i18n.SetLanguage(origLang) })

	for _, tc := range []struct {
		lang    string
		leading string
		width   string
	}{
		{"en", "Line spacing", "Column width"},
		{"ru", "Межстрочный интервал", "Ширина колонки"},
	} {
		i18n.SetLanguage(tc.lang)
		navHTML := buildNavBarHTML(NavInfo{
			PrevHref:   "ch1.html",
			NextHref:   "ch3.html",
			IndexHref:  "index.html",
			Title:      "Test Book",
			SourceName: "test.epub",
			Current:    2,
			Total:      3,
		})
		singleHTML := buildSinglePageHeader("test.epub", "Test Book", 0, false)
		controlsHTML := readerControlsHTML()

		wantLeading := `<span class="dht-sel"><label for="dht-leading-sel" class="dht-sel-label">` + tc.leading + `</label><select id="dht-leading-sel"`
		wantWidth := `<span class="dht-sel"><label for="dht-width-sel" class="dht-sel-label">` + tc.width + `</label><select id="dht-width-sel"`

		for _, sample := range []struct {
			name, html string
		}{
			{"navbar", navHTML},
			{"singlepage", singleHTML},
			{"controls", controlsHTML},
		} {
			if !strings.Contains(sample.html, wantLeading) {
				t.Errorf("%s (%s): missing visible leading label %q", sample.name, tc.lang, wantLeading)
			}
			if !strings.Contains(sample.html, wantWidth) {
				t.Errorf("%s (%s): missing visible width label %q", sample.name, tc.lang, wantWidth)
			}
		}
	}

	for _, want := range []string{
		`.dht-sel { display: inline-flex; flex-wrap: wrap; align-items: stretch; gap: var(--dht-gap); max-width: 100%; }`,
		`.dht-sel > .dht-glyph, .dht-sel > .dht-sel-label { align-self: center; }`,
		`.dht-sel-label { color: var(--dht-bar-fg); font-size: var(--dht-fs-note); white-space: nowrap; }`,
	} {
		if !strings.Contains(chromeUICSS, want) {
			t.Errorf("chromeUICSS missing %q", want)
		}
	}
}

func TestInjectNavBars_ScriptsAfterContentAndReadyGuards(t *testing.T) {
	dir := t.TempDir()
	page := `<!DOCTYPE html><html><head><title>Comic</title></head><body><section class="dht-page" id="page_001"><div class="ocr-fig"><img src="p1.png" alt="p1"><div class="ocr-box">HI</div></div></section></body></html>`
	if err := os.WriteFile(filepath.Join(dir, "page_001.html"), []byte(page), 0o644); err != nil {
		t.Fatal(err)
	}
	book := &epub.Book{
		Title:    "Comic",
		Manifest: []epub.ManifestItem{{ID: "p1", Href: "page_001.html", MediaType: "text/html"}},
		Spine:    []epub.SpineItem{{IDRef: "p1"}},
	}
	if err := InjectNavBars(book, dir, "comic.cbz"); err != nil {
		t.Fatal(err)
	}
	out := readFile(t, filepath.Join(dir, "page_001.html"))
	navIdx := strings.Index(out, `class="dht-navbar"`)
	revealIdx := strings.Index(out, `id="dht-js-reveal"`)
	secStart := strings.Index(out, `<section class="dht-page"`)
	secEnd := secStart + strings.Index(out[secStart:], `</section>`)
	zoomIdx := strings.Index(out, `id="dht-zoom-sync"`)
	readerIdx := strings.Index(out, `id="dht-reader"`)
	bodyEnd := strings.Index(out, `</body>`)
	if navIdx <= 0 || revealIdx <= navIdx || secStart <= revealIdx || secEnd <= secStart || zoomIdx <= secEnd || readerIdx <= zoomIdx || bodyEnd <= readerIdx {
		t.Fatalf("unexpected injection order: nav=%d reveal=%d secStart=%d secEnd=%d zoom=%d reader=%d bodyEnd=%d",
			navIdx, revealIdx, secStart, secEnd, zoomIdx, readerIdx, bodyEnd)
	}
	if !strings.Contains(navBarScript, `document.addEventListener("DOMContentLoaded", fn, { once: true })`) {
		t.Error("navBarScript missing DOMContentLoaded ready guard")
	}
	rs := readerScript("k", "page_001.html", 1, 1)
	if !strings.Contains(rs, `document.addEventListener("DOMContentLoaded", fn, { once: true })`) {
		t.Error("readerScript missing DOMContentLoaded ready guard")
	}
}

func TestFitWidthCSSAndClientWidthSync(t *testing.T) {
	for _, want := range []string{
		`html.dht-fitw main.dht-single:has(section.dht-page) { width:100%; max-width:none; margin-inline:0; padding-inline:0; box-sizing:border-box; }`,
		`html.dht-fitw .pdf-page-scan { max-width:none; width:var(--dht-fitw, 100%) !important; box-sizing:border-box; }`,
		`html.dht-fitw section.dht-page { max-width:none; width:100%; margin-inline:0; box-sizing:border-box; }`,
	} {
		if !strings.Contains(readerCSS, want) {
			t.Errorf("readerCSS missing %q", want)
		}
	}
	for _, want := range []string{
		`document.documentElement.clientWidth`,
		`new ResizeObserver(syncFitwWidth)`,
		`requestAnimationFrame(syncFitwWidth)`,
	} {
		if !strings.Contains(navBarScript, want) {
			t.Errorf("navBarScript missing %q", want)
		}
	}
}

func TestNavTitleDeduplication(t *testing.T) {
	cases := []struct {
		name      string
		source    string
		title     string
		wantTitle bool
	}{
		{"matching stem cbz", "nyoka-comic-3pages.cbz", "nyoka-comic-3pages", false},
		{"matching stem png case-insensitive", "Nyoka-Page.PNG", "nyoka-page", false},
		{"exact match", "readme.txt", "readme.txt", false},
		{"fd-sec double extension stem", "nyoka-comic-3pages.cbz.fd-sec", "nyoka-comic-3pages", false},
		{"distinct title kept", "nyoka-comic-3pages.cbz", "Nyoka the Jungle Girl #71", true},
		{"empty source keeps title", "", "Standalone Title", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			navHTML := buildNavBarHeaderHTML(NavInfo{
				IndexHref:  "index.html",
				SourceName: tc.source,
				Title:      tc.title,
				Current:    1,
				Total:      3,
			})
			singleHTML := buildSinglePageHeader(tc.source, tc.title, 3, false)
			for _, sample := range []struct{ kind, html string }{
				{"navbar", navHTML},
				{"singlepage", singleHTML},
			} {
				hasTitle := strings.Contains(sample.html, `class="nav-title"`)
				if hasTitle != tc.wantTitle {
					t.Errorf("%s (%q / %q): has nav-title = %v, want %v", sample.kind, tc.source, tc.title, hasTitle, tc.wantTitle)
				}
			}
		})
	}
}

func TestPurePagedHidesProseControls(t *testing.T) {
	if !strings.Contains(chromeUICSS, `.dht-btn[hidden], .dht-group[hidden], .dht-sel[hidden], .dht-navbar select[hidden], .dht-js-only { display: none !important; }`) {
		t.Error("chromeUICSS must enforce display:none on hidden .dht-sel and select elements")
	}
	rs := readerScript("k", "index.html", 1, 1)
	for _, want := range []string{
		`if (!document.querySelector("section.dht-page")) return;`,
		`dec.parentElement.hidden = true`,
		`if (fam) fam.hidden = true;`,
		`["dht-leading-sel", "dht-width-sel"]`,
	} {
		if !strings.Contains(rs, want) {
			t.Errorf("readerScript missing pure-paged prose-control hide logic %q", want)
		}
	}
}

func TestMultipageNavbarCompactAndRestingCollapse(t *testing.T) {
	for _, want := range []string{
		`max-width: min(12ch, 10%);`,
		`max-width: min(14ch, 12%);`,
		`html:not([data-dht-width]) body > :where(:not(.dht-navbar, .dht-bar-expand, .dht-contents, .dht-toolbar, .pdf-page-scan, main.dht-single, section.dht-page, script, style))`,
		`max-width: calc(46 * var(--dht-reader-scale, 1.75) * 1rem);`,
	} {
		if !strings.Contains(navBarCSS, want) {
			t.Errorf("navBarCSS missing %q", want)
		}
	}
	for _, want := range []string{
		`.dht-btn[aria-pressed="true"], .dht-btn[aria-expanded="true"]:not(#dht-bar-collapse)`,
		`.dht-navbar a.dht-nav-link, .dht-navbar a.disabled { font-size: var(--dht-fs-note); }`,
		`.dht-navbar select { font-size: var(--dht-fs-note); }`,
	} {
		if !strings.Contains(chromeUICSS, want) {
			t.Errorf("chromeUICSS missing %q", want)
		}
	}
}

func TestEnrichChapterTitle(t *testing.T) {
	cases := []struct {
		name      string
		html      string
		bookTitle string
		want      string
	}{
		{
			name:      "bare roman numeral appends book title",
			html:      `<!DOCTYPE html><html><head><title>II</title></head><body><p>Text</p></body></html>`,
			bookTitle: "Le Fantôme de l'Opéra",
			want:      `<title>II - Le Fantôme de l&#39;Opéra</title>`,
		},
		{
			name:      "empty title becomes book title",
			html:      `<!DOCTYPE html><html><head><title>  </title></head><body><p>Text</p></body></html>`,
			bookTitle: "My Book",
			want:      `<title>My Book</title>`,
		},
		{
			name:      "missing title inserted before closing head",
			html:      `<!DOCTYPE html><html><head><meta charset="utf-8"></head><body><p>Text</p></body></html>`,
			bookTitle: "My Book",
			want:      `<title>My Book</title></head>`,
		},
		{
			name:      "existing title containing book title left untouched",
			html:      `<!DOCTYPE html><html><head><title>My Book — Page 3</title></head><body><p>Text</p></body></html>`,
			bookTitle: "My Book",
			want:      `<title>My Book — Page 3</title>`,
		},
		{
			name:      "svg title in body is not touched",
			html:      `<!DOCTYPE html><html><head><title>Ch 1</title></head><body><svg><title>Cover</title></svg></body></html>`,
			bookTitle: "My Book",
			want:      `<title>Ch 1 - My Book</title></head><body><svg><title>Cover</title></svg>`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := enrichChapterTitle(tc.html, tc.bookTitle)
			if !strings.Contains(got, tc.want) {
				t.Errorf("enrichChapterTitle got:\n%s\nwant substring:\n%s", got, tc.want)
			}
		})
	}
}
