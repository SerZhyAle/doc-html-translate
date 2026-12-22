# Documents -> translatable HTML (browser extension)

A Chromium MV3 extension that opens **PDF, EPUB, MOBI, AZW3, FB2, RTF, TXT, Markdown, local HTML and
CBZ/CBT comics** and re-renders them as clean, semantic HTML so the browser's built-in **Translate page**
works on them for free (no API key, no invoice, no catch). Spin-off of [doc-html-translate](../README.md);
it ports that app's format extractors to run in-browser - PDF.js for PDF, a native unzip + DOM pipeline
for EPUB, hand-ported readers for TXT/RTF/FB2/HTML, the vendored `marked` for Markdown, and the vendored
`foliate-js` for MOBI/AZW3 (replacing the desktop's Calibre dependency). Comic archives open page by page
with each page's speech-bubble text recognized (OCR) and overlaid as translatable text; **CBR and CB7 are
desktop-app only** - a browser has no RAR/7z decoder, so those show a "use the desktop app" notice.

It also does **image OCR**: right-click a picture ("OCR & translate this image"), right-click an ordinary
web page ("OCR every image on this page"), open a standalone image file from the popup, or turn on "Use
OCR for images" for PDFs/EPUBs - the extension recognizes the text baked into the picture and lays it over
the image as real text, so the browser's **Translate page** reaches that too. The whole-page form does it
**without leaving the page**: a webcomic or a scanned archive keeps its layout, its links and its reading
order, and the recognized words sit on top of the art where they belong. English is bundled; more
languages download on demand. If you clear the extension's browser storage, download the language
again in the extension's OCR language settings.

**Available now on the [Chrome Web Store](https://chromewebstore.google.com/detail/nmcckamdocainafmmompkbmelkpbnmic) and on [Edge Add-ons](https://microsoftedge.microsoft.com/addons/detail/document-page-translator/anokfnnfiboaccbbpfkdaphejnkkhajh)**. You can also load it unpacked from this folder (see below). This extension is one of several forms of the same project - the desktop CLI/GUI, the Microsoft Store app, and this extension; see [Editions](../README.md#editions).

The make-or-break decision for PDF (per the PDF extension design notes):
reflow to flowing `<p>` / `<h2>` text, **not** the PDF.js canvas + text-layer overlay. The overlay
leaves the original glyphs under transform-scaled spans, which native translate doubles/garbles. Clean
reflow loses exact layout but yields a DOM the browser translates perfectly.

EPUB is simpler, for once: its content is *already* semantic XHTML, so there is no reflow heuristic. The work is
unzipping the archive (native `DecompressionStream`, no dependency), following the OPF spine in reading
order, sanitizing each chapter (drop scripts/styles, strip inline styles and event handlers), rewriting
its images to `blob:` URLs and its internal links to in-page anchors, and reading the authored TOC
(EPUB3 `nav.xhtml` or EPUB2 `toc.ncx`). All chapters are combined into one scrollable document so native
translate sees the whole book at once.

## Parity with the desktop app

This extension re-implements the desktop app's Go logic in JavaScript - there is no shared code, so the
two drift unless kept in sync deliberately. The canonical map of which JS module ports which Go file,
the invariants that must stay identical (theme palette, PDF reflow constants, EPUB TOC rules, OCR
download host / language catalog / CSS classes, defaults) and the intentional differences live in
**[../docs/PARITY.md](../docs/PARITY.md)**. Read it before changing ported logic; the per-file "ported
from" notes below are a pointer, not the source of truth.

**Interface languages.** Both editions ship the same 13: `en ru uk de it es fr pt ar hi bn ur zh`
(`_locales/zh_CN` for Chinese, per Chrome's naming). The default follows the browser; the options page
has an explicit override. `ar` and `ur` mirror the **chrome only** - the rendered document keeps its own
`lang` and direction, because carrying the interface language on the document would stop Chrome offering
"Translate page", which is the whole point of the extension. `test/i18n.test.mjs` guards the key sets.

**Settings transfer.** Options offers Export settings, Import settings and Reset settings. The JSON
file contains the extension's documented options, including both site lists and the interface-language
choice. It excludes document content, addresses read, OCR output, diagnostics and reading positions.
Reader text size, font, spacing, width and the last day/night choices stay in the browser profile.
Import checks the file format, version and every field before replacing options, then reports the
changed fields. Reset and an import that would overwrite settings ask in the extension's own dialog (Cancel first)
and restore or apply the documented defaults and browser language selection; the file (format version 2) also carries
the interface size, text size, controls and interface theme and the remembered page and groups. Copy diagnostics preserves the summary as JSON. Review diagnostics shows the same summary before sharing or downloading a ZIP. Both actions are on the About page. The same place has *Keep a detailed log for problem reports*, off by default: while on, warnings, errors and the main steps are kept on the device (no document names, addresses shortened to the site name) and go into the ZIP; switching it off deletes them.

## Layout

```text
manifest.json          MV3 manifest (+ "commands": the keyboard shortcuts)
src/
  background.js        service worker: declarativeNetRequest interception + on/off toggle + "open original",
                       keyboard commands, and the toolbar badge
  badge.js             the toolbar icon's per-tab state (job counts / off / error), owned by the worker
  intercept.js         the URL shapes interception agrees on - the DNR patterns, shared with the popup
                       and the command handler
  viewer.html/.js/.css viewer (the redirect target); detectFormat routes to the right reader -> renderBook
  viewer-answers.js    the answers of the viewer's notices, offers and export card: one button builder (glyph before the
                       caption), one wrapping row, at most one primary per surface (BUTTONS 2.0, ticket 119)
  missing-image.js     a document picture that fails to load: content.image and its alt text in its place, from one
                       capture-phase error listener (ICON-EXTERNAL section 13 F, ticket 122)
  reflow.js            PDF paragraph/heading heuristics ported from internal/pdf/extract.go
  toc.js               PDF outline -> nested TOC, ported from internal/pdf/toc.go
  epub.js              EPUB: unzip + OPF/spine + nav/NCX TOC + chapter sanitize, ported from internal/epub
  txt.js rtf.js html.js md.js fb2.js  ported readers for TXT / RTF / local HTML / Markdown / FB2
  ebook.js             MOBI + AZW3 (KF8) via vendored foliate-js (replaces the desktop's Calibre)
  comic.js             CBZ (zip) + CBT (tar) comics: natural page order, entry filter, lazy inflate; CBR/CB7 declined
  sanitize.js          shared HTML -> safe id-namespaced fragment for the new formats
  url-policy.js        link/resource URL rules, name removal, id namespacing with its references, remote-content parking
  site-host.js         the viewer's ?file= parameter, and which site the popup's per-site switch acts on
  export-html.js       the "save as HTML" shell: script-free content policy, image encoding, and the completeness plan (partial vs prepare-all) behind the export
  lang.js              source-language detection -> <html lang>
  i18n.js              interface language: t()/uiLang()/applyI18n(); stored override first, browser second
  popup.html/.js/.css  toolbar task panel: global + per-site checkboxes + "Use OCR for images" + language downloads;
                       reflects the active tab (a supported document gets a one-click open)
  options.html/.js/.css the options tab: a rail of six pages (general, ocr, sites, data, interface, about) and a pane;
                       options-nav.js (rail, drawer, page and viewport memory), options-data.js (settings file, reset and
                       import in the product's own dialog), options-about.js + product-inventory.js (About: links, resource
                       index, related products, diagnostics - nothing is requested on open)
  ui-sizing.css, ui-components.css, ui-boot.js, ui-profile.js, ui-settings.js, ui-help.js, ui-dialog.js, ui-groups.js,
  options-store.js     the pages' shared interface layer (ticket 119, slice X1): one token resolver (size, text, controls
                       profile, theme), the buttons / checkbox rows / groups / dialog, option-local help, and the stored options
                       and remembered page + groups (the separate `uiState` key); docs/PARITY.md and docs/UI_PROFILE.md
                       describe them
  ocr-lang.js          OCR languages: bundled English, on-demand download + IndexedDB cache
  ocr-lang-ui.js       the OCR-language picker the popup and the options page both render, with the
                       inline download-failure message and its retry
  ocr-overlay.js/.css  shared OCR unit: recognize -> opaque translatable plates over the image
  ocr-plates.js        the plate half of that unit: block geometry -> plate specs -> DOM + runtime fit
  ocr.html/.js/.css    standalone page for the right-click "OCR & translate this image" action
  page-ocr.js          whole-page OCR broker (in the service worker): intent, queue, host lifecycle
  page-agent.js        whole-page OCR inside the reader's document: finds pictures, draws/keeps plates
  page-overlay.css     anchoring for those plates + the reader's control bar (the pages' tokens and sizes, isolated from the page)
  ocr-host.html/.js    where the engine runs for a whole-page run - offscreen document, or an
                       extension-origin frame on browsers older than that API
  pdf-images.js        pull raster images out of a PDF page (embedded XObjects + scanned-page raster)
vendor/                pdfjs-dist + tesseract/ + marked + foliate/ (mobi.js) + fflate - generated, git-ignored
icons/                 16/32/48/128
test/                  node:test unit tests for the pure modules (reflow/toc/lang + epub unzip/path + i18n)
_locales/<code>/       interface strings for 13 languages (Chrome names the Chinese directory zh_CN)
build.mjs              `stamp` (date-time version), `vendor` (sync pdfjs) and `zip` (store package)
```

## Develop

```sh
npm install        # pulls pdfjs-dist + tesseract.js / tesseract.js-core (dev dependencies)
npm run vendor     # copies pdfjs + the Tesseract engine and eng.traineddata into vendor/ (run once after install)
npm run stamp      # sets manifest.json + package.json version to the date-time (yy.MMdd.HHmm) - run before reloading unpacked to see which build you're testing
npm test           # unit-tests the pure modules (no browser needed)
npm run appearance # regenerates the OCR overlay + theme palette regions of ocr-overlay.css / viewer.css from ../internal/appearance (zip refuses a stale region)
npm run build      # stamp + appearance + vendor + zip -> dist/ (store-ready; on a store tag, the version the tag names)
npm run zip        # only zip (uses the current version)
```

`vendor/` is generated and git-ignored; run `npm run vendor` before loading the extension. The version
is a **date-time stamp** (`yy.MMdd.HHmm`, same scheme as the desktop `build.ps1`) - it shows in the popup
and options footer and in `chrome://extensions`, so you can tell which build is loaded. `npm run build`
re-stamps automatically; for local unpacked testing run `npm run stamp` then reload the extension. A store
build stamps the version its `ext-cws-v` / `ext-edge-v` tag names instead ([PUBLISHING.md](PUBLISHING.md)).

## Load unpacked (Chrome / Edge)

1. Go to `chrome://extensions` (or `edge://extensions`), enable **Developer mode**.
2. **Load unpacked** -> select this `extension/` folder.
3. For local PDFs / EPUBs you have two options:
   - **Easiest / most robust:** open `chrome-extension://<id>/src/viewer.html` and click **Open file**
     to pick a PDF or EPUB from the OS dialog. This needs no toggle and no host access, and - because the
     file path never appears in any URL - it is immune to URL-based content blockers (a common cause of an
     `ERR_BLOCKED_BY_CLIENT` on the viewer page).
   - **Auto-intercept:** open the extension's **Details** and turn on **Allow access to file URLs**, then
     open a `file://...pdf` or `file://...epub` directly and it redirects to the viewer.

## Manual acceptance (the spec's gates - need a real browser)

The pure heuristics are covered by `npm test`. The end-to-end gates are manual:

- **Step 1 (PoC gate).** Open `chrome-extension://<id>/src/viewer.html?file=<pdf-url>` directly on a few
  text PDFs. Run **Translate page**. The whole document - including text that was off-screen at load -
  must translate with no doubled, overlapping, or scaled text. This de-risks the whole project.
- **Step 2 (interception).** Open any web or local `*.pdf` or `*.epub`; the viewer should auto-load.
  Toggle the extension off in the popup and confirm the native PDF viewer / EPUB download returns. Use
  **Original PDF** in the toolbar to open the untouched PDF in the native viewer without turning the
  extension off (EPUB has no native viewer, so that button is hidden for EPUBs).
- **Step 3 (reflow quality).** Paragraphs, headings, and the TOC should read comparably to the desktop
  app on the same PDFs.
- **Step 4 (reading UX).** Change font size/family/theme, jump pages, watch progress on a large PDF.
- **Step 5 (hardening).** Large, corrupt, password-protected, and scanned PDFs each give a correct
  result or a clear fallback (no crashes/hangs). Scanned PDFs show a "little or no text" notice that
  points back to the desktop OCR flow.
- **Step 6 (chunked rendering).** On a PDF of more than `PAGE_CHUNK` (50) pages: the status bar
  settles on "Pages 1-50 of N" instead of rendering the whole book, and scrolling to page 48 loads
  the next 50 without a jump or a flicker. Then the part that pays for the whole design: run
  **Translate page** while sitting on page 10, scroll past 48, and confirm the newly appended pages
  arrive translated and the existing translation survives. Jump to a far page via the page box and
  the TOC - both must land on real text, not an empty section. Finally "&#8595; HTML" must ask what
  the file would hold ("pages 1-50 of N"), offer the named partial export and **Prepare all pages**,
  and - after preparing - save the whole book and say "Saved - complete, all N pages".
- **Step 7 (content security).** A Markdown file with `[x](javascript:alert(1))`, saved with "&#8595; HTML"
  and opened from disk, does nothing on click. An EPUB with a remote image makes no request (DevTools
  Network) until **Load them**. A Markdown footnote link scrolls to its note. `https://site/viewer?file=a.pdf`
  is not intercepted. Run "OCR every image on this page" on three different sites (one with a strict
  content policy) - the web-accessible surface is now only `viewer.html`, `ocr-host.html` and
  `ocr-plates.js`, and page OCR must still work. A page that frames `ocr.html` gets nothing.

## Translate text in images (OCR)

Text baked into images (scanned pages, comics, screenshots) is invisible to the browser translator. The
extension can OCR it **on-device** (Tesseract, bundled) and lay the recognized text over the image as
real, translatable HTML, so one **Translate page** covers pictures too. Ways in:

- **Any web image:** right-click -> **OCR & translate this image**. Opens a new tab, OCRs the image,
  overlays the text, and sets `<html lang>` so the browser offers Translate page.
- **Every image on a page at once:** right-click anywhere on an ordinary web page ->
  **OCR every image on this page**. The page itself is not rebuilt or replaced: the plates are drawn
  over the pictures in the page you are already on, so links still navigate, scripts still run and the
  reading order is the one the site laid out. Pictures are read one at a time, starting from what is on
  screen, and a control bar in the corner shows progress and offers **Stop**, **Hide text**,
  **Select text** (plates are click-through until you ask for them, so a comic whose panels are links
  keeps working), **Scan new pictures** for anything the page loaded later, and **Remove**, which puts
  the page back exactly as it was. The plates are real text, so the browser's find reaches them and
  **Translate page** translates them along with the rest of the page. The recognizer itself runs
  outside the page - some sites' security policies refuse to run it inside, and where that happens the
  bar says so instead of quietly producing nothing.
- **Save a page's media file to translate it elsewhere:** right-click a picture, a video, a player or
  just the page -> **Save media file for translation**. The extension saves the item you clicked; if
  you clicked beside it, the file the frame shows by itself (an image or a video opened directly), or
  else the largest file of the frame - by the size the browser measured, or estimated from the
  picture's pixels or the video's length. Any file type is saved as it is, under the file's own name,
  into the browser's download folder. No extra permission is asked for: a page of the extension opens
  beside your tab, reads the file with the access the extension already has and hands it to the
  browser, then closes itself. A streamed video (a `blob:` address) cannot be saved this way.
- **A local image file:** click **Open file** in the viewer (or *Open a document..* in the popup) and pick
  a PNG / JPEG / GIF / BMP / WebP / JPEG XL (.jxl). It is OCR'd on open regardless of the *Use OCR for images* toggle -
  opening a bare image is itself the request to read its text. There is deliberately **no** file-type
  association for images (unlike PDF/EPUB), so opening an image URL never hijacks it - only the explicit
  Open file / right-click paths OCR images.
- **PDFs / EPUBs:** turn on **Use OCR for images** (in the toolbar popup, next to *Open file*, or in
  Options). Images are OCR'd lazily as they scroll into view; an "OCR: done/total" counter shows progress
  so a picture-heavy document never looks frozen.

**English is bundled** and works fully offline. Other languages (Russian, Ukrainian, Japanese, ..) are
optional: they download on demand from the tessdata_fast host and cache locally for reuse - the only new
network access, and only when you click **Download**. See `store/PRIVACY.md`.

## Remote content

A document can point at images on the internet - a cover on a CDN, or a one-pixel tracker that tells its
author the book was opened. The viewer **blocks those by default**: the image keeps a dashed placeholder
and a notice above the document offers **Load them** (this document) or **Always load remote content**.
The same switch is in the options page ("Load remote images in documents"). Images inside the file
itself (EPUB, MOBI, FB2, comics) are never affected.

Links keep only `http`, `https`, `mailto`, `tel` and in-document targets; anything else (`javascript:`,
`data:`, `file:` ..) becomes plain text. A file saved with "&#8595; HTML" carries its own content policy
that forbids script, so it stays inert when opened from disk, outside the extension.

## Toolbar badge and keyboard shortcuts

The toolbar icon mirrors what the extension is doing, so a conversion or an OCR pass running in a
background tab stays visible without opening the popup. The badge is per tab and derived only from
what the extension already knows (job counts it is told, and the interception options) - never from
the content of unrelated pages:

| Badge | Meaning |
| --- | --- |
| `..` (blue) | A document is downloading or being parsed; the job has nothing to count yet. |
| `3/7` (blue) | Progress of a job that counts: pages rendered, or images OCR'd. |
| `✓` (green) | The job finished; clears itself after a few seconds, or on the next navigation. |
| `!` (red) | The last job failed (a document that would not load or run). Clears on the next navigation or the next document. |
| `off` (grey) | Reflow is switched off for this tab's site under the active site mode; its documents open as usual. |
| *(none)* | Nothing happening on this tab. |

Two keyboard shortcuts are built in (change them in the browser's own
`chrome://extensions/shortcuts`):

- **Alt+Shift+O** - open the current document in the reader. On a document tab this is the popup's
  one-click open; on any other page it opens the viewer's empty state with its file picker. It never
  converts silently.
- **Alt+Shift+L** - turn reflow on or off for the current site, the popup's "On this site" switch
  without the popup. A no-op on browser pages (there is no site) and while interception is globally
  off (there is nothing to toggle per site).

## Resume reading

Reopen a document you read here and the viewer offers **Continue reading** - the page and the exact
spot where you stopped, not a rough fraction, so images that load late or a changed text size do not
move you away from the saved content. **Start over** clears the saved place instead, and the reading
begins from the top.

The place is kept per document in the browser profile's local extension storage, keyed by the file's
name, size, title and length - two different files that show the same title never trade places, and
nothing about your documents or reading history is ever sent anywhere. A link that names a section
directly (a `#fragment` in the URL) opens there, not at the saved place; the saved place is offered
only on a plain reopen. The oldest of the last 100 documents falls off the list.

## Saving the document

The toolbar's second download, "&#8595; HTML", saves the current on-screen view as one self-contained
`.html` - text, images, OCR plates, and the translation if you ran the browser's "Translate page".
What the file holds is stated before and after the save:

- A document that is fully on screen (most formats, a short PDF, a comic you have scrolled through)
  saves straight away, and the status bar says so: "Saved - complete, all N pages" (or "the complete
  document" for formats without pages).
- A long PDF renders 100 pages at a time and a comic inflates its pages as you scroll, so the export
  asks first: it names the extent ("pages 1-100 of 150"), and offers either **Export partial** - the
  pages reached, honestly labeled partial in the file-confirmation message - or **Prepare all pages**.
  Preparation renders and recognizes the rest right here in the viewer, exactly as scrolling there
  would, one page at a time with a **Stop** button; when it finishes, the complete file saves itself.
  A document too large to prepare safely (over 1000 remaining pages, or a complete file the tab cannot
  hold) says so instead of offering it.
- A stopped preparation writes no file and labels nothing complete - export again afterwards and you
  get exactly what is on screen.

## Known limitations

- Interception matches the **request URL path** (`*.pdf` / `*.epub`), so files served without a matching
  extension in the path aren't auto-intercepted (open them via **Open file** in the viewer), and a
  `.pdf` inside a query string (`viewer?file=a.pdf`) is left to the site. DNR can't see the response
  Content-Type before the request; when a document URL answers with a web page (a sign-in wall), the
  viewer says so and offers **Open original**.
- On install the extension opens its options once, on the **Image OCR** page, because a fresh install runs on the
  defaults (image OCR and automatic interception off). An update or a browser start never opens it.
- Automatic interception is off on a fresh install. After enabling it, **Site mode** in Options chooses
  **All sites except disabled sites** (the default) or **Only listed sites**. Both lists are preserved
  when switching modes; the popup shows the active mode and the current site's membership. In only
  listed sites mode, an empty list intercepts nothing. A listed domain also covers its subdomains.
  Local `file://` documents have no website to list, so their existing interception rule applies in
  either mode when global automatic interception is enabled.
- The popup's **On this site** switch controls the active mode's list. In all-sites mode it leaves a
  site's documents alone; in only listed sites mode it adds or removes that site. This applies wherever
  a site's documents are served from: a
  document on the site itself, and one on another host (a CDN) that a page of the site links to. On the
  viewer's own tab the switch names, and acts on, the site the shown document came from. A URL typed
  into the address bar has no page that opened it, so only its own host counts there.
- PDF.js text extraction is weaker than Poppler on ligatures / non-standard font maps (same caveat the
  desktop app notes for its pure-Go reader - exotic fonts remain a humbling experience).
- Scanned/image-only PDFs are out of scope (OCR); the viewer detects them and offers the original.
- EPUB: the viewer applies its own clean reading CSS and drops author stylesheets/inline styles, so
  heavily designed books lose their exact layout (by design - that is what makes them translate cleanly).
  ZIP64 archives are not supported (vanishingly rare for EPUB). DRM-protected EPUBs cannot be read.
- MOBI/AZW3 are parsed in-browser by the vendored `foliate-js` (no Calibre needed); DRM-protected Kindle
  files cannot be read (same as the desktop app). TXT/RTF/Markdown/FB2/HTML are opened via the file picker
  (or, for FB2/RTF, a `*.fb2` / `*.rtf` URL); plain `.txt`/`.html` pages are left to the browser.
- Comics: **CBZ (zip) and CBT (tar) only**. Pages load and OCR lazily as you scroll (OCR is forced on, since
  a comic has no text layer); page order is the archive's natural filename order. **CBR (RAR) and CB7 (7z)
  are declined** with a "use the desktop app" notice - a browser cannot decode RAR/7z. ZIP64 CBZs are not
  supported (same as EPUB).
- Input limits (the desktop app's numbers, see [docs/PARITY.md](../docs/PARITY.md) "Input limits"): an
  EPUB or CBZ/CBT is checked from its listing before anything is inflated and refused, with a notice
  naming the limit, above **20000 entries** or **4 GB** unpacked in total. A single EPUB file over
  **100 MB**, or a comic page over **200 MB**, is skipped by name; an entry that inflates past the size
  its listing declares is dropped rather than inflated in full. A TXT, Markdown, FB2, RTF or HTML document
  over **100 MB** is refused with the same notice before it is parsed. The desktop's image pixel budget has no
  counterpart here: the browser decodes images itself.
- Firefox and mobile are out of scope (different PDF + interception story).
- With OCR **off**, the viewer is text-extraction only (`getTextContent()`) and never rasterizes pages.
  OCR (Tesseract) uses WebAssembly, and scanned-PDF OCR rasterizes the page, so the manifest sets
  `"content_security_policy": { "extension_pages": "script-src 'self' 'wasm-unsafe-eval'; object-src 'self'" }`
  (`minimum_chrome_version` is 105, comfortably >= 103).
- OCR accuracy depends on image quality and the chosen language; stylized/vertical text may recognize
  imperfectly. Text is grouped by the engine's blocks, not by detected speech bubbles.
- Whole-page OCR answers for `<img>` elements only - a picture painted as a CSS background, into a
  `<canvas>` or by WebGL, and a video frame, are all out of scope, as are pictures inside a
  cross-origin frame. Pictures under about 96 px on a side are skipped as icons and sprites. The layer
  is not kept across a reload: it is a thing you ask for on the page in front of you, and **Remove**
  or a refresh takes it away. On a site whose security policy refuses an extension frame and a browser
  too old for an offscreen document, the run cannot start at all and says so - the single-image
  right-click path still works there, because it runs in a tab of the extension's own.

## Store packaging & publishing

`npm run zip` produces a minimal-permission, store-ready ZIP. The extension is **published on the
[Chrome Web Store](https://chromewebstore.google.com/detail/nmcckamdocainafmmompkbmelkpbnmic)** and
**[Edge Add-ons](https://microsoftedge.microsoft.com/addons/detail/document-page-translator/anokfnnfiboaccbbpfkdaphejnkkhajh)**. Listing copy and review-form answers live in
`store/LISTING.md`, the hosted privacy policy in `store/PRIVACY.md`
(served as `extension-privacy.html`), and the release/automation steps in [`PUBLISHING.md`](PUBLISHING.md).
Selling point for the listing: everything runs locally; only the browser's own translate touches the
network, and even that waits until you ask.

JPEG XL pictures use the packaged @jsquash/jxl decoder locally, then PNG for display, OCR and HTML export. Standalone pictures, EPUB resources, comic pages and embedded data/blob pictures are supported. Transparency is retained; animated JPEG XL uses its first displayed frame. Run `node build.mjs vendor-jxl` after installing dependencies to prepare only this codec, or use the full `npm run vendor` workflow.
