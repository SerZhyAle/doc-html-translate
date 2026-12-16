package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// SITE-STRUCTURE 0.5 section 10 (D2HTML-0170): the window links the manual section of each function from the screen
// where it is set up, started or repaired, through one table (GUIDE_SECTIONS) and one resolver (guideUrl). These tests
// hold the markup and the script to that table and the table to the anchors of the three manual pages.

const guideSite = "https://serzhyale.github.io/doc-html-translate/"

var guideManualPage = map[string]string{"en": "docs.html", "ru": "docs.ru.html", "uk": "docs.uk.html"}

// guideTable parses GUIDE_SECTIONS out of ui.html: section id -> language -> address.
func guideTable(t *testing.T) map[string]map[string]string {
	t.Helper()
	start := strings.Index(uiHTML, "const GUIDE_SECTIONS = {")
	if start < 0 {
		t.Fatal("ui.html has no GUIDE_SECTIONS table")
	}
	end := strings.Index(uiHTML[start:], "\n};")
	if end < 0 {
		t.Fatal("GUIDE_SECTIONS is not closed")
	}
	block := uiHTML[start : start+end]
	table := map[string]map[string]string{}
	var cur string
	idRe := regexp.MustCompile(`^\s*'([a-z-]+)': \{`)
	urlRe := regexp.MustCompile(`\b(en|ru|uk): '([^']+)'`)
	for _, line := range strings.Split(block, "\n") {
		if m := idRe.FindStringSubmatch(line); m != nil {
			cur = m[1]
			table[cur] = map[string]string{}
		}
		for _, m := range urlRe.FindAllStringSubmatch(line, -1) {
			if cur == "" {
				t.Fatalf("an address before any section id: %q", line)
			}
			table[cur][m[1]] = m[2]
		}
	}
	if len(table) == 0 {
		t.Fatal("GUIDE_SECTIONS parsed empty")
	}
	return table
}

func TestGuideLinksResolve(t *testing.T) {
	table := guideTable(t)

	// Every row names the three published languages, each its own manual page and the row's own anchor.
	for id, row := range table {
		for lang, page := range guideManualPage {
			want := guideSite + page + "#" + id
			if row[lang] != want {
				t.Errorf("GUIDE_SECTIONS[%s].%s = %q, want %q", id, lang, row[lang], want)
			}
		}
		if len(row) != len(guideManualPage) {
			t.Errorf("GUIDE_SECTIONS[%s] has %d languages, want exactly en, ru, uk (the fallback is the resolver's)", id, len(row))
		}
	}

	// Every anchor exists on all three manual pages of the tree the site is served from.
	for lang, page := range guideManualPage {
		b, err := os.ReadFile(filepath.Join("..", "..", "site", page))
		if err != nil {
			t.Fatalf("read %s: %v", page, err)
		}
		for id := range table {
			if !strings.Contains(string(b), `id="`+id+`"`) {
				t.Errorf("%s (%s) has no section id %q that GUIDE_SECTIONS links", page, lang, id)
			}
		}
	}

	// Every link in the markup, every dialog surface and every readiness issue names a row of the table.
	used := map[string]bool{}
	for _, m := range regexp.MustCompile(`data-guide="([^"]+)"`).FindAllStringSubmatch(uiHTML, -1) {
		used[m[1]] = true
	}
	for _, name := range []string{"GUIDE_BY_SURFACE", "GUIDE_BY_ISSUE"} {
		i := strings.Index(uiHTML, "const "+name+" = {")
		if i < 0 {
			t.Fatalf("ui.html has no %s", name)
		}
		j := strings.Index(uiHTML[i:], "};")
		for _, m := range regexp.MustCompile(`: '([a-z-]+)'`).FindAllStringSubmatch(uiHTML[i:i+j], -1) {
			used[m[1]] = true
		}
	}
	if len(used) == 0 {
		t.Fatal("no guide link in ui.html")
	}
	for id := range used {
		if _, ok := table[id]; !ok {
			t.Errorf("guide link %q names no row of GUIDE_SECTIONS", id)
		}
	}
	for id := range table {
		if !used[id] {
			t.Errorf("GUIDE_SECTIONS row %q is linked from no screen", id)
		}
	}

	// No manual address in the window outside the table: a hand-written href would bypass the resolver.
	start := strings.Index(uiHTML, "const GUIDE_SECTIONS = {")
	end := start + strings.Index(uiHTML[start:], "\n};")
	outside := uiHTML[:start] + uiHTML[end:]
	if m := regexp.MustCompile(`docs(\.ru|\.uk)?\.html`).FindString(outside); m != "" {
		t.Errorf("ui.html names %s outside GUIDE_SECTIONS; link it through data-guide and guideUrl()", m)
	}
}

// The resolver gives the English page to every interface language the site does not publish (item C).
func TestGuideResolverFallsBackToEnglish(t *testing.T) {
	i := strings.Index(uiHTML, "function guideUrl(id, lang) {")
	if i < 0 {
		t.Fatal("ui.html has no guideUrl(id, lang)")
	}
	body := uiHTML[i : i+strings.Index(uiHTML[i:], "\n}")]
	if !strings.Contains(body, "row[lang] || row.en") {
		t.Errorf("guideUrl does not fall back to the English row:\n%s", body)
	}
}

// Both link strings exist in every interface language (the dictionary test checks the key set; this names the pair).
func TestGuideLinkStrings(t *testing.T) {
	for _, key := range []string{"guideLink:", "guideLinkTitle:"} {
		if n := strings.Count(uiI18nJS, key); n != 13 {
			t.Errorf("i18n.js has %d %s entries, want 13 (one per interface language)", n, strings.TrimSuffix(key, ":"))
		}
	}
}
