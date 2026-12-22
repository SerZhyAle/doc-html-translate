package htmlgen

import (
	"regexp"
	"strings"
	"testing"

	"doc-html-translate/internal/i18n"
)

// anchorByClass returns the first <a ..> element whose class list holds class, up to its </a>.
func anchorByClass(t *testing.T, html, class string) string {
	t.Helper()
	m := regexp.MustCompile(`<a class="[^"]*\b` + regexp.QuoteMeta(class) + `\b[^"]*"[^>]*>.*?</a>`).FindString(html)
	if m == "" {
		t.Fatalf("no <a> with class %q in the bar", class)
	}
	return m
}

// The vocabulary was founded on this product's own defect: the page links read "Back" /
// "Forward" (nav.back and nav.forward's names) and drew ◀ / ▶ (no meaning, and media.play's
// shape). Paging is media.previous / media.next, in glyph and in name, in every language the
// chrome speaks (ICON-SET rules 1-3). This pins each pair so the breach cannot come back.
func TestPagingIsPreviousAndNextInEveryLanguage(t *testing.T) {
	defer i18n.SetLanguage(i18n.Language())

	// nav.back's and nav.forward's words in the languages that used them on these links.
	backWords := []string{"Back", "Назад", "Zurück", "Indietro", "Atrás", "Retour", "Voltar", "رجوع", "پیچھے"}
	forwardWords := []string{"Forward", "Вперёд", "Вперед", "Weiter", "Avanti", "Adelante", "Avançar", "آگے"}

	nav := NavInfo{PrevHref: "ch01.xhtml", NextHref: "ch03.xhtml", IndexHref: "index.html", Current: 2, Total: 3}
	for _, lang := range i18n.Codes {
		t.Run(lang, func(t *testing.T) {
			i18n.SetLanguage(lang)
			bar := buildNavBarHTML(nav)
			prev, next := anchorByClass(t, bar, "dht-prev"), anchorByClass(t, bar, "dht-next")

			for _, c := range []struct {
				link, id, name string
				banned         []string
			}{
				{prev, "media.previous", i18n.T(lang, "Previous page"), backWords},
				{next, "media.next", i18n.T(lang, "Next page"), forwardWords},
			} {
				if !strings.Contains(c.link, `d="`+Glyphs[c.id]+`"`) {
					t.Errorf("%s link does not draw %s: %s", c.id, c.id, c.link)
				}
				if !strings.Contains(c.link, c.name) {
					t.Errorf("%s link does not carry its name %q: %s", c.id, c.name, c.link)
				}
				for _, w := range c.banned {
					if c.name == w {
						t.Errorf("%s is named %q, another meaning's word", c.id, w)
					}
				}
			}
			for _, legacy := range []string{"&#9664;", "&#9654;", "&#9776;", "◀", "▶", "☰"} {
				if strings.Contains(bar, legacy) {
					t.Errorf("the bar still draws the pre-contract glyph %q", legacy)
				}
			}
			toc := regexp.MustCompile(`<a class="dht-nav-link" href="index.html">.*?</a>`).FindString(bar)
			if !strings.Contains(toc, Glyphs["nav.contents"]) || !strings.Contains(toc, i18n.T(lang, "Table of contents")) {
				t.Errorf("the contents link is not nav.contents with its name: %s", toc)
			}
		})
	}
}

// A disabled end of the book keeps the same glyph, so the pair reads the same on every page.
func TestDisabledPagingKeepsItsGlyph(t *testing.T) {
	bar := buildNavBarHTML(NavInfo{IndexHref: "index.html", Current: 1, Total: 1})
	for _, id := range []string{"media.previous", "media.next"} {
		if !strings.Contains(bar, Glyphs[id]) {
			t.Errorf("a one-page book's disabled link does not draw %s", id)
		}
	}
}

// Every glyph-only control carries a word as its accessible name (ICON-RENDER rule 8), and the
// theme options no longer borrow weather.clear, app.night-mode and camera.record-video.
func TestReaderControlsNameEveryGlyphOnlyControl(t *testing.T) {
	// Each glyph-only control draws its meaning and is named by that meaning's record, in every
	// language (ICON-RENDER rule 8, ICON-SET 0.15).
	defer i18n.SetLanguage(i18n.Language())
	controls := []struct{ id, glyph, name string }{
		{"dht-font-dec", "action.text-smaller", "Smaller text"},
		{"dht-font-inc", "action.text-larger", "Larger text"},
		{"dht-size-reset", "action.reset", "Reset text size"},
		{"dht-night-toggle", "app.night-mode", "Night mode"},
		// The single page's contents button, in its header rather than the shared controls.
		{"dht-contents-button", "nav.contents", "Table of contents"},
	}
	for _, lang := range i18n.Codes {
		i18n.SetLanguage(lang)
		html := readerControlsHTML() + buildSinglePageHeader("", "", 0, true)
		for _, c := range controls {
			m := regexp.MustCompile(`(?s)<button id="` + c.id + `"[^>]*>.*?</button>`).FindString(html)
			wantName := i18n.T(lang, c.name)
			if !strings.Contains(m, `aria-label="`+wantName+`"`) || !strings.Contains(m, `title="`+wantName+`"`) || !strings.Contains(m, `d="`+Glyphs[c.glyph]+`"`) {
				t.Errorf("%s: %s should draw %s named %q: %s", lang, c.id, c.glyph, wantName, m)
			}
		}
		ocrBtn := regexp.MustCompile(`(?s)<button id="dht-ocr-toggle"[^>]*>.*?</button>`).FindString(html)
		hideText, showText := htmlEscape(i18n.T(lang, "Hide text")), htmlEscape(i18n.T(lang, "Show text"))
		for _, want := range []string{
			`class="dht-btn"`,
			`title="` + hideText + `"`,
			`aria-label="` + hideText + `"`,
			`d="` + Glyphs["view.text-layer"] + `"`,
			`<span id="dht-ocr-label" class="dht-cap" data-reserve="` + showText + `">` + hideText + `</span>`,
		} {
			if !strings.Contains(ocrBtn, want) {
				t.Errorf("%s: dht-ocr-toggle missing %q: %s", lang, want, ocrBtn)
			}
		}
		if strings.Contains(ocrBtn, "dht-ico") || strings.Contains(ocrBtn, "aria-pressed") {
			t.Errorf("%s: dht-ocr-toggle must not be icon-only or carry aria-pressed: %s", lang, ocrBtn)
		}
		rs := readerScript("k", "page_001.html", 1, 1)
		for _, want := range []string{jsString(i18n.T(lang, "Hide text")), jsString(i18n.T(lang, "Show text"))} {
			if !strings.Contains(rs, want) {
				t.Errorf("%s: readerScript missing OCR toggle label %s", lang, want)
			}
		}
		if !strings.Contains(html, `d="`+Glyphs["app.theme"]+`"`) {
			t.Errorf("%s: the theme select does not show app.theme", lang)
		}
	}
	for _, wantCSS := range []string{`@media (pointer: coarse)`, `.dht-ico { padding: calc(4px * var(--dht-s)) var(--dht-pad); }`, `.dht-ico::after { content: attr(title); content: attr(title) / ""; }`} {
		if !strings.Contains(chromeUICSS, wantCSS) {
			t.Errorf("chromeUICSS missing touch caption rule %q", wantCSS)
		}
	}
	i18n.SetLanguage("en")
	html := readerControlsHTML()
	for _, legacy := range []string{"A&minus;", "&#9636;", "▤"} {
		if strings.Contains(html, legacy) {
			t.Errorf("a reader control still draws %q", legacy)
		}
	}
	for _, legacy := range []string{"&#9728;", "&#9681;", "&#9790;", "&#9679;", "☀", "◑", "☾", "●"} {
		if strings.Contains(html, legacy) {
			t.Errorf("a theme option still draws %q", legacy)
		}
	}
}

// The contents panel closes with nav.close's word, as the search panel does - never a typed
// cross, which is no vocabulary drawing (ICON-SET rule 1, ICON-RENDER rule 7).
func TestContentsPanelClosesWithTheWord(t *testing.T) {
	defer i18n.SetLanguage(i18n.Language())
	for _, lang := range i18n.Codes {
		i18n.SetLanguage(lang)
		panel := renderSingleContents(nil, 0)
		want := `<button id="dht-contents-close" type="button">` + i18n.T(lang, "Close") + `</button>`
		if !strings.Contains(panel, want) {
			t.Errorf("%s: the contents close is not the word %q: %s", lang, i18n.T(lang, "Close"), panel)
		}
		for _, legacy := range []string{"&#215;", "×"} {
			if strings.Contains(panel, legacy) {
				t.Errorf("%s: the contents panel still draws %q", lang, legacy)
			}
		}
	}
}

func TestGlyphSVGIsDecorativeAndThemed(t *testing.T) {
	for id := range Glyphs {
		svg := glyphSVG(id)
		for _, want := range []string{`viewBox="0 0 24 24"`, `aria-hidden="true"`, `fill="currentColor"`} {
			if !strings.Contains(svg, want) {
				t.Errorf("%s: %s lacks %s", id, svg, want)
			}
		}
	}
}

// The Search button is a disclosure that keeps its action glyph before its word (BUTTONS 2.0 section 2
// rules 1 and 4; ticket 119, slice R1): action.search, drawn from the vendored file, named by the
// meaning's word in every language, with the chord in its tooltip.
func TestSearchButtonDrawsSearchInEveryLanguage(t *testing.T) {
	defer i18n.SetLanguage(i18n.Language())
	for _, lang := range i18n.Codes {
		i18n.SetLanguage(lang)
		btn := regexp.MustCompile(`(?s)<button id="dht-search-button"[^>]*>.*?</button>`).FindString(searchControlsHTML())
		name := htmlEscape(i18n.T(lang, "Search"))
		for _, want := range []string{`d="` + Glyphs["action.search"] + `"`, name + `</button>`, `title="` + name + ` (Ctrl+F)"`, `aria-expanded="false"`} {
			if !strings.Contains(btn, want) {
				t.Errorf("%s: the Search button lacks %q: %s", lang, want, btn)
			}
		}
	}
}

// The version link opens the project site: its external-navigation marker is the vendored
// nav.open-external drawing as a CSS mask, mirrored in a right-to-left bar (ICON-SET rtl: mirror).
func TestVersionLinkCarriesTheExternalMarker(t *testing.T) {
	if !strings.Contains(chromeUICSS, "mask: "+glyphMaskURL("nav.open-external")) {
		t.Error("the version link's marker is not the vendored nav.open-external drawing")
	}
	if !strings.Contains(chromeUICSS, `.dht-navbar[dir="rtl"] a.nav-version::after { transform: scaleX(-1); }`) {
		t.Error("the external-navigation marker is not mirrored for a right-to-left bar")
	}
}
