package htmlgen

import (
	"fmt"
	"html"
	"os"
	"path" // hrefs are URLs, not OS paths
	"path/filepath"
	"strings"

	"doc-html-translate/internal/appearance"
	"doc-html-translate/internal/epub"
	"doc-html-translate/internal/fsutil"
	"doc-html-translate/internal/i18n"
	"doc-html-translate/internal/logging"
)

// projectURL is the home page opened from the version link in the navbar.
const projectURL = "https://serzhyale.github.io/doc-html-translate/"

// NavInfo describes navigation links for a single chapter page.
type NavInfo struct {
	PrevHref     string // empty if first page
	NextHref     string // empty if last page
	IndexHref    string // relative path to index.html
	Title        string
	SourceName   string // original source file name, shown on the left of the bar
	Current      int
	Total        int
	BookKey      string   // stable per-book id for localStorage (reading position)
	BookmarkKey  string   // split-independent per-book id for localStorage (local bookmarks)
	SelfHref     string   // this page's href relative to the book root
	PageHrefs    []string // book-root URL paths of all spine pages in reading order
	SkippedPages []string // archive pages skipped on a single-surviving-page output (no separate TOC page)
}

// navBarCSS is the inline style for the sticky navigation bar. Colours come from the
// shared theme variables (readerCSS) so the bar follows the reading theme, matching the
// browser extension's viewer chrome. The sizes, the buttons and the groups are chromeUICSS.
const navBarCSS = `
<style id="dht-nav">
  .dht-navbar {
    position: sticky;
    top: 0;
    z-index: 9999;
    background: var(--dht-bar-bg);
    color: var(--dht-bar-fg);
    border-bottom: 1px solid var(--dht-border);
    display: flex;
    /* Every control of one visual line takes the line's height (BUTTONS 2.0 section 3 rule 4); the
       text spans centre themselves (chromeUICSS). */
    align-items: stretch;
    /* wrap, like the extension viewer's toolbar: at 200% browser zoom or in a narrow
       window the controls reflow onto a second line instead of running off the edge
       (WCAG 1.4.4 / 1.4.10 - text zoom must not cost content or function). */
    flex-wrap: wrap;
    gap: var(--dht-gap);
    padding: var(--dht-gap) var(--dht-pad);
    font-family: "Segoe UI", system-ui, Arial, sans-serif;
    font-size: var(--dht-fs);
  }
  .dht-navbar .nav-file {
    font-weight: 600;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    max-width: min(12ch, 10%);
  }
  .dht-navbar .nav-title {
    font-weight: 400;
    color: var(--dht-muted);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    max-width: min(14ch, 12%);
  }
  /* INPUT-PARITY 0.9 rule 1: truncated file name and book title are focusable and expand in full
     on keyboard focus (and hover), so sighted keyboard users never rely on a pointer tooltip. */
  .dht-navbar .nav-file:focus-visible, .dht-navbar .nav-file:focus, .dht-navbar .nav-file:hover,
  .dht-navbar .nav-title:focus-visible, .dht-navbar .nav-title:focus, .dht-navbar .nav-title:hover {
    max-width: 100%;
    white-space: normal;
    overflow: visible;
    text-overflow: clip;
    overflow-wrap: anywhere;
  }
  .dht-navbar .nav-turn a.dht-next { font-weight: 600; }
  html.dht-bar-collapsed .dht-navbar { display: none; }
  .dht-btn.dht-bar-expand {
    display: none;
    position: fixed;
    top: 4px;
    inset-inline-end: 8px;
    z-index: 9999;
    align-items: center;
    justify-content: center;
    box-sizing: border-box;
    min-width: var(--dht-tgt);
    min-height: var(--dht-tgt);
    padding: 0;
    background: var(--dht-bar-bg);
    color: var(--dht-bar-fg);
    border: 1px solid var(--dht-border);
    border-radius: var(--dht-radius);
    font-family: "Segoe UI", system-ui, Arial, sans-serif;
    font-size: var(--dht-fs);
    cursor: pointer;
  }
  html.dht-bar-collapsed .dht-bar-expand { display: inline-flex; }
  .dht-bar-expand:hover { border-color: var(--dht-accent); }
  .dht-bar-expand:focus-visible { outline: 2px solid var(--dht-accent); outline-offset: 2px; }
  @media print { .dht-bar-expand { display: none !important; } }
  /* Default comfortable reading column on multi-page chapter pages when the reader leaves
     Column width on Default, matching single-page mode (46em) without affecting .dht-navbar,
     image pages, or an explicit width choice (including Full width = none). */
  html:not([data-dht-width]) body > :where(:not(.dht-navbar, .dht-bar-expand, .dht-contents, .dht-toolbar, .pdf-page-scan, main.dht-single, section.dht-page, script, style)) {
    max-width: calc(46 * var(--dht-reader-scale, 1.75) * 1rem);
    margin-inline: auto;
  }
  img {
    max-height: 100vh;
    height: auto;
    width: auto;
    max-width: 100%;
    object-fit: contain;
  }
</style>
`

const navBarScript = `
<script id="dht-zoom-sync">//<![CDATA[
(function () {
	function hrefWithFitw(rawHref) {
		try {
			var url = new URL(rawHref, window.location.href);
			// The fit-width choice rides link rewriting so a
			// multi-file image book keeps its mode from page to page.
			url.searchParams.set("w", document.documentElement.classList.contains("dht-fitw") ? "1" : "0");
			return url.href;
		} catch (e) {
			return rawHref;
		}
	}

	// --- Fit width (image-page books, ticket 59) ---
	// Comic or scanned pages fill the window's width. The choice is per-session
	// (sessionStorage, plus the w parameter above) - never a persisted appearance setting.
	// The toggle button is revealed only where image pages exist (.pdf-page-scan,
	// section.dht-page); a text book never sees a control that would do nothing.
	function syncFitwWidth() {
		if (!document.documentElement.classList.contains("dht-fitw")) return;
		var w = document.documentElement.clientWidth || window.innerWidth || 0;
		if (w > 0) document.documentElement.style.setProperty("--dht-fitw", Math.floor(w) + "px");
	}

	function onReady(fn) {
		if (document.readyState === "loading") {
			document.addEventListener("DOMContentLoaded", fn, { once: true });
		} else {
			fn();
		}
	}

	function readFitw() {
		var params = new URLSearchParams(window.location.search);
		var fromQuery = params.get("w");
		if (fromQuery === "1") return true;
		if (fromQuery === "0") return false;
		try {
			return sessionStorage.getItem("dht_fitw") === "1";
		} catch (e) {
			return false;
		}
	}

	function applyFitw(on) {
		document.documentElement.classList.toggle("dht-fitw", on);
		if (on) {
			syncFitwWidth();
			if (window.requestAnimationFrame) {
				window.requestAnimationFrame(syncFitwWidth);
			}
		} else {
			document.documentElement.style.removeProperty("--dht-fitw");
		}
		try {
			sessionStorage.setItem("dht_fitw", on ? "1" : "0");
		} catch (e) {
			// ignore storage errors
		}
		var btn = document.getElementById("dht-fitw-toggle");
		if (btn) btn.setAttribute("aria-pressed", on ? "true" : "false");
		return on;
	}

	// An image carrying an OCR overlay is off limits: its plates are positioned in percent of
	// the .ocr-fig container, so the image must fill that container exactly (.ocr-fig>img is
	// width:100%, and the container's aspect-ratio already preserves the proportion this guard
	// exists to protect). Writing an inline width here beats that rule - the picture falls back
	// to its natural width while the container keeps the column's, and every plate lands off the
	// text by the difference. Measured on a 640 px scene in a 1216 px column: the plate moved
	// from x=48 to x=91 and grew from 405 px wide to 770.
	function hasOCROverlay(img) {
		return !!(img && img.closest && img.closest(".ocr-fig"));
	}

	// Keep image proportions when any script/style changes image height.
	function preserveImageProportion(img) {
		if (!img || hasOCROverlay(img)) return;

		function apply() {
			var nw = img.naturalWidth || 0;
			var nh = img.naturalHeight || 0;
			if (!nw || !nh) {
				return;
			}

			var hStyle = (img.style && img.style.height) ? img.style.height : "";
			var hAttr = img.getAttribute("height") || "";
			var explicitHeight =
				(hStyle && hStyle !== "auto") ||
				(hAttr && hAttr !== "auto");

			if (!explicitHeight) {
				// Default path: let browser preserve ratio naturally.
				img.style.width = "auto";
				return;
			}

			var renderedH = img.getBoundingClientRect().height;
			if (!renderedH || renderedH <= 0) {
				img.style.width = "auto";
				return;
			}

			var computedW = Math.round((renderedH * nw) / nh);
			if (computedW > 0) {
				img.style.width = String(computedW) + "px";
			}
		}

		if (img.complete) {
			apply();
		} else {
			img.addEventListener("load", apply, { once: true });
		}
	}

	function installImageAspectGuards() {
		var images = document.querySelectorAll("img");
		images.forEach(function (img) {
			if (hasOCROverlay(img)) return;
			preserveImageProportion(img);
			var observer = new MutationObserver(function () {
				preserveImageProportion(img);
			});
			observer.observe(img, {
				attributes: true,
				attributeFilter: ["style", "height", "width"]
			});
		});
	}

	function getIndexHref() {
		var indexLink = document.querySelector('.dht-navbar a[href*="index.html"]');
		if (!indexLink) return "";
		return indexLink.getAttribute("href") || "";
	}

	function isLegacyXHTMLHref(href) {
		return /\.xhtml?(?:[?#]|$)/i.test(href || "");
	}

	var fitw = applyFitw(readFitw());
	onReady(function () {
		installImageAspectGuards();
		syncFitwWidth();
		var fitwBtn = document.getElementById("dht-fitw-toggle");
		if (fitwBtn && document.querySelector(".pdf-page-scan, section.dht-page")) {
			fitwBtn.hidden = false;
			fitwBtn.addEventListener("click", function () {
				fitw = applyFitw(!fitw);
			});
		}
	});
	// A fit-width page tracks the window, not one measured moment.
	window.addEventListener("resize", function () {
		syncFitwWidth();
	});
	if (window.ResizeObserver) {
		new ResizeObserver(syncFitwWidth).observe(document.documentElement);
	}

	// Legacy guard: if a chapter .xhtml is opened directly, redirect to index.html.
	if (isLegacyXHTMLHref(window.location.pathname)) {
		var indexHref = getIndexHref();
		if (indexHref) {
			window.location.replace(hrefWithFitw(indexHref));
			return;
		}
	}

	var links = document.querySelectorAll(".dht-navbar a[href]");
	links.forEach(function (link) {
		link.addEventListener("click", function (event) {
			var rawHref = link.getAttribute("href");
			if (!rawHref) {
				return;
			}

			// Block direct chapter-to-chapter XHTML navigation in legacy folders.
			if (isLegacyXHTMLHref(rawHref)) {
				event.preventDefault();
				var idx = getIndexHref();
				if (idx) {
					window.location.href = hrefWithFitw(idx);
				}
				return;
			}

			link.setAttribute("href", hrefWithFitw(rawHref));
		});
	});

	// --- Edge-scroll auto-navigation ---
	// PageDown at bottom → next page; PageUp at top → prev page.
	// Wheel: 3 consecutive overflow ticks in same direction → navigate.
	(function () {
		var SCROLL_THRESHOLD = 3;
		var overflowCount = 0;
		var overflowDir = 0;

		function isAtBottom() {
			return Math.round(window.scrollY + window.innerHeight) >= document.documentElement.scrollHeight - 4;
		}
		function isAtTop() {
			return window.scrollY <= 4;
		}
		function tryNavigate(dir) {
			var actions = document.querySelector(".nav-actions");
			if (!actions) return;
			var link = actions.querySelector(dir > 0 ? ".dht-next" : ".dht-prev");
			if (link && !link.classList.contains("disabled")) {
				link.click();
			}
		}

		document.addEventListener("wheel", function (e) {
			if (e.ctrlKey) return;
			var dir = e.deltaY > 0 ? 1 : (e.deltaY < 0 ? -1 : 0);
			if (dir === 0) return;
			var atEdge = (dir > 0 && isAtBottom()) || (dir < 0 && isAtTop());
			if (atEdge) {
				if (dir === overflowDir) {
					overflowCount++;
				} else {
					overflowDir = dir;
					overflowCount = 1;
				}
				if (overflowCount >= SCROLL_THRESHOLD) {
					overflowCount = 0;
					tryNavigate(dir);
				}
			} else {
				overflowCount = 0;
				overflowDir = 0;
			}
		}, { passive: true });

		document.addEventListener("keydown", function (e) {
			if (e.ctrlKey || e.altKey || e.metaKey || e.repeat) return;
			// Never fight a focused control or an in-book link: with the focus anywhere but
			// the page itself - a navbar button, the search panel, a link mid-book - the
			// browser's own key behavior owns the event. This is the one keyboard handler
			// for page turning, shared with the accessibility pass's rules (ticket 57).
			var t = e.target;
			if (t && t !== document.body && t !== document.documentElement) return;
			// Shift extends a text selection with the arrows and PageUp/PageDown (INPUT-PARITY: a
			// modified key is the browser's); only Shift+Space, the native "page up", is ours.
			if (e.shiftKey && e.key !== " ") return;
			var dir = 0;
			if (e.key === "PageDown" || e.key === "ArrowDown" || e.key === "ArrowRight") dir = 1;
			else if (e.key === "PageUp" || e.key === "ArrowUp" || e.key === "ArrowLeft") dir = -1;
			else if (e.key === " ") dir = e.shiftKey ? -1 : 1;
			else return;
			// The arrows and the space bar turn pages exactly where PageUp and PageDown do:
			// at the edge, after their native scrolling has nothing left to move.
			if (dir > 0 && isAtBottom()) {
				e.preventDefault();
				tryNavigate(1);
			} else if (dir < 0 && isAtTop()) {
				e.preventDefault();
				tryNavigate(-1);
			}
		});
	})();
})();
//]]></script>
`

// PaletteStyleNames are this edition's names for the reader palette: the colour tokens are
// prefixed because the page is a book's own document, whose CSS may already use short names.
var PaletteStyleNames = appearance.PaletteNames{Prefix: "dht-", Attr: "data-dht-theme"}

// readerCSS styles the reading themes ([12]), the reader font variables (size + family), the
// command layer of the chrome (chromeUICSS), the thin reading-progress bar and the index-page
// toolbar ([14]). It is injected into <head> on both chapter pages and index.html. The four themes'
// colours come from internal/appearance, the one source the extension's viewer.css palette is
// generated from too - edit them there, not here (docs/PARITY.md "Reader theme palette"). The
// missing-picture handler travels with it, its script after the styles, so every page that carries
// the styles catches a failed picture from the first one on (missingimage.go).
var readerCSS = `
<style id="dht-reader-css">
` + appearance.PaletteCSS(PaletteStyleNames) + `
  :root {
    /* keep in step with DEFSZ in the reader script: this styles the page before that
       runs, so a mismatch shows as the text resizing under the reader on every load */
    --dht-reader-size:175%; --dht-reader-font:Georgia,"Times New Roman",serif;
  }
  html, body { background:var(--dht-bg) !important; color:var(--dht-fg) !important; }
  body { font-size:var(--dht-reader-size); font-family:var(--dht-reader-font); }
  body a { color:var(--dht-link); }
  /* A page that is nothing but a scan. The converter has already sized this box to the
     window (see pdf.pageScanBox: min of the image's own width, 96vw and its height in vh),
     so all that is left is to centre it out of the narrow text column it sits in - by
     shifting the box, not by widening the column, which would wreck the measure of a page
     that does have text. The image fills the box; with OCR on, .ocr-fig fills it instead
     and the image fills that, so the plates stay pinned to what they cover. */
  .pdf-page-scan { margin-left:50%; transform:translateX(-50%); }
  .pdf-page-scan img { display:block; width:100%; height:auto; max-height:none; margin:0; }

  @media (prefers-reduced-motion: reduce) {
    .dht-navbar *, .dht-toolbar * { animation:none !important; transition:none !important; }
    html { scroll-behavior:auto !important; }
  }
  .dht-progress { position:absolute; inset-inline-start:0; bottom:0; height:3px; width:0; background:var(--dht-accent); transition:width .12s linear; }
  /* Invisible hit band so the 3px visual bar is easy to hover without overlapping the navbar
     buttons above (--dht-gap is 8px at scale 1, 7px at scale 0.875). */
  .dht-progress::before { content:""; position:absolute; inset-inline:0; top:-4px; bottom:-6px; }
  /* The bar's readable companion (ticket 59): the same number as a tooltip on hover or on
     keyboard focus - the bar is a focusable progressbar - so it stays a 3px line. It drops
     below the sticky bar so it never covers navbar buttons or the focus ring, anchors to the
     bar's inline start so its place does not move with the width, and mirrors with the
     interface's direction. */
  .dht-progress-tip { display:none; position:absolute; top:calc(100% + 6px); inset-inline-start:8px;
    padding:2px 8px; border:1px solid var(--dht-border); border-radius:var(--dht-radius);
    background:var(--dht-bar-bg); color:var(--dht-bar-fg); font-size:var(--dht-fs-note); line-height:1.4;
    white-space:nowrap; pointer-events:none; }
  #dht-progress:hover .dht-progress-tip, #dht-progress:focus-visible .dht-progress-tip { display:block; }
  /* Reading comfort (ticket 59): line spacing and column width apply only once the reader
     picks one - the shipped measure differs by surface (46em single page, 1400px generated
     pages, a book's own styles), so no default is stamped on load. Both persist globally
     with the other appearance settings. Column width constrains and centres only the reading
     content, never body or .dht-navbar, so the sticky bar stays full width. On multipage
     chapters, --dht-width-col resolves em against body's scale (--dht-reader-scale * 1rem)
     so headings and prose share one column width instead of scaling with each element's em. */
  html[data-dht-leading] body { line-height:var(--dht-leading); }
  html[data-dht-width] body { max-width:none; }
  html[data-dht-width] main.dht-single,
  html[data-dht-width] section.dht-page { max-width:var(--dht-width); margin-inline:auto; }
  html[data-dht-width] body > :where(:not(.dht-navbar, .dht-bar-expand, .dht-contents, .dht-toolbar, .pdf-page-scan, main.dht-single, section.dht-page, script, style)) { max-width:var(--dht-width-col, var(--dht-width)); margin-inline:auto; }
  /* Fit width (ticket 59): an image-page book's pages span the window; --dht-fitw is the
     window width the resize listener keeps in sync. The overlay container
     fills whatever its section measures (width:100%), so plates stay pinned to the art. */
  html.dht-fitw main.dht-single:has(section.dht-page) { width:100%; max-width:none; margin-inline:0; padding-inline:0; box-sizing:border-box; }
  html.dht-fitw .pdf-page-scan { max-width:none; width:var(--dht-fitw, 100%) !important; box-sizing:border-box; }
  html.dht-fitw section.dht-page { max-width:none; width:100%; margin-inline:0; box-sizing:border-box; }
  /* The chrome's focus ring draws in the reading theme's accent: the browser default can
     disappear on the dark and night bars, and a keyboard reader must see where they are.
     Scoped to the chrome - the book's own links keep the author's styling. Lives in
     readerCSS, not navBarCSS, because index.html carries the toolbar without the navbar. */
  .dht-navbar :focus-visible, .dht-toolbar :focus-visible, .dht-search-panel :focus-visible {
    outline: 2px solid var(--dht-accent);
    outline-offset: 2px;
  }
` + chromeUICSS + missingImageCSS + missingPagesNoticeCSS + `
</style>
` + searchCSS + bookmarksCSS + missingImageScript

// readerMarker opens the reader script; its presence marks a page as already injected.
const readerMarker = `<script id="dht-reader">`

// readerScript emits the theme + reading-position controller injected into
// every page. On chapter pages (self != "") it restores and tracks scroll
// position and drives the progress bar; on index.html (self == "") it wires up
// the "Continue reading" link. The theme choice is global and lives in
// localStorage so it survives across sessions (unlike the fit-width sessionStorage).
func readerScript(bookKey, self string, idx, total int) string {
	return fmt.Sprintf(`
`+readerMarker+`//<![CDATA[
(function(){
	var BOOK = %s;
	var SELF = %s;
	var IDX = %d;
	var TOTAL = %d;
	var OCR_ON_D = %s, OCR_OFF_D = %s;
	var OCR_HIDE = %s, OCR_SHOW = %s;

	var THEME_KEY = "dht_theme", SIZE_KEY = "dht_fontsize", FAM_KEY = "dht_family";
	var FAMILIES = {
		serif: 'Georgia,"Times New Roman",serif',
		sans: '"Segoe UI",system-ui,Arial,sans-serif',
		mono: '"Cascadia Code",Consolas,monospace'
	};
	// DEFSZ is a percentage of the browser's own body size (16px unless the reader changed
	// it), so 175 lands on ~28px - matching the extension viewer's own default. It sits far
	// above 100 on purpose: this is a reading view, not a web page. MAXSZ has to stay well
	// clear of DEFSZ, or A+ would have nowhere to go.
	var MINSZ = 70, MAXSZ = 300, STEPSZ = 10, DEFSZ = 175;

	// Theme (dropdown, 4 themes; global, localStorage). The quick night-mode toggle swaps
	// between the reader's day family (light, sepia) and night family (dark, night),
	// remembering the last theme of each so a toggle round trip lands where it left. The
	// applied theme is mirrored in themeNow, so the toggle and its pressed state read what
	// is on screen even where storage throws.
	var DAY_KEY = "dht_theme_day", NIGHT_KEY = "dht_theme_night";
	function isNightTheme(t){ return t === "dark" || t === "night"; }
	function getTheme(){ try { return localStorage.getItem(THEME_KEY) || "light"; } catch(e){ return "light"; } }
	var themeNow = getTheme();
	function applyTheme(t){
		document.documentElement.setAttribute("data-dht-theme", t);
		var s = document.getElementById("dht-theme-sel");
		if (s && s.value !== t) s.value = t;
	}
	function setTheme(t){
		themeNow = t;
		try { localStorage.setItem(THEME_KEY, t); localStorage.setItem(isNightTheme(t) ? NIGHT_KEY : DAY_KEY, t); } catch(e){}
		applyTheme(t);
		syncNightBtn();
	}
	var nightBtn = document.getElementById("dht-night-toggle");
	function syncNightBtn(){
		if (nightBtn) nightBtn.setAttribute("aria-pressed", isNightTheme(themeNow) ? "true" : "false");
	}
	function lastFamilyTheme(night){
		try { return localStorage.getItem(night ? NIGHT_KEY : DAY_KEY) || ""; } catch(e){ return ""; }
	}
	applyTheme(themeNow);
	syncNightBtn();
	if (nightBtn) nightBtn.addEventListener("click", function(){
		var night = isNightTheme(themeNow);
		setTheme(lastFamilyTheme(!night) || (!night ? "night" : "light"));
	});
	var tsel = document.getElementById("dht-theme-sel");
	if (tsel) tsel.addEventListener("change", function(){ setTheme(tsel.value); });

	// Text size (A-/A+), scales the em-based content without touching images.
	function getSize(){ var n; try { n = parseInt(localStorage.getItem(SIZE_KEY), 10); } catch(e){} return (!n || Number.isNaN(n)) ? DEFSZ : n; }
	// persist only when the reader actually asked for a size. Writing it on every load
	// would stamp the current default into storage the first time any book is opened, and
	// a later change to DEFSZ could then never reach anyone who had ever read anything.
	function applySize(n, persist){
		if (n < MINSZ) n = MINSZ; if (n > MAXSZ) n = MAXSZ;
		document.documentElement.style.setProperty("--dht-reader-size", n + "%%");
		document.documentElement.style.setProperty("--dht-reader-scale", String(n / 100));
		if (persist) { try { localStorage.setItem(SIZE_KEY, String(n)); } catch(e){} }
		return n;
	}
	var sizeNow = applySize(getSize(), false);
	var dec = document.getElementById("dht-font-dec");
	if (dec) dec.addEventListener("click", function(){ sizeNow = applySize(sizeNow - STEPSZ, true); });
	var inc = document.getElementById("dht-font-inc");
	if (inc) inc.addEventListener("click", function(){ sizeNow = applySize(sizeNow + STEPSZ, true); });
	var rst = document.getElementById("dht-size-reset");
	if (rst) rst.addEventListener("click", function(){ sizeNow = applySize(DEFSZ, true); });

	// Line spacing and column width (ticket 59): global appearance choices, persisted like
	// the theme. Nothing is applied until the reader picks one - the shipped measure differs
	// by surface (46em single page, 1400px generated pages, a book's own styles), so no
	// default is stamped on load; "Default" hands the measure back to the surface.
	var LEAD_KEY = "dht_leading", WIDTH_KEY = "dht_width";
	function applyLeading(v){
		var root = document.documentElement;
		if (v) {
			root.setAttribute("data-dht-leading", "");
			root.style.setProperty("--dht-leading", v);
		} else {
			root.removeAttribute("data-dht-leading");
			root.style.removeProperty("--dht-leading");
		}
		var s = document.getElementById("dht-leading-sel");
		if (s && s.value !== v) s.value = v;
	}
	function applyWidth(v){
		var root = document.documentElement;
		if (v) {
			root.setAttribute("data-dht-width", "");
			root.style.setProperty("--dht-width", v);
			var m = /^(\d+(?:\.\d+)?)em$/.exec(v);
			root.style.setProperty("--dht-width-col", m ? ("calc(" + m[1] + " * var(--dht-reader-scale, 1.75) * 1rem)") : v);
		} else {
			root.removeAttribute("data-dht-width");
			root.style.removeProperty("--dht-width");
			root.style.removeProperty("--dht-width-col");
		}
		var s = document.getElementById("dht-width-sel");
		if (s && s.value !== v) s.value = v;
	}
	function readStored(k){ try { return localStorage.getItem(k) || ""; } catch(e){ return ""; } }
	function storeSetting(k, v){ try { localStorage.setItem(k, v); } catch(e){} }
	applyLeading(readStored(LEAD_KEY));
	applyWidth(readStored(WIDTH_KEY));
	var lsel = document.getElementById("dht-leading-sel");
	if (lsel) lsel.addEventListener("change", function(){ storeSetting(LEAD_KEY, lsel.value); applyLeading(lsel.value); });
	var wsel = document.getElementById("dht-width-sel");
	if (wsel) wsel.addEventListener("change", function(){ storeSetting(WIDTH_KEY, wsel.value); applyWidth(wsel.value); });

	// Collapsible reader toolbar (D2HTML-0284): global persistence in localStorage so small-screen
	// readers do not have to re-hide the bar on every chapter.
	var BAR_KEY = "dht_bar_collapsed";
	var barCollapse = document.getElementById("dht-bar-collapse");
	var barExpand = document.getElementById("dht-bar-expand");
	function applyBarCollapsed(collapsed){
		document.documentElement.classList.toggle("dht-bar-collapsed", !!collapsed);
		if (barCollapse) barCollapse.setAttribute("aria-expanded", collapsed ? "false" : "true");
		if (barExpand) barExpand.setAttribute("aria-expanded", collapsed ? "false" : "true");
	}
	applyBarCollapsed(readStored(BAR_KEY) === "1");
	if (barCollapse) barCollapse.addEventListener("click", function(){
		storeSetting(BAR_KEY, "1");
		applyBarCollapsed(true);
		if (barExpand) barExpand.focus();
	});
	if (barExpand) barExpand.addEventListener("click", function(){
		storeSetting(BAR_KEY, "0");
		applyBarCollapsed(false);
		if (barCollapse) barCollapse.focus();
	});

	// Font family (dropdown).
	function getFam(){ try { return localStorage.getItem(FAM_KEY) || "serif"; } catch(e){ return "serif"; } }
	function applyFam(f){
		document.documentElement.style.setProperty("--dht-reader-font", FAMILIES[f] || FAMILIES.serif);
		var s = document.getElementById("dht-family-sel");
		if (s && s.value !== f) s.value = f;
	}
	function setFam(f){ try { localStorage.setItem(FAM_KEY, f); } catch(e){} applyFam(f); }
	applyFam(getFam());
	var fsel = document.getElementById("dht-family-sel");
	if (fsel) fsel.addEventListener("change", function(){ setFam(fsel.value); });

	// OCR layer (toggle button). On a comic or a scan the plates cover the original
	// lettering, which is the point when translating but in the way when reading the art -
	// so the layer can be hidden without losing it. The control is only revealed on a page
	// that actually has plates. The choice is global (localStorage), like the theme: a
	// reader who wants the artwork wants it for the whole book.
	function onReady(fn){
		if (document.readyState === "loading") {
			document.addEventListener("DOMContentLoaded", fn, { once: true });
		} else {
			fn();
		}
	}
	var OCR_KEY = "dht_ocr";
	onReady(function(){
		var ocrBtn = document.getElementById("dht-ocr-toggle");
		if (ocrBtn && document.querySelector(".ocr-fig")) {
			ocrBtn.hidden = false;
			var getOCR = function(){ try { return localStorage.getItem(OCR_KEY) !== "off"; } catch(e){ return true; } };
			var ocrOn = getOCR();
			var ocrPath = ocrBtn.querySelector("path");
			var ocrCap = document.getElementById("dht-ocr-label");
			var applyOCR = function(on){
				document.documentElement.classList.toggle("dht-ocr-off", !on);
				var label = on ? OCR_HIDE : OCR_SHOW;
				ocrBtn.setAttribute("title", label);
				ocrBtn.setAttribute("aria-label", label);
				if (ocrCap) {
					ocrCap.textContent = label;
					ocrCap.setAttribute("data-reserve", on ? OCR_SHOW : OCR_HIDE);
				}
				if (ocrPath) ocrPath.setAttribute("d", on ? OCR_ON_D : OCR_OFF_D);
			};
			applyOCR(ocrOn);
			ocrBtn.addEventListener("click", function(){
				ocrOn = !ocrOn;
				try { localStorage.setItem(OCR_KEY, ocrOn ? "on" : "off"); } catch(e){}
				applyOCR(ocrOn);
			});
		}
	});

	// Pure image-page books (comics, standalone images) carry only section.dht-page entries and
	// OCR plates sized in cqw; prose typography controls (text size, font family, line spacing,
	// column width) have no effect on them and would otherwise crowd the bar onto an orphan row.
	onReady(function(){
		if (!document.querySelector("section.dht-page")) return;
		var root = document.querySelector("main.dht-single") || document.body;
		for (var c = root.firstElementChild; c; c = c.nextElementSibling) {
			if (c.matches("section.dht-page,hr.dht-page-sep,script,style,.dht-navbar,.dht-bar-expand,.dht-contents,.dht-toolbar")) continue;
			if (c.classList && c.classList.contains("dht-chapter") && c.querySelector("section.dht-page")) continue;
			return;
		}
		var dec = document.getElementById("dht-font-dec");
		if (dec && dec.parentElement && dec.parentElement.classList.contains("dht-group")) dec.parentElement.hidden = true;
		var fam = document.getElementById("dht-family-sel");
		if (fam) fam.hidden = true;
		["dht-leading-sel", "dht-width-sel"].forEach(function(id){
			var el = document.getElementById(id);
			if (el) {
				var wrap = el.closest(".dht-sel");
				if (wrap) wrap.hidden = true; else el.hidden = true;
			}
		});
	});

	// Page jump (image-page books only; the select is absent otherwise). Jumping is a plain
	// anchor scroll, and the box tracks the scroll so it always names the page on screen.
	onReady(function(){
		var psel = document.getElementById("dht-page-sel");
		if (psel) {
			psel.addEventListener("change", function(){
				var el = document.querySelector(psel.value);
				if (el) el.scrollIntoView();
			});
			var pages = document.querySelectorAll(".dht-page");
			if (pages.length) {
				var syncing = false;
				var syncSel = function(){
					syncing = false;
					// The page whose top is nearest above the viewport's is the one being read.
					var best = 0;
					for (var i = 0; i < pages.length; i++) {
						if (pages[i].getBoundingClientRect().top <= 80) best = i; else break;
					}
					var want = "#" + pages[best].id;
					if (pages[best].id && psel.value !== want) psel.value = want;
				};
				window.addEventListener("scroll", function(){
					if (syncing) return;
					syncing = true;
					window.requestAnimationFrame(syncSel);
				}, {passive: true});
				syncSel();
			}
		}
	});

	// The search and contents panels hang under the sticky bar, and the bar's height is however the
	// controls wrap: a narrow window or a long translation makes it two or three lines. The panels
	// read this height instead of assuming one line, so the bar never covers them (BUTTONS 2.0
	// section 4 rule 2: rows wrap, so nothing below them may sit at a fixed offset).
	var bar = document.querySelector(".dht-navbar");
	if (bar) {
		var syncBarHeight = function(){ document.documentElement.style.setProperty("--dht-bar-h", bar.offsetHeight + "px"); };
		syncBarHeight();
		if (window.ResizeObserver) new ResizeObserver(syncBarHeight).observe(bar);
		else window.addEventListener("resize", syncBarHeight);
	}

	var POS_KEY = "dht_pos:" + BOOK;
	function readPos(){ try { return JSON.parse(localStorage.getItem(POS_KEY) || "null"); } catch(e){ return null; } }
	function writePos(p){ try { localStorage.setItem(POS_KEY, JSON.stringify(p)); } catch(e){} }
	function frac(){
		var h = document.documentElement.scrollHeight - window.innerHeight;
		if (h <= 0) return 0;
		var f = window.scrollY / h;
		return f < 0 ? 0 : (f > 1 ? 1 : f);
	}
	function setBar(f){
		var bar = document.getElementById("dht-progress");
		if (!bar) return;
		var overall = TOTAL > 0 ? ((IDX - 1 + f) / TOTAL) : f;
		var pct = Math.round(overall * 100);
		bar.style.width = (overall * 100).toFixed(2) + "%%";
		// The number form of the bar: assistive tech reads aria-valuenow; sighted readers
		// get the same figure as a tooltip on hover or keyboard focus (ticket 59).
		bar.setAttribute("aria-valuenow", String(pct));
		var tip = document.getElementById("dht-progress-tip");
		if (tip) tip.textContent = pct + "%%";
	}

	if (SELF) {
		var saved = readPos();
		// A URL fragment is an explicit destination (a TOC entry, a footnote, a shared
		// link); the saved position only applies to a plain open of the page.
		if (!location.hash && saved && saved.href === SELF && typeof saved.frac === "number") {
			window.addEventListener("load", function(){
				var h = document.documentElement.scrollHeight - window.innerHeight;
				if (!location.hash && h > 0) window.scrollTo(0, saved.frac * h);
			});
		}
		var ticking = false;
		window.addEventListener("scroll", function(){
			if (ticking) return;
			ticking = true;
			window.requestAnimationFrame(function(){
				var f = frac();
				setBar(f);
				writePos({href: SELF, idx: IDX, frac: f});
				ticking = false;
			});
		}, {passive:true});
		setBar(frac());
	} else {
		var p = readPos();
		var cont = document.getElementById("dht-continue");
		// file:// pages share one storage origin, so only a relative href is trusted here.
		if (cont && p && typeof p.href === "string" && p.href && !/^[a-z][a-z0-9+.-]*:|^[\/\\]/i.test(p.href)) {
			cont.setAttribute("href", p.href);
			cont.style.display = "inline-flex";
		}
	}
})();
//]]></script>
`, jsString(bookKey), jsString(self), idx, total, jsString(glyphPath("view.text-layer")), jsString(glyphPath("view.text-layer--off")), jsString(i18n.S("Hide text")), jsString(i18n.S("Show text")))
}

// progressBarHTML is the reading-progress bar as both the chapter navbar and the single-page
// header emit it: a focusable progressbar whose number form (aria-valuenow, and the tooltip
// the readerCSS shows on hover or focus) the reader script keeps in step with the width.
func progressBarHTML() string {
	return fmt.Sprintf(`<div id="dht-progress" class="dht-progress" role="progressbar" tabindex="0" aria-label="%s" aria-valuemin="0" aria-valuemax="100" aria-valuenow="0"><span id="dht-progress-tip" class="dht-progress-tip" aria-hidden="true"></span></div>`,
		html.EscapeString(i18n.S("Reading progress")))
}

// buildNavBarHeaderHTML generates the navigation bar markup and reveal script (without trailing scripts).
func buildNavBarHeaderHTML(nav NavInfo) string {
	// Paging is media.previous / media.next - never nav.back / nav.forward, which leave a screen
	// (ICON-SET rule 2, the vocabulary's founding example). Glyph and name travel together and
	// are pinned by tests/iconography_test.go in all thirteen languages.
	labelPrev, labelNext, labelTOC := i18n.S("Previous page"), i18n.S("Next page"), i18n.S("Table of contents")
	glyphPrev, glyphNext := glyphSVG("media.previous"), glyphSVG("media.next")

	// A paging end with no page is an <a> without href: it names its state to assistive technology
	// (aria-disabled) and keeps its glyph. The glyph precedes the caption on both links
	// (BUTTONS 2.0 section 2 rule 4: glyphs precede captions at the reading start).
	prevLink := fmt.Sprintf(`<a class="disabled" aria-disabled="true">%s %s</a>`, glyphPrev, labelPrev)
	if nav.PrevHref != "" {
		prevLink = fmt.Sprintf(`<a class="dht-nav-link dht-prev" href="%s">%s %s</a>`, html.EscapeString(nav.PrevHref), glyphPrev, labelPrev)
	}

	nextLink := fmt.Sprintf(`<a class="disabled" aria-disabled="true">%s %s</a>`, glyphNext, labelNext)
	if nav.NextHref != "" {
		nextLink = fmt.Sprintf(`<a class="dht-nav-link dht-next" href="%s">%s %s</a>`, html.EscapeString(nav.NextHref), glyphNext, labelNext)
	}

	indexLink := fmt.Sprintf(`<a class="dht-nav-link" href="%s">%s %s</a>`, html.EscapeString(nav.IndexHref), glyphSVG("nav.contents"), labelTOC)
	info := fmt.Sprintf(`<span class="nav-info">%d / %d</span>`, nav.Current, nav.Total)

	var fileEl string
	if strings.TrimSpace(nav.SourceName) != "" {
		fileEl = fmt.Sprintf(`<span class="nav-file" tabindex="0">%s</span>`,
			html.EscapeString(nav.SourceName))
	}

	var titleEl string
	if strings.TrimSpace(nav.Title) != "" && !navTitleRedundant(nav.SourceName, nav.Title) {
		titleEl = fmt.Sprintf(`<span class="nav-title" tabindex="0">%s</span>`,
			html.EscapeString(nav.Title))
	}

	versionLink := fmt.Sprintf(
		`<a class="nav-version" href="%s" target="_blank" rel="noopener" title="%s">%s</a>`,
		projectURL, html.EscapeString(projectURL), html.EscapeString(versionLabel()))

	// prev/next are one group that flows with the other controls from the reading start; it is not
	// pinned to the far corner (BUTTONS 2.0 section 4 rule 2: spare space stays empty).
	turn := fmt.Sprintf(`<span class="nav-turn">%s%s</span>`, prevLink, nextLink)

	// The bar declares its own language and direction. <html lang> carries the *document's*
	// language - that is what makes Chrome offer "Translate page", the product's free flow - so
	// interface words in a different language must be attributed to themselves here, or the
	// detector can be pulled towards the chrome and the offer never appears.
	return fmt.Sprintf(`<div class="dht-navbar" lang="%s"%s>%s%s<div class="nav-actions">%s%s%s%s%s%s</div>%s</div>%s%s%s`,
		i18n.Language(), chromeDirAttr(),
		fileEl, titleEl, indexLink, jsOnlyHTML(readerControlsHTML()), versionLink, info, turn, jsOnlyHTML(barCollapseButtonHTML()), jsOnlyHTML(progressBarHTML()), jsOnlyHTML(barExpandButtonHTML()), jsRevealScript, missingPagesNoticeHTML(nav.SkippedPages))
}

func buildNavBarScriptsHTML(nav NavInfo) string {
	searchIndexHref := nav.IndexHref
	if nav.Total == 1 {
		searchIndexHref = ""
	}
	bmKey := nav.BookmarkKey
	if bmKey == "" {
		bmKey = nav.BookKey
	}
	return navBarScript +
		readerScript(nav.BookKey, nav.SelfHref, nav.Current, nav.Total) +
		searchScript(nav.BookKey, nav.SelfHref, searchIndexHref) +
		bookmarksScript(bmKey, nav.SelfHref, nav.IndexHref, nav.Current, nav.Total, nav.PageHrefs)
}

// navTitleRedundant reports whether title merely repeats sourceName or its file stem
// (for example "nyoka-comic-3pages.cbz" paired with "nyoka-comic-3pages", or a FileDO
// container "book.cbz.fd-sec" paired with "book"). Repeating it wastes navbar space.
func navTitleRedundant(sourceName, title string) bool {
	src := strings.TrimSpace(sourceName)
	t := strings.TrimSpace(title)
	if src == "" || t == "" {
		return false
	}
	if strings.EqualFold(t, src) {
		return true
	}
	ext := path.Ext(src)
	if ext == "" {
		return false
	}
	stem := strings.TrimSuffix(src, ext)
	if stem != "" && strings.EqualFold(t, stem) {
		return true
	}
	if strings.EqualFold(ext, ".fd-sec") && stem != "" {
		if innerExt := path.Ext(stem); innerExt != "" {
			innerStem := strings.TrimSuffix(stem, innerExt)
			if innerStem != "" && strings.EqualFold(t, innerStem) {
				return true
			}
		}
	}
	return false
}

// buildNavBarHTML generates the complete navigation bar HTML including trailing scripts.
func buildNavBarHTML(nav NavInfo) string {
	return buildNavBarHeaderHTML(nav) + buildNavBarScriptsHTML(nav)
}

func barCollapseButtonHTML() string {
	return iconButton("dht-bar-collapse", "nav.collapse", html.EscapeString(i18n.S("Hide toolbar")), ` aria-expanded="true"`)
}

func barExpandButtonHTML() string {
	label := html.EscapeString(i18n.S("Show toolbar"))
	return fmt.Sprintf(`<button id="dht-bar-expand" class="dht-btn dht-ico dht-bar-expand" type="button" lang="%s"%s aria-expanded="false" title="%[3]s" aria-label="%[3]s">%[4]s</button>`,
		i18n.Language(), chromeDirAttr(), label, glyphSVG("nav.expand"))
}

// jsOnlyHTML wraps controls that require JavaScript so readers with scripts disabled see no
// inert buttons, selects, or progress bars, while jsRevealScript unwraps them on load.
func jsOnlyHTML(inner string) string {
	return `<div class="dht-js-only" hidden><template>` + inner + `</template></div>`
}

const jsRevealScript = `<script id="dht-js-reveal">//<![CDATA[
(function(){
	document.documentElement.classList.add("dht-js");
	var nodes=document.querySelectorAll(".dht-js-only");
	for(var i=0;i<nodes.length;i++){
		var el=nodes[i],t=el.firstElementChild;
		if(el.classList.contains("dht-toolbar")){
			el.hidden=false;el.classList.remove("dht-js-only");
			if(t&&t.tagName==="TEMPLATE")t.replaceWith(t.content);
		}else if(t&&t.tagName==="TEMPLATE"){
			el.replaceWith(t.content);
		}else{
			el.hidden=false;el.classList.remove("dht-js-only");
		}
	}
})();
//]]></script>`

// chromeDirAttr returns ` dir="rtl"` for a right-to-left interface language, or "" otherwise.
// It applies to the chrome only: an Arabic *interface* over a left-to-right book must not
// mirror the book, so this never reaches the content area.
func chromeDirAttr() string {
	if i18n.IsRTL(i18n.Language()) {
		return ` dir="rtl"`
	}
	return ""
}

// chromeGroup wraps controls that belong together (one task) in a wrapping row. The group moves as
// one unit when it fits a line and wraps its own buttons when it is wider than the line (BUTTONS 2.0
// section 4 rule 3); it is plain layout, not a toolbar - the bar stays an ordinary Tab row.
func chromeGroup(parts ...string) string {
	return `<div class="dht-group">` + strings.Join(parts, "") + `</div>`
}

// iconButton is a glyph-only command button: the meaning's drawing, and the meaning's localized name
// as its tooltip and its accessible name (ICON-RENDER rule 8); under @media (pointer: coarse), CSS
// reveals title as a visible touch caption via ::after (BUTTONS 2.3 section 9 D1). state is the
// attribute run a toggle carries (aria-pressed, hidden) with its leading space, "" for a command.
func iconButton(id, glyph, name, state string) string {
	return fmt.Sprintf(`<button id="%[1]s" class="dht-btn dht-ico" type="button"%[2]s title="%[3]s" aria-label="%[3]s">%[4]s</button>`,
		id, state, name, glyphSVG(glyph))
}

// readerControlsHTML returns the shared reader controls (text size, toggles, font and measure
// selects, search) used identically in the chapter navbar, the single-page header and the index
// toolbar, so both the generated HTML and the browser extension expose the same operations. They
// travel in task groups: text size, the toggles, the appearance selects and the search.
func readerControlsHTML() string {
	titleFont, titleTheme := i18n.S("Font"), i18n.S("Theme")
	tLight, tSepia := i18n.S("Light"), i18n.S("Sepia")
	tDark, tNight := i18n.S("Dark"), i18n.S("Night")
	fSerif, fSans, fMono := i18n.S("Serif"), i18n.S("Sans"), i18n.S("Mono")
	titleLeading := i18n.S("Line spacing")
	titleWidth := i18n.S("Column width")
	tDefault := i18n.S("Default")
	tNarrow, tNormal := i18n.S("Narrow"), i18n.S("Normal")
	tWide, tFull := i18n.S("Wide"), i18n.S("Full width")
	titleFitw := i18n.S("Fit width")
	hideText := html.EscapeString(i18n.S("Hide text"))
	showText := html.EscapeString(i18n.S("Show text"))
	// Each glyph-only button draws its vocabulary meaning (action.text-smaller / -larger,
	// app.night-mode, action.reset) and carries that meaning's localized name as its accessible
	// name (ICON-RENDER rule 8). The OCR toggle carries a visible swapping caption ("Hide text"
	// / "Show text") with matching title/aria-label, width reserve and glyph state
	// (view.text-layer / view.text-layer--off), and no aria-pressed (matching the extension's
	// in-page OCR bar and standalone OCR page). It is rendered on every page but hides itself
	// when the page carries no plates (see the reader script), so the chrome stays identical
	// across editions and a text book never shows a control that would do nothing. The theme
	// select shows app.theme once; its choices are words, never the sun or the moon of other
	// meanings. Fit width draws no glyph: the vocabulary names no such meaning, and a private
	// picture is not an option (ICON-SET rule 5), so it is a word-only button - text-only is
	// permitted for a command without a recognisable meaning (BUTTONS 2.0 section 2 rule 1).
	// Spacing steps and width steps are shared constants on both editions (docs/PARITY.md).
	textSize := chromeGroup(
		iconButton("dht-font-dec", "action.text-smaller", i18n.S("Smaller text"), ""),
		iconButton("dht-font-inc", "action.text-larger", i18n.S("Larger text"), ""),
		iconButton("dht-size-reset", "action.reset", i18n.S("Reset text size"), ""))
	toggles := chromeGroup(
		iconButton("dht-night-toggle", "app.night-mode", i18n.S("Night mode"), ` aria-pressed="false"`),
		fmt.Sprintf(`<button id="dht-ocr-toggle" class="dht-btn" type="button" hidden title="%[1]s" aria-label="%[1]s">%[2]s <span id="dht-ocr-label" class="dht-cap" data-reserve="%[3]s">%[1]s</span></button>`,
			hideText, glyphSVG("view.text-layer"), showText),
		fmt.Sprintf(`<button id="dht-fitw-toggle" class="dht-btn" type="button" hidden aria-pressed="false" title="%[1]s" aria-label="%[1]s">%[1]s</button>`, titleFitw))
	selects := chromeGroup(
		fmt.Sprintf(`<select id="dht-family-sel" title="%[1]s" aria-label="%[1]s"><option value="serif">%[2]s</option><option value="sans">%[3]s</option><option value="mono">%[4]s</option></select>`,
			titleFont, fSerif, fSans, fMono),
		fmt.Sprintf(`<span class="dht-sel"><label for="dht-leading-sel" class="dht-sel-label">%[1]s</label><select id="dht-leading-sel" title="%[1]s" aria-label="%[1]s"><option value="">%[2]s</option><option>1.4</option><option>1.6</option><option>1.9</option><option>2.2</option></select></span>`,
			html.EscapeString(titleLeading), tDefault),
		fmt.Sprintf(`<span class="dht-sel"><label for="dht-width-sel" class="dht-sel-label">%[1]s</label><select id="dht-width-sel" title="%[1]s" aria-label="%[1]s"><option value="">%[2]s</option><option value="36em">%[3]s</option><option value="46em">%[4]s</option><option value="64em">%[5]s</option><option value="none">%[6]s</option></select></span>`,
			html.EscapeString(titleWidth), tDefault, tNarrow, tNormal, tWide, tFull),
		fmt.Sprintf(`<span class="dht-sel">%[1]s<select id="dht-theme-sel" title="%[2]s" aria-label="%[2]s"><option value="light">%[3]s</option><option value="sepia">%[4]s</option><option value="dark">%[5]s</option><option value="night">%[6]s</option></select></span>`,
			glyphSVG("app.theme"), titleTheme, tLight, tSepia, tDark, tNight))
	return textSize + toggles + selects + chromeGroup(searchControlsHTML(), bookmarksControlsHTML())
}

// missingPagesNoticeCSS styles the localized notice shown when pages inside a
// readable archive were skipped. Uses only reading-theme variables so all four
// themes and RTL chrome work without hard-coded palette colours.
const missingPagesNoticeCSS = `
  .dht-missing-pages {
    box-sizing: border-box;
    width: 95%;
    max-width: 1400px;
    margin: 1em auto;
    padding: 0.75em 1em;
    border: 1px solid var(--dht-border);
    border-inline-start: 4px solid var(--dht-accent);
    border-radius: var(--dht-radius, 4px);
    background: var(--dht-bar-bg);
    color: var(--dht-bar-fg);
    font-family: "Segoe UI", system-ui, Arial, sans-serif;
    font-size: 0.9rem;
    line-height: 1.45;
  }
  .dht-missing-pages p { margin: 0; }
  .dht-missing-pages ul { margin: 0.4em 0 0; padding-inline-start: 1.4em; }
  .dht-missing-pages li { margin: 0.15em 0; overflow-wrap: anywhere; }
  html[data-dht-width] body > .dht-missing-pages,
  html:not([data-dht-width]) body > .dht-missing-pages { max-width: 1400px; }
`

// missingPagesNoticeHTML renders a visible localized notice naming skipped pages
// with the chrome's own lang/dir (keeping the document's <html lang> untouched).
func missingPagesNoticeHTML(skipped []string) string {
	if len(skipped) == 0 {
		return ""
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, `<aside class="dht-missing-pages" role="note" lang="%s"%s>`,
		html.EscapeString(i18n.Language()), chromeDirAttr())
	fmt.Fprintf(&sb, `<p>%s</p><ul>`,
		html.EscapeString(i18n.S("Missing pages (%d): these pages were unreadable, incomplete, or too large and were skipped.", len(skipped))))
	for _, name := range skipped {
		fmt.Fprintf(&sb, `<li><bdi dir="auto">%s</bdi></li>`, html.EscapeString(name))
	}
	sb.WriteString("</ul></aside>\n")
	return sb.String()
}

// versionLabel formats the running app version for display in the navbar.
// Numeric calendar versions are prefixed with "v"; "dev" and the like are shown as-is.
func versionLabel() string {
	v := strings.TrimSpace(logging.AppVersion)
	if v == "" {
		v = "dev"
	}
	if v != "dev" && !strings.HasPrefix(v, "v") {
		v = "v" + v
	}
	return v
}

// InjectNavBars adds a sticky navigation bar to all spine HTML files.
// It inserts CSS into <head> and the nav bar right after <body>.
// sourceName is the original input file name, shown on the left of the bar.
func InjectNavBars(book *epub.Book, outputDir, sourceName string) error {
	spineHrefs := book.SpineHrefs()
	total := len(spineHrefs)
	if total == 0 {
		return nil
	}
	WriteFavicon(outputDir)
	bookKey := readerKey(book)
	bmKey := bookmarkKey(book)

	// Build full href paths (with BasePath prefix)
	fullHrefs := make([]string, total)
	urlFullHrefs := make([]string, total)
	for i, href := range spineHrefs {
		if book.BasePath != "" && book.BasePath != "." {
			fullHrefs[i] = book.BasePath + "/" + href
		} else {
			fullHrefs[i] = href
		}
		urlFullHrefs[i] = epub.URLPath(fullHrefs[i])
	}

	for i, href := range fullHrefs {
		filePath := filepath.Join(outputDir, filepath.FromSlash(href))

		// Calculate relative paths from this file's directory to siblings and index
		thisDir := filepath.Dir(href)

		var prevRel, nextRel string
		if i > 0 {
			prevRel = epub.URLPath(relativePath(thisDir, fullHrefs[i-1]))
		}
		if i < total-1 {
			nextRel = epub.URLPath(relativePath(thisDir, fullHrefs[i+1]))
		}
		indexRel := relativePath(thisDir, "index.html")

		nav := NavInfo{
			PrevHref:     prevRel,
			NextHref:     nextRel,
			IndexHref:    indexRel,
			Title:        book.Title,
			SourceName:   sourceName,
			Current:      i + 1,
			Total:        total,
			BookKey:      bookKey,
			BookmarkKey:  bmKey,
			SelfHref:     urlFullHrefs[i],
			PageHrefs:    urlFullHrefs,
			SkippedPages: singlePageSkipped(total, book.SkippedPages),
		}

		if err := injectNavIntoFile(filePath, nav); err != nil {
			// Best-effort: warn and continue
			logging.Errorf("WARNING: navbar inject skip %s: %v\n", href, err)
		}
	}

	return nil
}

func singlePageSkipped(total int, skipped []string) []string {
	if total == 1 && len(skipped) > 0 {
		return skipped
	}
	return nil
}

// injectNavIntoFile reads an HTML file, injects the navbar CSS and HTML.
func injectNavIntoFile(filePath string, nav NavInfo) error {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return err
	}

	content := string(data)
	// A spine may list one file twice. A second pass would stack a second bar and run the
	// navbar and reader scripts twice, so a page that already carries the reader is done.
	if strings.Contains(content, readerMarker) {
		return nil
	}
	navHeader := buildNavBarHeaderHTML(nav)
	navScripts := buildNavBarScriptsHTML(nav)

	content = enrichChapterTitle(content, nav.Title)

	// Inject the tab icon + CSS before </head>. The icon lives at the output root, so the
	// link is relative to this page's own depth.
	if idx := indexASCIIFold(content, "</head>"); idx >= 0 {
		icon := ""
		if !containsGeneratedFavicon(content, path.Dir(nav.SelfHref)) {
			icon = faviconLink(path.Dir(nav.SelfHref))
		}
		content = content[:idx] + icon + navBarCSS + readerCSS + content[idx:]
	}

	// Inject navbar header after <body> (or <body ...>) and scripts before </body>.
	bodyIdx := findBodyTagEnd(content)
	if bodyIdx >= 0 {
		content = content[:bodyIdx] + navHeader + content[bodyIdx:]
		afterHeader := bodyIdx + len(navHeader)
		if closeBody := lastIndexASCIIFold(content, "</body>"); closeBody >= afterHeader {
			content = content[:closeBody] + navScripts + content[closeBody:]
		} else {
			content = content[:afterHeader] + navScripts + content[afterHeader:]
		}
	}

	return fsutil.WriteFile(filePath, []byte(content), 0o644)
}

// enrichChapterTitle appends the book title to a chapter page's <head><title> when it is
// not already present (for example "II" -> "II - Le Fantôme de l'Opéra"), or sets it when
// the <title> is empty or absent. Only inspects <head> so embedded <svg><title> is untouched.
func enrichChapterTitle(content, bookTitle string) string {
	bookTitle = strings.Join(strings.Fields(bookTitle), " ")
	if bookTitle == "" {
		return content
	}
	headEnd := indexASCIIFold(content, "</head>")
	if headEnd < 0 {
		return content
	}
	headStart := indexASCIIFold(content[:headEnd], "<head")
	if headStart < 0 {
		headStart = 0
	}
	head := content[headStart:headEnd]

	// Locate <title> (or <title ...>) inside <head>.
	searchFrom := 0
	for {
		rel := indexASCIIFold(head[searchFrom:], "<title")
		if rel < 0 {
			// No <title> in <head>; insert one before </head>.
			return content[:headEnd] + "<title>" + html.EscapeString(bookTitle) + "</title>" + content[headEnd:]
		}
		tagStart := searchFrom + rel
		afterName := tagStart + len("<title")
		if afterName < len(head) && head[afterName] != '>' && head[afterName] != ' ' && head[afterName] != '\t' && head[afterName] != '\n' && head[afterName] != '\r' {
			searchFrom = afterName
			continue
		}
		gtRel := strings.IndexByte(head[afterName:], '>')
		if gtRel < 0 {
			return content
		}
		innerStart := afterName + gtRel + 1
		closeRel := indexASCIIFold(head[innerStart:], "</title>")
		if closeRel < 0 {
			return content
		}
		innerEnd := innerStart + closeRel
		existing := strings.Join(strings.Fields(html.UnescapeString(head[innerStart:innerEnd])), " ")
		var nextTitle string
		switch {
		case existing == "":
			nextTitle = bookTitle
		case strings.Contains(strings.ToLower(existing), strings.ToLower(bookTitle)):
			return content
		default:
			nextTitle = existing + " - " + bookTitle
		}
		absStart := headStart + innerStart
		absEnd := headStart + innerEnd
		return content[:absStart] + html.EscapeString(nextTitle) + content[absEnd:]
	}
}

// findBodyTagEnd finds the position right after the <body...> tag.
func findBodyTagEnd(content string) int {
	bodyStart := indexASCIIFold(content, "<body")
	if bodyStart < 0 {
		return -1
	}
	// Find the closing > of the <body> tag
	closeIdx := strings.Index(content[bodyStart:], ">")
	if closeIdx < 0 {
		return -1
	}
	return bodyStart + closeIdx + 1
}

// relativePath computes a relative URL path from fromDir to target.
// Both use forward slashes (URL convention).
func relativePath(fromDir, target string) string {
	// Normalize to forward slashes
	fromDir = strings.ReplaceAll(fromDir, "\\", "/")
	target = strings.ReplaceAll(target, "\\", "/")

	if fromDir == "." || fromDir == "" {
		return target
	}

	fromParts := strings.Split(fromDir, "/")
	targetDir := filepath.Dir(target)
	targetDir = strings.ReplaceAll(targetDir, "\\", "/")
	targetBase := filepath.Base(target)

	targetParts := strings.Split(targetDir, "/")
	if targetDir == "." || targetDir == "" {
		targetParts = nil
	}

	// Find common prefix length
	common := 0
	for common < len(fromParts) && common < len(targetParts) && fromParts[common] == targetParts[common] {
		common++
	}

	// Build relative path: go up from fromDir, then down to target
	var parts []string
	for i := common; i < len(fromParts); i++ {
		parts = append(parts, "..")
	}
	for i := common; i < len(targetParts); i++ {
		parts = append(parts, targetParts[i])
	}
	parts = append(parts, targetBase)

	return strings.Join(parts, "/")
}
