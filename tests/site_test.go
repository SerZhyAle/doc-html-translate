package tests

// Product-site guards (PAGE-STYLE, PAGE-CONTENT, SITE-FAMILY-MAP; docs/contracts/). The site is
// static HTML served from the repository root by GitHub Pages, so nothing but these tests stops a
// page from drifting off the kit, dropping a sibling from the family footer, or bringing back the
// old contact address. What is checked here is what the contracts call machine-checkable: the kit
// bytes, the footer URLs, the contact string, the language value space, the release links, and
// the house typography of the author-language pages.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// kitSHA256 is the SHA-256 of the PAGE-STYLE reference kit (contracts catalog,
// product-web-pages/reference/sza-kit.css, 3.14, 31992 bytes, LF) measured 2026-12-03. The catalog is the
// source, this constant only follows it: assets/sza-kit.css and both help copies must stay byte copies;
// page-local rules go into assets/site.css. Re-vendor the file and update this constant only together with
// a catalog change of the reference (tools/sitecheck B4a compares the served kit with the catalog copy directly).
const kitSHA256 = "b784a1b0237a86aa554757abd249b12dba62773704f4e14e061864e281c550da"

// pageResolverText is the pre-paint resolver of PAGE-STYLE section 7, whitespace removed. Every page
// carries exactly this text in its <head> (SITE-EXPERIENCE rule 7); a foreign stored sza-theme or
// sza-lang value falls back to prefers-color-scheme / navigator.language.
const pageResolverText = `(function(){try{vart=localStorage.getItem('sza-theme');if(t!=='dark'&&t!=='light')t=matchMedia('(prefers-color-scheme:light)').matches?'light':'dark';document.documentElement.setAttribute('data-theme',t);varl=localStorage.getItem('sza-lang');if(l==='uk')l='ua';if(l!=='ru'&&l!=='en'&&l!=='ua'){varn=(navigator.language||'en').toLowerCase();l=n.indexOf('ru')==0?'ru':n.indexOf('uk')==0?'ua':'en';}document.documentElement.setAttribute('data-lang',l);}catch(e){}})();`

var localeLandings = []string{"ar", "bn", "de", "es", "fr", "hi", "it", "pt", "ru", "uk", "ur", "zh"}

// authorPages are written in the author languages (RU/EN/UA) and keep the house typography.
var authorPages = []string{
	"index.html", "extension.html", "docs.html", "docs.ru.html", "docs.uk.html",
	"privacy.html", "install-trust.html", "release-notes.html", "extension-privacy.html", "support.html",
	"capability-matrix.html", "capability-matrix.ru.html", "capability-matrix.uk.html",
}

func sitePages() []string {
	pages := append([]string{}, authorPages...)
	for _, c := range localeLandings {
		pages = append(pages, c+"/index.html")
	}
	return pages
}

// SITE-FAMILY-MAP 1.1 section 2, every row but this product's own.
var familyURLs = []string{
	"https://serzhyale.github.io/FastMediaSorter_mob_v2/",
	"https://serzhyale.github.io/FastMediaSorter_Lite/",
	"https://serzhyale.github.io/FastMediaSorter_WEB/",
	"https://serzhyale.github.io/CyrFlip/",
	"https://serzhyale.github.io/FileDO/",
	"https://serzhyale.github.io/StreamsPlayer/",
	"https://serzhyale.github.io/StreamsPlayer_Android/",
	"https://serzhyale.github.io/OneClickRunner/",
	"https://serzhyale.github.io/universal-agent-kit/",
	"https://serzhyale.github.io/DeviceInfo_Android/",
	"https://serzhyale.github.io/Tourist_Android/",
	"https://serzhyale.github.io/Filler_Android/",
	"https://sza.od.ua",
}

// familyLabels is the Tool cell of each SITE-FAMILY-MAP row (1.10), as the footer grid writes it. The hub
// row is absent: the map names it "SZA (hub)" and the grid's own short label is not part of the map.
var familyLabels = map[string]string{
	"https://serzhyale.github.io/FastMediaSorter_mob_v2/": "Fast Media Sorter &amp; Organizer",
	"https://serzhyale.github.io/FastMediaSorter_Lite/":   "Fast Media Sorter &amp; Sharing for Windows",
	"https://serzhyale.github.io/FastMediaSorter_WEB/":    "FastMediaSorter for Web",
	"https://serzhyale.github.io/CyrFlip/":                "CyrFlip",
	"https://serzhyale.github.io/FileDO/":                 "FileDO",
	"https://serzhyale.github.io/StreamsPlayer/":          "STREAMS Player",
	"https://serzhyale.github.io/StreamsPlayer_Android/":  "StreamsPlayer",
	"https://serzhyale.github.io/OneClickRunner/":         "OneClickRunner",
	"https://serzhyale.github.io/universal-agent-kit/":    "Universal Agent Kit",
	"https://serzhyale.github.io/DeviceInfo_Android/":     "DeviceInfo",
	"https://serzhyale.github.io/Tourist_Android/":        "Tourist",
	"https://serzhyale.github.io/Filler_Android/":         "Filler",
}

func TestSiteKitIsReferenceCopy(t *testing.T) {
	// Raw bytes on purpose: .gitattributes keeps these files -text, so a CRLF checkout is a failure.
	for _, rel := range []string{
		filepath.Join("assets", "sza-kit.css"),
		filepath.Join("help", "sza-kit.css"),
		filepath.Join("cmd", "doc-html-ui", "help", "sza-kit.css"),
	} {
		b, err := os.ReadFile(filepath.Join("..", rel))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(b)
		if got := hex.EncodeToString(sum[:]); got != kitSHA256 {
			t.Errorf("%s is not the PAGE-STYLE reference kit\n got  %s\n want %s\nmove page-local rules to assets/site.css", rel, got, kitSHA256)
		}
	}
}

func TestSitePagesLoadCyrillicFontPair(t *testing.T) {
	const wantLink = `https://fonts.googleapis.com/css2?family=Manrope:wght@400;500;600;700;800&family=Golos+Text:wght@400;500;600;700&display=swap`
	for _, p := range append(sitePages(), "404.html") {
		raw := readRepoFile(t, strings.Split(p, "/")...)
		if !strings.Contains(raw, wantLink) {
			t.Errorf("%s does not load the PAGE-STYLE 3.13 Cyrillic font pair (%s)", p, wantLink)
		}
		if strings.Contains(raw, "family=Outfit") || strings.Contains(raw, "Plus+Jakarta+Sans") {
			t.Errorf("%s still references Outfit / Plus Jakarta Sans (no basic Cyrillic subset)", p)
		}
	}
}

func TestSitePagesListedInCanonStamp(t *testing.T) {
	if _, err := os.Stat(filepath.Join("..", ".sza-canon.json")); os.IsNotExist(err) {
		t.Skip("local-only .sza-canon.json not present")
	}
	var stamp struct {
		Site struct {
			Pages []string `json:"pages"`
		} `json:"site"`
	}
	if err := json.Unmarshal([]byte(readRepoFile(t, ".sza-canon.json")), &stamp); err != nil {
		t.Fatal(err)
	}
	got := append([]string{}, stamp.Site.Pages...)
	want := sitePages()
	sort.Strings(got)
	sort.Strings(want)
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf(".sza-canon.json site.pages does not list the served pages\n got  %v\n want %v", got, want)
	}
}

func TestSitePagesUseKitThenSiteStylesheet(t *testing.T) {
	re := regexp.MustCompile(`<link rel="stylesheet" href="(?:\.\./)?assets/sza-kit\.css">\s*<link rel="stylesheet" href="(?:\.\./)?assets/site\.css">`)
	for _, p := range sitePages() {
		if !re.MatchString(readRepoFile(t, strings.Split(p, "/")...)) {
			t.Errorf("%s does not link assets/sza-kit.css immediately followed by assets/site.css", p)
		}
	}
}

// The owner decision of 2026-10-06: every page uses the full device width, never a centred column.
// The 1.3 kit owns the width (--wide:100%, --gutter:clamp(..)); the page layer must not set --wide or
// --gutter again, give the page box a pixel cap, or centre it with margin:auto (PAGE-STYLE section 5).
func TestSiteUsesFullDeviceWidth(t *testing.T) {
	kit := readRepoFile(t, "assets", "sza-kit.css")
	if !strings.Contains(kit, "--wide:100%;") || !strings.Contains(kit, "--gutter:clamp(16px,2.5vw,40px)") {
		t.Error("assets/sza-kit.css is not the 1.3 kit: --wide:100% and the --gutter clamp are missing")
	}
	css := readRepoFile(t, "assets", "site.css")
	if m := regexp.MustCompile(`--(?:wide|gutter)\s*:`).FindString(css); m != "" {
		t.Errorf("assets/site.css sets %s; the kit owns the page width, the page layer carries only what it does not", m)
	}
	if regexp.MustCompile(`\.(?:container|section|get)\s*\{[^}]*(?:max-width:\s*\d|width:\s*min\()`).MatchString(css) {
		t.Error("assets/site.css caps the width of the page box with a pixel value or min(); the page must span the whole viewport")
	}
	if regexp.MustCompile(`\.(?:container|site-header)\s*\{[^}]*margin:[^;}]*\bauto\b`).MatchString(css) {
		t.Error("assets/site.css centres the page box with margin:auto; the page must span the whole viewport")
	}
}

// The pre-paint resolver is the PAGE-STYLE section 7 text, the same on every page; a page-local
// addition (the ?lang= / ?l= query, a pinned language) is a separate script that never mentions sza-theme.
func TestSitePagesCarryTheCatalogResolver(t *testing.T) {
	script := regexp.MustCompile(`(?s)<script>(.*?)</script>`)
	for _, p := range sitePages() {
		html := readRepoFile(t, strings.Split(p, "/")...)
		head := html[:strings.Index(html, "</head>")]
		var resolvers []string
		for _, m := range script.FindAllStringSubmatch(head, -1) {
			if strings.Contains(m[1], "sza-theme") {
				resolvers = append(resolvers, strings.Join(strings.Fields(m[1]), ""))
			}
		}
		if len(resolvers) != 1 {
			t.Errorf("%s: want exactly one head script reading sza-theme, got %d", p, len(resolvers))
			continue
		}
		if want := strings.Join(strings.Fields(pageResolverText), ""); resolvers[0] != want {
			t.Errorf("%s: the pre-paint resolver is not the PAGE-STYLE section 7 text\n got  %s\n want %s", p, resolvers[0], want)
		}
	}
}

func TestSiteFooterCarriesTheFamilyMap(t *testing.T) {
	footerRe := regexp.MustCompile(`(?s)<footer class="site-footer">.*?</footer>`)
	for _, p := range append(sitePages(), "404.html") {
		footer := footerRe.FindString(readRepoFile(t, strings.Split(p, "/")...))
		if footer == "" {
			t.Errorf("%s has no site-footer", p)
			continue
		}
		if !strings.Contains(footer, `class="tools-grid"`) || !strings.Contains(footer, "<h2") {
			t.Errorf("%s: footer lacks the headed tools grid", p)
		}
		for _, u := range familyURLs {
			if !strings.Contains(footer, `href="`+u+`"`) {
				t.Errorf("%s: footer does not link %s", p, u)
			}
		}
		// the grid only: the 404 page, served from any depth, links its own Support page by absolute address
		if strings.Contains(regexp.MustCompile(`(?s)<div class="tools-grid">.*?</div>`).FindString(footer), "https://serzhyale.github.io/doc-html-translate/") {
			t.Errorf("%s: footer grid lists this product itself", p)
		}
		if !strings.Contains(footer, "mailto:sza@ukr.net") {
			t.Errorf("%s: footer lacks the contact sza@ukr.net", p)
		}
		if strings.Contains(footer, "FastMediaSorter v2") {
			t.Errorf("%s: Android sibling name must match SITE-FAMILY-MAP 1.3", p)
		}
		for u, label := range familyLabels {
			if !strings.Contains(footer, `href="`+u+`" target="_blank" rel="noopener"><b>`+label+`</b>`) {
				t.Errorf("%s: footer card of %s must be labelled %q (SITE-FAMILY-MAP 1.10 Tool cell)", p, u, label)
			}
		}
		windowsType := "Windows media and file manager"
		if local, ok := landingWindowsType[strings.TrimSuffix(p, "/index.html")]; ok {
			windowsType = local
		}
		if !strings.Contains(footer, "<b>Fast Media Sorter &amp; Sharing for Windows</b><span>"+windowsType+"</span>") {
			t.Errorf("%s: the Windows card must read the SITE-FAMILY-MAP 1.10 Type cell %q", p, windowsType)
		}
		// The DeviceInfo row (1.14): the pages that keep the English Type cell pin it here; a landing's translated
		// cell is the termbase term family-type-deviceinfo, pinned per language by
		// TestSiteLandingFooterTypesAreInThePageLanguage.
		if _, landing := landingWindowsType[strings.TrimSuffix(p, "/index.html")]; !landing {
			const deviceInfoCard = `<a href="https://serzhyale.github.io/DeviceInfo_Android/" target="_blank" rel="noopener"><b>DeviceInfo</b><span>Android and Wear OS device information</span></a>`
			if !strings.Contains(footer, deviceInfoCard) {
				t.Errorf("%s: the DeviceInfo card must read the SITE-FAMILY-MAP 1.14 Type cell %q", p, "Android and Wear OS device information")
			}
		}
		grid := regexp.MustCompile(`(?s)<div class="tools-grid">.*?</div>`).FindString(footer)
		const touristURL = "https://serzhyale.github.io/Tourist_Android/"
		if n := strings.Count(grid, `href="`+touristURL+`"`); n != 1 {
			t.Errorf("%s: Tourist card appears %d times in the grid, want 1", p, n)
		}
		// The FastMediaSorter for Web row (1.16): one card in the grid, the English Type cell on the
		// non-landing pages; a landing's translated cell is the termbase term family-type-fms-web,
		// pinned per language by TestSiteLandingFooterTypesAreInThePageLanguage.
		const fmsWebURL = "https://serzhyale.github.io/FastMediaSorter_WEB/"
		if n := strings.Count(grid, `href="`+fmsWebURL+`"`); n != 1 {
			t.Errorf("%s: FastMediaSorter for Web card appears %d times in the grid, want 1", p, n)
		}
		if _, landing := landingWindowsType[strings.TrimSuffix(p, "/index.html")]; !landing {
			const fmsWebCard = `<a href="https://serzhyale.github.io/FastMediaSorter_WEB/" target="_blank" rel="noopener"><b>FastMediaSorter for Web</b><span>Browser media sorter</span></a>`
			if !strings.Contains(grid, fmsWebCard) {
				t.Errorf("%s: the FastMediaSorter for Web card must read the SITE-FAMILY-MAP 1.16 Type cell %q", p, "Browser media sorter")
			}
		}
		if _, landing := landingWindowsType[strings.TrimSuffix(p, "/index.html")]; !landing {
			const touristCard = `<a href="https://serzhyale.github.io/Tourist_Android/" target="_blank" rel="noopener"><b>Tourist</b><span>Android and Wear OS hiking kit</span></a>`
			if !strings.Contains(grid, touristCard) {
				t.Errorf("%s: Tourist card lacks the SITE-FAMILY-MAP 1.15 English Type cell", p)
			}
		}
		const fillerURL = "https://serzhyale.github.io/Filler_Android/"
		if n := strings.Count(grid, `href="`+fillerURL+`"`); n != 1 {
			t.Errorf("%s: Filler card appears %d times in the grid, want 1", p, n)
		}
		if _, landing := landingWindowsType[strings.TrimSuffix(p, "/index.html")]; !landing {
			const fillerCard = `<a href="https://serzhyale.github.io/Filler_Android/" target="_blank" rel="noopener"><b>Filler</b><span>Android and Wear OS storage filler</span></a>`
			if !strings.Contains(grid, fillerCard) {
				t.Errorf("%s: Filler card lacks the SITE-FAMILY-MAP 1.18 English Type cell", p)
			}
		}
		const streamsPlayerAndroidURL = "https://serzhyale.github.io/StreamsPlayer_Android/"
		if n := strings.Count(grid, `href="`+streamsPlayerAndroidURL+`"`); n != 1 {
			t.Errorf("%s: StreamsPlayer (Android) card appears %d times in the grid, want 1", p, n)
		}
		if _, landing := landingWindowsType[strings.TrimSuffix(p, "/index.html")]; !landing {
			const streamsPlayerAndroidCard = `<a href="https://serzhyale.github.io/StreamsPlayer_Android/" target="_blank" rel="noopener"><b>StreamsPlayer</b><span>Android and Wear OS stream player</span></a>`
			if !strings.Contains(grid, streamsPlayerAndroidCard) {
				t.Errorf("%s: StreamsPlayer (Android) card lacks the SITE-FAMILY-MAP 1.20 English Type cell", p)
			}
		}
		if strings.Contains(footer, `<a href="https://github.com/SerZhyAle">GitHub</a>`) {
			t.Errorf("%s: the footer's link to the author's profile is labelled bare GitHub, the word the page uses for the repository (site audit F29)", p)
		}
	}
}

// A language landing renders the Type cell of the family map in its own language (ticket E0111, site audit F25, the
// catalog's PROPOSAL-2026-11-08-family-map-type-in-the-page-language): an English grid put /zh/ under half of its own
// script. "Portfolio" is the same word in several of them, so it is not listed.
var landingWindowsType = map[string]string{
	"ar": "مدير وسائط وملفات لنظام Windows",
	"bn": "Windows মিডিয়া ও ফাইল ম্যানেজার",
	"de": "Medien- und Dateimanager für Windows",
	"es": "Gestor de medios y archivos para Windows",
	"fr": "Gestionnaire de médias et de fichiers pour Windows",
	"hi": "Windows मीडिया और फ़ाइल प्रबंधक",
	"it": "Gestore di media e file per Windows",
	"pt": "Gestor de multimédia e ficheiros para Windows",
	"ru": "Медиа- и файловый менеджер для Windows",
	"uk": "Медіа- та файловий менеджер для Windows",
	"ur": "Windows میڈیا اور فائل مینیجر",
	"zh": "Windows 媒体与文件管理器",
}

func TestSiteLandingFooterTypesAreInThePageLanguage(t *testing.T) {
	tb := loadTermbase(t)
	var footerTerms []termEntry
	for _, e := range tb.Terms {
		if e.Scope == "footer" {
			footerTerms = append(footerTerms, e)
		}
	}
	if len(footerTerms) < 13 {
		t.Fatalf("configs/termbase.json has only %d footer family-map terms, want 13", len(footerTerms))
	}
	english := []string{"Android media sorter", "Windows media and file manager", "Windows layout fixer", "Windows storage CLI", "Windows stream player", "Android and Wear OS stream player", "Windows tray launcher", "AI-dev methodology", "Android and Wear OS device information", "Android and Wear OS hiking kit", "Android and Wear OS storage filler", "Browser media sorter"}
	for _, c := range localeLandings {
		grid := regexp.MustCompile(`(?s)<div class="tools-grid">.*?</div>`).FindString(readRepoFile(t, c, "index.html"))
		for _, cell := range english {
			if strings.Contains(grid, "<span>"+cell+"</span>") {
				t.Errorf("%s/index.html: the footer grid still reads %q in English", c, cell)
			}
		}
		for _, term := range footerTerms {
			want := term.Forms[c].Use
			if term.ID == "family-type-tourist" && !strings.Contains(grid, `<b>Tourist</b><span>`+want+`</span>`) {
				t.Errorf("%s/index.html: Tourist card lacks localized Type %q", c, want)
			}
			if term.ID == "family-type-filler" && !strings.Contains(grid, `<b>Filler</b><span>`+want+`</span>`) {
				t.Errorf("%s/index.html: Filler card lacks localized Type %q", c, want)
			}
			if term.ID == "family-type-streamsplayer-android" && !strings.Contains(grid, `<b>StreamsPlayer</b><span>`+want+`</span>`) {
				t.Errorf("%s/index.html: StreamsPlayer card lacks localized Type %q", c, want)
			}
			if !strings.Contains(grid, "<span>"+want+"</span>") {
				t.Errorf("%s/index.html: footer grid lacks termbase Type %q (%s)", c, want, term.ID)
			}
		}
	}
}

// The first acquisition control sits right under the tagline on every landing, before the text and the demo (ticket
// E0111, site audit F6: on a 664 px phone screen it was 3 screens down), and it is the page's one primary button for
// the Store. The "New:" paragraphs live below #get (F67).
func TestSiteLandingsLeadWithTheInstallControl(t *testing.T) {
	const store = "https://apps.microsoft.com/detail/9PMHSWQPR6V1"
	first := regexp.MustCompile(`(?s)<span class="tagline">.*?</span>\s*<div class="button-group hero-cta"><a class="btn btn-primary btn-sm" href="` + regexp.QuoteMeta(store) + `"[^>]*>Microsoft Store</a><a class="btn btn-ghost btn-sm" href="#get">`)
	hero := regexp.MustCompile(`(?s)<section class="hero">.*?</section>`)
	pages := []string{"index.html"}
	for _, c := range localeLandings {
		pages = append(pages, c+"/index.html")
	}
	for _, p := range pages {
		raw := readRepoFile(t, strings.Split(p, "/")...)
		if !first.MatchString(raw) {
			t.Errorf("%s: the tagline is not followed by the Microsoft Store button and the link to #get", p)
		}
		if n := strings.Count(raw, `class="btn btn-primary btn-sm" href="`+store+`"`); n != 1 {
			t.Errorf("%s: %d primary Microsoft Store buttons, want the hero's one", p, n)
		}
		if strings.Contains(hero.FindString(raw), `<p class="lead"><b>`) {
			t.Errorf("%s: a \"New:\" paragraph is back in the hero; it belongs below #get", p)
		}
		if !strings.Contains(raw, `id="whats-new"`) {
			t.Errorf("%s: no #whats-new section", p)
		}
	}
}

// One visible link text leads to one target on a page, in each language (ticket E0111, site audit F29). A query
// string is not a target: ?lang= is the same page.
func TestSiteOneLinkTextOneTarget(t *testing.T) {
	for _, p := range append(sitePages(), "404.html") {
		doc := parseSitePage(t, p)
		langs := []string{""}
		if strings.Contains(readRepoFile(t, strings.Split(p, "/")...), `data-l="ua"`) {
			langs = []string{"en", "ru", "ua"}
		}
		for _, lang := range langs {
			targets := map[string]string{}
			walkHTML(doc, func(n *html.Node) bool {
				if l, ok := attrOf(n, "data-l"); ok && lang != "" && l != lang {
					return false
				}
				if n.DataAtom != atom.A {
					return true
				}
				href, ok := attrOf(n, "href")
				text := visibleText(n, lang, true)
				if !ok || text == "" {
					return true
				}
				href, _, _ = strings.Cut(href, "?")
				href = strings.TrimSuffix(href, "index.html")
				if href == "" || href == "./" {
					href = "."
				}
				if was, seen := targets[text]; seen && was != href {
					t.Errorf("%s [%s]: %q leads to both %s and %s", p, lang, text, was, href)
				}
				targets[text] = href
				return true
			})
		}
	}
}

func TestSiteOneContactAddress(t *testing.T) {
	files := append(sitePages(), "extension/store/PRIVACY.md", "README.md", "README_RU.md", "README_UK.md")
	for _, f := range files {
		if strings.Contains(readRepoFile(t, strings.Split(f, "/")...), "serzhyale@gmail.com") {
			t.Errorf("%s states serzhyale@gmail.com; the one contact is sza@ukr.net (SITE-FAMILY-MAP rule 3)", f)
		}
	}
}

// Every SZA page shares one origin and one localStorage 'sza-lang'. The value space is ru|en|ua;
// a reader maps a stored 'uk' to 'ua' so a page written by an older build never shows all three
// languages at once.
func TestSiteLanguageValueSpace(t *testing.T) {
	bad := regexp.MustCompile(`data-(?:l|lang|set-lang)="uk"`)
	for _, p := range sitePages() {
		raw := readRepoFile(t, strings.Split(p, "/")...)
		if m := bad.FindString(raw); m != "" {
			t.Errorf("%s keys Ukrainian as %s; the value is ua", p, m)
		}
		if strings.Contains(raw, "getItem('sza-lang')") && !strings.Contains(raw, "if(l==='uk')l='ua'") {
			t.Errorf("%s reads sza-lang without mapping a stored uk to ua", p)
		}
	}
	if js := readRepoFile(t, "assets", "site.js"); !strings.Contains(js, "l === 'uk' ? 'ua'") {
		t.Error("assets/site.js no longer maps uk to ua")
	}
}

func TestSiteNoBranchLinksForBinaries(t *testing.T) {
	re := regexp.MustCompile(`github\.com/SerZhyAle/doc-html-translate/(?:tree|blob|raw)/(?:master|main)/build`)
	for _, p := range sitePages() {
		if m := re.FindString(readRepoFile(t, strings.Split(p, "/")...)); m != "" {
			t.Errorf("%s links a binary on a branch (%s); link /releases/latest", p, m)
		}
	}
}

// House typography on the author-language pages: no long dash outside <title>, no ellipsis
// character, no three-dot ellipsis. Scripts and styles are code, not prose.
func TestSiteAuthorPagesTypography(t *testing.T) {
	strip := regexp.MustCompile(`(?s)<script\b.*?</script>|<style\b.*?</style>|<title>.*?</title>`)
	for _, p := range authorPages {
		raw := readRepoFile(t, p)
		prose := strip.ReplaceAllString(raw, "")
		for _, bad := range []string{"—", "…", "..."} {
			if strings.Contains(prose, bad) {
				t.Errorf("%s: prose carries %q (house style: plain hyphen, '..')", p, bad)
			}
		}
		for _, m := range regexp.MustCompile(`(?s)<script\b.*?</script>`).FindAllString(raw, -1) {
			if strings.Contains(m, "—") {
				t.Errorf("%s: a script string carries a long dash", p)
			}
		}
	}
}

// SITE-STRUCTURE 0.3 section 2: a product that publishes a support route beyond its footer contact ships a
// Support page and links it from every page footer. The landings of the ten machine-translated locales sit in a
// folder, and the 404 page is served from any depth, so each reaches the page by the address that works there.
func TestSiteFooterLinksTheSupportPage(t *testing.T) {
	footerRe := regexp.MustCompile(`(?s)<footer class="site-footer">.*?</footer>`)
	for _, p := range append(sitePages(), "404.html") {
		footer := footerRe.FindString(readRepoFile(t, strings.Split(p, "/")...))
		want := `href="support.html"`
		switch {
		case p == "404.html":
			want = `href="` + siteBase + `support.html"`
		case strings.Contains(p, "/"):
			want = `href="../support.html"`
		}
		if !strings.Contains(footer, want) {
			t.Errorf("%s: the footer does not link the Support page (%s)", p, want)
		}
	}
}

// The Support page states its routes where the privacy page and the manual state them: the issue tracker, the
// one author contact, the diagnostics archive of the app (-report) and the extension's Copy diagnostics button.
func TestSiteSupportPageStatesItsRoutes(t *testing.T) {
	raw := readRepoFile(t, "support.html")
	for _, want := range []string{
		`https://github.com/SerZhyAle/doc-html-translate/issues`, `mailto:sza@ukr.net`, `<code>-report</code>`,
		`Send logs to the author`, `Copy diagnostics`, `docs.html#logs`, `docs.ru.html#logs`, `docs.uk.html#logs`,
	} {
		if !strings.Contains(raw, want) {
			t.Errorf("support.html lost %q", want)
		}
	}
	if strings.Contains(raw, `noindex`) {
		t.Error("support.html is marked noindex; a Support page is announced and indexed")
	}
}
