# Cross-edition parity

Ticket 92 (2026-10-04), `OCR-PIPELINE` 1.9: both editions retain repaired transcripts,
type heights, confidence and token counts alongside each cluster's source line boxes.
Screen and grey sweep merging partitions partly duplicated candidates into covered and
uncovered line runs at the existing 0.20 union-overlap threshold; missing line association
keeps the conservative block fallback. Additions enter the existing engine column order.
Identical, stronger transcripts may corroborate a contained narrower line box when the
removed width exceeds one type/line height; accepted text is never rewritten. Drawn line
bounds use retained word unions rather than an inflated engine line header.

Mask bounds expand by their existing pad and clamp to the image; stripes keep source
coordinates relative to the expanded bounds, use square corners, and compensate for a
runtime lift. Each fit restores the original stripe positions. Multi-line ragged-right
copy aligns left only when left-edge spread is at most half the font basis and right-edge
spread exceeds it. Neither script direction nor a source font is inferred. Font and
recognition confidence constants stay unchanged. Both editions' regression tests cover
missing tails, duplicate refusal, source order, corroborated boxes and drawable masks.

The single source of truth for what must stay identical across the project's editions, what is
intentionally different, and how to keep them from drifting. **If you add or change a user-facing
feature, read this file first and update it.**

Why this file exists: the app ships as two independent codebases that do **not** share code - a Go
desktop app (CLI / GUI / MSIX Store) and a JavaScript browser extension. Logic is ported from Go to JS
by hand, so shared constants and heuristics drift silently unless they are pinned here. See the
[Editions](../README.md#editions) section for the user-facing framing.

> Convention: this file is the *reference* (the invariants and the map). The actionable backlog of
> open gaps lives in the parity ticket `DEV/plan/2026-07-01_cross-edition-parity.md` (never committed; open gaps are tickets in `DEV/plan/`).
> When a gap is closed, update both.

## Editions and codebases

| Edition | Codebase | Language | Entry point |
|---|---|---|---|
| CLI (`doc-html-translate.exe`) | shared Go | Go | [`cmd/doc-html-translate/main.go`](../cmd/doc-html-translate/main.go) |
| GUI (`doc-html-ui.exe`) | shared Go (shells out to CLI) | Go + HTML | [`cmd/doc-html-ui/main.go`](../cmd/doc-html-ui/main.go), [`ui.html`](../cmd/doc-html-ui/ui.html) |
| Microsoft Store app (MSIX) | same Go GUI + CLI, packaged | Go | [`publishing/msix/README.md`](../publishing/msix/README.md) |
| Browser extension | independent JS | JavaScript (MV3) | [`extension/src/`](../extension/src/) |
| Website / docs | static | HTML | GitHub Pages |

The CLI, GUI and MSIX app are one codebase (the GUI drives the CLI), so parity work is really
**Go (all three) vs the JS extension**, plus **CLI vs GUI** for the settings surface.

## The port map (Go <-> JS)

Each JS module re-implements the named Go code. A change to one side is a change to the other.

| Capability | Go | JS (extension) |
|---|---|---|
| PDF paragraph/heading reflow | [`internal/pdf/extract.go`](../internal/pdf/extract.go) (`rowsToText`, `classifyBlock`, `isLigaturesArtifact`) | [`extension/src/reflow.js`](../extension/src/reflow.js) |
| PDF outline -> TOC | [`internal/pdf/toc.go`](../internal/pdf/toc.go) | [`extension/src/toc.js`](../extension/src/toc.js) |
| PDF page images: selection, MRC composition, same-shape dedupe | [`internal/pdf/images.go`](../internal/pdf/images.go) (`selectPageImages`, `sameShapeRaster`), [`internal/pdf/mrc.go`](../internal/pdf/mrc.go) (`mrcPair`, `writeMRCComposite`) | [`extension/src/pdf-images.js`](../extension/src/pdf-images.js) (`needsPageComposite`, `dedupeSameShape`, `sameShapeRaster`) |
| EPUB unzip + OPF/spine + sanitize + TOC | [`internal/epub/`](../internal/epub/) (`epub.go`, `toc.go`) | [`extension/src/epub.js`](../extension/src/epub.js) |
| EPUB chapter normalization (XHTML syntax, cover SVG, charset) | [`internal/epub/normalize.go`](../internal/epub/normalize.go) (`xhtmlToHTMLSyntax`, `rewriteCoverSVGs`), [`charset.go`](../internal/epub/charset.go) (`decodeToUTF8`) | [`extension/src/epub-normalize.js`](../extension/src/epub-normalize.js) (`xhtmlToHtmlSyntax`, `coverSvgImage`), [`charset.js`](../extension/src/charset.js) (`decodeChapter`) |
| Plain text -> paragraphs/pages | [`internal/txt/`](../internal/txt/) | [`extension/src/txt.js`](../extension/src/txt.js) |
| Plain text: source-encoding decode | [`internal/txt/extract.go`](../internal/txt/extract.go) (`decodeText`) | [`extension/src/txt.js`](../extension/src/txt.js) (`decodeText`) |
| RTF reader + code-page decode | [`internal/rtf/`](../internal/rtf/) | [`extension/src/rtf.js`](../extension/src/rtf.js) |
| Markdown -> HTML | [`internal/md/`](../internal/md/) (`goldmark`) | [`extension/src/md.js`](../extension/src/md.js) (vendored `marked`) |
| FB2 XML -> sections/TOC | [`internal/fb2/`](../internal/fb2/) | [`extension/src/fb2.js`](../extension/src/fb2.js) |
| HTML `<body>` extract | [`internal/htmlconv/`](../internal/htmlconv/) | [`extension/src/html.js`](../extension/src/html.js) |
| HTML input charset | [`internal/htmlconv/extract.go`](../internal/htmlconv/extract.go) (`parseDocument`) | [`extension/src/charset.js`](../extension/src/charset.js) (`decodeHtml`) |
| MOBI / AZW3 (KF8) | [`internal/mobi/`](../internal/mobi/) (built-in pure-Go MOBI6/KF8 parser; optional non-DRM Calibre fallback) | [`extension/src/ebook.js`](../extension/src/ebook.js) (vendored `foliate-js`) |
| JPEG XL decode and PNG normalization | [`internal/jxl/`](../internal/jxl/), [`internal/img/`](../internal/img/) | [`extension/src/jxl.js`](../extension/src/jxl.js) |
| Comic archive -> page book | [`internal/comic/`](../internal/comic/) (CBZ/CBT stdlib; CB7 via `bodgit/sevenzip` BSD-3-Clause; CBR via `nwaples/rardecode/v2` BSD-2-Clause; optional 7-Zip fallback) | [`extension/src/comic.js`](../extension/src/comic.js) (CBZ/CBT only; CBR/CB7 declined) |
| Comic natural page order + entry filter | [`internal/comic/natural.go`](../internal/comic/natural.go), `extract.go` (`isPageEntry`) | [`extension/src/comic.js`](../extension/src/comic.js) (`naturalCompare`, `isPageEntry`) |
| Comic forced-OCR decision | [`internal/pipeline/pipeline.go`](../internal/pipeline/pipeline.go) (`comic.IsComic` -> `forceOCR`) | [`extension/src/viewer.js`](../extension/src/viewer.js) (`loadComicData` -> `registerImagesForOcr(.., true)`) |
| FileDO secret file (.fd-sec) unwrap | [`internal/fdsec/`](../internal/fdsec/) (decrypted by FileDO - the copy carried in the x64 packages, else an installed one; the run unwraps first and converts the inner type) | (none - desktop-only by design, see Intentional divergences) |
| Input limits (archive listing budget, per-entry caps, capped inflation) | [`internal/limits/`](../internal/limits/) (+ `internal/epub` `maxEntryBytes`, `internal/comic` `maxPageBytes`) | [`extension/src/limits.js`](../extension/src/limits.js) |
| HTML sanitize -> fragment | (EPUB-only in Go: `epub.go` normalize) | [`extension/src/sanitize.js`](../extension/src/sanitize.js) |
| OCR overlay (recognize -> plates) | [`internal/ocr/overlay.go`](../internal/ocr/overlay.go), `tesseract.go` | [`extension/src/ocr-overlay.js`](../extension/src/ocr-overlay.js) (recognition) + [`ocr-plates.js`](../extension/src/ocr-plates.js) (plates) + `ocr-overlay.css` (overlay rules generated from `internal/appearance`) |
| OCR line clustering + text filter | [`internal/ocr/tesseract.go`](../internal/ocr/tesseract.go), [`text.go`](../internal/ocr/text.go) (`isTranslatable`) | [`extension/src/ocr-cluster.js`](../extension/src/ocr-cluster.js), [`ocr-text.js`](../extension/src/ocr-text.js) (`isTranslatable`) |
| Save a web page's media file for translation | (none - extension-only by design, see Intentional divergences) | [`extension/src/media-save.js`](../extension/src/media-save.js) (menu action, frame scan, download naming) |
| Whole-page OCR on a live web page | (none - extension-only by design, see Intentional divergences) | [`extension/src/page-ocr.js`](../extension/src/page-ocr.js) (broker), [`page-agent.js`](../extension/src/page-agent.js) (in-page), [`ocr-host.js`](../extension/src/ocr-host.js) (engine host) |
| OCR halftone-screen detection (rescue rung, additive line sweep) | [`internal/ocr/screen.go`](../internal/ocr/screen.go) (`screenPitch`, `mergeScreenBlocks`, `refineAcceptedBoxes`) | [`extension/src/ocr-screen.js`](../extension/src/ocr-screen.js) (`screenPitch`, `mergeScreenBlocks`, `refineAcceptedBoxes`) |
| OCR plate concealment mode (fill / reconstruct / mask) | [`internal/ocr/conceal.go`](../internal/ocr/conceal.go) (`measureRing`, `decideMode`, `plateBackground`) | [`extension/src/ocr-conceal.js`](../extension/src/ocr-conceal.js) (`measureRing`, `decideMode`, `plateBackground`) |
| OCR language manager | [`internal/ocr/tessdata.go`](../internal/ocr/tessdata.go) | [`extension/src/ocr-lang.js`](../extension/src/ocr-lang.js) |
| Reader chrome (themes, fonts, controls) | [`internal/htmlgen/navbar.go`](../internal/htmlgen/navbar.go) (`readerCSS`, `readerScript`), [`chromecss.go`](../internal/htmlgen/chromecss.go) (`chromeUICSS`: sizes, buttons, groups) | [`extension/src/viewer.css`](../extension/src/viewer.css), [`viewer.js`](../extension/src/viewer.js), [`viewer.html`](../extension/src/viewer.html) |
| Local bookmarks (per-book panel, sorting, fallback) | [`internal/htmlgen/bookmarks.go`](../internal/htmlgen/bookmarks.go), [`reader_key.go`](../internal/htmlgen/reader_key.go) (`BookmarkKey`) | [`extension/src/bookmarks.js`](../extension/src/bookmarks.js), [`viewer.html`](../extension/src/viewer.html), [`viewer.css`](../extension/src/viewer.css) |
| Vocabulary glyphs (`ICON-SET`) | [`internal/htmlgen/glyphs.go`](../internal/htmlgen/glyphs.go) (`Glyphs`, `glyphSVG`) | [`extension/src/glyphs.js`](../extension/src/glyphs.js) (`GLYPHS`, `glyph`, `applyGlyphs`) |
| Missing document picture (stand-in, ICON-EXTERNAL 13 F) | [`internal/htmlgen/missingimage.go`](../internal/htmlgen/missingimage.go) | [`extension/src/missing-image.js`](../extension/src/missing-image.js) (`installMissingImageFallback`) |
| Source-language detection | [`internal/textutil/lang.go`](../internal/textutil/lang.go) (`DominantScript`, `DeclarationContradicted` - the guard half only; Go declares only a stated language, see "Declared source language") | [`extension/src/lang.js`](../extension/src/lang.js) |
| Declared-language tag | [`internal/textutil/lang.go`](../internal/textutil/lang.go) (`NormalizeLangTag`) | [`extension/src/lang.js`](../extension/src/lang.js) (`normalizeLangTag`) |
| Settings / options surface | [`internal/config/flags.go`](../internal/config/flags.go), [`ui.html`](../cmd/doc-html-ui/ui.html) | [`popup.js`](../extension/src/popup.js), [`options.js`](../extension/src/options.js), [`background.js`](../extension/src/background.js) |

## Shared invariants (MUST stay identical on both sides)

These are duplicated across codebases, mostly with no shared source. Changing a value on one side
without the other is a bug. Each row cites the two places that must agree.

Every section below opens with a **Guard** line: `Guarded by` names the test that fails when the two
sides part, `Prose only` means nothing but this document holds them together - being right there is
currently luck, and the line names what a future ticket would have to pin. The marks were derived from
the test files (`tests/*_test.go`, `extension/test/*.test.mjs`) on 2026-09-24; a one-sided unit test
does not count, only a check that reads both editions or a single source both derive from.

### Shared appearance (OCR overlay unit, reader theme palette)

**Guard:** Guarded by `TestAppearanceRolesMatchSource`, `TestAppearanceNoRoleDeclaredOutsideSource` and
`TestAppearanceComparatorDetectsDrift` ([`tests/appearance_parity_test.go`](../tests/appearance_parity_test.go)).

The one invariant here that is **not duplicated**: the OCR overlay's container, image and plate roles and
the four reader themes are written once, in
[`internal/appearance/appearance.json`](../internal/appearance/appearance.json), and both editions derive
their CSS from it. The desktop app builds it at run time
([`internal/appearance`](../internal/appearance/appearance.go) `OverlayCSS` / `PaletteCSS`, called by
`overlay.go` and `navbar.go`) and still inlines it into every page; the extension generates it into marked
regions of `ocr-overlay.css` and `viewer.css` ([`gen-appearance.mjs`](../extension/scripts/gen-appearance.mjs),
`npm run appearance`, checked before every package). **Neither edition's copy may be edited by hand** -
change `internal/appearance/appearance.json` and regenerate. See its [README](../internal/appearance/README.md).

The gate compares every declaration of every role and theme on both sides against the source, keyed on
the role or theme, never on a selector or custom-property name, so naming stays per-edition and outside
the comparison. A declaration one side has and the other lacks fails and names the property, the role and
the side missing it - the hairline `box-shadow` ring that shipped on the extension's plate only is the
case it was built from. A difference is legal only when the source's `divergences` list names it with a
reason; that list is what the gate reads, and an entry that licenses a declaration but matches nothing
fails too. It also fails on a rule outside the derived path - outside the generated regions, or anywhere
in the desktop Go sources - that targets a role selector or declares a palette colour.

The first full run (2026-09-24) found one equivalence case and resolved it rather than listing it: the
image role's reset guard (`margin:0; max-height:none`) sat on the role in the desktop app but in the
extension's reader stylesheet only, so the standalone OCR page relied on a browser default. It is on the
role now, on both sides; the viewer's `#content img` reset skips the overlay image instead of being
overridden. The viewer's spacing of the container in its reading column is named in `divergences` as
placement, not appearance.

### Input format detection is by byte signature, not extension

**Guard:** Prose only. The Go sniffer has its own unit tests (`internal/txt/sniff_test.go`), but nothing
compares the two signature lists; a future ticket would pin the set of magics both `detectFormat` and the
Go sniffer recognize, and the `PK..` tie-break by extension.

Both editions decide what a file *is* from its leading bytes, not its name, so a mislabelled or
extensionless file still routes correctly and a binary is never fed to a text reader.

- **Extension:** `extension/src/viewer.js` `detectFormat` tests `%PDF`, `PK..` (ZIP), `{\rtf`, MOBI's
  `BOOKMOBI`, and image magics, before falling back to the filename extension. Both EPUB and CBZ are ZIP,
  so the one case the signature cannot settle - `PK..` - is broken by the filename extension: a `.cbz`
  routes to the comic reader, any other ZIP to the EPUB reader (the EPUB hot path is unchanged), where a
  non-EPUB ZIP fails with `not an EPUB (missing META-INF/container.xml)`. For unsigned binaries (such as an
  EXE renamed `.txt`), `extension/src/txt.js` `looksBinary` rejects NUL bytes while keeping UTF-8 BOM and
  BOM/BOM-less UTF-16 working. Anything unrecognized routes to the PDF reader, which reports an unreadable
  file clearly. So a `.docx` or DjVu fails with a real error rather than rendering as garbage.
- **Go:** the CLI still dispatches known extensions by name (its readers are extension-keyed), and both
  the `.txt` arm and the `default:` "unknown extension" arm sniff leading bytes via `internal/txt`
  `LooksBinary` before handing a file to the text extractor. The `default:` arm also refuses known
  unsupported binary, office, archive, media, and executable extensions (`internal/pipeline`
  `KnownUnsupportedExtension`, such as `.docx`, `.xlsx`, `.pptx`, `.zip`, `.exe`, `.djvu`) regardless of
  bytes, and `internal/epub` checks for `META-INF/container.xml` before unpacking so a `.docx` renamed
  `.epub` fails with `not an EPUB (missing META-INF/container.xml)`. A recognized binary signature - ZIP,
  RAR, 7z, tar (`ustar` at offset 257), DjVu, and defensively PDF/MOBI/image - is refused and named;
  anything else with a NUL byte in the first 4 KB is refused as "binary data". A BOM is checked first, so
  UTF-16 text (which is full of NUL bytes) is not mistaken for binary, and BOM-less UTF-16 is recognized by
  its NULs sitting on one byte parity (the text decoder's step 4, below). Shared pre-flight readiness
  (`internal/readiness` `Check`, backing both GUI `/api/readiness` and CLI `input check`) calls the same
  `internal/pipeline` `UnsupportedReason` check so unsupported or binary inputs report `action`
  (`unsupportedFormat`) before conversion starts. (Desktop GUI queue pre-flight logging in
  `cmd/doc-html-ui/ui.html` has no extension counterpart because the extension has no batch queue.)

The two are not byte-identical by design - the extension re-renders in a live tab and leans on the PDF
reader's error path, while the Go CLI is a batch converter that must refuse with a non-zero exit and no
output directory. What must stay true on both: **detection is signature-first, and a binary never
becomes a document.** Go: `internal/txt/sniff.go`. JS: `extension/src/viewer.js` `detectFormat` /
`imageMime` / `isMobiBytes`.

### Plain-text source-encoding decode order

**Guard:** Guarded by the shared fixtures in [`tests/testdata/legacy-text/`](../tests/testdata/legacy-text/)
(`tests/legacy_text_test.go` `TestLegacyTextFixtures` and `extension/test/legacy-text.test.mjs` read the
same inputs and expected texts), and by `TestParityLegacyTextTables`, which compares the candidate list,
the Western label and the UTF-16 sniff window. The damage threshold and the NUL-pattern rule are pinned
by the fixtures, not compared as source.

Both editions decide a `.txt` file's encoding from its bytes, in this order. The **order is the
invariant**: the same file must not read correctly on one edition and as mojibake on the other.

| # | Test | Result |
|---|---|---|
| 1 | `EF BB BF` | UTF-8; the mark is removed, never shown |
| 2 | `FF FE` | UTF-16LE |
| 3 | `FE FF` | UTF-16BE |
| 4 | BOM-less UTF-16: in the first 4096 bytes the NULs sit on one byte parity (below) | UTF-16LE (odd offsets) or UTF-16BE (even offsets) |
| 5 | UTF-8 with damage below the threshold (below) | UTF-8; each invalid subpart becomes one U+FFFD |
| 6 | DOS box-drawing / block-art runs (`0xB0`-`0xDF`, below) | `ibm866` when non-box high bytes form Russian words, else `cp437` |
| 7 | a legacy Cyrillic code page is confidently detected (below) | that code page |
| 8 | otherwise | windows-1252, the Western fallback |

- **BOM-less UTF-16 (step 4).** The high byte of every Latin letter, digit, space and punctuation mark is
  zero, and 8-bit text has no NUL at all. The dominant parity must hold at least 2 NULs and cover 5% of
  the code units; the other parity at most a tenth as many. Such a file is often valid UTF-8 (ASCII and
  Cyrillic code units are all bytes below 0x80), which is why this step comes before step 5. The Go
  binary sniff (`LooksBinary`) accepts the same pattern as text.
- **Damaged-UTF-8 threshold (step 5, owner decision 2026-09-25).** Counted with the WHATWG UTF-8
  decoder (the one `TextDecoder` runs): the bytes are UTF-8 when they hold at least one valid multi-byte
  sequence and the invalid bytes are under 1% of those sequences, or when the only invalidity is a
  sequence cut off by the end of the data. One bad byte used to send a whole Russian book to step 6.
- **Output.** Always valid UTF-8; damage is visible as U+FFFD, one per maximal invalid subpart (the
  WHATWG rule), never dropped. Go: `internal/textutil` `DecodeUTF8`, which the PDF line normalizer uses
  too (extracted page text).

Go: `internal/txt/extract.go` `decodeText`, `internal/txt/decode.go` (`sniffUTF16`, `acceptAsUTF8`),
`internal/textutil` (`MeasureUTF8`, `DecodeUTF8`, `LookupCodec`).
JS: `extension/src/txt.js` (`decodeText`, `sniffUtf16`, `measureUtf8`, `acceptAsUtf8`).

**One difference that is not drift:** step 1 is implicit on the JS side. `TextDecoder` strips a leading
BOM by itself unless `ignoreBOM` is set, so the extension never had the UTF-8-BOM leak the Go side did.
Both arrive at the same text; only Go has to say so out loud.

**Code-page tables are the browser's (with one explicit CP437 table).** Every WHATWG-labelled legacy
decode (TXT Cyrillic candidates, the Western fallback, RTF code pages, FB2 declarations) resolves a
WHATWG Encoding Standard label: `TextDecoder(label)` in the extension, `internal/textutil` `LookupCodec`
(`golang.org/x/text/encoding/htmlindex`) in Go. Where a single-byte code page leaves a byte in
0x80-0x9F undefined (0x81 in windows-1252, 0x98 in windows-1251), the WHATWG index maps it to the C1
control of the same value and `x/text` to U+FFFD; `LookupCodec` follows the browser, so both editions
emit the same character. Because the WHATWG Encoding Standard has no `ibm437` / `cp437` label, DOS
CP437 uses an explicit 0x80-0xFF single-byte table on both sides (`charmap.CodePage437` in Go,
`CP437_HIGH` in `extension/src/txt.js`), compared entry-by-entry by `TestParityLegacyTextTables`.

Scope: `.txt`, RTF and FB2 (next section). HTML input and EPUB chapters follow their own declarations
(see "EPUB and HTML content fidelity"); Markdown is read as UTF-8 by both editions.

#### Plain-text paragraphs

**Guard:** Guarded by the shared fixture [`tests/testdata/txt_paragraph_cases.json`](../tests/testdata/txt_paragraph_cases.json),
run by `TestParagraphsSharedCases` ([`internal/txt`](../internal/txt/paragraph_parity_test.go)) and
`splitParagraphs: shared Go/JS fixture` ([`extension/test/txt.test.mjs`](../extension/test/txt.test.mjs)).

After decoding, every line separator is a line break in both editions: CR LF, CR, NEL (U+0085), LS
(U+2028), PS (U+2029), vertical tab and form feed. Text with a blank line splits into paragraphs at blank
lines (the lines between join with a space); text with none is one paragraph per line. The extension
used to know only CR and LF, so a page-break form feed on its own line read as text and the same file
split into four paragraphs there and two on the desktop (audit finding X34). Go:
`internal/textutil` `NormalizeLineSeparators`, `internal/txt` `parseParagraphs`. JS: `txt.js`
`splitParagraphs`.

#### Steps 6-7: DOS box-drawing and legacy Cyrillic code-page detection

The DOS box-drawing thresholds, CP437 high-byte table, Cyrillic candidate set, letter-frequency table,
and confidence floor **must be identical** on both sides, or the same DOS-era `.txt` / `.nfo` decodes
to one code page here and another there.

- **DOS box-drawing / block-art detection (step 6).** Checked before the Cyrillic prose sweep because
  DOS box-drawing and block bytes (`0xB0`-`0xDF`) overlap Cyrillic letters in ISO-8859-5, KOI8-R, and
  Windows-1251. Input triggers DOS mode when contiguous runs of at least **3** identical bytes in
  `0xB0`-`0xDF` total at least **6** bytes and at least **10%** of all high bytes (`>= 0x80`). Once in
  DOS mode, the decoder chooses `ibm866` over `cp437` only when the non-box high bytes decode under
  `ibm866` to at least **3** Russian letters covering at least half of those non-box high bytes, with
  average Russian letter frequency at least **1.5** and at least one contiguous run of **3+** Russian
  letters containing at least **2** distinct lowercase letters (preventing repeated CP437 symbols such
  as `»»»`, `«««`, or `≡≡≡` from being misread as Cyrillic); otherwise it decodes as `cp437`.
- **Candidates, most-likely-first (step 7):** Windows-1251, KOI8-R, CP866 (`ibm866` as a TextDecoder label),
  ISO-8859-5. This is the RU/UA audience's set, not a general code-page sweep.
- **Selection by frequency-weighted fit.** Each candidate's decoding is scored by the summed expected
  frequency of the Russian letters it contains; the highest wins. This is load-bearing: cp1251 and
  KOI8-R remap the *same* byte range, so both yield ~the same *number* of Cyrillic letters (fraction
  0.761 vs 0.760 on the corpus fixture) - only the frequency weighting separates them (16718 vs 10612).
- **Confidence by Cyrillic fraction.** Russian letters over all characters must reach **0.30**, or the
  bytes fall through to windows-1252 (step 8). Measured: the real cp1251 fixture is 0.76; French Latin-1
  mis-read as KOI8-R (which tops the *weight* score) is 0.17, so the floor rejects it. Selection needs
  weight, confidence needs fraction - neither metric alone does both.
- **Known limit, accepted:** a very short, accent-dense non-Russian string can exceed 0.30 and be
  mis-decoded. Short files carry too little signal; the floor is the agreed trade.

Go: `internal/txt/legacy.go` (`legacyCandidates`, `ruLetterFreq`, `cyrillicFit`, `minCyrillicFraction`,
`looksDOSBoxDrawing`, `detectDOSBoxDrawing`, `decodeCP437`, `detectLegacy`). JS: `extension/src/txt.js`
(`LEGACY_CANDIDATES`, `RU_LETTER_FREQ`, `cyrillicFit`, `MIN_CYRILLIC_FRACTION`, `CP437_HIGH`,
`looksDosBoxDrawing`, `detectDosBoxDrawing`, `decodeCp437`, `detectLegacy`). RTF does not guess: its code page is declared (next section).

### RTF and FB2 text decoding

**Guard:** Guarded by the shared fixtures in [`tests/testdata/legacy-text/`](../tests/testdata/legacy-text/)
(WordPad Russian RTF with a font table, LibreOffice RTF with `\uc` and `\'XX` fallbacks, a cp1252 RTF, a
windows-1251 FB2 with a poem), read by `tests/legacy_text_test.go` and
`extension/test/legacy-text.test.mjs`, and by `TestParityLegacyTextTables`, which compares the RTF code-page,
charset, destination, symbol and break tables and the FB2 declaration window value by value. The same
RTF unit cases run on both sides (`internal/rtf/parse_test.go`, `extension/test/rtf.test.mjs`).

**RTF** is read in one forward pass with RTF's group state:

The group-state stack has a shared limit of 1,024 groups. A deeper document fails with
`rtf group nesting exceeds 1024` before another state is pushed. RTF paragraphs normalize CR/LF,
NEL, LS, PS, vertical tab and form feed before splitting on blank lines. Both rules are guarded by
[`tests/testdata/rtf_cases.json`](../tests/testdata/rtf_cases.json) in the Go and extension RTF tests.

- **Destinations.** Each `{` copies the group state and `}` restores it. The font table is read for
  charsets and never shown. The known non-text destinations (`colortbl`, `stylesheet`, `info`, `pict`,
  `object`, header and footer variants, `listtable`, `fldinst`, `xe`, `tc` and the rest of
  `skippedDestinations`) and every `{\*\..}` group are skipped. Only known names are listed, so an unknown
  generator's text is never hidden. `fldrslt`, `pntext` and `listtext` are visible text and stay.
- **Unicode.** `\uN` is signed 16-bit (a negative N adds 65536); a surrogate pair of two `\u` words
  becomes one character, a lone surrogate U+FFFD. After each `\uN` the next `\ucN` characters are the
  fallback and are dropped: a text byte, a `\'XX` escape or a control word each counts as one; `{` or `}`
  ends the fallback. `\ucN` defaults to 1 and is scoped to its group.
- **Binary.** `\binN` skips N raw bytes by count, braces and backslashes included; an N past the end
  skips to the end.
- **Parameters.** A control word's number keeps its first 10 digits. Go also saturates the magnitude at
  2^31-1, so the 32-bit build cannot overflow (ticket 47, X29); JS numbers are doubles and need no clamp.
  The two differ only on values above 2^31-1, which no RTF writer emits and which end at the same place
  for `\bin` and `\uc`.
- **Control symbols.** `\~` U+00A0, `\_` U+2011, `\-` dropped, `\{ \} \\` literal, `\<newline>` a paragraph
  break. Symbol words (`\emdash`, `\ldblquote`, `\bullet`, ..) map to their characters; `\par`, `\line`,
  `\sect`, `\page`, `\row` break the paragraph; `\tab` and `\cell` are a tab. Raw CR/LF in the source are
  not text.
- **Code page.** `\'XX` escapes and raw high bytes decode in the current font's code page (`\fcharsetN`
  mapped to a code page, or the font's `\cpgN`), else the document's `\ansicpgN` (`\mac` = 10000), else
  1252. `\fcharset0` and `1` mean "the document's code page". A code page with no WHATWG label (437,
  850) falls back to 1252. Consecutive bytes decode together, through one decoder per code page per
  document, so a double-byte code page sees both halves of a character and nothing creates a decoder
  per byte.

Go: `internal/rtf/parse.go`, `internal/rtf/codepage.go`. JS: `extension/src/rtf.js`.

**FB2:**

- **Encoding.** A BOM wins, then the encoding the XML declaration names (in the first 1024 bytes),
  resolved as a WHATWG label, then UTF-8. An unknown label, or a UTF-16 label with no BOM, reads as
  UTF-8; damaged UTF-8 shows U+FFFD instead of failing the parse.
- **Prose elements.** Everything in a `<body>` that holds text becomes a paragraph, in document order:
  `<p>` (in sections, epigraphs, citations, annotations, titles), `<subtitle>` (class `subtitle`),
  `<text-author>` (class `text-author`), table cells `<td>`/`<th>`, and each `<stanza>` as one paragraph
  of class `stanza` with its `<v>` lines separated by `<br>`. A stanza's own `<title>` and `<subtitle>`
  come first, before its verses. Inline markup is flattened and whitespace collapses to single spaces.
  A section title is a paragraph in the Go pages and a heading in the extension, as before.
- **Cover and missing pictures.** The first image of a `<coverpage>` opens the book, ahead of the first
  body text. An `<image>` whose `<binary>` is missing leaves the visible note
  `[image not found: <id>]`, never a silent gap. The extension used to drop a stanza's title and
  subtitle, never show the cover, and drop a dangling image (audit findings B34, B35); guarded by the
  shared case [`tests/testdata/fb2_parity_cases.json`](../tests/testdata/fb2_parity_cases.json)
  (`TestFB2SharedCase` in [`internal/fb2`](../internal/fb2/parity_test.go), `parseFb2: shared Go/JS
  fixture` in [`extension/test/fb2.test.mjs`](../extension/test/fb2.test.mjs)).

Go: `internal/fb2/content.go` (`decodingReader`, `parseFB2`). JS: `extension/src/fb2.js` (`decodeFb2`,
`renderBlock`).

### Reader theme palette

**Guard:** Guarded by `TestAppearanceRolesMatchSource` - the palette is part of the
[shared appearance](#shared-appearance-ocr-overlay-unit-reader-theme-palette), derived on both sides
from `internal/appearance/appearance.json`.

Exactly four themes, in this order: **`light`, `sepia`, `dark`, `night`**. Eight colour tokens per
theme. The **values are identical by construction**; only the custom-property names and the `<html>`
attribute differ (see [Intentional divergences](#intentional-divergences-do-not-fix)).

The table is the human-readable form of `internal/appearance/appearance.json` - generated-from, not
authoritative. Change a colour there, not here, then update this table.

| Theme | bg | fg | muted | bar-bg | bar-fg | border | accent | link |
|---|---|---|---|---|---|---|---|---|
| light (`:root`) | `#faf9f7` | `#1b1b1b` | `#6b6b6b` | `#ffffff` | `#222222` | `#e2e0db` | `#2563eb` | `#1a4fb4` |
| sepia | `#f4ecd8` | `#4a3f2f` | `#6b5f48` | `#efe6cf` | `#4a3f2f` | `#ddd0b0` | `#8a5a2b` | `#7a4a1b` |
| dark | `#1a1a1c` | `#e6e4df` | `#aaa79f` | `#232327` | `#e6e4df` | `#36363b` | `#5b8dff` | `#8fb4ff` |
| night | `#0a0a0b` | `#9a9a9a` | `#8a8a86` | `#131315` | `#b8b8b8` | `#262629` | `#5599d6` | `#6aa8e0` |

The sepia/dark/night `muted` values were re-derived 2026-09-29 (ticket 57): the previous ones read
2.8-4.4:1 behind the secondary chrome text, under WCAG AA's 4.5:1. The re-derived ones clear 5:1 on
both `bg` and `bar-bg` of their theme and stay visibly dimmer than `fg`.

Emitted by [`navbar.go`](../internal/htmlgen/navbar.go) `readerCSS` (`--dht-*`, `data-dht-theme`) and the
generated region of [`viewer.css`](../extension/src/viewer.css) (`--*`, `data-theme`).
The extension popup and options pages also derive their light and dark browser appearance from
the same source through generated [`chrome-palette.css`](../extension/src/chrome-palette.css).
They use the light theme for a light browser and the dark theme for a dark browser; this choice
does not change the reader's selected theme.

### Reader chrome accessibility floor (2026-09-29)

Both editions hold their reader chrome (navbar / toolbar, search panel, notices, dialogs) to the
same floor, verified in ticket 57's checklist; the book's own content is out of scope:

- Reader command controls are at least 32x32 CSS px for a fine pointer and 48x48 under
  `@media (pointer: coarse)` (`UI-SIZING` 1.1 section 2, `BUTTONS` 2.0 section 3). The 28 / 44 floors of
  `ICON-RENDER` section 13 E (tickets 57, 90 and 108) are superseded for the covered buttons since ticket 119
  (slice R1, 2026-10-20): see
  [Reader chrome: sizes, buttons and groups](#reader-chrome-sizes-buttons-and-groups-ticket-119-slice-r1-2026-10-20).
- The chrome draws its own `:focus-visible` ring in the theme's accent colour, because the browser
  default can vanish on the dark and night bars; the book's own links keep the author's styling.
- Accent-filled buttons take the theme's `bg` as their ink, not white: white passes 4.5:1 only on
  the light and sepia accents.
- Status text (conversion stages, search result counts) sits in a `role="status"` live region, fed
  per stage - never per log line or per OCR event.
- Right-to-left interface languages mirror the chrome through logical properties
  (`margin-inline-start`, `border-inline-end`), never `left`/`right`.
- Truncated document titles and file names in the reader bar (`.nav-file` and `.nav-title` in
  `internal/htmlgen`, `#doc-title` in `extension/src/viewer.{html,css}`) carry `tabindex="0"` and
  expand in place on `:focus-visible`, `:focus`, and `:hover` instead of relying on hover-only
  `title` tooltips (`INPUT-PARITY` 0.9 rule 1). Desktop GUI shortcut hints (`Ctrl+Shift+F`,
  `Ctrl+Enter`, `Esc` as inline `<kbd class="kbd-hint" dir="ltr">`), queue placement above Recent,
  drop-box queued count, inline pre-run per-file readiness on queue rows (`.qnote` wired with
  `aria-describedby`), blocked queue row reasons, and finished-queue rerun feedback
  (`#queueNotice` in `cmd/doc-html-ui/ui.html`) are desktop-GUI-only surfaces with no extension
  counterpart because the extension has no batch queue.

### Reader chrome: sizes, buttons and groups (ticket 119, slice R1, 2026-10-20)

**Guard:** Guarded by `TestReaderChromeAccessibilityFloor` and `TestReaderChromeButtonMarkup`
([`internal/htmlgen/navbar_test.go`](../internal/htmlgen/navbar_test.go)) for the generated CSS and markup, by
`TestEditionGlyphTablesAreTheVendoredDrawings` ([`tests/iconography_test.go`](../tests/iconography_test.go)) for the
glyphs, and - measured in a real browser, both editions against one rule set - by
`node tools/uicheck/run.mjs --only reader` ([`tools/uicheck/README.md`](../tools/uicheck/README.md)).

Both editions' reader chrome - the chapter bar, the single-page bar, the index toolbar and the extension viewer's
toolbar, with their search and contents panels - meets `BUTTONS` 2.0 and `UI-SIZING` 1.1 with the same numbers.
`BOOLEAN-OPTION`, `SETTINGS-NAVIGATION` and `COLLAPSIBLE-GROUP` do not apply to a reading page: the mode toggles
are not options, and the contents tree is navigation. The size-profile record is
[`UI_PROFILE.md`](UI_PROFILE.md) "Reader chrome".

| Token | Fine pointer | Coarse pointer |
|---|---|---|
| Single-line height and target | 32 | 48 |
| Padding per side | 12 | 16 |
| Glyph tier | 16 | 20 |
| Radius, border, button and wrapped-row gap, glyph-to-caption gap | 4, 1, 8, 8 | 4, 1, 8, 8 |

### Collapsible reader toolbar (D2HTML-0284, 2026-12-16)

**Guard:** Guarded by `TestCollapsibleToolbar` ([`internal/htmlgen/navbar_test.go`](../internal/htmlgen/navbar_test.go)) for the desktop chapter and single-page bars, and by `extension/test/viewer-toolbar-collapse.test.mjs` for the extension viewer.

Both editions let the reader hide the sticky top toolbar to reclaim vertical reading space on small screens and restore it via a floating top-end icon button (`nav.collapse` / `nav.expand`, localized `"Hide toolbar"` / `"Show toolbar"` in all 13 languages). Collapsed state persists globally (`localStorage` `dht_bar_collapsed` on desktop, `viewerPrefs.barCollapsed` in `chrome.storage.local` in the extension), transfers focus between the collapse and expand buttons on toggle, and hides the floating expand button in `@media print`.
| Type: controls, note text | 14, 12 | 14, 12 |

All of them are CSS custom properties on the chrome root (`--dht-*` in `chromeUICSS`, `--*` in `viewer.css`),
multiplied by `clamp(0.875, ui, 2)`; `--dht-ui` / `--ui` is 1 and no size selector is exposed yet, so the clamp
(smallest target 28 / 42) is the contract for a later one, not a shipped setting. The profile is the primary pointer
(`@media (pointer: coarse)`), never an event.

- **Flow.** Controls travel in task groups (`.dht-group` / `.group`) that flow from the reading start and wrap whole
  buttons before a caption; nothing is pinned to the far end; every button of one visual line takes the line's
  height (`align-items: stretch`); widths are content widths. Text members (file name, title, counter) centre
  themselves.
- **Names.** The glyph precedes the caption (Next page included). Glyph-only commands (text size, reset, night, text
  layer, the single-page contents button) carry the meaning's name as `title` and `aria-label`. Search is
  `action.search` and its word. **Fit width, Open file, Original PDF, Select text and the panels' Close are word-only** (component policy under `ICON-RENDER` 0.26 section 28 item I and `BUTTONS` 2.3 section 2 rule 1: verbal commands without a catalog glyph stay text-only beside glyph commands; native `<select>` pickers are editors outside the command set). No boolean option heading in either edition draws a glyph (`ICON-RENDER` section 25 rule 1).
- **State.** Toggles carry `aria-pressed`, the Search and Contents disclosures `aria-expanded` (they keep their action
  glyphs, as the GUI's Pages button does), a paging end with no page `aria-disabled="true"`. A selected control is a
  distinct face plus an inset bar along the block end in the ink colour - not colour alone. Forced colours replace
  that with the system's selected pair and keep the progress fill and the mask-drawn markers in system colours;
  `prefers-contrast: more` draws the borders in the ink.
- **Panels.** The search panel of a sticky bar is anchored to the bar's own bottom edge (Go) or the bar's measured
  height (`--bar-h`, extension), and the Go contents panel and every jump target (`scroll-margin-top`) follow
  `--dht-bar-h`, so a bar that wraps never covers them. The index toolbar is not sticky and keeps a fixed place.
- **External links.** The Go version link and the extension viewer's two outside links draw `nav.open-external` (a CSS
  mask in Go, an inline glyph in JS; `rtl: mirror`).
- **Shortcuts.** The Search tooltip names the chord, "Search (Ctrl+F)", `\u2066⌘+F\u2069` on macOS (`INPUT-CHORD` 0.5 rule 5: the platform glyph for display; `INPUT-CHORD` 0.7 item Q: LTR-isolated so `⌘+F` stays left-to-right in `ar`/`ur` RTL; the chord itself is still Cmd+F) - the same string in both editions.

Decisions recorded here (ticket 119): the bar stays an ordinary Tab row (no `role="toolbar"`); the reader pages get
**no help button** (ticket 118 decision 5 stands); the Go reader's Ctrl+wheel page zoom (`navBarScript`, 50 to 300
percent) is **unchanged and an open decision for the owner** (`BUTTONS` 4 rule 7: bindings must not override browser
ownership - and the zoom also scales the chrome's own targets, a 32 px target is 16 px at 50 percent); sighted touch naming for glyph-only buttons (`BUTTONS` 2.3 section 9 items
A-E, section 11 item F, Q9 decision) uses CSS-only route D1 (`::after` `content: attr(title)` with `/ ""` AT fallback):
under `@media (pointer: coarse)` on the reader bar and index toolbar, the extension viewer toolbar and the official site
(`#themeBtn`, `#toTop`), and under `html[data-input="touch"]` in the GUI launcher (`btnHelp`, `dlgHelp`, `btnSwap`,
`.opt-help`) and the extension `.opt-help` control (`ui-components.css`); `#toTop` also carries a matching `title`
(ticket E0150; extension `.opt-help` aligned in D2HTML-0197);
the extension viewer's notices, resume offer, export card and status Cancel were taken by the extension slice (X1,
"Viewer notices and the export card" below); the contents tree rows
are navigation, not buttons (the extension's chevron `<button>` takes the target token). One extension fix rode along:
the OCR group (`#grp-ocr`) is `hidden` until a document has plates, but a `display` rule beat `[hidden]`, so it was
always visible - it now hides as documented.
- **Script-free Go pages (`D2HTML-0209`, 2026-12-12).** Go-generated pages hide script-dependent controls (`.dht-js-only` with `<template>` unwrapped by `dht-js-reveal`, plus `.dht-contents` hidden unless `html.dht-js` is set) when scripts are disabled, leaving non-script `<nav>` links, `Previous page`, `Next page`, and `Table of contents` links visible and functional; redirect stubs carry `<meta http-equiv="refresh">` and a plain body link beside `location.replace(..)`.
- **Go multipage reader init, fit-width overflow, and image-page TOC labels (`D2HTML-0335`, 2026-12-21).** In Go-generated output, chapter/page reader scripts (`navBarScript`, `readerScript`, `searchScript`, `bookmarksScript`) inject before `</body>` and wrap DOM content queries in `DOMContentLoaded` guards so `#dht-ocr-toggle` and `#dht-fitw-toggle` unhide reliably on multi-page comic and image pages; `Fit width` tracks `document.documentElement.clientWidth` with `ResizeObserver` and resets single-page comic container padding/margins to prevent horizontal overflow; and image-page fallback TOC entries skip OCR overlay plates and emit localized `Page {1}` labels (matching the extension viewer's `vPageN`). The extension viewer renders inside a single live tab with its own stylesheet and `Page {1}` TOC and is unaffected.
- **OCR toggle label and image-page TOC summary count (`D2HTML-0338`, 2026-12-22).** Both editions display the OCR text-layer toggle with a visible swapping caption (`Hide text` when plates are visible, `Show text` when hidden), matching state-aware `title` and `aria-label`, width reservation (`data-reserve`), `view.text-layer` / `view.text-layer--off` glyphs, and no `aria-pressed` (matching `page-agent.js` and `ocr.js`); Go uses `i18n` keys `Hide text` / `Show text` held equal to the extension's `pageOcrHide` / `pageOcrShow` across all 13 languages, while `#grp-ocr` keeps `ttOcrLayer`. In Go-generated `index.html`, books whose spine entries are all image pages (`section.dht-page` or `.pdf-page-scan`) show localized `Pages: %d` instead of `Chapters: %d`; the extension viewer renders no TOC summary count line.

### Extension interface: options page, popup, image-OCR page, OCR bar (ticket 119, slice X1, 2026-10-20)

**Guard:** Guarded in `npm test` by `extension/test/ui-sizing.test.mjs` (the token numbers equal the viewer's, the clamp
and the declared 28 / 42 floors), `options-structure.test.mjs` (rail, pages, groups, option rows, no sliding switch,
LTR source-language literal), `options-store.test.mjs` (serialized writes), `options.test.mjs` (rapid edits, RTL bidi,
active saved-flash re-translation), `settings-transfer.test.mjs` (version 2 round trip, version 1 still imports), `popup.test.mjs`, `ocr-lang-ui.test.mjs`,
`page-agent.test.mjs` (the bar's four drawings are the table's), `product-inventory.test.mjs` and `i18n.test.mjs`; by
`TestExtensionDrawsOnlyTabledGlyphs` ([`tests/iconography_test.go`](../tests/iconography_test.go)) for the glyphs; and measured in a
real browser by `node tools/uicheck/run.mjs --only extension` ([`tools/uicheck/README.md`](../tools/uicheck/README.md)).

The extension's own pages meet `UI-SIZING` 1.1, `BUTTONS` 2.0, `BOOLEAN-OPTION` 2.0, `COLLAPSIBLE-GROUP` 1.1 and, on the
options page, `SETTINGS-NAVIGATION` 2.0 with the desktop launcher's numbers and component rules (record:
[`UI_PROFILE.md`](UI_PROFILE.md)). The shared tokens are one file, [`ui-sizing.css`](../extension/src/ui-sizing.css), with the
launcher's names (`--ui --tx --s --t --gm --tgt --pad --glyph --box --gap --gap-group --radius --fs`); the shared components are
[`ui-components.css`](../extension/src/ui-components.css) (buttons, rows, options, groups, the dialog); the scripts are
`ui-boot.js` + `ui-profile.js` (profile, resolved once), `ui-help.js` (option-local help), `ui-dialog.js`, `ui-groups.js`. The
viewer's toolbar keeps the scoped copy slice R1 wrote in `viewer.css`; a test holds the two blocks to the same pixels.
`extension/src/{options,popup,viewer,save,ocr}.html` render with `Sza.UiKit.Web` 0.1.0 component forms (`.uk-shell`, `.uk-rail`,
`.uk-nav-row`, `.uk-page-header`, `.uk-group`, `.uk-row`, `.uk-check`, `.uk-btn`, `<sza-dialog>`, `.uk-notice`) while keeping
`data-uk-profile="ordinary"`, `internal/appearance` (`chrome-palette.css`, `viewer.css`) parity, and `ocr-host.html` excluded as
the UI-less WASM recognizer host (`D2HTML-0213`).

| Edition | Surface | Rail pages | Notes |
|---|---|---|---|
| Desktop launcher | one window | `convert ollama ocr windows interface advanced about` | the launcher runs conversions |
| Extension | options tab | `general ocr sites data interface about` | six pages; About last; the popup is a task panel with no rail |

Intentional differences (do NOT "fix"):

- **Pages.** The extension has no conversion run, Ollama or Windows integration, so six pages, not seven. Their order,
  ids, drawer breakpoint (60 text-em of the window container: 840 CSS px ordinary in the extension; 720 CSS px in the launcher's compact desktop default at 12 px base text, or 780 CSS px under ordinary at 13 px) and memory rules are the launcher's.
- **Palette.** The launcher draws from its own APP-STYLE table in `light-dark()`; the extension keeps the shared chrome
  palette ([`chrome-palette.css`](../extension/src/chrome-palette.css), generated from `internal/appearance`) and writes only
  the roles that palette lacks (state hues, the veils) in `ui-sizing.css`, because `minimum_chrome_version` 105 has no
  `light-dark()`. The control border and the checkbox outline use the muted ink (5:1 against the page), not the palette's
  quiet `--border` (1.3:1), so a 3:1 outline holds; the viewer's toolbar still draws the quiet border (open item, section 6
  of `UI_PROFILE.md`).
- **Interface theme.** System / Light / Dark is `data-chrome-theme` on the root, which outranks the media query; "System"
  sets nothing and the browser's own setting keeps deciding live. The two forced rules are generated with the palette
  (`chromePaletteCSS` in `scripts/gen-appearance.mjs`).
- **Persistence.** `uiSize`, `textSize`, `inputProfile` and `chromeTheme` are keys of the stored `options` (defaults in
  `defaults.js`), exported and imported with the settings file (format version 2; a version 1 file still imports, the missing
  keys take their defaults; an unknown value falls back instead of refusing the file). The last page and the group states
  are **not** in `options`: they are the separate key `uiState`, because every write of `options` makes `background.js` rebuild
  the interception rules and refresh every tab's badge, and a click on the rail must not run an operation
  (`SETTINGS-NAVIGATION` 4 rule 3). The file carries the page and groups (`ui`, so an export and an import round-trip); page
  viewports stay out, like reading positions. Extension `options` edits serialize through `options-store.js`'s write
  queue (deferring `storage.onChanged` refills while local writes are in flight), the options page isolates
  `<code dir="ltr">&lt;html lang&gt;</code>` in RTL locales, and active `.saved.show` notices re-translate on UI language
  changes - all extension-only mechanics with no desktop launcher equivalent.
- **Input profile.** `ui-boot.js` reads the primary pointer once, in `<head>`, before the first paint (a coarse pointer or
  none is touch); the saved setting is Automatic / Mouse and keyboard / Touch, as in the launcher. The extension
  options `.opt-help` caption uses `html[data-input="touch"]` (matching the GUI launcher); the viewer's toolbar,
  the generated reader and the official site use `@media (pointer: coarse)` with no JavaScript event (ticket E0150, D2HTML-0197).
- **Diagnostics.** Copy diagnostics writes the same JSON that Review diagnostics previews. A confirmed share hands
  a ZIP to the browser's file share or to a local download, with no `downloads` permission. On desktop the review
  covers recent run logs as well. Both carriers exclude document text.
- **Detailed log.** The desktop app always writes a run log for each conversion and packs the recent ones into its
  report. The extension keeps a log only while the reader switches on *Keep a detailed log for problem reports* (off
  by default, `extension/src/log.js`, ticket D2HTML-0376): warnings, errors and the main steps, addresses shortened to
  the host and file type, no document names, deleted when switched off, added to the review ZIP as its own entry.
  Declined on desktop: switching its run log off by default would leave its reports empty.
- **About.** Updates are the browser store's (the extension never checks; the listings and the releases page are linked);
  the resource index is a static inventory with each bundled component's own licence file, not a local lookup; the related
  products and every link come from one module, [`product-inventory.js`](../extension/src/product-inventory.js), whose
  addresses are only ones the repository already publishes. Opening About requests nothing.
- **Reset and import.** Both ask in the product's own dialog (Cancel first and focused, the acting answer on the danger face,
  no native `confirm()`); a reset of settings that already are the defaults, and an import that changes nothing, ask nothing.
- **Image-OCR page.** It follows the chrome palette (it was a fixed dark page), sizes and profile like the other pages, and still
  declares no `lang` of its own for the chrome: the page's language is the OCR language, so the browser offers the right
  translation.
- **OCR bar on a web page** ([`page-overlay.css`](../extension/src/page-overlay.css), `page-agent.js`). It keeps its own dark
  surface over any page and takes the same tokens under the `--dht-` prefix, declared on the bar itself, never on the page's
  root; the saved size, text size and controls are read once when the bar is made (hidden until then). A content script cannot
  import `glyphs.js` (not web accessible), so the bar carries its four drawings itself and a test holds them to the table.
  Select text is a stable-name toggle (`aria-pressed`, no second caption), Hide and Show text swap with a width reserve.
  `page-agent.js` is 610 lines (581 before this slice): splitting the bar out needs a second injected file in `page-ocr.js`
  and is not done here.

**Viewer notices and the export card** (the second part of slice X1, 2026-10-20; the viewer's own chrome, so this text is the
record both the toolbar's and these surfaces' behaviour is pinned by - `extension/test/viewer.test.mjs` for the structure,
`--only extension` for the geometry). The export card (`.export-dialog`), the remote-images notice (`.remote-notice`), the
resume offer (`.resume-notice`), the generic notices (`.notice`: empty state, failures, the little-text banners, the password
prompt) and the status bar's Cancel (`#status-stop`) take `BUTTONS` 2.0 and `UI-SIZING` 1.1 with the toolbar's own buttons and
tokens (`viewer.css` extends the token scope to them; `viewer-answers.js` builds the answers):

- **Order and rank.** The answers of a surface that asks something read in reading order - the dismissing answer first, any
  helping action, the final affirmative last - and at most one is primary (`BUTTONS` 4 rule 4, 2 rule 2). The export card reads
  Cancel, Export partial, Prepare all (the one primary); when a complete export is not possible it reads Cancel, Export partial
  (the primary). The resume offer reads Start over, Continue reading (the primary): the order changed, Continue used to come
  first. The remote-images notice has no primary (neither answer is the recommended one; the blocked state is the safe default)
  and reads Load them, Always load remote content. A generic notice puts its buttons in one row and makes the first the primary
  (Open a document, or Open original PDF when that is all it has); the second recovery is an ordinary answer. Faces are neutral
  (transparent, the theme's border) except the primary's accent; no answer carries a tint.
- **Focus and keys.** The export card, the one dialog-like surface, takes its focus on Cancel when it opens (it used to focus
  Export partial) and Escape is its Cancel, returning focus to Export; Enter on the default focus is therefore Cancel. The inline
  offers take no focus (`role="status"` in the flow). What the actions do is unchanged.
- **Shape and type.** Radius 4, the 32 / 48 targets, content widths, whole-button wrapping with equal line heights and the 8 px
  gap, the glyph before the caption (Cancel `action.cancel`, Export partial and Prepare all `action.export`, Start over
  `action.cancel`, Continue reading `feature.continue-reading`, the remote answers `action.download`, Open a document
  `content.document`; Open original PDF and Unlock are words) with every caption kept. The surfaces set their own type from the
  chrome tokens (14 px at the ordinary scale), so the reader's A+ / A- no longer reaches them; before, they inherited the body's
  `--reader-size` (28 px by default).
- **Placement.** The two offers are inserted above `#layout` (the contents-and-text row) instead of before `#content` inside it:
  `#layout` is a flex row, so an offer placed there became a third column shrunk to its own width beside the text, not the bar
  across the page its comment described.
- **Status Cancel.** A glyph and a caption on the shared button rule; the rule sets `display`, so `#status-stop[hidden]` says
  `display: none` again - without it the control showed on every page.

Not part of this slice and still owed (also in `UI_PROFILE.md`, section 6): the password prompt and the little-text banners of
the EPUB and PDF paths (the rule is applied; no encrypted PDF or image-only EPUB was opened in the harness). The extension's
help route is its existing "Guide & help" link to the site's extension guide, with no help pages of its own (owner decision of
2026-10-30, `UI_PROFILE.md` section 4).

### Shared web UI kit adoption (`Sza.UiKit.Web` 0.1.0, D2HTML-0184, 2026-12-11)

**Guard:** Guarded by `TestUIKitVendoredMetadataAndCrossEditionIdentity`, `TestUIKitRouteServesEmbeddedSet` and `TestUIHTMLIntegratesUIKit` ([`cmd/doc-html-ui/uikit_test.go`](../cmd/doc-html-ui/uikit_test.go)), and by [`extension/test/uikit-web.test.mjs`](../extension/test/uikit-web.test.mjs), `TestAppearanceRolesMatchSource` and `TestAppearanceNoRoleDeclaredOutsideSource`.

Both editions vendor the eight `Sza.UiKit.Web` `0.1.0` files (`tokenSource`: `Sza.UiKit` `0.3.0`, governing contract `PAGE-STYLE` `3.15`: `tokens.css`, `glyphs.css`, `sza-uikit.css`, `sza-uikit.js`, `sza-uikit.mjs`, `VERSION.json`, `LICENSE.txt`, `COVERAGE.md`) byte-for-byte into [`cmd/doc-html-ui/uikit/`](../cmd/doc-html-ui/uikit/) (embedded via `//go:embed all:uikit` and served at `/uikit/`) and [`extension/src/uikit/`](../extension/src/uikit/) (packaged with MV3 `src/`). The UI-less recognizer host [`extension/src/ocr-host.html`](../extension/src/ocr-host.html) is intentionally excluded.

- **Desktop GUI compact profile & shared palette (`D2HTML-0212`).** [`cmd/doc-html-ui/ui.html`](../cmd/doc-html-ui/ui.html) defaults to `data-uk-profile="compact"` (`WINDOWS-UI` 0.16 section 19: 24 px controls, 14 px checkboxes, 12 px body, 2 px radius) with the `Sza.UiKit 0.3.0` colour palette in `light-dark()`, migrated onto `.uk-*` / `<sza-dialog>` component forms while preserving `--uk-scale`, `data-uk-profile="ordinary"`, `data-input="touch"`, and `D2HTML-0203` start-aligned rail rows.
- **MV3 extension component migration (`D2HTML-0213`).** `extension/src/{options,popup,viewer,save,ocr}.html` migrated onto `.uk-*` / `<sza-dialog>` component forms while keeping `data-uk-profile="ordinary"` and [`internal/appearance/appearance.json`](../internal/appearance/appearance.json) (`chrome-palette.css`, `viewer.css`) parity via `--uk-scale` and `--uk-*` bridges; [`extension/src/ocr-host.html`](../extension/src/ocr-host.html) stays excluded and generated reader chrome (`internal/htmlgen`) stays out of scope.
- **Classic script & 13-language sync.** All covered pages load `uikit/sza-uikit.js` with zero `eval`, remote URLs, or `fetch`, and both `cmd/doc-html-ui/ui.html` and `extension/src/i18n.js` sync the active locale's shared labels into `SzaUiKit.strings`.

### Reader search (2026-09-29)

Both editions match a literal phrase without changing the document language. Case folding uses
the document's `<html lang>` through `toLocaleLowerCase`, and because lowering can change string
length (Turkic dotted I) every lowered code unit carries the offset it came from, so match offsets
always point into the original text - a highlight lands on what was matched (pinned by the
extension suite). Results show a text-node context and highlight the chosen match. The UI language
applies to search controls only. Search marks and queries are never persisted. OCR plates are
ordinary searchable text where they exist.

The generated desktop reader searches the current page in the live DOM and the whole book through
`dht-search-index.js`, written after OCR and translation. The file is a local script so chapter pages
can load it under `file://`; result links carry the query and per-page match ordinal. The merged
single page searches its live DOM. The extension searches its rendered document model; a whole-book
PDF search first renders the remaining pages, while a current-page search stays in the visible section.
The two implementations live in [`internal/htmlgen/search.go`](../internal/htmlgen/search.go) and
[`extension/src/reader-search.js`](../extension/src/reader-search.js).

**Empty-state and OCR coverage hint (D2HTML-0220, 2026-12-13):** both editions count whole pages
lacking searchable text (zero non-chrome document text nodes and at least one document image or
deferred scan/comic page placeholder), so ordinary illustrated text pages are never flagged. Four
states match across both editions in all 13 UI languages: (1) all pages searchable with zero
matches shows a plain "No matches found" status with no OCR hint; (2) all pages in the chosen scope
unindexed images explains that the page or document has no searchable text and points to image text
recognition; (3) mixed books with zero matches report the unsearchable image page count alongside
the OCR hint; (4) mixed books with matches show results normally plus an unobtrusive unsearchable
image page count. Switching between current page and whole book recomputes coverage for the chosen
scope, and an empty query shows no warning. **Intentional difference:** the extension viewer's
empty-state message includes a direct "Recognize text in images" button (`#search-ocr`) that runs
OCR on the current scope and re-runs the search; saved desktop HTML files cannot launch local OCR
tools and show plain re-conversion guidance instead.

### Reading position (resume) (2026-09-29)

**Guard:** Guarded for the identity by the golden pairs - `TestReaderKeyGoldenValues`
([`internal/htmlgen/reader_key_test.go`](../internal/htmlgen/reader_key_test.go)) and
`readerKey matches the desktop ReaderKey`
([`extension/test/reading-position.test.mjs`](../extension/test/reading-position.test.mjs)) pin the
same hex values; the rest of this section is prose only.

Both editions remember where the reader stopped, per document, and bring it back on a plain reopen.
The identity is the same on both sides: an FNV-1a 64 hash over the source file's name and byte size
plus the title and page/section count as extracted, bound once per load before any translation can
rewrite the title. Two documents that share a displayed title never trade places (name or size
differs), a genuine reopen finds its own position, and a document that cannot be identified reliably
(no usable name or title) gets no resume at all rather than another book's place. A URL fragment is
an explicit destination and wins on both sides: restore happens only when `location.hash` is empty.
Positions stay on the device - the desktop's `localStorage` (`dht_pos:*`), the extension's
`chrome.storage.local` map (`readingPositions`) - and nothing about a document or its reading
history is ever sent anywhere; a stored record carries only numbers and an element id, never the
document's text or a full URL.

What intentionally differs is the restore surface and the saved shape. The desktop output is a
multi-file book: a chapter page restores its own scroll fraction silently, `index.html` offers a
"Continue reading" link to the last-read chapter, and every scroll frame writes `{href, frac}`. The
extension renders one scrolling document: it offers a bar with **Continue reading** and **Start
over** (the reset deletes the saved position), and saves a stable anchor - the current section's
page index, the deepest element id at or above the reading line, and pixel offsets from that
element and from the section's top - so images that load late or a changed text size do not move
the resumed reader away from the saved content. Extension writes are throttled (2 s trailing edge,
flushed when the tab hides) and the per-profile map is pruned to the newest 100 documents.
Sources: [`internal/htmlgen/navbar.go`](../internal/htmlgen/navbar.go) (`readerScript`, `POS_KEY`),
[`extension/src/reading-position.js`](../extension/src/reading-position.js),
[`viewer.js`](../extension/src/viewer.js) `maybeOfferResume`.

### Local bookmarks (D2HTML-0222, 2026-12-13)

**Guard:** Guarded for identity by `TestBookmarkKeyGoldenValues`
([`internal/htmlgen/bookmarks_test.go`](../internal/htmlgen/bookmarks_test.go)) and
`bookmarkKey matches desktop BookmarkKey`
([`extension/test/bookmarks.test.mjs`](../extension/test/bookmarks.test.mjs)); guarded for shared
13-language chrome labels by `TestEditionsNameSharedControlsAlike`
([`tests/iconography_test.go`](../tests/iconography_test.go)) and `extension/test/i18n.test.mjs`.

Both editions let readers save multiple named local bookmarks inside any book, completely separate
from the single automatic reading position ("Continue reading"). Identity uses a split-independent
FNV-1a 64 hash over `(sourceName, sourceSize, originalTitle)` derived before translation so
re-converting a book with different page splits keeps its bookmarks attached instead of dropping
them, while distinct books (even when translated in the browser) never share bookmarks. Storage
stays strictly local: desktop HTML pages use `localStorage` under `dht_bookmarks:<key>`, and the
extension viewer uses `chrome.storage.local` under `bookBookmarks` (capped at 100 books and 200
bookmarks per book).

Bookmarks list in reading order (page ascending, then scroll position inside the page), support
optional inline rename on add or from the list, show an empty state ("No bookmarks in this book
yet") with an add action when empty, and report browser storage errors calmly instead of silently
losing edits. When a saved page or anchor is no longer present after re-conversion (or points past
the last page), clicking the bookmark shows a recoverable notice offering a jump to the nearest
available page or removal of the outdated entry. Because `ICON-SET` defines no bookmark glyph, the
toolbar disclosure and panel buttons stay word-only (`BUTTONS` 2.3 / `ICON-RENDER` 0.26). Desktop
bookmarks controls ride `.dht-js-only > template` inside `IsReaderChrome`, staying hidden without
scripts and excluded from translation and search indexing.
Sources: [`internal/htmlgen/bookmarks.go`](../internal/htmlgen/bookmarks.go),
[`internal/htmlgen/reader_key.go`](../internal/htmlgen/reader_key.go) (`BookmarkKey`),
[`extension/src/bookmarks.js`](../extension/src/bookmarks.js),
[`extension/src/viewer.js`](../extension/src/viewer.js).

### Reader comfort controls (2026-09-29)

**Guard:** Guarded by `TestParityReaderComfortControls`
([`tests/reader_parity_test.go`](../tests/reader_parity_test.go)) for the ladders, storage keys and
scoping below, and by `TestEditionsNameSharedControlsAlike`
([`tests/iconography_test.go`](../tests/iconography_test.go)) for the words; the glyphs ride
[`GLYPH-MAP.md`](GLYPH-MAP.md).

The reading-comfort additions of ticket 59 are one design on both editions:

- **Line spacing** and **column width** are adjustable from the reader controls and are global
  appearance choices: they persist across sessions (the desktop's `localStorage` keys
  `dht_leading` / `dht_width`, the extension's `viewerPrefs` in `chrome.storage.local`). Nothing is
  applied until the reader picks one - the shipped measure differs by surface, so no default is
  stamped on load - and the select's first option, **Default**, hands the measure back to the
  surface. The ladders are identical on both sides: line spacing `1.4`, `1.6`, `1.9`, `2.2`; column
  width `36em` (Narrow), `46em` (Normal), `64em` (Wide) and `none` (Full width). On the desktop the
  width applies to and centres the text column of every surface (`main.dht-single`,
  `section.dht-page`, and top-level content blocks on multipage chapters - never `body` or
  `.dht-navbar`); in the extension it is `#content`'s cap.
- **The night-mode quick toggle** (`app.night-mode`, `aria-pressed`) swaps between the day family -
  `light`, `sepia` - and the night family - `dark`, `night` - remembering the last theme picked
  from each family (the desktop's `dht_theme_day` / `dht_theme_night`, the extension's `dayTheme` /
  `nightTheme` inside `viewerPrefs`), defaulting to `light` / `night` when a family was never
  chosen. **Reset text size** (`action.reset`) returns the size to the shipped default and persists
  the choice, exactly as the A-/A+ buttons would.
- **Zoom stays per session** on both sides, and so does the desktop's **fit-width** mode for
  image-page books (comics, scans): a class on the root plus a zoom-compensated width variable,
  carried like the zoom percent itself (sessionStorage `dht_fitw`, and the `w` query parameter that
  rides the same link rewriting as `z`). The toggle button appears only where image pages exist.
- **Storage scoping is unchanged**: appearance choices survive sessions, zoom-class state does not,
  and nothing here migrates values saved by earlier versions.

What is intentionally desktop-only: **keyboard page turning** (the arrows and the space/shift-space
bar at the scroll edges, with the same behavior as PageUp/PageDown, and a guard that yields every
key to a focused control or an in-book link - one keyboard owner in `navBarScript`, coordinated with
the accessibility pass), because the extension's viewer is one scrolling document the browser
already keys through; the **fit-width zoom mode**, because the extension has no percentage zoom for
it to sit beside and its page images already fill the reading column; and the **progress-bar
readout** (a focusable `progressbar` whose percentage shows on hover or focus), because the
extension states progress as numbers in its own status bar.

Sources: `readerScript` / `navBarScript` in
[`navbar.go`](../internal/htmlgen/navbar.go), `DEFAULT_PREFS` / `applyPrefs` / `wireToolbar` in
[`viewer.js`](../extension/src/viewer.js), `viewer.html` / `viewer.css`.

### Reader fonts

**Guard:** Guarded by `TestParityReaderFonts` ([`tests/reader_parity_test.go`](../tests/reader_parity_test.go)),
which compares the three stacks of both `FAMILIES` literals, spaces and double quotes dropped, and the
values printed below.

Serif / sans / mono families, the same stacks both sides (spacing and quoting differ and do not matter):
`serif` = `Georgia,"Times New Roman",serif` · `sans` = `"Segoe UI",system-ui,Arial,sans-serif` ·
`mono` = `"Cascadia Code",Consolas,monospace`. Sources: `readerScript` `FAMILIES` in
[`navbar.go`](../internal/htmlgen/navbar.go), `FAMILIES` in [`viewer.js`](../extension/src/viewer.js).

### Vocabulary glyphs (2026-09-25)

**Guard:** `tests/iconography_test.go` - both tables hold the vendored drawings of `assets/glyphs/` verbatim,
every glyph the extension names is in its table, and the two editions call a shared control by the same
words in all thirteen languages. `internal/htmlgen/glyphs_test.go` pins the paging pair and the reader's
glyph-only controls.

One meaning, one picture, one name in both editions (`ICON-SET` rules 1-3; the inventory is
[`GLYPH-MAP.md`](GLYPH-MAP.md)). Where both editions show the same control they draw the same vocabulary
glyph: the table of contents is `nav.contents` under the words "Table of contents" (Go `i18n` key = the
extension's `ttToc`, per language). Text size is `action.text-smaller` / `action.text-larger`, the text
layer `view.text-layer`, the theme select `app.theme` and the page jump `nav.go-to-page` (`ICON-SET` 0.15),
each named alike on both sides (Go "Smaller text" / "Larger text" / "Text layer" / "Theme" / "Go to page" = the
extension's `ariaSmallerText` / `ariaLargerText` / `ttOcrLayer` / `ariaTheme` / `ttGoToPage`). The
reading-comfort controls joined them on 2026-09-29 (ticket 59): the night-mode toggle is `app.night-mode`
("Night mode" = `ariaNightMode`) and the size reset is `action.reset` ("Reset text size" = `ariaResetTextSize`,
the record's name qualified by its object as the catalog qualifies `action.convert` by its target). The
Pages drawer button of the launcher and of the extension options page is the same pair since D2HTML-0190
(2026-12-07): `nav.menu` under the Pages words (`pagesLabel` on both sides, unchanged), the label naming
the destination it opens while the drawing names the menu meaning. Since D2HTML-0338 (2026-12-22), the text
layer toggle draws `view.text-layer` / `view.text-layer--off` beside a swapping caption (`Hide text` /
`Show text` = `pageOcrHide` / `pageOcrShow`) with matching `title`/`aria-label`, width reservation, and no
`aria-pressed`; the night toggle keeps `aria-pressed`. The theme options are words on either
side. Colour is `currentColor`, never a literal
(`ICON-RENDER` rule 2).

Glyphs one edition has and the other does not, by surface rather than by drift: the paging pair
(`media.previous` / `media.next`) exists only in the desktop book, which pages
and has an index page; the extension's viewer is one scrolling document. `feature.continue-reading`
is drawn by both since 2026-09-29 (ticket 53): the desktop index page's continue link and the
extension's resume offer. `action.save` and `action.export` exist only in the extension's viewer and popup (and, since slice X1 of ticket 119, its options
page, which also draws `app.settings`, `system.internet`, `action.import`, `action.extract-text`, `action.text-settings`,
`app.info`, `action.copy`, `action.remove`, `action.download`, `action.retry`, `action.cancel`, `app.help` and `content.document`,
the launcher's meanings; the first three were vendored with that slice);
`nav.open-external` marks the outside links of the extension's viewer and popup and, since ticket 119 (slice R1), the
desktop reader's version link (a CSS mask); `action.search` is the Search button of both readers, and `content.image` is the stand-in of a document picture that cannot be shown (see "Missing document pictures"). `nav.expand` / `nav.collapse` are
in both, drawn differently by surface: a button in the extension's table of contents, a CSS mask over the
`<details>` marker in the desktop index. The GUI launcher and the site carry their own inline copies, held to the same vendored files.

The GUI launcher's buttons are a deliberate divergence by surface (2026-10-11, ticket 112, revised
2026-10-20 by tickets 119 and 120): as a desktop window it follows `BUTTONS` 2.0 - every command button
carries its meaning's glyph (the product's recorded policy, `docs/UI_PROFILE.md`), and its one modal
dialog's answers are neutral faces (Cancel first, the affirmative last, the safe answer focused; the
state hues of `ICON-RENDER` 0.19 section 14 are retired). The converted book and the extension are
browser surfaces: their chrome stays mono, and nothing here asks a future editor to "fix" the
launcher's window buttons' glyphs. The launcher's inline glyph table is `BTN_GLYPHS` in
`cmd/doc-html-ui/ui.html`, held to the vendored files by the same guard; `action.retry` and
`action.update` are catalogued meanings since `ICON-SET` 0.31/0.33 and no longer pinned as provisional.

### Missing document pictures (ticket 122, 2026-10-21)

**Guard:** `internal/htmlgen/missingimage_test.go` (the handler is in the head, listens in the capture phase, draws the
vendored `content.image`, makes no request and carries no palette value), `extension/test/missing-image.test.mjs` and
`extension/test/epub-dom.test.mjs` (the stand-in, the listener's wiring, the cover alt), the shared `cover` cases of
`tests/testdata/content_fidelity_cases.json` (`TestContentFidelitySharedCases`, `epub-parity.test.mjs`), and
`tools/uicheck --only reader` (a real failing picture in Chromium, both editions).

A picture of the document that cannot be shown - missing, refused or broken - draws `content.image` with the picture's alt
text in place of the browser's broken-image icon (`ICON-EXTERNAL` section 13 F; `ICON-SET` note on `content.image`).

| Invariant | Go app | Extension |
|---|---|---|
| Trigger | one capture-phase `error` listener on `document` - an error event does not bubble - in the page head, ahead of the first `<img>` ([`missingimage.go`](../internal/htmlgen/missingimage.go)) | the same, installed first in `main()` ([`missing-image.js`](../extension/src/missing-image.js) `installMissingImageFallback`) |
| Result | the failed `<img>` is replaced in place by `span.dht-missing-img`: the `dht-glyph` svg (the vendored `content.image` path) and, when the alt is not blank, the alt as a text span | `span.missing-img`: the `glyph` svg and the alt text span |
| Alt | the picture's own `alt`, trimmed; blank is the glyph alone; no string of this product, so nothing to translate into thirteen languages | the same |
| Request | none: the failed picture is swapped out, never retargeted | the same |
| Valid pictures | untouched: the handler runs only for a picture whose load failed | the same |
| OCR overlay guard | leaves a picture inside `.ocr-fig` untouched so plates stay pinned to its box | leaves `.ocr-overlay-img` and pictures inside `.ocr-overlay` untouched (`D2HTML-0197`) |
| Cover wrapper | the `<title>` of a single-image SVG wrapper, whitespace collapsed, is the `<img>` alt; "" when the wrapper has none ([`normalize.go`](../internal/epub/normalize.go) `svgTitleText`) | `coverSvgTitle` ([`epub-normalize.js`](../extension/src/epub-normalize.js)); an `alt` on the `<image>` still wins |
| Shared cases | the `alt` of each `cover` case in `tests/testdata/content_fidelity_cases.json` | the same file |

Intentional differences (do NOT "fix"):

- Layout follows the surface: the book's stand-in is `inline-flex` (the book's own CSS decides how a picture displays), the
  viewer's is a centred block, as every picture of the viewer is.
- A picture that is not in the EPUB archive: the viewer's renderer shows the stand-in for it (`rewriteImg`, `convertSvgImage`), where
  it used to drop the `<img>` (a cover wrapper left an `<img>` with no src); the desktop copy keeps the `<img>` pointing at the missing file and the handler catches it.
- The viewer's OCR queue puts a picture back when recognition fails; it puts back the stand-in when a load error replaced the
  picture first (`missingImageFor`).

### PDF reflow heuristics

**Guard:** Guarded by `TestParityReflowConstants`.

| Constant | Value | Go | JS |
|---|---|---|---|
| Paragraph Y-gap factor | `1.5` x median line spacing | `extract.go` (`medianGap*1.5`) | `PARA_GAP_FACTOR` [`reflow.js:19`](../extension/src/reflow.js#L19) |
| First-line indent threshold | `8` pt | `indentThreshold` | `INDENT_THRESHOLD` [`reflow.js:17`](../extension/src/reflow.js#L17) |
| Left-margin baseline | 25th percentile of first-word X | `extract.go` | `reflow.js` |
| Median line-spacing fallback | `12` | `extract.go` | `reflow.js` |
| Ligature-artifact filter | `>= 4` tokens, every one a letters-only fragment of `<= 2` letters, distinct fragments `<= 0.5` x tokens | `isLigaturesArtifact`, `ligature*` | `isLigaturesArtifact`, `LIGATURE_*` in [`reflow.js`](../extension/src/reflow.js) |
| Heading word caps | "short" `<= 8`, "medium" `<= 14` **script-aware words** | `classifyBlock`, `scriptWords` | `classifyBlock`, `countWords` [`reflow.js`](../extension/src/reflow.js) |
| CJK word estimate | a run of Han / Hiragana / Katakana counts as `ceil(runes / 2)` words; every other run (Hangul included - Korean spaces its words) counts as one; whitespace ends a run, a token mixing scripts counts each run on its own | `cjkRunesPerWord`, `scriptWords` | `CJK_RUNES_PER_WORD`, `countWords` |
| Heading centring baseline | centred = more than `headingCenterSpaces` (8) past **the page's own left margin** - the smallest leading-space count of the page's text lines - not past column 0 | `pageLeftMargin`, `headingCenterSpaces` | the geometric `isCentered` already measures against the 25th/75th-percentile text column, so no constant |

Both sides now name these constants (Go: a documented `const` block in `extract.go`; JS: the
`*_FACTOR`/`*_THRESHOLD`/`LIGATURE_*`/`CJK_RUNES_PER_WORD` consts in `reflow.js`) and `tests/parity_test.go` asserts the values match. See
the JS-only additions under [Intentional divergences](#intentional-divergences-do-not-fix).

The word caps count **script-aware words**, not whitespace tokens (ticket 73, corpus case
`zh-textpdf-un-a-res-70-1`): Chinese and Japanese write without spaces, so whitespace alone counted a
whole paragraph as one or two "words" - always short, and on a page whose every line read as centred,
every paragraph became a heading (400 of them on 32 pages). Both editions now count a Han / Hiragana /
Katakana run as `ceil(runes / 2)` words; the centring signal is measured from the page's own left margin
so a whole-column indent stops faking centreing. The shared case table
[`tests/testdata/pdf_heading_cases.json`](../tests/testdata/pdf_heading_cases.json) drives both editions'
`classifyBlock` unit tests (Go: `TestClassifyBlockSharedCases`; JS: the shared heading fixture in
`reflow.test.mjs`), and `TestParityReflowConstants` fails if either stops reading it.

The ligature-artifact filter drops a row only when all three parts of the signature hold - enough tokens,
each a short letters-only fragment, and mostly repeats - because each part alone matches real text. Its
earlier form (average word length under 3 letters over 4 or more words) dropped "Text of page 2", "Is it so?
I do." and short verse or dialogue. A residue is accepted: a bare run of repeated one- or two-letter words
with no punctuation ("no no no no") still reads as an artifact. The filter runs on every text path: per block
on the desktop's PDFium path, per row on the desktop's pure-Go path and in the extension. The shared case
table [`tests/testdata/ligature_artifact_cases.json`](../tests/testdata/ligature_artifact_cases.json) drives
both editions' unit tests, and `TestParityReflowConstants` fails if either stops reading it.

### PDF page-image selection

**Guard:** The synthetic two-layer case in `tests/testdata/pdf_mrc_pair.json` is read by both editions'
tests. A future ticket would also pin `aspectRatioTolerance` == `ASPECT_RATIO_TOLERANCE` and the
keep-the-largest rule.

When a PDF page yields more than one raster, both editions collapse ordinary **proportional-scale
duplicates** - the same picture embedded at two resolutions - down to the largest, so a scanned page
is not shown twice. Layered MRC pages use the composition rule below first.
The signal is the aspect ratio: a uniform scale preserves it, so two rasters whose ratios match within
**`aspectRatioTolerance = 0.01` (1%)** are the same image and only the larger is kept. Differently-shaped
images (a composed page: an illustration beside a figure) are all kept - guessing "the page" among genuinely
distinct images would be wrong as often as right.

Go: `internal/pdf/images.go` `selectPageImages` / `sameShapeRaster` / `betterPageRaster` / `aspectRatioTolerance`.
JS: `extension/src/pdf-images.js` `dedupeSameShape` / `sameShapeRaster` / `ASPECT_RATIO_TOLERANCE`.

**Which rasters reach the reader - the same rule on every path.** Both editions show every raster a page
paints, whatever its size, and whether OCR is on or off; the dedupe and MRC composition above decide
which page image reaches the reader. The desktop extracts them during conversion; the extension
extracts a page's rasters lazily, as the reader scrolls near
the page (`viewer.js` `deferPageImages`), on the default path as well as with OCR on. What the OCR option
decides is only whether the shown pictures are recognized. One named difference sits on that side: the
extension does not queue a raster under **`OCR_MIN_SIDE = 64`** px on a side for recognition (`pdf-images.js`
`ocrWorthy`, marked `data-dht-no-ocr`) - an icon or a bullet carries no line of text - while the desktop has no
such gate. It changes recognition cost, never what is displayed. Ticket 77 measured both halves of the old
gap on the corpus: extraction used to run only with OCR on, and even then pdf.js hands over a JPEG it decoded
through the browser's `ImageDecoder` as a `VideoFrame`, which the extractor did not recognize, so most
illustrations were dropped silently (`en-illpdf-little-nemo`: 1 of the desktop's 15 images; 10 of the
other 14 were `VideoFrame` JPEGs, 4 were icons under the old 64 px display floor).

**MRC page composition.** Before same-shape deduplication, the desktop recognizes a pair with one
unmasked background and one same-shape `/Mask` foreground with at least four times the background's
pixel count. It decodes the JBIG2 stencil, scales the background to foreground size, and writes one
composed JPEG for display and OCR (`internal/pdf/mrc.go`).
If a mask or raster cannot be decoded, it falls back to the existing unmasked-raster preference. A
soft `/SMask` does not trigger this rule. The extension has no separate `/Mask` signal in pdf.js's
image objects, so a pair of same-shape images with a smaller side of at least 256 pixels and at least
a 4:1 pixel-count ratio uses pdf.js's full-page render. That preserves the PDF paint order, mask,
and paper colour. If rendering fails, it uses the extracted images. This geometric trigger can also
rasterize an ordinary pair embedded at
very different resolutions; the resulting page still shows its painted content.

The **thumbnail** half of the problem is handled asymmetrically by construction, not by drift (see
[Intentional divergences](#intentional-divergences-do-not-fix)): the Go extractor drops pdfcpu's `/Thumb`
image explicitly (`img.Thumb`), while the extension never sees a thumbnail at all - it mines the page's
paint operators, and a `/Thumb` is a page-dict entry the content stream never paints.

### EPUB TOC parsing

**Guard:** Prose only. A future ticket would pin the source priority and the `<nav>` selection order,
most cheaply by running one fixture EPUB through both parsers and comparing the trees.

| Rule | Both sides |
|---|---|
| TOC source priority | EPUB3 `nav.xhtml` (`properties="nav"`) preferred; EPUB2 `toc.ncx` used **only** if nav yields 0 entries |
| NCX item lookup | `<spine toc="..">` idref first, then media-type `application/x-dtbncx+xml` |
| `<nav>` selection order | `epub:type="toc"` -> `role="doc-toc"` -> first `<nav>` |
| Entry survival | drop an entry whose target is unresolvable **unless** it has surviving children (then it becomes a label-only node) |
| Label | first `<a>` (or `<span>`) not inside a nested `ol`/`ul` |

Sources: [`internal/epub/toc.go`](../internal/epub/toc.go), [`extension/src/epub.js`](../extension/src/epub.js).
A TOC target resolves through `resolveBookPath` from the TOC document's folder in both editions (next
section), so a root-relative, backslash or `?query` target reaches the same chapter; the desktop app
used to join the raw value itself and drop all three (audit finding E36).
Title whitespace normalization (Go NCX now uses `collapseWS`, matching the nav path and the extension)
was aligned in the 2026-07-01 parity pass. External TOC links (ticket
`bugfix-reader-layer-and-single-page`, 2026-09-25): Go's `ExternalHref` ([`links.go`](../internal/epub/links.go))
counts any scheme or `//` prefix as external, keeps `http`/`https`/`mailto` entries as written (never under
the base folder) and turns any other scheme (`javascript:`, `data:`, `vbscript:`, `tel:`, ..) into a
label-only entry. The extension's `isExternalHref` (any `://`, or `mailto:`/`tel:`/`data:`) drops every
external entry, and a `javascript:` value fails `resolveBookPath` (colon), so neither edition ever renders a
script link. The remaining intentional difference - Go keeps web/mail TOC entries, the extension drops them
(single in-memory DOM) - is listed under [Intentional divergences](#intentional-divergences-do-not-fix).

### EPUB href resolution

**Guard:** Guarded by the shared fixture [`tests/testdata/epub_href_cases.json`](../tests/testdata/epub_href_cases.json),
which `TestResolveBookPathSharedCases` ([`internal/epub/resolve_test.go`](../internal/epub/resolve_test.go)) and
`resolveBookPath: shared Go/JS fixture` ([`extension/test/epub.test.mjs`](../extension/test/epub.test.mjs)) both
run. A case added for one edition runs against the other. Where TOC entries and chapter links land is
guarded the same way by [`tests/testdata/epub_target_cases.json`](../tests/testdata/epub_target_cases.json)
(`TestTOCTargetSharedCases` / `TestLinkTargetSharedCases` in [`internal/epub`](../internal/epub/target_parity_test.go),
`resolveTocAnchor` / `rewriteAnchor: shared Go/JS target fixture` in
[`extension/test/epub-parity.test.mjs`](../extension/test/epub-parity.test.mjs)).

Every name the book supplies - the container `full-path`, each manifest href, each TOC target, a
root-relative chapter link, and (in the extension) every link and image - becomes a path through one
function, `resolveBookPath`
([`resolve.go`](../internal/epub/resolve.go), [`epub.js`](../extension/src/epub.js)). Ticket
`hotfix-epub-href-containment` introduced it after a crafted spine made the desktop single-page merge read
and then delete a file next to the book.

| Step | Both sides |
|---|---|
| 1 | cut `?query` and `#fragment` off the **raw** value, so an encoded `%23` stays part of the file name |
| 2 | percent-decode once; a malformed or non-UTF-8 escape keeps the raw text |
| 3 | `\` is a separator |
| 4 | refuse a colon (drive letter, scheme, stream), a leading `//` (UNC), control characters, a segment ending in a dot or space, and DOS device names (`CON`, `NUL`, `COM1`..) |
| 5 | a leading `/` is relative to the book root; anything else resolves against the referring file's directory |
| 6 | the result must name something strictly inside the book, or the name is dropped |

A manifest item that fails is dropped with a warning (Go: localized log line, extension: console), and its
spine entries go with it; a spine item whose file is missing costs only that chapter. A chapter link
written from the book root (`/OEBPS/ch2.xhtml`, or with backslashes) reaches the book root in both
editions: the desktop app rewrites it relative to its file, because under `file://` a leading slash
names the drive root (audit finding E37); a relative link keeps its own resolution.

**Container.** `META-INF/container.xml` names the package document by the first `<rootfile>` whose
media type is `application/oebps-package+xml` or whose `full-path` ends in `.opf` (any letter case), with a
non-empty path. A container naming only other renditions has no package, and both editions refuse the
book rather than read some other file as one; the extension used to fall back to the first rootfile of
any type (audit finding B48). Guarded by [`tests/testdata/epub_container_cases.json`](../tests/testdata/epub_container_cases.json)
(`TestContainerSharedCases`, `parseContainer: shared Go/JS fixture`). Go: `epub.go` `parseContainer`.
JS: `epub.js` `parseContainer`. The Go app resolves
once, at OPF parse time, and every later stage uses the resolved `ManifestItem.Href` - a decoded file path
that generated HTML escapes through `URLPath`.

Intentional difference: case collisions. The Go app writes files, so it compares its generated names
(`index.html`) with book files ignoring case and warns when two archive entries differ only in case (NTFS
would keep one). The extension keeps entries in a `Map` keyed by exact name, where nothing is overwritten.

### EPUB and HTML content fidelity (2026-09-25)

**Guard:** Guarded by the shared fixture [`tests/testdata/content_fidelity_cases.json`](../tests/testdata/content_fidelity_cases.json)
- charset, XHTML-syntax and cover-SVG cases - run by `TestContentFidelitySharedCases`
([`internal/epub`](../internal/epub/content_parity_test.go)), `TestCharsetSharedCases`
([`internal/htmlconv`](../internal/htmlconv/parity_test.go)) and the `content fidelity: shared Go/JS ..`
tests in [`extension/test/epub-parity.test.mjs`](../extension/test/epub-parity.test.mjs).

Ticket `06_2026-09-24_bugfix-epub-html-content-fidelity` moved the desktop EPUB normalization onto the
parsed tree and made HTML input charset-aware; ticket 45 (audit finding B46) ported the three extension
halves it had left open:

| Behaviour | Go app | Extension |
|---|---|---|
| Single-image SVG cover -> `<img>` | DOM, only the outermost `<svg>` whose sole drawing is one `<image>` (title, desc, defs, metadata and whitespace aside) ([`normalize.go`](../internal/epub/normalize.go) `rewriteCoverSVGs`; its `<title>` is the `<img>` alt, see "Missing document pictures") | the same rule ([`epub-normalize.js`](../extension/src/epub-normalize.js) `coverSvgImage`, used by `epub.js` `convertSvgImage`); any other SVG stays whole, text and all, its `<image>` pointed at the in-memory picture |
| Link rewrites | real link attributes only, resolved per file ([`links.go`](../internal/epub/links.go) `rewriteLinks`) | `<a>` on the DOM, resolved per chapter (`rewriteAnchor`) - same model |
| XHTML self-closing tags (`<a id/>`, `<script/>`, `<title/>`) | expanded before parsing, for an item of the XHTML media type or an `.xhtml`/`.xhtm` name, the nav document included; an empty SVG `<title/>` no longer swallows what follows | the same token rewrite (`epub-normalize.js` `xhtmlToHtmlSyntax`) before `renderChapter` parses the chapter as `text/html` |
| Unterminated tag (a `<` with no `>` anywhere after it) | the tokenizer drops the incomplete token and the bytes after it | the rewrite emits the rest of the chapter verbatim and stops - the viewer keeps what the desktop drops; both linear (ticket 86) |
| Chapter charset | BOM, then XML declaration, then meta charset; undeclared is UTF-8 ([`charset.go`](../internal/epub/charset.go)) | the same order ([`charset.js`](../extension/src/charset.js) `decodeChapter`, behind `epub.js` `decodeText`) |
| HTML-input charset | BOM, then meta charset (a UTF-16 label read from ASCII is UTF-8), then detection: valid UTF-8 is UTF-8, anything else windows-1252, and a windows-1252 or Latin-1 label on valid UTF-8 reads as UTF-8 ([`htmlconv`](../internal/htmlconv/extract.go) `parseDocument`) | the same ([`charset.js`](../extension/src/charset.js) `decodeHtml`, used by `html.js`) |
| Long-chapter splitting | [`htmlsplit`](../internal/htmlsplit/) splits through wrappers, by characters, keeping root attributes and retargeting links | none - the viewer renders one DOM, nothing to split (by construction) |
| HTML input images / styles | copied locally ([`internal/assets`](../internal/assets/)) | the viewer cannot reach a local page's sibling files (by construction) |

### HTML input language

**Guard:** Guarded by the shared fixture [`tests/testdata/html_lang_cases.json`](../tests/testdata/html_lang_cases.json)
(`TestLangSharedCases` in [`internal/htmlconv`](../internal/htmlconv/parity_test.go), `parseHtml: declared
language` in [`extension/test/html.test.mjs`](../extension/test/html.test.mjs)).

The language a converted HTML page declares comes from the same place in both editions: `<html>` first,
then `<body>` (only the body's content is kept, so its declaration is lifted), each by `lang` and then
`xml:lang`, a blank value counting as none. The extension used to read `<html lang>` only (audit finding
E28). One difference stays, by design: the desktop app copies the tag as found into the output's
`<html lang>`, the extension normalizes it (`lang.js` `normalizeLangTag`: `en_us` becomes `en-US`, a tag it
cannot read becomes none), because the viewer compares it with its own detection. Consequence: an
unusual tag (`x-klingon`, `zh-Hant-TW`) is declared as written by the desktop app and shortened or dropped
by the extension, which then falls back to detecting the language from the text. Go:
`htmlconv` `rootAttrs`. JS: `html.js` `declaredLang`.

### Markdown sections

**Guard:** Guarded by the shared fixture [`tests/testdata/md_section_cases.json`](../tests/testdata/md_section_cases.json)
(`TestSectionsSharedCases` in [`internal/md`](../internal/md/parity_test.go), `parseMarkdown: sections` in
[`extension/test/md.test.mjs`](../extension/test/md.test.mjs)).

A Markdown document pages at its top-level `<h1>` and `<h2>` headings in both editions; text before the
first heading is a section of its own. A heading inside a blockquote or a list item belongs to that block
and opens no section. The desktop app used to cut at every `<h1`/`<h2` in the rendered HTML, splitting a
blockquote across two pages with unbalanced markup (audit finding E26). Go: `md` `splitBySections`
(depth-tracking tokenizer over goldmark's output). JS: `md.js` `parseMarkdown` (the fragment's top-level
nodes of marked's output).

A contents entry of a section is named by its heading only, never by the heading glued to the section's
first words (D2HTML-0172). Go: `htmlgen` `BuildFallbackTOC` (multi-page output; the rule holds for every
format without authored contents - a page that does not open with a heading, and every PDF page, keeps its
text snippet), pinned by `TestBuildFallbackTOC_PageNamedByOpeningHeading` and
`TestBuildFallbackTOC_GuessedHeadingsKeepSnippet`. JS: `md.js` `parseMarkdown` (the section's `toc` entry).
Intentional difference: the desktop also lists a page's deeper headings below it, and a page without an
opening heading under its first words; the extension's Markdown contents hold the `h1`/`h2` sections only.

### Single-page merge and the reader layer (2026-09-25)

**Guard:** Prose only on the cross-edition side. The desktop behaviour is pinned by
`internal/htmlgen/merge_test.go` and `reader_key_test.go`; nothing runs the extension against it.

Ticket `09_2026-09-24_bugfix-reader-layer-and-single-page` fixed the desktop merge and reader script.
Checked against the extension on the same date:

| Behaviour | Go app | Extension |
|---|---|---|
| Merging chapters into one page | [`merge.go`](../internal/htmlgen/merge.go) `prepareMerge`: relative `src`/`href`/`srcset` and CSS `url()` (style attributes, `<style>` blocks) rebased from the chapter folder to the merged page's folder; only **colliding** ids renamed `cN-<id>`, so book CSS aimed at ids keeps working | `renderChapter` namespaces **every** id `d<index>-<id>` in one in-memory DOM and loads images as `blob:` URLs, so there is no folder to rebase (by construction) |
| `chapter.html#note` and bare `chapter.html` links | in-page `#<id>` / `#dht-ch-N` chapter marker; a root (`<body>`) id lands on the marker | `rewriteAnchor`: `#d<idx>-<frag>` / `#epub-sec-<idx>`; root ids re-exposed as marker anchors - same model |
| Reading-position key | `epub.Book.ReaderKey` from source name + size + original title + page count, set once before translation | the same four inputs through `reading-position.js` `readerKey` (FNV-1a 64), bound once in `setPageTotal`, before any translation can rewrite the title - see [Reading position (resume)](#reading-position-resume-2026-09-29) |
| Restore vs URL fragment | restore only when `location.hash` is empty | same rule: the resume offer is skipped when `location.hash` is set; a TOC click scrolls to the anchor directly (`scrollToAnchor`) |
| Single-page contents | [`singlecontents.go`](../internal/htmlgen/singlecontents.go) maps EPUB navigation and PDF bookmarks through merge anchors; heading fallback injects unique ids; a compact, closable panel tracks the visible section. Untitled image pages retain the page selector. | [`viewer.js`](../extension/src/viewer.js) provides a collapsible contents panel for authored EPUB navigation and PDF outlines, with in-page anchors and visible-section tracking. It overlays narrow screens and closes with Escape; image-only pages have no manufactured entry. |
| Script literals / hrefs | `jsString` (JSON) for script values, `epub.URLPath` for every generated path | links stay DOM attributes set through `setAttribute` - nothing is spliced into script text |

### Comic archive page order and entry filter

**Guard:** Guarded by `TestParityComicPageFilter` for the page-extension set, and by the shared archives in
[`tests/testdata/archive-parity/`](../tests/testdata/archive-parity/) (generated by its `gen.go`) for the
listing - a symlink among the pages, a TAR entry named three ways, a ZIP behind a stub - read by
`TestArchiveParityComics` ([`internal/comic`](../internal/comic/archive_parity_test.go)) and `archive
fixtures: shared Go/JS page lists` ([`extension/test/comic.test.mjs`](../extension/test/comic.test.mjs)).
Page order (`naturalLess` / `naturalCompare`) beyond those lists is prose only.

A comic archive (CBZ/CBR/CB7/CBT) is a container of page images with no text layer; the reader OCRs each
page into translatable plates (forced on, like a standalone image - opening a comic *is* the request to
read its bubbles). Two rules must match exactly on both editions, or the same archive reads with different
pages, or the same pages in a different order:

- **Page order is natural (numeric-aware) filename order.** Page order *is* archive entry order by
  filename, so this is correctness, not cosmetics: a plain lexicographic sort puts `page10.jpg` before
  `page2.jpg`. Runs of ASCII digits compare by value; equal value (`"2"` vs `"02"`) breaks toward the
  shorter raw run so the order is total and stable. Go: [`internal/comic/natural.go`](../internal/comic/natural.go)
  `naturalLess`. JS: [`extension/src/comic.js`](../extension/src/comic.js) `naturalCompare`.
- **Page-entry filter.** A page is a regular file whose extension is one of **`png jpg jpeg gif webp bmp`**
  (TIFF deliberately excluded - browsers cannot display it, and it is vanishingly rare in comics).
  Ignored: directory entries, `ComicInfo.xml`, `Thumbs.db`, hidden dotfiles (`.DS_Store`, `._*`), and
  anything under `__MACOSX/`. Go: `internal/comic/extract.go` `pageExts` / `isPageEntry`. JS:
  `extension/src/comic.js` `PAGE_EXTS` / `isPageEntry`. Guarded by `tests/parity_test.go`
  (`TestParityComicPageFilter`).
- **TAR entry names follow Go's `archive/tar`** (2026-09-25). A GNU `L` record names the next entry, a
  PAX `x` record's `path=` / `size=` override the next header, a `GNU.sparse.*` key marks the entry sparse
  (skipped - its stored bytes are not the page), the ustar prefix field is joined only in USTAR/PAX headers
  (a GNU header keeps other data there), and a `\0` typeflag counts as a regular file unless the name ends
  in `/`. With both a GNU `L` record and a PAX `path=`, the `L` name wins, as `archive/tar` applies it
  after merging the PAX record (the extension had it the other way round, audit finding B31). The `L`/`K`/`x` records are consumed and not counted as entries, as in Go, so the entry budget
  matches too. Go: [`readers_tar.go`](../internal/comic/readers_tar.go) (`tar.Reader`). JS: `comic.js`
  `tarEntries`, pinned by `test/comic.test.mjs`. Before this the extension read only the 100-byte name
  field and the prefix, so long page names and PAX archives listed different pages than the desktop.

Container support differs by capability, not drift (see [Intentional divergences](#intentional-divergences-do-not-fix)):
the desktop app opens all four (CB7 via pure-Go `bodgit/sevenzip` and CBR via pure-Go `nwaples/rardecode/v2`, with user-installed 7-Zip retained strictly as an optional fallback), while the
extension opens **CBZ (ZIP) and CBT (TAR) only** - a browser has no RAR/7z decoder and cannot shell out,
so it recognizes a CBR/CB7 by signature and shows a "use the desktop app" notice.

- **Desktop fatal I/O abort (`D2HTML-0403`, 2026-12-24).** In Go comic extraction (`internal/comic`),
  any output-write failure (`fsutil.Write`, `fsutil.WriteFile`) and any source-read OS/device I/O failure
  (during archive open/read, `pg.open()`, `CopyCapped`, or 7-Zip `openExtracted` `Lstat`/`Open`) abort
  extraction immediately with a wrapped `*fsutil.IOError`, route to `ExitIOError` (`2`, matching
  `OCR-INVOCATION` section 1) with a plain localized message naming the target or source disk/folder,
  run output cleanup, and write no completion record. Archive-format corruption inside a readable archive
  (such as `zip.ErrChecksum`, `flate.CorruptInputError`, or `io.ErrUnexpectedEOF`) remains skippable.
  The browser extension renders pages inside a live tab without local disk writes or raw device handles;
  its per-page failure notice is documented below (`D2HTML-0404`).
- **Desktop truncated-page validation and missing-pages notice (`D2HTML-0405`, 2026-12-24).** In Go comic
  extraction (`internal/comic`), each extracted page undergoes lightweight zero-raster-allocation
  completeness validation before entering the book: PNG (chunk framing from `IHDR` through `IEND`), JPEG
  (`SOI` `FF D8` + `EOI` `FF D9`, ignoring trailing zero bytes), GIF (`GIF87a`/`GIF89a` header + `0x3B`
  trailer), WebP (`RIFF` declared length), BMP (header, DIB, and pixel-offset bounds), and JXL
  (codestream/container signature only; full decode stays in `jxl.NormalizeBook`). Truncated or invalid
  pages are removed and skipped rather than kept as broken images. Every skipped page inside a readable
  archive (corrupt, truncated, oversized, or dropped during 7-Zip unpack) is recorded on
  `epub.Book.SkippedPages` in natural order, printed as a localized console summary naming the missing
  entries, and rendered as a localized `.dht-missing-pages` notice (using reading-theme variables and
  chrome `lang`/`dir`, preserving `<html lang>`) in multi-page `index.html`, single-page `index.html`,
  and the single surviving page when only one page remains.
- **Desktop TIFF fatal I/O and missing-frame reporting (`D2HTML-0406`, 2026-12-24).** In Go standalone image
  and multi-frame TIFF extraction (`internal/img`), `encodePNG`, `copyFile`, and page HTML writes use
  atomic `fsutil.Write`/`fsutil.WriteFile` and wrap write failures as `*fsutil.IOError` (`ExitIOError=2`
  through `internal/pipeline`, with cleanup and no completion record). OS/device source read errors in
  `copyFile`, `tiffFrameOffsets`, and `decodeTIFFFrame` (including `limits.TIFFFrameSize` probing and
  errors swallowed or stringified by `tiff.Decode`) abort immediately with fatal read `*fsutil.IOError`
  naming the source path. Genuine corrupt or oversized TIFF frames inside a readable file remain
  skippable and are recorded on `epub.Book.SkippedPages` as `<filename> (frame <N>)` so the console
  summary and generated `.dht-missing-pages` HTML notice name them. The browser extension has no
  multi-frame TIFF decoder and no local disk writes.
- **Extension comic failed-page notice, truncated-page validation, and image alt text (`D2HTML-0404`, `D2HTML-0415`, 2026-12-25).** In the browser
  extension viewer (`extension/src/viewer.js` `insertComicPage`, `viewer.css` `#content .comic-page-error`),
  each inflated page passes lightweight zero-raster-allocation structural validation (`validateComicImage` in
  `extension/src/comic.js`, mirroring `internal/comic/validate.go` for PNG `IHDR`..`IEND`, JPEG `SOI`/`EOI`
  with trailing zero padding, GIF `GIF87a`/`GIF89a` + `0x3B`, WebP `RIFF` length, BMP header/DIB/pixel-offset
  bounds, and JXL signature via `isJxl`). When validation, inflation, or decoding fails (`pg.load()` /
  `validateComicImage()` / `imageBlob()` rejection or `img` load `error`), the `.comic-page-pending` placeholder
  (or failed `<img>` / `.ocr-pending` wrapper) is replaced in place by a localized `.comic-page-error` notice
  (`role="note"`, chrome `lang`/`dir`, preserving `<html lang>`) styled with reader theme tokens and naming
  the 1-based page number (`vComicPageFail`) plus the archive entry name wrapped in `<bdi dir="auto">`.
  Truncated pages are therefore not rendered half-drawn or sent to OCR, and partial HTML export counts only
  surviving pages. Loaded comic page images receive `data-comic-page="1"` (so `missing-image.js`'s
  document-level capture listener leaves them to the comic error handler) and a localized `img.alt` matching
  desktop page numbering (`vComicPageAlt`: `{title} - page {n} of {total}`).
  Divergence from desktop: the extension skips raw OS/device I/O fatal aborts because it reads archives from
  in-memory tab buffers with no local disk writes, and reports each failed page inline where its placeholder
  sat rather than in an upfront summary list because inflation is lazy on scroll.

### Input limits

**Guard:** Guarded by `TestParityInputLimits` ([`tests/limits_parity_test.go`](../tests/limits_parity_test.go)),
which compares the Go and JS values and pins the published numbers. Ticket
`12_2026-09-24_bugfix-resource-budgets`.

One hostile or merely huge file must be turned into a message before it is allocated: the desktop app
ships a 32-bit build with a 2 GB address space, and a browser tab has less. Both editions probe first (an
archive listing, an image header) and refuse or degrade from the probe. The same archive must be refused
by both editions, so these numbers are one invariant:

| Limit | Value | Go | JS |
|---|---|---|---|
| Archive entry count (EPUB, CBZ, CBT; CBR/CB7 desktop only) | `20000` - also the comic page cap | `limits.MaxArchiveEntries` | `ARCHIVE_MAX_ENTRIES` |
| Archive unpacked total, over the entries that will be unpacked | `4 GB` (`4 << 30`) | `limits.MaxArchiveTotalBytes` | `ARCHIVE_MAX_TOTAL_BYTES` |
| One EPUB file | `100 MB` | `internal/epub` `maxEntryBytes` | `EPUB_MAX_ENTRY_BYTES` |
| One comic page | `200 MB` | `internal/comic` `maxPageBytes` | `COMIC_MAX_PAGE_BYTES` |
| One document read whole (TXT, Markdown, FB2, RTF, HTML) | `100 MB` | `limits.MaxTextInputBytes` | `TEXT_MAX_INPUT_BYTES` |
| Full image decode (desktop only) | `100` megapixels and `32768` px per side | `limits.MaxImagePixels` / `MaxImageSide` | - (the browser decodes images itself) |

The rules that go with the numbers:

- **Listing first.** Entry count and unpacked total are checked from the ZIP central directory, the TAR
  headers or `7z l -slt` before any entry is unpacked; over either, the whole archive is refused with a
  localized message naming the limit. The total counts only the entries that will be unpacked (an entry
  skipped for its own size does not count).
- **Per-entry caps skip by name.** An entry whose listed size is over its cap is skipped with a warning
  that names it (Go: console/run log; JS: `console.warn`), and the rest of the book converts. An entry that
  holds more bytes than its listing states is an error for that entry, never a silently shortened file
  (Go: `limits.CopyCapped`, and the zip reader's own size check; JS: `inflateRawCapped` capped at the
  listed size).
- **Inflation counts bytes.** Neither edition inflates an entry whole and measures afterwards.
- **A document read whole is sized first** (ticket 47, E27). TXT, Markdown, FB2, RTF and HTML are refused
  over the text budget with a localized message naming it, before any parse. Go checks the size on disk
  and caps the read (`limits.ReadTextInput`); JS checks the fetched bytes before the parser runs
  (`viewer.js` `loadFromData`, `limits.js` `checkTextInput`), because a browser only learns the size
  once it holds them.
- **The extension's page raster is capped** (2026-09-25, extension-only): a scanned PDF page rasterized
  for OCR is drawn at scale 2 unless that canvas would pass `RASTER_MAX_PIXELS` (16 MP) or
  `RASTER_MAX_SIDE` (8192 px), in which case the scale shrinks to fit ([`pdf-images.js`](../extension/src/pdf-images.js)
  `rasterScale`). No shared constant: the desktop app renders pages through its own tools and has the
  decode budget above instead.
- **Symlinks are never followed.** A ZIP entry is a regular file or it is not unpacked, read the way Go's
  `archive/zip` reads the mode (the host that wrote the entry decides: Unix and macOS keep `st_mode`,
  FAT, NTFS and VFAT only a directory bit). A comic's symlink is never a page; an EPUB's is never
  unpacked, and a chapter the spine named through it is dropped. The entry still counts toward the entry
  budget, and in an EPUB toward the unpacked total, as it does on the desktop. On the desktop, files unpacked
  via the optional 7-Zip fallback are `Lstat`-checked. The extension used to keep a symlink as a file holding its target's name
  (audit findings B30, E39). Go: `archive/zip` `FileHeader.Mode`. JS: `limits.js` `zipEntryIsRegular`.
- **Container by signature.** `PK\x03\x04` ZIP, `Rar!\x1a\x07` RAR, `7z\xBC\xAF\x27\x1C` 7z, `ustar` at
  offset 257 TAR; with no signature the file's extension decides (`.cbz` ZIP, `.cbt` TAR, `.cbr` RAR,
  `.cb7` 7z) in both editions, and a ZIP behind a stub is read from where it starts, as `archive/zip`
  finds it (the extension used to fall back to TAR, audit finding B32). Go: `internal/comic`
  `sniffContainer` / `containerKind`; JS: `comic.js` `detectContainer` / `zipBaseOffset`. A RAR saved as
  `.cbz` converts on the desktop via the built-in pure-Go RAR reader (with optional 7-Zip fallback) and is declined in the extension with the "use the desktop
  app" notice.

Desktop-only, by capability: a TIFF frame whose header is over the pixel budget is refused, and a PDF raster
pdfcpu renders as TIFF (Flate CMYK or Indexed CMYK) over the budget is left as a `.tif` rather than turned into
the PNG the browser can show (converting either needs the full decode). An image on a page over the budget is shown untouched and OCR
degrades: Tesseract still reads it in its own process, while the in-process passes (staging, grey ladder,
screen pass, plate colours) are skipped with a warning, because shrinking it would itself need the full
decode. The OCR worker pool is `min(CPU count, memory count)`, the memory count assuming four 4-byte
copies of the largest image against 1 GB (32-bit) or 4 GB (64-bit).

### OCR

**Guard:** Guarded by the `TestParityOCR*` family, `TestPlateRulesHaveOneImplementation`
([`tests/parity_test.go`](../tests/parity_test.go)) and, for the plate's CSS, the [shared
appearance](#shared-appearance-ocr-overlay-unit-reader-theme-palette) gate. Individual rows below name
their own test where one exists.

| Contract | Value / rule | Go | JS |
|---|---|---|---|
| Bundled language | `eng` only, provisioned at build time (not committed) | `scripts/lib/tessdata.ps1` `Install-EngTessdata` (every desktop package: build, installer, MSIX, release zip) -> `<exe>/tessdata/eng.traineddata`, same size + SHA-256 as `download.go` `packDigests["eng"]` and `build.mjs` `ENG_TRAINEDDATA_SHA256` (`tests/tessdata_pin_test.go`) | `npm run vendor` -> `vendor/tesseract/lang/` |
| traineddata filename | `<code>.traineddata`, `code` = Tesseract name | [`tessdata.go`](../internal/ocr/tessdata.go) | [`ocr-lang.js`](../extension/src/ocr-lang.js) |
| Plate granularity | one plate per **proximity cluster of confident text lines** (not per paragraph - the engine folds imagery into text paragraphs and splits uniform prose arbitrarily). Flatten the recognition to lines, drop noise (below), then grow a plate while the next line keeps the **line pitch** - top of one line to top of the next - within `OCR_CLUSTER_PITCH_FACTOR (1.2) x` the page's reference pitch and the lines share an x-extent; a bigger step - a figure, a section break, a new column - starts a new plate. The reference is the **median pitch over the image**, taken over successive kept lines that share a column and sit no further apart than `OCR_MAX_LEADING_RATIO (3) x` the median ink height (beyond that it is a section break, not leading); a page that yields no pitch at all falls back to the ink-box gap. The factor multiplies the pitch and **never the height of the recognized ink box** - all-caps lettering boxes far shorter than its own line, and measuring against the ink split one balloon into three plates. Proximity is not the whole test: a line also has to be the **same type size** as the cluster it would join - its ink height within `OCR_TYPE_SIZE_RATIO (1.6)` of the cluster's own median, either way round - because a page with separated regions gives the page-wide pitch estimate steps that belong to no single text, and a headline can then sit closer to the body than the body's own missing lines do. A fourth rule then looks at the page instead of at the neighbours: a finished cluster that covers more than `OCR_MAX_PLATE_COVERAGE (0.52)` of the image **and** whose own line boxes fill less than `OCR_MIN_PLATE_LINE_FILL (0.72)` of its height is **released into one plate per line** - a form, a list or an application window carries one type at one pitch, so nothing in its typography separates its regions, and the whole page arrives as one plate. Released, not refused: every recognized word still reaches a plate | [`tesseract.go`](../internal/ocr/tesseract.go) `clusterLines` / `medianLinePitch` / `sameTypeSize` | [`ocr-cluster.js`](../extension/src/ocr-cluster.js) `clusterLines` / `medianLinePitch` / `sameTypeSize` |
| Line integrity (before clustering) | A recognizer "line" is not always one line: PSM 3's layout analysis can walk across a picture and return a phrase from the left of the page and a phrase from the right as **one line box**. Every grouping rule below then reads them as one text and none can recover - the stitched box genuinely spans both columns, so the column test sees a real overlap, and the coverage release does not fire either because the plate is wide but short. So before anything else, a line is **cut between two consecutive words whose boxes stand more than `OCR_MAX_WORD_GAP_RATIO (3.5) x` the line's median word height apart**, each run boxed to its own words and carrying its own mean confidence - and **also at any narrower gap a stroke crosses**: a path of ink through the strip between the two boxes from `OCR_BOUNDARY_REACH (0.14) x` the median word height above the words' band to the same distance below it, ink being `PLATE_MIN_CONTRAST` (55) from a paper read in the rows just outside the word boxes. That is a balloon outline or a panel rule; a letter the recognizer left out of its box stays inside the band. And where two balloons stand close enough to touch, the outlines may never appear **between** the words at all: the recognizer reads their touching arcs as tokens of the stitched line, so the stroke runs *inside* the boundary token's box (2026-09-29, a public-service Superman page). The third piece of evidence is the outlier trim's own comparison applied at the cut: a line is **also cut before any word whose own box stands more than `OCR_TYPE_SIZE_RATIO (1.6) x` the line's median word height tall** - a box that tall reaches into a neighbouring row, which no lettering of one line does - the token leading the next region's run, where the orphan rule answers for it. Pinned by the shared split fixture [`tests/testdata/ocr_balloon_stitch_cases.json`](../tests/testdata/ocr_balloon_stitch_cases.json) and the engine's own captured page TSV (`internal/ocr/testdata/superman_stitch.tsv`). A run a stroke cut off that cannot be a plate on its own (`isTranslatable`) is an **orphan** - the outline or artwork read as text - and is parked with the lines the confidence floor drops. The gap is measured **between the boxes**, not left-to-right, so a right-to-left line is judged the same way round. Cutting alone is not enough: the runs then interleave left, right, left, right down the page, and the clustering closes a plate on the first line that does not belong to it - so the runs of a **page** that was cut are **regrouped into columns** (x-overlap, the clustering's own test) and handed over column by column, top to bottom. The scope is the page and not the paragraph, because the clustering deliberately merges across the paragraph boundaries the engine invents and the engine invents them mid-column. A page nothing was cut on keeps the engine's order untouched. Columns are formed from the lines the **pass's own** confidence floor keeps - `OCR_RESCUE_LINE_CONF` on a rescue or screen pass, `OCR_MIN_LINE_CONF` on the ordinary one - in both editions (the extension ordered every pass by the ordinary floor, audit finding B64; pinned by `TestParityOCRColumnOrderFloor` and the shared case [`tests/testdata/ocr_column_order_cases.json`](../tests/testdata/ocr_column_order_cases.json)) | [`tesseract.go`](../internal/ocr/tesseract.go) `(*ocrLine).splitWideGaps` / `lineFromWords` / `orderColumns`, [`boundary.go`](../internal/ocr/boundary.go) `strokeBetween` / `paperLuma` | [`ocr-cluster.js`](../extension/src/ocr-cluster.js) `splitWideGaps` / `strokeBetween` / `paperLuma` / `orderColumns`, [`ocr-overlay.js`](../extension/src/ocr-overlay.js) `collectLines` / `strokePlane` |
| Plate geometry | percent of natural image size; plate bbox = **union of the cluster's line boxes**; baseline `font-size` in `cqw` from `fontBasis(b) / width * 100 * FONT_FIT (0.92)`, stored in `data-ocr-cqw` when shrunk statically by `fitStaticFontCqw` so text stays inside its plate box without script (`D2HTML-0209`, `OCR-INVOCATION` 1.3 item J.3); block-level container `display:block; width:100%; aspect-ratio:W/H; container-type:inline-size; line-height:1.1` with the image at `width:100%; margin:0; max-height:none` on the image role itself, on both editions (a page-level `img` reset must not offset or shrink the overlay image, or the percent-positioned plates drift vertically - up above the image centre, down below it); the container and image CSS come from [`internal/appearance`](../internal/appearance/appearance.json); plates **centre their text** (`align-items:center`) inside their source region (`min-height`) with `overflow:hidden` | [`overlay.go`](../internal/ocr/overlay.go) (`percentStyleAndBase`, `fitStaticFontCqw`), [`tesseract.go`](../internal/ocr/tesseract.go) | [`ocr-plates.js`](../extension/src/ocr-plates.js) `plateSpecs` (`fitStaticFontCqw`) / `renderPlates` / `buildOverlay` |
| Plate runtime re-fit | The compile-time font size is computed from the **source** geometry and cannot know the reflowed - or later translator-swapped - text length, so a fixed size clips a third of plates. After layout each plate's font is shrunk (down to `0.5 x` the starting `data-ocr-cqw` baseline) or grown (up to `1.15 x` `data-ocr-cqw`) until the text fits its source-region box; if it still overflows at that floor the box is allowed to grow (`height:auto`) so **nothing is ever clipped**. A released plate follows the written overflow rule (OCR-OVERLAY rule 9, OCR-PIPELINE amendment 1.4 A, since 2026-09-26): it grows down while its bottom stays inside the picture, and once it would pass the picture's bottom edge it is lifted - bottom pinned to that edge, growing upward, never above the picture's top; plates are in reading order in the document, so where two overlap the later one is on top; every fit restores the source top first, so a lift is undone when the text shrinks back (`lift` / `liftPlate`, pinned by `TestParityOCRFontFit`). The fit reads the box's `min-height` as a share of the picture's height, never as pixels: Chrome reports the computed value of the percentage `min-height` as the string `34.29%`, and reading it as 34.29 px pinned the box to 34 px and pushed it past the bottom of any picture under 100 css px tall (the phone court-caption case, ticket 110; both editions, `TestPlateStaysInsideAShortPhoneFigure`). Re-runs on window resize and whenever a `MutationObserver` sees the page translator swap a plate's text. When script does not run, `fitStaticFontCqw` keeps the written `font-size` inside the plate's bounds (`OCR-INVOCATION` 1.3 item J.3) and `min-height` still avoids clipping | [`overlay.go`](../internal/ocr/overlay.go) `ocrScript` / `ensureScript` | [`ocr-plates.js`](../extension/src/ocr-plates.js) `fitPlate` / `scheduleFit` |
| Plate colours | adaptive, sampled from the source image (best-effort; falls back to white `#fff` / dark `#111`): background = median colour over the whole block ("paper"); text = **median** of pixels standing out from bg (L1 dist > `90`) within the first line (`1.3 x` line height), else near-black/near-white; contrast floor `55` luma; `15` per mille / `6`-px min-ink threshold. Median and not mean on both counts: a glyph's edge is a ramp of antialiased pixels running from the ink to the paper and the deviation test admits most of that ramp, so averaging lands between the two by construction - measured on a caption of rgb(17,17,17) on rgb(253,253,253), mean rgb(61,61,61) against median rgb(7,7,7). **Which of the two is the paper is then decided by the band just outside the block** (`1/3` of a **line height** - not of the 1.3-line ink strip - on each side, floor 2 px, deciding only on `>= RING_MIN_SAMPLES (40)` sampled pixels), and the pair is swapped when that band sits nearer the ink: the median assumes the text is the minority of its own box, which holds for body text in a balloon and fails for heavy display capitals, whose strokes fill more of a tight box than the paper between them - measured, a poster's word came out as cream lettering on a near-black ground, the exact inverse of the poster. **Integer arithmetic on both** (2026-09-25): the ring band, the ink strip and the min-ink count are floored and luma is truncated, as the desktop's integer division does; before that the extension rounded the band and the strip and compared a fractional luma against `140` and `55`, so a block near a threshold got a different ink per edition. The numbers are named constants on both sides (`inkDeviationMin` .. `fallbackLightInk` == `INK_DEVIATION_MIN` .. `FALLBACK_LIGHT_INK`), pinned by `TestParityOCRPlateColourNumbers` | [`overlay.go`](../internal/ocr/overlay.go) `blockColors` | [`ocr-overlay.js`](../extension/src/ocr-overlay.js) `blockColors` |
| Plate concealment mode (2026-09-26) | Each plate records how it hides the source as `data-ocr-mode` = `fill` / `reconstruct` / `mask` and `data-ocr-mode-conf` (two decimals), decided from the **ring just outside the block only** - the band `ringNearerInk` reads (`lh / RING_PAD_DIVISOR`, at least `RING_MIN_PAD`), in four sides with the corners on top and bottom - never from the whole paragraph. Per side: the median colour, and how many pixels stand further than `INK_DEVIATION_MIN` (90) from it. A ring of fewer than `RING_MIN_SAMPLES` pixels is **`mask` at 0**; a ring whose busy share exceeds `MODE_BUSY_MAX` (0.06) is **`mask`**, confidence `(busy - max) / max`; otherwise the confidence is `1 - busy / max` and the mode is **`reconstruct`** when the two sides on the axis of larger spread differ by more than `MODE_FLAT_SPREAD` (40, L1 over RGB) **and** both sides across that axis sit within a sixth of that spread of its midpoint (a ramp shows its middle halfway along; an edge beside the block does not - a panel rule next to a white caption measured 515), else **`fill`**. Painting: `fill` is the sampled paper as before; `reconstruct` is `linear-gradient(to bottom|to right, <from side median>, <to side median>)`; `mask` is one paper-coloured `linear-gradient(p,p) Xcqw Ycqw/Wcqw Hcqw no-repeat` layer per line box, grown by `max(RING_MIN_PAD, lh / MODE_MASK_PAD_DIVISOR (6))` each side, positioned in `cqw` from the plate's corner so the stripes stay on the source lines when the fit grows the plate; the rest of the plate is transparent. Without a sampled paper the plate keeps the default CSS. The source `<img>` is never modified in any mode. A mask on a one-line block paints what the fill paints (its stripe is clipped to the plate). Bounds and the corpus measurement: `DEV/research/RESEARCH_ocr-concealment-modes_2026-09-26.md`. Guarded by `TestParityOCRConcealment` | [`conceal.go`](../internal/ocr/conceal.go) `measureRing` / `decideMode` / `gradientAxis` / `plateBackground`, [`overlay.go`](../internal/ocr/overlay.go) `wrapImage` | [`ocr-conceal.js`](../extension/src/ocr-conceal.js) `measureRing` / `decideMode` / `gradientAxis` / `plateBackground`, [`ocr-overlay.js`](../extension/src/ocr-overlay.js) `sampleColors` (`RING`), [`ocr-plates.js`](../extension/src/ocr-plates.js) `plateSpecs` / `renderPlates` |
| Noise filter | two gates. **Line confidence:** before clustering, drop a recognized line whose mean word confidence is `< OCR_MIN_LINE_CONF (50)` - real text scores ~80-97, "text" hallucinated from a drawing scores ~0-50, so this keeps plates off imagery and keeps oversized noise boxes from inflating the font. **Text (`isTranslatable`)** on the assembled plate text: drop when `< 5` letters (also kills numbers/symbols); letters but no vowels; the whole text is an address (URL/email/domain/path); or "mishmash" - among letter-bearing tokens, `< 0.5` are word-like (`>= 2` letters + a vowel), needs `>= 3` such tokens. Short CJK (`>= 2` ideographs) is kept; "CJK" is a character of the Han, Hiragana, Katakana or Hangul **script**, astral planes included - Go's script tables, the extension's `\p{Script=..}` classes, pinned by the shared cases in [`tests/testdata/ocr_translatable_cases.json`](../tests/testdata/ocr_translatable_cases.json) (the extension used BMP block ranges, so halfwidth katakana, compatibility jamo and astral Han were rejected there and kept on the desktop, audit finding B38) | [`tesseract.go`](../internal/ocr/tesseract.go), [`text.go`](../internal/ocr/text.go) `isTranslatable` | [`ocr-cluster.js`](../extension/src/ocr-cluster.js), [`ocr-text.js`](../extension/src/ocr-text.js) `isTranslatable` |
| Pipe misread repair (2026-09-28) | A serif capital I is a bare vertical stroke and the recognizer reads it as the pipe token `|` - on the 2026-09-28 field repro every one of a photographed school page's 15 standalone "I" tokens came back as `|`, and the translation kept each bar while losing the subject ("I get up at seven o'clock" arrived as the imperative "Вставай в семь"). So in the cluster **flush, after the translatability gate passes on the raw text**, every member line's bare `|` token is rewritten to `I` - the ordinary plate and every line the coverage release splits the cluster into alike; the gate never sees the repaired text, so pipe garbage (balloon outlines, table rules - no letters) can never be resurrected as plates. Two guards, both reading the token's own word box, spare a bar: a pipe **taller than the text's own type** (its box over `OCR_TYPE_SIZE_RATIO (1.6) x` the cluster's median ink height - the trim's own test) is the outline the outlier trim handles; and a pipe inside the cluster's **pipe grid** - centres grouped within the median ink height, a column repeating on two or more lines, a grid being at least two columns each on at least half the pipe-carrying lines (every row of a real table carries the rule; a page of misreads sprinkles its bars, and even a margin of line-initial ones is one column, not a grid). A token with no word box behind it is repaired. The discard record keeps the raw text. Residual, accepted: a lone genuine pipe in prose ("roses \| violets") becomes "roses I violets", and a one-rule table loses its bar. Pinned by the shared cases in [`tests/testdata/ocr_pipe_repair_cases.json`](../tests/testdata/ocr_pipe_repair_cases.json), the gate-order / table-grid / token-height tests in both cluster suites and the corpus balloon scene (`TestClusterLinesSurvivesAnOutlineArtefact` / "an outline artefact does not split a balloon"). Contract: `OCR-PIPELINE` amendment 1.5 | [`text.go`](../internal/ocr/text.go) `repairPipeMisreads`, [`tesseract.go`](../internal/ocr/tesseract.go) `repairLinePipes` / `pipeGrid` / `(*ocrLine) pipeCenters` (flush) | [`ocr-text.js`](../extension/src/ocr-text.js) `repairPipeMisreads`, [`ocr-cluster.js`](../extension/src/ocr-cluster.js) `repairLinePipes` / `pipeGrid` (flush), [`ocr-overlay.js`](../extension/src/ocr-overlay.js) `collectLines` (pipe boxes) |
| Pre-OCR resolution handling | Gate on **estimated DPI**, not raw pixel count (a page scan clears 1000 px even at ~100 DPI, so a pixel gate upscales clean renders for nothing or misses the scans that need it). Estimate DPI from the long side over an assumed `OCR_ASSUMED_PAGE_INCHES (11)`-tall page; below `OCR_UPSCALE_DPI_FLOOR (120)` enlarge `OCR_UPSCALE_FACTOR (2 x)` (high-quality) before recognition and divide recognized coordinates back; **always declare the resolution** to Tesseract (`user_defined_dpi`, clamped `>= OCR_MIN_DECLARED_DPI (70)`, doubled when upscaled) so layout analysis separates regions - adjacent balloons - it otherwise merges. Measured: a ~90-DPI newsprint scan gains hugely from the upscale, a ~150-DPI scan only needs the DPI declared (upscaling over-segments it) | [`tesseract.go`](../internal/ocr/tesseract.go) `prepareForOCR` / `estimateDPI` / `scaleDown` | [`ocr-overlay.js`](../extension/src/ocr-overlay.js) `upscaleForOcr` / `estimateDpi` |
| Page-segmentation mode | Tesseract runs in **PSM 3 (AUTO)** on both editions so layout analysis isolates real text regions on an illustrated/scanned page (a speech bubble, a caption) instead of reading the whole frame as one block. The desktop CLI's default is already PSM 3 (made explicit via `--psm`); the extension must set it because tesseract.js defaults to PSM 6 (SINGLE_BLOCK), which folds scene edges into the recognized text (stray punctuation, digits) and mis-merges separate regions into one plate | [`tesseract.go`](../internal/ocr/tesseract.go) `ocrPageSegMode` | [`ocr-overlay.js`](../extension/src/ocr-overlay.js) `OCR_PSM` |
| Grey rescue ladder | An image whose ordinary colour pass returns **no plates at all** is retried on a greyscale copy, first with the engine's own thresholder (`thresholding_method 0`), then with Leptonica's tiled one (`1`), then with the engine's own again but asking for **sparse text (PSM 11)** instead of a page; **every rung runs and the strongest result wins** - more confident words, with a tie keeping the earlier rung - and an image that reads normally never enters the ladder. Tesseract's default thresholder runs Otsu **per RGB channel** and takes ink only where every channel agrees - harmless on flat paper, but on saturated artwork (a brick-red comic panel behind a white balloon, a coloured poster) the channels disagree over the lettering and the mask that reaches recognition holds no text. The second rung then changes *who* thresholds: one global cut-off cannot survive a background that varies across the image (on a sky gradient Otsu splits the gradient itself and a white caption comes out the same value as its ground), while a tiled thresholder decides locally. The third rung changes neither the pixels nor the thresholder but what Tesseract is told to find: a poster is a few large words placed for effect, and the layout analysis PSM 3 runs finds no page in it and drops them. It is a **ladder, not a replacement** - the colour pass wins where lettering is separated by hue rather than brightness, so retrying only after an empty result leaves every image that works today unchanged | [`tesseract.go`](../internal/ocr/tesseract.go) `greyRescuePasses` / `greyRescue` / `greyRendition` / `strictlyBetter` | [`ocr-overlay.js`](../extension/src/ocr-overlay.js) `GREY_RESCUE_PASSES` / `greyRescue` / `greyRendition` / `strictlyBetter` |

**OCR download version and catalog are aligned** (2026-07-01 parity pass) and guarded by
`tests/parity_test.go`:

- **tessdata version = 4.0.0** on both sides. Go pins GitHub `tessdata_fast/raw/4.0.0` (plain,
  [`tessdata.go`](../internal/ocr/tessdata.go)); the extension loads
  `tessdata.projectnaptha.com/4.0.0_fast` (gzip, [`ocr-lang.js`](../extension/src/ocr-lang.js)) and
  bundles eng from the same 4.0.0 ([`build.mjs`](../extension/build.mjs)). Different host/format,
  identical upstream bytes -> matching recognition.
- **Download integrity is desktop-only (intentional).** The desktop app accepts only catalogue codes
  (`ocr.CheckLang`, called by `-ocr-download`, the GUI's `/api/ocr-download` and `ocr.Download`
  itself) and installs a pack only when its size and SHA-256 match the table pinned in
  [`download.go`](../internal/ocr/download.go) `packDigests` (plain 4.0.0 files), through a unique
  temp file and a rename, into the per-user folder (`os.UserCacheDir()/doc-html-translate/tessdata`,
  looked up before `<exe>/tessdata`). The extension cannot share that table: tesseract.js fetches the
  gzipped build from projectnaptha itself and caches it in IndexedDB, so the bytes it receives are
  neither the plain files nor seen by extension code. Its catalogue gate is the `LANGS` list the
  picker is built from.
- **Recognition uses local language packs.** The desktop uses its existing local tessdata lookup.
  The extension checks the SDK's IndexedDB cache when opening the language picker and before
  starting a worker for a downloaded language. Only the explicit Download action can use the model
  CDN. If browser storage is cleared, the picker offers Download again and preserves the preference.
- **Language catalog = 14** on both sides (`eng rus ukr jpn jpn_vert deu fra spa ita por pol chi_sim
  chi_tra kor`): `tessdata.go` `Available` == `ocr-lang.js` `LANGS`. (`chi_tra` is ticket 74,
  2026-09-29: Traditional Chinese had no pack, so Taiwan/Hong Kong/Macau and pre-1950s printing
  could not be OCR'd; `chi_tra_vert` was measured on the ticket's corpus cartoon and declined -
  the hand-lettered vertical inscription reads no better with it than with `chi_tra`.)
- **Overlay grouping constants** identical: `OCR_MIN_LINE_CONF = 50`, `OCR_CLUSTER_PITCH_FACTOR = 1.2`,
  `OCR_MAX_LEADING_RATIO = 3`, `OCR_TYPE_SIZE_RATIO = 1.6`, `OCR_MAX_PLATE_COVERAGE = 0.52` and
  `OCR_MIN_PLATE_LINE_FILL = 0.72` (`tesseract.go` `ocrMinLineConf` /
  `ocrClusterPitchFactor` / `ocrMaxLeadingRatio` / `ocrTypeSizeRatio` / `ocrMaxPlateCoverage` /
  `ocrMinPlateLineFill` ==
  [`ocr-cluster.js`](../extension/src/ocr-cluster.js)). The **quantity** each factor multiplies is part
  of the invariant, not only its value: equal numbers over different quantities still group all-caps
  lettering differently, so `TestParityOCRClustering` also pins the expression that computes the bound
  (`pitchMax` from the reference pitch), the one that measures a pitch (`y0` to `y0`), that the size
  break is weighed against the **cluster's** median height rather than the page's, and that it is
  symmetric (the ratio multiplies the smaller of the two heights) - on both sides. **What the ratio
  measures is the median of a line's own word heights, not its line box** (`tesseract.go`
  `(*ocrLine).inkHeight` == `ocr-cluster.js` `lineInkHeight`, pinned by the same test). The box is the
  union of the words, so one tall artefact sets it for the whole line: measured in the extension
  edition on `synth-adjacent-balloons` (2026-08-15), the balloon's left outline is recognized as `|`
  and the line `| NOT EVEN` boxes 37 px beside 13 px for `SLIGHTLY.`, a 2.85x step the ratio reads as
  two type sizes - so one balloon became two plates and the taller one reached onto the protected
  outline. A line whose engine reports no word boxes falls back to the line box on both sides, so the
  rule never becomes looser through a quantity it does not have. **The same artefact is also kept out
  of the line's own box** (`trimOutlierWords`, both sides, pinned by the same test): reading the type
  size correctly regroups the balloon but the box is still the union of its words, so the plate drawn
  from it kept reaching onto the protected outline - measured at 148 px of damage before the type-size
  fix and 160 px after it, because the plate then spanned both lines. A word is dropped from the box
  only when it carries no letter or digit **and** is taller than `OCR_TYPE_SIZE_RATIO` times the
  line's median word height; either condition alone would delete real words or real punctuation, and a
  line made of nothing else keeps its box. The type-size ratio
  is bracketed by two measurements on the corpus's hand-drawn line boxes: the widest spread a single
  text shows on its own is 1.42x (`samson-and-delilah-03-scroll`, 19 lines of one caption) and the
  narrowest step between two texts a reader separates is 1.86x (`poster-display-type-on-flat-colour`,
  headline over body). Moving it needs a new measurement of both, not a scene that would like it moved.
- **The plate-coverage release** is the fourth grouping rule and the only one that looks at the page
  rather than at a line's neighbours. Pitch and type size cannot separate a form, a list or an
  application window - one type, one column, an even pitch - so the whole page arrives as one plate.
  A finished cluster is **released into one plate per line** when it is *both* too big and too loose:
  its box covers more than `OCR_MAX_PLATE_COVERAGE (0.52)` of the image **and** its own line boxes
  account for less than `OCR_MIN_PLATE_LINE_FILL (0.72)` of the box's height. `tesseract.go`
  `releaseOversized` == `ocr-cluster.js` `releaseOversized`, and `TestParityOCRClustering` pins both
  conditions on both sides, because either alone releases a scene the corpus says is one plate.
  Releasing and not refusing is part of the invariant: every recognized word still reaches a plate,
  and the released lines skip `isTranslatable` (the assembled text already passed it). Both bounds are
  bracketed from opposite directions in
  `DEV/research/ocr_plate_coverage_2026-08-13.md`;
  the *area* version of the fill was measured on the same run and separates nothing, which is why the
  rule is stated on the vertical axis.
- **The word-gap split** is the only rule that runs *before* the clustering, because it repairs the
  clustering's input rather than its output. `OCR_MAX_WORD_GAP_RATIO = 3.5` on both sides
  (`tesseract.go` `ocrMaxWordGapRatio` == [`ocr-cluster.js`](../extension/src/ocr-cluster.js)), and
  `TestParityOCRClustering` pins three expressions besides the number, because equal constants over
  different quantities would again say nothing: the gap is measured **between the two boxes**
  (`max(w.x0-prev.x1, prev.x0-w.x1)`) so a right-to-left line is not silently exempt; it is weighed
  against the median of the line's own **word** heights, not the line box, for the same reason
  `inkHeight` is; and each run is boxed to **its own words** (`lineFromWords` / `unionOf`), because
  handing both halves the stitch's box back leaves the clustering exactly where it started. The
  companion rule `orderColumns` is pinned on both sides too - without it the split trades one
  oversized plate for three fragments. The ratio is bracketed over the 46 lab scenes plus
  `test_doc/1.png`, on the 199 multi-word lines that clear the confidence floor
  (`DEV/research/ocr_word_gap_2026-09-12.md`): the
  widest gap inside a line that really is one line is 2.57x, the narrowest cross-region stitch above
  it is 4.80x, and 3.5 is the geometric middle. The band under it **overlaps** - comic balloons drawn
  side by side stitch at 1.00-3.46x while real lines reach 3.07x - so no ratio separates it, and it is
  cut on evidence from the pixels between the two words instead: **the stroke test** (lab ticket 16,
  Phase 07 Step 07.3, 2026-09-25). `OCR_BOUNDARY_REACH = 0.14` on both sides (`tesseract.go`
  `ocrBoundaryReach` == `ocr-cluster.js`), and `TestParityOCRClustering` pins what the number is
  applied to: a gap is cut when it is too wide **or** a stroke crosses it; the reach is the words'
  median height times the constant, in the recognizer's own pixels; the path must run past the band on
  **both** sides (one side is a descender) and reach the far row; ink is the plate colours'
  `PLATE_MIN_CONTRAST` from a paper read **outside** the word boxes (bold lettering fills half of its
  own box); every pass reads the plane of the picture itself, not the grey or low-passed copy it hands
  the recognizer; and an untranslatable run a stroke cut off is an orphan that `orderColumns` parks.
  The reach is bracketed on all 1043 word gaps of the corpus with the desktop engine
  (`DEV/research/ocr_balloon_boundary_2026-09-25.md`):
  at 0.07 and below a real line is cut (a masthead's J, left out of its box), at 0.30 the first stitch is
  lost, and 0.14 is the geometric middle. The luminance differs by construction and not by a rule: the
  desktop reads `frame.grey()` (Go's JFIF weights), the extension `luma()` of the prepared canvas (the
  same 299/587/114 weights, truncated) - within one level of each other, and each edition's decoder
  already differs by more than that.
  **The tall-word cut** is the third evidence of the same split (`OCR-PIPELINE` 1.7 A, narrowed by 1.10 A,
  ticket E0128): the cut goes before a word whose box stands over `OCR_TYPE_SIZE_RATIO` (1.6, not the 2.5
  the catalog text of 1.7 A once named) times the line's median word height **and which carries no letter
  or digit** - `hasLetterOrDigit` == `/[\p{L}\p{N}]/u`, the outlier trim's own predicate, pinned on both
  sides by the same `TestParityOCRClustering` row as the stroke cut. Height alone cut every honest labelled
  line it acted on (33 of 33 on the desktop engine, 23 of 23 on the extension's) and no ratio separated them
  from the stitches (`DEV/research/RESEARCH_ocr-tall-word-letter-direction_2026-10-30.md`);
  with the letter rule 2 of 33 and 1 of 23 are still cut and 11 of 13 and 8 of 8 stitches keep their cut.
  The shared fixture `tests/testdata/ocr_balloon_stitch_cases.json` is read by `internal/ocr`
  (`TestSplitWideGapsCutsWhereTheOutlineIsTheToken`) and `extension/test/ocr-cluster.test.mjs` alike.
  **Not covered, measured:** when the recognizer reads both outlines of a balloon pair as one token of
  their own (`ff`, `fj`, `})j`) no gap holds a stroke and the line stays stitched - the lab's
  `synth-side-by-side-balloons` is built with 16 px of padding so that it does not do this, and its
  comment says why. The same holds when the boundary token carries a letter and no stroke crosses the
  gap: the Superman page the tall-word cut was built for (ticket 67) reads its two boundary tokens as
  `“J` and `A`, so since 1.10 its middle panel is one plate again - a named limit, owner decision of
  2026-10-30 (the plate-level lab run belongs to the release).
- **Overlay resolution constants** identical: `OCR_UPSCALE_DPI_FLOOR = 120`, `OCR_ASSUMED_PAGE_INCHES = 11`,
  `OCR_MIN_DECLARED_DPI = 70` and `OCR_UPSCALE_FACTOR = 2` (`tesseract.go` `ocrUpscaleDPIFloor` /
  `ocrAssumedPageInches` / `ocrMinDeclaredDPI` / `ocrUpscaleFactor` == `ocr-overlay.js`). Guarded by
  `TestParityOCRClustering`.
- **Page-segmentation mode** identical: PSM `3` (AUTO). `tesseract.go` `ocrPageSegMode` (passed to the
  CLI as `--psm 3`) == `ocr-overlay.js` `OCR_PSM` (applied via `setParameters({tessedit_pageseg_mode})`).
  The extension must set it explicitly because tesseract.js defaults to PSM 6 (SINGLE_BLOCK); the
  desktop CLI's own default is already 3.
- **Grey rescue ladder** identical: the retry order for an image the colour pass could not read is
  `[engine-default thresholder (0) at PSM 3, Leptonica tiled Otsu (1) at PSM 3, engine-default at
  PSM 11]` over a greyscale copy - `tesseract.go` `greyRescuePasses` == `ocr-overlay.js`
  `GREY_RESCUE_PASSES`, and `thresholdEngineDefault` / `thresholdLeptonicaOtsu` /
  `ocrSparsePageSegMode` == `THRESHOLD_ENGINE_DEFAULT` / `THRESHOLD_LEPTONICA_OTSU` /
  `OCR_SPARSE_PSM` (guarded by `TestParityOCRGreyRescue`).
- **Which rung wins** identical: every rung runs and the strongest result is kept, where strength is
  the number of words the rung placed and a tie keeps the earlier rung - `tesseract.go`
  `resultStrength` / `strictlyBetter` == `ocr-cluster.js` `resultStrength` / `strictlyBetter`
  (guarded by `TestParityOCRRungComparator`). It replaces a first-non-empty-wins rule that let a rung
  recovering one word end the search before a later rung could recover six. A word is one the
  recognizer returned - the plate carries the count (`Block.tokens` == the block's `tokens`), and only a
  plate without one is counted by its text's fields - because the CJK word join below leaves a Japanese
  plate one field per line (2026-09-29, `OCR-PIPELINE` amendment 1.8 C).
- **The rescue floor was re-measured and did not move** - `ocrRescueLineConf` **80** ==
  `OCR_RESCUE_LINE_CONF`, guarded by `TestParityOCRGreyRescue`. It is recorded here because the
  re-measurement is the reason the number is now trustworthy rather than inherited, and because it
  says what the next attempt must not repeat. Over the 46 lab scenes and the 13 annotated ones
  (2026-08-15,
  `DEV/research/ocr_rescue_floor_2026-08-15.md`),
  genuine rescued lettering runs 32.8-69.2 and invented lettering 8.4-73.9 - they **overlap**, so no
  single floor separates them and moving the number only trades one scene's loss for another's. The
  rule the distribution did support - a lower gate for a line carrying a run of four letters, at the
  middle of the empty band those lines bracket (36.1 `allie` / 58.3 `KPECTbAHHH!`) - was
  implemented in both editions, run over the corpus and **rejected by the corpus**: under the app's
  default `eng` a Cyrillic poster then gets a 782x310 px plate of transliterated debris
  (`TPAXATBCR: 4 y`) over its own lettering where it previously got none, which is the regression
  the floor exists to prevent. Both editions are back at 80 and the gap is left open.
- **The anchored rescue admission** identical (2026-09-28, ticket 29; OCR-PIPELINE amendment 1.6) -
  `tesseract.go` `markRescueAdmission` == `ocr-cluster.js` `markRescueAdmission`, and the constants
  with it: `ocrRescueAnchorConf` **47** == `OCR_RESCUE_ANCHOR_CONF`, `ocrRescueAnchorRun` **4** ==
  `OCR_RESCUE_ANCHOR_RUN`, `ocrRescueAnchorVotes` **2** == `OCR_RESCUE_ANCHOR_VOTES` (guarded by
  `TestParityOCRRescueAdmission` and `TestParityOCRGreyRescue`). A rescue rung may keep a sub-floor
  line when the line clears 47, carries a 4-letter run, and its own pass holds at least two
  floor-clearing 4-letter-run anchors, one of them at the line's type size. The votes floor is what
  the 2026-09-25 attempt lacked: both scenes it regressed were read by a pass holding exactly one
  confident line, and on an English scene read with `rus` that line (`МОТ ЕУЕМ`, 81.4) was itself
  debris. The grey rungs are the only passes that ask for the admission; the ordinary pass and the
  screen passes keep their measured floors. Its companion fix: a line of the **unordered sparse
  rung** that fails the ordinary join but fits inside the open cluster's band - same column, same
  type size, y-overlapping the span - **joins the open cluster** on both sides
  (`ocrLine.unordered` == `line.unordered`, stamped by the pass that read it), because PSM 11's
  rows arrive in no particular order and a late row used to split the cluster it belongs to.
- **The confidence floor keeps a record of what it rejected** - `tesseract.go` `keepLine` +
  `Result.Dropped` == `ocr-cluster.js` `keepLine` + `droppedLines`, guarded by
  `TestParityOCRDroppedLines`. The floor is the one place the overlay decides against words the
  recognizer *did* read, and until 2026-08-15 it was silent: a scene where the poster's first word
  came back correctly at 69.2 and was thrown away at a floor of 80 looked, in every output either
  edition produced, exactly like a scene where nothing was recognized. Three things are part of the
  invariant, not decoration:
  - **one predicate.** Both editions ask `keepLine` from `clusterLines` *and* from the record, so
    the record cannot describe a decision that is no longer taken. Two copies of `conf >= floor`
    would pass every constant check and drift the first time either moved.
  - **diagnostics only.** Nothing renders it and `resultStrength` does not weigh it - a rung's
    strength is still the words it *placed* - so the record cannot change which rung a reader sees.
  - **it travels with the rung that won**, not merged across the ladder's rungs, because a merged
    set describes no single decision. Across *passes* it is merged, in the same order on both
    editions (2026-09-25, before that the extension replaced the ordinary pass's drops with the
    ladder's): the ordinary pass's drops, then the ladder's (its winning rung, or the rung that read
    the most when none placed anything) or the screen sweep's. The ordinary pass ran whatever the
    ladder did afterwards, so its rejections are the reader's loss either way.
  - **every gate, named** (2026-09-25, OCR-OVERLAY rule 12 "which threshold it failed"). Each entry
    carries `gate`: `confidence` (the floor, `keepLine`), `translatable` (a cluster
    `isTranslatable` refused - each of its lines, recorded inside `clusterLines` where the decision
    is taken), `screen-merge` (a screen-sweep plate `mergeScreenBlocks` refused as a duplicate) or
    `grey-merge` (the same refusal in the grey sweep, 2026-09-29) - a plate, with its lines' mean
    confidence, `Block.Conf` / block `conf`. `floor` is the floor of
    the pass that read the line, so a translatable drop from the ladder still says it was read at
    80. The sweep's own floor drops are recorded too. Guarded by `TestParityOCRDiscardGates`.
  - **display space** (OCR-OVERLAY rule 2). The desktop builds the record in the upscaled image's
    space and `scaleDown` brings it back with the plates; the extension's `collectLines` has
    already divided by the scale.

  Both editions write it as one JSON line per recognized image into an `ocr-diag.jsonl` in the same
  shape - `file`, `width`, `height`, `blocks` (each: `text`, the box, `lineH`, and since 2026-09-26 `conf`, the
  block's mean line confidence), `dropped` (each: `text`, `conf`, `floor`, `gate`, the box) - and **also for an image that produced no
  plates at all**, the case OCR-OVERLAY rule 12 says the record exists for. `blocks` and `dropped`
  are always arrays, never omitted: both empty is "read fine, found no text", no blocks with a
  non-empty `dropped` is "everything was thrown away". The desktop writes it from `applyOverlays`
  into the `DOCHT_OCR_DIAG` sidecar (`diag.go`, guarded by `TestDiagnosticsRecordDiscardsForNoPlateImage`);
  until 2026-09-25 the no-plate arm kept the record as far as `applyOverlays` and then wrote nothing.
  The extension has no environment variable to hang a sidecar on, so `overlayImage` leaves the
  recognizer's record on the overlay container as a JS property (`ocrRecord`, never an attribute -
  it cannot reach the rendered DOM) and the lab harness `extension/scripts/ocrlab.mjs` writes it
  through `makeDiagRecord`, whose output is pinned byte-for-byte to the desktop line by
  `test/ocrlab-evidence.test.mjs`. **Intentional difference:** the desktop line also carries each
  block's rendered `style` and sampled colours; the browser resolves those at layout time, and the
  evidence plates already record them as laid out.
- **Plate colour orientation** identical: the band just outside a block decides which sampled colour
  is the paper, over `RING_MIN_SAMPLES (40)` pixels - `overlay.go` `ringNearerInk` / `ringMinSamples`
  == `ocr-overlay.js` `ringNearerInk` / `RING_MIN_SAMPLES` (guarded by
  `TestParityOCRPlateColourOrientation`). **Intentional implementation difference:** the desktop app writes an
  8-bit grey PNG, the extension draws through a canvas `grayscale(1)` filter and stays RGBA. Both
  reach the same place - per-channel Otsu over three identical channels is one decision - and the
  browser has no cheap way to emit 8-bit grey.
- **Halftone screen rung** identical: the ladder's **last** rung, tried only after both grey rungs
  returned nothing. It measures the period of the dot screen the picture is printed with and hands
  Tesseract a copy low-passed with a Gaussian of `sigma = pitch / 4`, at the rescue confidence floor
  and the engine-default thresholder. `screen.go` `ocrScreenSigmaDivisor` / `ocrScreenTile` /
  `ocrScreenMinPitch` / `ocrScreenMaxPitch` / `ocrScreenMaxTiles` / `ocrScreenMinEnergy` /
  `ocrScreenPeakFloor` / `ocrScreenTileFrac` == `ocr-screen.js` `OCR_SCREEN_*` (guarded by
  `TestParityOCRScreenRung`, which also pins the rung's **position** after the grey ladder and the
  fact that the sigma is derived from the measured pitch on both sides). The kernel is derived
  rather than fixed because a screen's pitch depends on the press and on the scan resolution; the
  measurements behind the divisor are in
  `DEV/research/ocr_halftone_2026-08-12.md`.
  **Intentional implementation difference:** the desktop app convolves the 8-bit grey copy itself,
  the extension applies CSS `blur(<sigma>px)` in the same canvas draw as `grayscale(1)`. CSS blur is
  a Gaussian whose length *is* the standard deviation, so both build the same kernel.
- **Additive screen sweep** identical: the same low-pass, spent on a page the ordinary pass *did*
  read. The rescue ladder cannot reach that page - it fires only for an image with no plates at all,
  and on a real comic the dialogue on clean balloons reads fine while the caption printed as a tint
  does not - so `tesseract.go` `screenSweep` == `ocr-overlay.js` `screenSweep` runs on the opposite
  branch. Three parts, all shared and all guarded by `TestParityOCRScreenRung`:
  - **Trigger:** the detector restricted to the area no plate covers (`screenPitchOutside` ==
    `screenPitch(.., covered)`), so the second recognition is spent only where there is screened area
    the reader is not served on. A tile more than `ocrScreenTileCoverMax` == `OCR_SCREEN_TILE_COVER_MAX`
    = `0.5` covered by an existing plate is dropped from the vote.
  - **Merge:** every plate the ordinary pass produced survives untouched; a sweep plate joins it only
    when the plates already accepted cover at most `ocrScreenMergeMaxOverlap` ==
    `OCR_SCREEN_MERGE_MAX_OVERLAP` = `0.2` of *its own* area, measured as the **union** of the
    overlaps. The union is what makes a candidate straddling two existing plates a duplicate; a
    per-plate rule would see two halves under the bound and let it through.
  - **Confidence:** the rescue floor, unchanged. Inherited rather than re-derived, and recorded as a
    lower bound: the local prior is the rescue prior (nothing was found *in this region*) while a
    wrong plate costs more here, landing on a page the reader is otherwise happy with.

  The pass is additive because it is not better as a replacement - measured, it gains on screened
  material (+47% and +18% confident words) and loses badly where there is no screen (16 confident
  words to 0 on one cover), see
  `DEV/research/ocr_halftone_2026-08-12.md` §5.
  **Intentional implementation difference:** the extension multiplies its covered rectangles back up
  by the upscale factor before the detector sees them, because `collectLines` has already divided its
  blocks by it while the prepared image has not been downscaled. The Go app downscales after the
  sweep, so there every rectangle is already in prepared-image coordinates.
- **Additive grey sweep** (2026-09-29, `OCR-PIPELINE` amendment 1.7) identical: the rescue ladder's
  first rung - the plain grey rendition, engine-default thresholder, page segmentation - spent
  additively on a page that already read, for the lettering the colour thresholder kills outright
  (display lettering and captions whose ink and paper agree in one RGB channel and split in another)
  while everything around it reads fine. `tesseract.go` `greySweep` == `ocr-overlay.js` `greySweep`:
  - **Trigger:** the ordinary pass's own layout analysis marks the regions it isolated and
    recognition returned no words for - the desktop keeps them as `Result.unread` from the raw TSV's
    wordless line rows; the extension's `collectLines` gathers wordless line units onto the array it
    returns, and the split-line regroup carries them onto the array it builds (`orderColumns` returns
    a new one) - the desktop computes `Result.unread` from the reordered lines themselves, so there
    the reordering cannot lose the mark. The sweep fires only when a marked region stands where the accepted plates leave at
    most `OCR_SCREEN_MERGE_MAX_OVERLAP` of it covered - the same bar a candidate must clear. A page
    whose marked regions are all served pays nothing. **Intentional edition difference:** an engine
    that never surfaces a wordless line unit leaves the extension's array empty and the sweep
    unfired; the desktop reads the raw TSV, where the rows always exist.
  - **Merge, confidence, record:** the screen sweep's, unchanged - rescue floor, union-overlap
    merge, refusals recorded under the gate `grey-merge`, input untouched on every failure. No
    rescue admission: the pass's prior and rendition were never measured with one.
- **The opaque paper is on the plate box** - identical on both sides, and this is a decision taken
  against the corpus rather than a default. The box carries the sampled paper (the plate role's
  `background:#fff` in `internal/appearance/appearance.json`, overridden per plate by the sampled
  colour in the inline style) and the text sits directly in it; there is no inner span, and
  `TestParityOCRFontFit` fails if the string `ocr-ink` reappears in either edition. The box is what
  covers the source region, so the box is what has to be opaque.
  **Both carriers were shipped and both were measured.** Carrying the paper on an inline span around
  the string (`box-decoration-break:clone`, painted once per *rendered* line) gives it the shape of
  the words, which is why it was tried: a block box is wider than centred copy on its last line, and
  the rectangle put 91 px of paper over the photograph on either side of a 984 px caption's 759 px
  last line. But over the 46 lab scenes the string carrier left a mean **93%** of the source
  lettering still showing under a plate against **17%** for the box - a plate that conceals almost
  nothing it covers, and a regression against the lab's recorded 0.28 bound - so it lasted one day
  (2026-08-13) and the box carrier is back. Sizing paper from the **source** line boxes remains
  rejected for its own measured reason: the rendered string wraps where the source did not, and the
  page translator changes its length again, so paper cut to the source lines comes apart from the
  words on it. The box's over-cover is bounded from the other side now, by the plate-coverage rule
  and the type-size rule in the grouping row above. Evidence:
  `DEV/research/ocr_plate_coverage_2026-08-13.md`.
- **The plate prints its own colours** - `print-color-adjust:exact` (plus the `-webkit-` prefix
  Chromium still reads) on the plate role in `internal/appearance/appearance.json`, which both
  editions derive from; `TestParityOCRPrintPlate` pins that the source keeps it. Scoped
  to the plate, so the rest of the document keeps the browser's print economy. **What it recovers
  was measured rather than assumed, and the measurement corrected the expectation.** Printing an
  overlaid page with "Background graphics" unchecked - the default - does not leave the plate
  transparent over legible source lettering, which is what
  `DEV/plan/done/2026-08-12_ocr-exchange-followups.md`
  item 2 predicted: Chromium repaints the plate **white** and darkens its text to keep contrast
  against it. So the printed page stays readable and stops matching the artwork - every sampled
  balloon, panel and paper tone becomes a stark white patch. Measured 2026-08-15 on
  `img-png_Nyoka-comic-page` through `Page.printToPDF(printBackground:false)`, the same code path as
  the print dialog, by diffing the PDF's colour operators: **20 of 20 plate papers forced to
  `1 1 1`** and 14 ink colours darkened without the declaration, **0 forced** with it, out of 59
  colour operators on the page. The extension edition, measured with the same instrument on a
  harness carrying the shipped `ocr-overlay.css`: 3 of 3 papers forced, 0 with it. Chrome's
  `--print-to-pdf` command line cannot see this difference at all - it never prints backgrounds and
  ignores the opt-in - so a check for this has to go through CDP.
- **Plate ink is a median**, not a mean, of the pixels that stand out from the sampled paper - the
  deviation test admits a glyph's antialiased edge, and averaging that ramp lands between the ink
  and the paper (measured rgb(61,61,61) for source lettering of rgb(17,17,17)). Same guard.
- **Runtime fit runs both ways**: the cqw font shrinks to a floor of 50% and grows to a ceiling of
  `1.15x` the compile-time size (`overlay.go` `ocrScript` `cap=base*1.15` == `ocr-plates.js`
  `FONT_GROW_CAP`), stopping one step before the content overflows. The ceiling is the guard against
  "fill the box": a block box includes the leading between its lines, so filling it would print the
  translation larger than the words it covers.
- **Plate font-fit factor** identical: `0.92` - `overlay.go` `fontFitFactor` == `ocr-plates.js`
  `FONT_FIT` (guarded by `TestParityOCRFontFit`). Plate font-size = the block's **type height** x this
  factor; below `1.0` so translated text (often longer) has room before it overflows the block. The
  type height (`Block.TypeH` / `typeHeight`, since 2026-09-26) is the median of the block's lines'
  word-height medians - the same measure the type-size test of clustering reads - so one tall artefact
  in a line box no longer sets the font (OCR-OVERLAY rule 5, OCR-PIPELINE amendment 1.4 B); a per-line
  released plate takes its own line's. The line height (`LineH` / `lineHeight`, the line boxes' median)
  stays the basis of the colour sampling, the ring and the concealment ring. `fontBasis` in both
  editions falls back to the line height for a block that carries no type height.
- **Constant status markers** (OCR-OVERLAY rule 13 as amended in 1.2, OCR-PIPELINE amendment 1.4 C):
  every constant of the OCR-PIPELINE section 5 status table carries a comment
  `OCR-OVERLAY rule 13: <status> - <source>.` (status `derived`, `inherited` or `policy`) directly
  above its declaration, in both editions, with the same status on both sides. `tests/ocr_constant_status_test.go` holds the
  table name by name and fails on a missing marker or a status that disagrees with it.

- **Display space is the only coordinate space** - the shared invariant behind every percentage
  above. Boxes are in the pixels of the picture *as a reader sees it*, which is the file's stored
  pixels turned by its EXIF orientation, and the image must fill its overlay container exactly, or
  percentages of the container stop being percentages of the image. Each edition reaches it by its
  own route and neither has a constant to share:
  - the desktop app applies the orientation itself, to the copy tesseract reads
    ([`internal/ocr/exif.go`](../internal/ocr/exif.go), used by `stageForOCR`), and turns the
    decoded image it samples plate colours from with it. EXIF parsing in Go is JPEG-only (PNG `eXIf`
    and WebP can carry orientation tags, but a rotated camera photo is a JPEG in practice, and an
    untested parser is worse than a documented gap); the extension relies on `createImageBitmap`
    which handles all browser-supported image formats with EXIF. Without this, a portrait phone shot is
    recognized on its side - no OSD runs in either PSM this app uses - and whatever does read lands
    in a space the plates are not in;
  - the extension reaches it through the decoder: every `createImageBitmap` in `ocr-overlay.js` is
    passed `BITMAP_OPTS = { imageOrientation: "from-image" }`, and the plates go over the same
    `<img>`, so both sides of the comparison are in display space. The option is **named rather than
    inherited**: `createImageBitmap`'s own default moved from `"none"` to `"from-image"` while the
    spec settled, so an unnamed call makes the agreement hold for as long as the browser default
    does and no longer. `TestParityOCRExifOrientation` pins the constant *and* that no bare
    `createImageBitmap` call is left - the recognizer's bitmap, the colour sample and the grey rungs
    must all be in the same space, and one bare call is enough to break that.

  The container half of the invariant is a desktop-only hazard, because only the desktop page ships
  other scripts: the navbar's image-aspect guard used to write an inline `width` on every image,
  which beats `.ocr-fig>img{width:100%}` and left the picture at its natural width inside a
  column-width container. Measured on a 640 px scene in a 1216 px column, every plate rendered at
  1.9x its size and off its text - while drifting 0 px between viewports, because it was equally
  wrong at all of them. The guard now skips images inside `.ocr-fig`
  (`internal/htmlgen/navbar.go`, guarded by `TestImageAspectGuardSkipsOCROverlay`).

- **Vertical lettering is catalogued, not supported by design** - `jpn_vert` is in the language
  catalog on both sides (`tessdata.go` == `ocr-lang.js`), so a user can choose the vertical-text model
  and recognition works. The plate itself is a horizontal flex container and clustering assumes vertical
  pitch between horizontally overlapping lines (whereas vertical writing places lines side by side).
  Vertical layout is unsupported in both editions.

- **RTL and CJK handling** - short CJK ideographs bypass the alphabetic minimum-length and vowel rules
  in `isTranslatable` (`text.go` == `ocr-text.js`). Plates inherit the document's DOM `dir` without
  edition-specific RTL word re-sorting. Geometry robustness under RTL replacement is verified by the
  `rtl-arabic` translation-stress case (1.8x length in `tools/ocrlab/runner/stress.go` == `STRESS_CASES`
  in `ocrlab.mjs`), ensuring no clipping or drift occurs.

- **CJK word join** identical (2026-09-29, ticket 75; `OCR-PIPELINE` amendment 1.8) - a line's words
  join with no space where they meet on Han, kana or CJK punctuation (U+3000-U+303F, U+30FB-U+30FC,
  U+FF00-U+FFEF), and where Hangul is involved only when the gap between their boxes is under
  `OCR_HANGUL_JOIN_GAP_RATIO = 0.33` x the median height of the line's words; a space beside a Latin
  word, a digit or ASCII punctuation is kept. A plate's lines join the same way on Han, kana and CJK
  punctuation, while a Hangul line break keeps its space. `text.go` `joinLineWords` / `joinPlateLines` /
  `ocrHangulJoinGapRatio` == `ocr-text.js` `joinLineWords` / `joinPlateLines` /
  `OCR_HANGUL_JOIN_GAP_RATIO`; the desktop builds a line's text once the line is complete
  (`tsvLines`, and `lineFromWords` for a run the split cut), the extension in `collectLines` through
  the recognizer scale. Guarded by the shared fixture `tests/testdata/ocr_cjk_join_cases.json`
  (`TestCJKJoinSharedCases`, `ocr-text.test.mjs`), `TestParityOCRCJKJoin` (value and call sites) and
  the constant status markers. Measured in `DEV/research/RESEARCH_cjk-word-join_2026-09-29.md`.

- **Positioning acceptance gates absolute IoU floor, not drift alone** - `tests/testdata/ocrlab/thresholds.json`
  and `tools/ocrlab/report/gate.go` gate the `position` dimension on mean IoU against ground truth
  (overall floor `0.77`, category floors for comic `0.75` and texture `0.74`) rather than on drift alone.
  A systematic offset (such as a mis-sized container) drifts 0 px across viewports because it is equally
  wrong at all of them; the IoU floor catches it.

- **Empty-result language report** identical in substance: when a pass recognized nothing at all,
  both editions name the language data that was used - code plus catalog name, `tessdata.go`
  `LangLabel` == `ocr-lang.js` `langLabel` - and say where to change it (`-ocr-lang` / the extension
  popup). "No text found" is a true sentence about the data that was loaded and reads as a verdict on
  the picture, which is the wrong lesson when an English recognizer was pointed at a Russian page.
  Guarded by `TestParityOCRLangReport`. **Intentional difference in the trigger, not the message:**
  the desktop reports once per book, at the end of a pass it knows is finished; the extension's queue
  grows as the reader scrolls and never ends, so it speaks once `OCR_EMPTY_RUN_HINT (3)` images have
  come back with nothing and none has yet carried text. There is no shared constant here - the
  desktop's boundary is "the run finished".

- **OCR layer toggle** present in both, with the same three rules: the control is **revealed only on a
  document that carries plates** (a text book must not show a control that would do nothing); the
  choice is **global and persisted**, like the theme, because a reader who wants to see the artwork
  wants it for the whole book; and hiding is **`display:none`, never `visibility`/`opacity`** - a
  hidden plate must not keep taking pointer events, must not be read out by a screen reader, and must
  not offer the page translator text to swap inside a layer the reader turned off. The plates cover
  the source lettering, which is the point when translating and in the way when reading the art.
  Per-edition wiring (the class names differ, see below, and so does the storage):
  `internal/htmlgen/navbar.go` `#dht-ocr-toggle` -> `html.dht-ocr-off` + localStorage `dht_ocr`;
  `extension/src/viewer.js` `#btn-ocr` -> `html.ocr-layer-off` + `viewerPrefs.ocrLayer`.
  Since D2HTML-0338 (2026-12-22), both buttons show a visible swapping caption (`Hide text` /
  `Show text`, width-reserved via `data-reserve`), dynamic `title` / `aria-label`, and glyph state
  (`view.text-layer` / `view.text-layer--off`) without `aria-pressed`, matching `page-agent.js` and
  `ocr.js`.

**Still divergent (tracked in the parity ticket):**

- **CSS class names** differ: Go `.ocr-fig` / `.ocr-box`; JS `.ocr-overlay` / `.ocr-plate` /
  `.ocr-overlay-img` / `.ocr-badge`. Cosmetic; deferred. The toggle's off-state class is part of this
  split (`dht-ocr-off` / `ocr-layer-off`) and moves with it if the names are ever unified. Named in
  the `divergences` list of `internal/appearance/appearance.json`; the appearance gate is blind to
  names and compares only the declarations.
- **Default OCR language rule**: Go derives from `-src` (`TessLang`, else `eng`); the extension uses a
  fixed persisted `eng` (it has no translation source language). Intentional for now. `TessLang` derives
  only catalog languages (`Available`), so a `-src` the catalog cannot read (`nl`, `cs`, `hi`..) gives
  `eng` and the script check, never a pack no command can install; a region subtag maps to its language
  (`pt-BR` -> `por`, `zh-CN` -> `chi_sim`). The desktop GUI's OCR language select defaults to an
  automatic entry that sends no `-ocr-lang`, so the GUI reaches the same rule and the script check.
- **The script check that corrects an unchosen language is desktop-only.** When `-ocr-lang` is empty
  the Go app puts the book's first image through Tesseract's `--psm 0` script pass and lets the answer
  correct the default - adding a language for the detected script where its data is installed
  (`rus+eng`), and otherwise producing **no plates** plus a line naming the script and the download
  ([`internal/ocr/script.go`](../internal/ocr/script.go)). The extension has no port, for two reasons
  that are about the edition rather than about the rule: its OCR language is an explicit, persisted
  choice in the popup rather than a value inferred from a translation flag, and the pass needs
  `osd.traineddata`, ~10 MB the extension neither vendors nor downloads today. The consequence is real
  and is not pretended away - a reader who never opens the popup gets the same transliterated debris on
  a Cyrillic page that the desktop no longer produces. Measured 2026-10-30 (ticket E0121): with the
  default `eng` the extension draws debris plates on 3 of the 5 Cyrillic corpus images, the desktop on 2,
  and the discard record's refused share does not separate them from honest pages
  (`DEV/research/RESEARCH_ocr-rule10-extension-cyrillic_2026-10-30.md`);
  a dated exception in the catalog registry.
  The desktop also **records** the check (OCR-OVERLAY 1.3 A, ticket 121 phase B): on every OCR run the
  run log says where the language came from (chosen with `-ocr-lang` or assumed) and what the check made
  of it, and the `DOCHT_OCR_DIAG` sidecar carries the same on each
  image's line (`lang`, `langSource`, `scriptCheck` - `chosen`, `no-verdict`, `under-floor`, `agrees`,
  `latin-ignored`, `corrected` or `stopped` - and `script` / `scriptConf` when the check gave a verdict).
  The record observes `resolveScript`'s decision and changes none of it. The extension writes no such
  record: it has no check and so no verdict to record (its sidecar line is the one the lab harness pins).

### Settings defaults

**Guard:** Prose only for the default values and the extension side. `TestParityGUIExposesEveryCLIFlag`
([`tests/ui_cli_parity_test.go`](../tests/ui_cli_parity_test.go)) guards only that the GUI exposes every
CLI flag; a future ticket would pin the shared defaults (`-src`/`-dst`, OCR language, `enabledByDefault`)
across `flags.go`, `ui.html` and `defaults.js`.

Canonical defaults (from [`flags.go`](../internal/config/flags.go)): `-split 5000`, `-toc-depth 0`
(unlimited), `-src en`, `-dst ru`, `-max-cost 0` (no limit), `-ocr false`, `-ocr-lang ""` (falls back
to `-src`, else `eng`), `-ollama-model gemma3:12b`, `-ollama-parallel 1`, `-ollama-ctx 8192`.

Invariant: **the GUI must expose every CLI flag** (see `ui-cli-parity`). Known
default mismatches (GUI split=0, extension source-lang=auto, extension OCR-lang fixed `eng`) are tracked
in the parity ticket.

The GUI always forwards `-split` (its default 0 differs from the CLI's 5000, so leaving it out would
turn splitting on), forwards the Ollama fields only with `-ollama` and `-max-cost` only with `-google`,
and treats an empty or malformed box as its own default. `TestAssembledArgsSurviveGarbageFields`
([`hardening_test.go`](../cmd/doc-html-ui/hardening_test.go)) feeds such values through the real CLI parser.

**File-type association is opt-in, off by default, on every edition** (2026-07-15; expanded 2026-12-04). No edition makes
itself the default handler / auto-interceptor without an explicit user action; instead each offers a
right-click "convert" entry. Desktop: nothing is registered without a yes (APP-BEHAVIOUR rules 4 and 11,
2026-09-25) - the no-arg first run and the GUI's first-run question offer the non-destructive "Convert to
HTML" verb + "Open with" ([`windowsreg`](../internal/windowsreg/register_windows.go)
`RegisterContextMenu`/`RegisterOpenWith`/`ApplyShellConfig`, removable from the GUI via `ApplyShellConfig` or `RemoveShellEntries`), and the
GUI no longer re-adds them on every launch. On the Windows settings page, the unpackaged GUI exposes
independent per-operation toggles: master Explorer integration, "Convert to HTML" for documents & comics
(defaulting to opening the app window for parameters, with an option to run immediately via CLI),
"Convert to HTML" for standalone images (opening the app window so recognition languages and output folder
can be chosen), and "Open with" separately for documents & comics and for images. The CLI keeps its
existing non-destructive flags (`-register-openwith` / `integration add`) covering documents, comics,
`.fd-sec` and images. Becoming the default handler is a separate opt-in for documents and comics only
(CLI `-register`, GUI association toggle, one-time first-run prompt) and `-unregister` reverses it; images
and `.fd-sec` never enter `SupportedExtensions`. Both report what Windows actually uses (the user's own
`UserChoice` wins over the class key) and `-unregister` restores the handler saved at registration
(2026-09-25, desktop-only). Extension:
[`defaults.js`](../extension/src/defaults.js) `enabledByDefault` is **`false`** (no DNR interception until
the popup toggle is on); the "Convert with doc-html-translate" right-click item
([`background.js`](../extension/src/background.js)) is the always-available on-demand path, and Windows
Explorer registry integration is intentionally declined for the browser extension (no registry access;
keeps its own browser context menu). See
[Intentional divergences](#intentional-divergences-do-not-fix) for the MSIX exception.

The extension also opens its options **once, on install** (2026-12-15): a fresh install runs on the defaults above, and
nothing on screen said that image OCR (`ocrImages`) is off, so a reader never learned it could be switched on.
[`background.js`](../extension/src/background.js) `openWelcomeSettings` remembers the Image OCR page in `uiState` and opens
the options tab when `onInstalled` reports `install` - never on an update or a browser start. Desktop: not applicable - a
desktop run starts from its own window and the first-run prompt above, never from silent defaults.

The extension alone has a site mode for automatic interception: all sites except the disable list
(default), or only the allowlist. Its two lists survive mode changes. The desktop editions have no
always-on website interception surface, so this control has no desktop counterpart. The global
auto-interception switch remains off by default in either mode.

The extension's `options` also hold the interface settings the launcher keeps under the same meanings (ticket 119, slice
X1): `uiSize` ordinary, `textSize` ordinary, `inputProfile` auto and `chromeTheme` system (see
[Extension interface](#extension-interface-options-page-popup-image-ocr-page-ocr-bar-ticket-119-slice-x1-2026-10-20)).
The settings file is format version 2; its page and group memory is the separate `uiState` key.

### Product URL and feedback address

**Guard:** Prose only. Spot-checked consistent on 2026-08-15 across the 13 splash files, the GUI and the
three extension pages; a future ticket would pin both strings in every file the table lists.

Every edition surfaces the same product page and the same feedback address. Both are duplicated string
constants - changing either is a cross-edition change; update all rows together.

| Element | Value | Sources |
|---|---|---|
| Product site | `https://serzhyale.github.io/doc-html-translate/` | CLI splash [`app.go`](../internal/app/app.go) (`internal/app/splash/*.txt`), navbar [`projectURL`](../internal/htmlgen/navbar.go#L17), GUI [`ui.html`](../cmd/doc-html-ui/ui.html) byline, extension [`popup.html`](../extension/src/popup.html) / [`viewer.html`](../extension/src/viewer.html) / [`options.html`](../extension/src/options.html) |
| Feedback | `mailto:sza@ukr.net` | CLI splash [`app.go`](../internal/app/app.go), GUI [`ui.html`](../cmd/doc-html-ui/ui.html) byline, extension [`popup.html`](../extension/src/popup.html) / [`viewer.html`](../extension/src/viewer.html) / [`options.html`](../extension/src/options.html) |

### Guide links from the screens (D2HTML-0170, 2026-12-01)

**Guard:** `TestGuideLinksResolve` and `TestGuideResolverFallsBackToEnglish` (`cmd/doc-html-ui/guide_test.go`), the guide
test of [`extension/test/product-inventory.test.mjs`](../extension/test/product-inventory.test.mjs), and
`scripts/site-addresses.ps1` over `configs/site-held-addresses.jsonl`.

`SITE-STRUCTURE` 0.5 section 10: the screen where a function is set up, started or repaired links the section of the
online manual (`docs.html`, `docs.ru.html`, `docs.uk.html`) that covers it. Both editions hold the addresses in one
literal table - section id to the three published languages - and resolve them through one function that gives every
other interface language the English page; the link's tooltip says "(in English)" in those ten languages.

| Edition | Table and resolver | Screens linked |
|---|---|---|
| Desktop | `GUIDE_SECTIONS`, `guideUrl()` in [`ui.html`](../cmd/doc-html-ui/ui.html) | Convert run row (`workflow`), translation engines and the Ollama page (`quick-start`), the readiness line per missing tool, key or service, the Image OCR, Windows and Advanced pages (`flags`), About: Support and diagnostics (`logs`) and Resources (`external-tools`), the run-failed, secret-file and cost questions (`logs`, `secret-files`, `flags`) |
| Extension | `GUIDE_SECTIONS`, `guideHref()` in [`product-inventory.js`](../extension/src/product-inventory.js) | options About: Support and diagnostics (`logs`) |

**Divergence (intentional):** the extension links one section only. Its conversion is described by the edition page
`extension.html`, not by a section of the manual, and the manual's `logs` section is the only task section that names the
extension (Copy diagnostics, Review diagnostics); a function no section covers owes no link (section 10 item B).

### Report field labels

**Guard:** Guarded by `TestParityReportFields`.

Both editions hand the author a labelled `label: value` block, one field per line (the desktop archive's
`report.txt`, the `report` lines inside the extension's JSON envelope), and both write it **in English
whatever the interface language is** - the author reads one format, and a summary they cannot read is
worse than none. The two blocks are produced independently, so the labels they share are pinned here. Beside the
block each edition carries the machine-readable summary of `DIAGNOSTIC-REPORT` 8 A and 8 B: the archive's
`environment.txt` (`KEY=value` lines opening with `schema_version=1`) and the envelope's members (`schemaVersion: 1`,
`app`, `environment`, `options`, `lastRun`); the two schema versions move together.

| Element | Go app | Extension |
|---|---|---|
| Producer | [`report.ReportText`](../internal/report/environment.go) -> `report.txt` in the archive (the same facts as `report.Environment` -> `environment.txt`) | [`reportText`](../extension/src/diagnostics.js), carried by [`reportEnvelope`](../extension/src/diagnostics.js) -> the clipboard and the saved file |
| Shared labels | `edition`, `version`, `platform`, `interface language`, `ocr` | same five, same spelling |
| Rest of the block | `ocr languages`, `ocr data dir`, `ollama model`, and `logs left out` (only when the archive size rules left run logs out; additive, last line; `logs_left_out=N` in `environment.txt`) | `user agent`, `auto reflow`, `theme`, `source language`, `ocr language`, `disabled hosts`, `last format`, `last pages`, `last error`, `last run at` |

Renaming a shared label on one side only makes two reports that cannot be read the same way. Guarded by
`TestParityReportFields`, which also pins `SchemaVersion` (`internal/report/environment.go`) equal to `SCHEMA_VERSION`
(`extension/src/diagnostics.js`).

### Contract variants (ticket 120, 2026-10-20)

The design record of the supported variants of shared contracts that are not UI profile choices (those are in
[UI_PROFILE.md](UI_PROFILE.md) section 4). Each is recorded as a permanent supported variant in the catalog registry,
with a review condition and no deadline; the registry row names the clause and the proposal filed for it.

- **Diagnostic report (`DIAGNOSTIC-REPORT`).** Conforming since ticket E0122 (Q3, 2026-10-30), the owner having chosen
  conformance over three permanent variants: (1) *Carriers, 8 A:* the extension clipboard and the ZIP's
  `doc-html-translate-diagnostics.json` entry carry the single JSON envelope with the readable lines beside the facts.
  The ZIP is the browser handoff carrier adopted for 0.16 (D2HTML-0188). (2) *Environment summary, 2 and 8 B:* the desktop `environment.txt` is
  `KEY=value` lines opening with `schema_version=1`, and the labelled block moved to its own entry `report.txt`
  (`TestBuildProducesReadableArchive`, `TestParityReportFields`). (3) *User-authored names, 2 and 8 B:* a document
  file name or title is replaced by a placeholder in every run log, at write time for the names the run registers
  (`report.HideDocument`, `report.HideFolder`) and again when the archive is built for paths and `Title:` lines
  (`internal/report/names.go`; `TestHideDocument*`, `TestRedactHidesDocumentFileNames`), and `settings.json` loses
  `recent` and `output` (`TestBuildLeavesTheUsersNamesOutOfTheSettingsCopy`); the author cannot see which book a report
  is about and asks in the message. (4) *Placeholders, 3:* a personal path reads `%USERPROFILE%` or `%LOCALAPPDATA%`,
  not `<USER>` or `<APP_DATA>`; 0.15 accepts any placeholder without the profile name.
- **Media classification (`MEDIA-CLASSIFICATION`).** The converter is a scoped reader, not a classifier: it
  converts what it is given and refuses binary content by signature. A `.svg` and a text `STREAM` file such as
  `.m3u8` are read as text and converted as prose, and `.tif`, `.cb7`, `.cbt`, `.azw3`, `.html` and `.htm` are
  converted although the contract's tables do not list them (`internal/pipeline/pipeline.go`).
- **Secret files (`FDSEC-BEHAVIOUR` sections 18 and 19).** FileDO's output is never forwarded (invariant 8) and the
  restore reads one thing from its stderr: beside exit 14 (the unified exit-code vocabulary of `FDSEC-BEHAVIOUR` 2.0),
  the exact closed line `reason=destination-name`. With it the
  product names the cause (the file name sealed inside cannot be created on this computer, nothing was converted, the
  original is unchanged, open it with FileDO itself); without it - an older FileDO, a near-miss line, another exit
  code - the plain I/O text stays (full disk, no access or a file in use). Neither message carries the sealed name; the
  original container is preserved and nothing is committed. The product offers no alternative destination or name,
  because its destination is a private work folder the user never sees.
- **Demo video captions (`DOC-EXTERNAL-QUALITY` section 9 F).** `assets/demo.mp4` (made by `scripts/store/make-demo.mjs`)
  shows the product's English interface with burned-in English captions, also on the RU and UK pages; the video's
  accessible name and the figcaption on all three languages say so.

### OCR lab evidence schema

**Guard:** Guarded by `TestParityOCRLabEvidenceSchema`, `TestParityOCRLabReusedFrom` and `test/ocrlab-evidence.test.mjs`.

Not a shipped surface - a **developer** contract. The OCR visual-fidelity lab
([`tools/ocrlab`](../tools/ocrlab/README.md)) grades both editions with one metrics package against one
set of annotations, so both runners must describe a run in the same terms. Only the *shape* is pinned:
strategic §6 accepts that the Tesseract CLI and tesseract.js recognize different text, and each edition
is compared with the annotations rather than with the other's output.

| Element | Go app | Extension |
|---|---|---|
| Schema | [`evidence.SchemaVersion`](../tools/ocrlab/evidence/evidence.go) | `SCHEMA_VERSION` in [`_ocrlab-evidence.mjs`](../extension/scripts/_ocrlab-evidence.mjs) |
| Plate fields | `Plate` JSON tags, in declaration order | `makePlate()` keys, same order |
| Stress cases | `StressCases` in [`stress.go`](../tools/ocrlab/runner/stress.go) | `STRESS_CASES` in [`ocrlab.mjs`](../extension/scripts/ocrlab.mjs) - same six names, texts, factors, directions |
| Viewports | `Viewports` in [`browser.go`](../tools/ocrlab/runner/browser.go) | `VIEWPORTS` in `ocrlab.mjs` - 1280x800@1, 768x1024@1, 390x844@2 |
| Geometry space | natural image pixels | natural image pixels |
| Screenshot space | natural image pixels, resampled locally by `CropToImage` in [`browser.go`](../tools/ocrlab/runner/browser.go) | natural image pixels, resampled locally by `assembleToNatural` in [`_ocrlab-image.mjs`](../extension/scripts/_ocrlab-image.mjs) |
| Clip slack | `evidence.ClipSlackPx` = 4 | `CLIP_SLACK_PX` = 4 |
| Scene language (procedure `ocrlab-110-v1`) | `isoToTess` / `regionToTess` and `SceneLang` in [`lang.go`](../tools/ocrlab/evidence/lang.go); `Scene.Lang`, `LangSource`, `Unmeasured` | `ISO_TO_TESS` / `REGION_TO_TESS` and `sceneLang` in [`_ocrlab-lang.mjs`](../extension/scripts/_ocrlab-lang.mjs); `makeScene` emits the same three fields. Guarded by `TestParityOCRLabLangTable` |
| Reused-scene provenance (ticket 110 phase 07) | `Scene.ReusedFrom` (`ReusedFrom`: `bundle`, `declarationSha256`, `producerDigest`, `collectedAt`, `reusedAt`, `integrity`), additive and `omitempty`; written only by `evidence.Apply` | `makeScene` / `makeReusedFrom` in [`_ocrlab-evidence.mjs`](../extension/scripts/_ocrlab-evidence.mjs), same fields and order; the record comes from `ocrlab reuse`, which calls the same `evidence.Apply`. Guarded by `TestParityOCRLabReusedFrom` |

Ticket 110 phase 07 (scene reuse): a scene whose edition, producer digest (every non-test byte of the
shipped code, the extension and the runners, never the scorer), scene inputs, language, viewports and
stress cases, engine and browser identity and procedure equal an earlier complete, passing run is copied
instead of collected; scoring, the gate and the report always rerun on it. The rule lives once, in
[`evidence/reuse.go`](../tools/ocrlab/evidence/reuse.go): the desktop runner calls it directly and the
extension producer reaches it through `ocrlab reuse` (`--fresh` / `--reuse-from` on the extension,
`-fresh` / `-reuse-from` on the desktop runner), so the two editions cannot reuse by different rules.
Evidence from before the feature has no producer digest and is collected once. The document campaign
([`tools/doccorpus`](../tools/doccorpus/README.md)) applies the same idea per case with its own key
(`reuse.mjs`); it is not a parity surface, because it drives both editions through one runner.

Ticket 109 uses evidence schema 2 in both producers, while the Go reader retains schema-1 inspection.
Horizontal overflow joins vertical overflow in `Clipped()`. Optional memory fields name the measured
snapshot (`go-runtime-sys-snapshot` or `browser-js-heap-used-snapshot`), never peak process RSS.
An explicit `observations` array proves browser success independently of plate count. Both producers
capture all 18 viewport/stress combinations, with normal and text-hidden images at natural dimensions.
Diagnostic selectors follow each edition's actual plate class (`.ocr-box` versus `.ocr-plate`) and
must preserve layout. Strict/normalized accuracy and diagnostic pixel measurements use the shared Go
scorer; uncalibrated paint/readability diagnostics cannot introduce an acceptance bound.

Both producers freeze the same local declaration through `evidence.Freeze` (the extension calls
`ocrlab declare`) and record source stability through `ocrlab finish` / `evidence.Finish`. The
declaration and full family inventory are separate local envelopes, not changes to `OCR-EXCHANGE`.
Legacy evidence without these inputs is exploratory. Reports, comparisons and draft validation use
one Go implementation for both editions. Changing corpus, truth, stress matrix, scorer or browser
conditions makes a regression comparison ineligible; different editions remain separate verdicts.

Both runners capture at the viewport's own resolution and do the mapping into image space themselves.
Neither may ask the browser to render the clip at the natural size: measured on 2026-08-12, a
`Page.captureScreenshot` reply past about four megabytes of base64 is dropped and takes the DevTools
connection with it, which is why 17 of 45 scenes were recorded as extension crashes that were never
crashes at all. The extension additionally captures in bands (`CaptureBandPx`) because its clip is the
image rather than the viewport and can be arbitrarily tall. Since ticket 109 the Go runner also
captures the whole image in bands, with a pixel-count reply budget. The two transport budgets remain
an **intentional difference**; neither changes viewport layout or measurement coordinates.
Both producers capture an integer outer CSS rectangle and crop it in device pixels before assembly.
This preserves fractional phone layouts without losing edge rows to Chromium's clip rounding.
Declared band dimensions and crop support are checked before resampling; an incomplete capture is
unavailable evidence, never a complete picture made by stretching its visible fragment.

The clip slack decides what counts as a translation the reader cannot finish, which is one of the
strategic spec's hard gates, so it has to mean the same thing in both editions. It is 4 px rather than
the re-fit script's 1 px because `scrollHeight` and `clientHeight` are each rounded to an integer from a
fractional layout: measured over the whole corpus on 2026-08-12, every plate a one-pixel rule called
clipped overshot by 2 or 3 px with nothing actually hidden.

Bump the schema version on **both** sides or neither. Guarded by `TestParityOCRLabEvidenceSchema` and by
[`test/ocrlab-evidence.test.mjs`](../extension/test/ocrlab-evidence.test.mjs), which validates a run the
Go runner actually emitted.

### Declared source language (2026-09-26)

The extension's standalone image OCR page takes its source language from the selected OCR
language (for example `jpn` and `jpn_vert` become `ja`). It starts without a hard-coded
English document language, then sets `<html lang>` and `Content-Language` as soon as the
stored OCR choice is read, before recognition inserts text. The desktop image output has
no declared source language because its OCR language is an engine setting rather than a
document declaration. Ordinary web-page OCR tags its plates, not the host page.

A wrong `<html lang>` can stop Chrome offering "Translate page", so the document's language comes only
from what the source states. Both editions read the same declarations:

| Source | Declaration read | Go | JS |
|---|---|---|---|
| FB2 | `<title-info><lang>` (not `<src-title-info>`, which is the original's) | [`fb2/content.go`](../internal/fb2/content.go) | [`fb2.js`](../extension/src/fb2.js) |
| EPUB | `dc:language` (Go skips a first entry that is not a tag and takes the next) | [`epub/epub.go`](../internal/epub/epub.go) `parseOPF` | [`epub.js`](../extension/src/epub.js) `parseOpf` |
| HTML | `<html lang>` (Go also `xml:lang`) | [`htmlconv/extract.go`](../internal/htmlconv/extract.go) | [`html.js`](../extension/src/html.js) |

- **The tag rule is identical:** a primary subtag of 2-3 letters plus an optional 2-letter region, lower /
  upper cased, and a longer word does not pass as a tag (`russian` -> none, `zh-Hans` -> `zh`).
  `textutil.NormalizeLangTag` == `lang.js` `normalizeLangTag`, pinned by the same cases in
  `internal/textutil/lang_test.go` and `extension/test/reflow.test.mjs`.
- **Go never guesses.** An extractor whose source states no language (TXT, RTF, Markdown, PDF, image,
  comic) writes `<html>` with no `lang`, and the merged page and the TOC index take the book's declared
  language, else the first page's, else none - never a default `en`. The book's statement outranks the
  first page because a first page is not a sample of the book: every Project Gutenberg EPUB opens with a
  cover wrapper (`wrap0000.html`) declaring `lang="en"` whatever the book's language, and the merge used
  to label French, Russian, Chinese and Japanese books English (ticket 71, corpus cases
  `fr-epub-phantom-opera` / `ru-epub-moskoviya`). A merged chapter whose own `<html lang>` differs from
  the page's keeps it on its chapter wrapper. This is the extension's order too (`book.lang` =
  `dc:language` first). An EPUB page that declares no language of its own is given the package's
  `dc:language`. `dir` is read from `<html>`, then `<body>`, by the merge
  and the index alike. Guarded by `TestConvertedSourceLanguage` (Russian FB2 -> `<html lang="ru">`,
  Markdown -> no `lang`) and `internal/htmlgen` `TestGenerateIndexCarriesDocumentLang`.
- **Intentional difference:** where nothing is stated the extension still fills in a language - PDF
  `/Lang` metadata, then the `lang.js` script heuristic - because its viewer has the text sample in hand
  and sets `lang` at view time. **A declaration is trusted only when the text does not contradict it**
  (ticket 76, the shared `tests/testdata/pdf_lang_cases.json` fixture): with a text sample in hand, a
  declared language whose script (Latin for `en-GB`) does not include the sample's dominant script (Han
  for a Simplified Chinese UN resolution carrying its template's `/Lang (en-GB)`) is dropped and the
  script heuristic decides; a language the script table cannot speak for (`bn`, `ta`, `ka`..) is never
  dropped. The heuristic itself states nothing when the sample has nothing to say: empty text means no
  `lang`, never an invented `en`, and a Cyrillic sample is Ukrainian only on the Ukrainian-only letters
  `ї є ґ` - not `і`, which pre-1918 Russian used constantly. The Go app leaves `lang` off and lets Chrome
  detect the language; it does not read PDF `/Lang` yet, and `textutil.DeclarationContradicted` (same
  script table, same block counter, same fixture) is the guard its future reader must apply before
  trusting a declaration. The one Go page that keeps `lang="en"` is the "nothing to convert" PDF fallback
  page, whose only text is the app's own English note.

### Interface language set, and what the interface language must never touch

**Guard:** Prose only for the code list, its order and the RTL/font sets - nothing compares `i18n.Codes`
with the extension's `LOCALES` and `_locales/`; a future ticket would. The chrome-only rule is guarded by
`TestConvertedChromeLanguage` (desktop side).

Both editions ship the same 13 interface languages, in this order, `en` first:

`en ru uk de it es fr pt ar hi bn ur zh`

RTL is `ar` and `ur`. Script fonts: `Nirmala UI` for `hi`/`bn`, `Microsoft YaHei UI` for `zh`. The extension's
`_locales` directories use Chrome's own naming (`pt`, `zh_CN`); Store locale tags use `pt-br` and `zh-hans`.
The packaged extension ZIP also carries `pt_BR` and `pt_PT`, copies of `pt`, because the browser stores list
Portuguese only under those two codes; the source tree keeps one `pt` folder.
Adding a language means adding it on **both** sides plus the site, the installer and the listings.

| Element | Go app | Extension |
|---|---|---|
| Code list | [`i18n.Codes`](../internal/i18n/i18n.go) | [`test/i18n.test.mjs`](../extension/test/i18n.test.mjs) `LOCALES` + `_locales/` dirs |
| Resolution order | explicit `-ui-lang` -> saved -> system ([`i18n.Resolve`](../internal/i18n/i18n.go)) | stored override -> `chrome.i18n.getUILanguage()` -> `en` ([`src/i18n.js`](../extension/src/i18n.js)) |
| RTL / fonts | `i18n.IsRTL`, `i18n.FontFamily` | `RTL_UI_LANGS` in `src/i18n.js`, `FONT_STACKS` in `cmd/doc-html-ui/i18n.js` for the GUI |

**The invariant both sides must keep:** the interface language dresses the *chrome* only. The converted
document keeps its own `<html lang>` and its own direction - the Go side sets `lang`/`dir` on the navbar
div ([`chromeDirAttr`](../internal/htmlgen/navbar.go)), and the extension sets them on the toolbar,
status line, TOC, search panel and notices ([`applyI18n`](../extension/src/i18n.js)). Carrying the UI
language on `<html lang>` would stop Chrome offering "Translate page", which is the product's entire
free workflow. Guarded by [`TestConvertedChromeLanguage`](../tests/smoke_test.go), the RTL assertions
in [`make-screenshot.ps1`](../scripts/store/make-screenshot.ps1), and the extension's
[`viewer.test.mjs`](../extension/test/viewer.test.mjs) language-attribution test.

### Protected files

A file locked by DRM or a password is refused in plain words in both editions, and no result is
produced: an EPUB whose `META-INF/encryption.xml` encrypts anything with an algorithm other than font
obfuscation (`http://www.idpf.org/2008/embedding`, `http://ns.adobe.com/pdf/enc#RC`), an EPUB with a
password-encrypted ZIP entry, and a CBZ with a password-encrypted page. Desktop:
`internal/epub/protected.go`; extension: `ProtectedError` (`extension/src/limits.js`).

## Intentional divergences (do NOT "fix")

- **Close after conversion:** the desktop GUI can remember a choice to close its launcher after a successful conversion or queue. The extension converts inside its reader tab, which is the result, so it does not close that tab.

- **In-app help.** F1, the `?` button and the help pages (CONTEXT-HELP, ticket 118) exist in the desktop GUI launcher only. The browser extension's popup, options and viewer and the converted reader pages are other interfaces of this product that the contract does not name; they get no help button and no F1 until the owner opens a follow-up ticket (decision 5 of ticket 118). No help code is ported between the editions.

- **Command line.** The desktop executables answer a command line by the grammar of APP-COMMANDS rules 1 and 3
  (`commands`, `version`, the manifest `docs/cli-commands.json` and the reference `docs/CLI.md`, ticket E0143), and the
  later command groups extend it (tickets E0144 to E0147). The browser extension has no process command line - a
  popup, an options page and a viewer tab are its only entry points - so it declines the whole contract; there is no
  extension manifest of commands and no port of `internal/commands`. The frozen spellings (`-h`, `-help`, `--help`,
  `-version`, `--version`) are the desktop converter's. The convert group (`convert`, `output status`, `--result`, ticket
  E0145) is the desktop converter's too: the extension converts inside its reader tab, has no output folder and no
  completion record to ask about, and so declines it; the rule that decides whether a result is reused
  (`outputpath.CheckReuse`) stays a Go-side rule and is not ported. The inspection group (`doctor`, `input check`,
  `ocr langs`, ticket E0146) is the desktop's too: it reports the helper programs, the Tesseract language data and the
  local Ollama server that only the desktop app uses, and `internal/readiness` is the one check the window and the verb
  share. The extension has no helper programs to find, keeps its own recognition-language list in its options page and
  ships no command line, so it declines the group and ports nothing. The maintenance group (`ocr download`,
  `report build`, `integration add`, `default-handler set`, `default-handler release`, ticket E0147) is the desktop's
  too: it fetches the Tesseract language data of the desktop app, packs the desktop's run logs and writes the Windows
  registry, and the extension has no Windows registry, no run-log store and no command line, so it declines the group
  and ports nothing.

- **Update checks.** The desktop GUI offers a manual GitHub release check and an optional daily check,
  off by default. The CLI has no update request. The MSIX GUI reports that Microsoft Store handles
  its updates, and the browser extension relies on its browser store. No update checker is ported
  between the Go and JavaScript editions (ticket 64).

Desktop conversion readiness (ticket 54) checks the optional installed Calibre and 7-Zip fallback
helpers, Tesseract, OCR language data, the saved Google key, and the local Ollama service/model before a
desktop run. The browser extension uses its own parsers and OCR engine and has no desktop helper
or local model dependency, so this readiness surface is intentionally desktop-only.

These are by design. Do not "sync" them without a decision - document changes here instead.

- **Conversion progress.** The desktop GUI and MSIX window receive structured stages and known page/image counts from the Go CLI over the existing stdio marker stream. The console keeps its human-readable log. The browser extension already reports conversion status in its viewer and does not use this desktop stream.

- **EPUB output model.** Go extracts a **multi-file book to disk** and does **not** sanitize chapter
  HTML (it opens local files in the user's own browser). The extension merges the whole spine into **one
  in-memory DOM** and therefore sanitizes (drops `script/style/inline styles/on*` and `name` - an image
  map's is namespaced instead, as `usemap` finds it by name - keeps only
  `http`/`https`/`mailto`/`tel`/relative/fragment links), rewrites `<img>` to `blob:` URLs, and
  namespaces ids together with every reference to them (anchors, SVG `href` and `url(#id)`, `usemap`,
  `label for`, `headers`, `aria-*` id lists). So sanitize, image-blobbing and anchor remapping exist **only in the
  extension** by design. The shared URL rules live in [`url-policy.js`](../extension/src/url-policy.js).
- **Single-page merge styling and scoping.** In Go, single-page output is created by merging spine pages
  into a single `index.html` file on disk ([`internal/htmlgen`](../internal/htmlgen/singlepage.go)). To
  preserve each source page's head and body `<style>` blocks and `<body>` attributes without cross-chapter
  style collisions, Go wraps each chapter in `<div class="dht-chapter dht-ch-N ...">` and scopes all CSS
  rules to `.dht-ch-N` (with ID renames and relative CSS URL rebasing). The extension has no such file
  merge: it parses fragments into its shared viewer DOM, where FB2 and PDF reflow styles are provided by
  [`viewer.css`](../extension/src/viewer.css) (`#content p.stanza`, `#content p.subtitle`, etc.) and PDF
  flipped images are physically normalized on canvas extraction ([`pdf-images.js`](../extension/src/pdf-images.js)
  `paintFlips`).
- **Remote content is opt-in in the extension only** (2026-09-25). The viewer parks every remote
  `src`/`srcset`/`poster`/`background`/SVG `href` a document carries until the reader allows it - per
  document from a notice, or always (`allowRemoteContent`, default off, in [`defaults.js`](../extension/src/defaults.js)).
  Opening a document must not tell its author, or an embedded tracker, that it was opened, and the
  viewer's fetches carry the extension's host access. The desktop app writes a local file the reader's
  own browser opens under its own rules and fetches nothing itself, so it has no such setting. The
  extension's "save as HTML" file also carries its own script-free content policy
  ([`export-html.js`](../extension/src/export-html.js)), because the file leaves the extension's policy
  behind; the desktop output's own `javascript:` question is ticket `bugfix-reader-layer-and-single-page`.
- **New-format parsing stacks differ by design.** The extension reimplements the pure-Go extractors
  in JS feeding a shared renderer: TXT/RTF/FB2/HTML are hand ports, but Markdown uses the vendored
  **`marked`** (Go uses `goldmark`) and MOBI/AZW3 use the vendored **`foliate-js`** (Go uses its
  built-in pure-Go MOBI6/KF8 parser in [`internal/mobi/`](../internal/mobi/), ported from `foliate-js`,
  by default and keeps user-installed **Calibre** only as an optional fallback for non-DRM edge-case
  failures; DRM fails immediately with `epub.ErrProtected`). New formats build their fragment via
  [`sanitize.js`](../extension/src/sanitize.js); EPUB keeps its own `renderChapter`. Behavioural parity
  ("opens and reads correctly") is the bar, not byte-identical HTML. MOBI/KF8 book-internal links
  (`filepos:`, `kindle:pos:`) are resolved by `ebook.js` onto a `data-dht-target` marker that survives
  the sanitizer; a marker the document itself carries is stripped from every section before that,
  whether or not the section has a book link of its own (audit finding B33), so a document can never
  plant an in-page link. On the desktop side, the built-in MOBI6/KF8 extractor rewrites `filepos:` and
  `kindle:pos:` links directly onto chapter hrefs and element anchors, so there is no `data-dht-target`
  marker there.
- **How images reach the page differs by edition, but both show them.** FB2's embedded `<binary>` images:
  Go decodes each referenced binary to a **sibling file** ([`internal/fb2`](../internal/fb2/extract.go),
  `imageFileName`), the extension inlines it as a **`data:` URL** by id
  ([`fb2.js`](../extension/src/fb2.js)) - the same file-vs-inline split as EPUB above. Local images
  referenced by an HTML file: Go **copies the sibling files** from the source's directory subtree into the
  output ([`internal/htmlconv`](../internal/htmlconv/extract.go) through the [`internal/assets`](../internal/assets/copier.go) `Copier`, confined against `../`
  traversal); the extension has **no analogue and needs none** - a URL-loaded page lets the browser resolve
  relative images against the origin, and a file picked through the picker grants no directory access to
  reach its siblings anyway. So HTML local-image copying is intentionally **Go-only**.
- **Reader features that are Go-only:** page zoom (Ctrl+wheel, `?z=`) and the separate `index.html`
  TOC page / multi-file navigation. Reading-position persistence left this list on 2026-09-29
  (ticket 53): the extension resumes too, with its own offer-and-reset surface - see
  [Reading position (resume)](#reading-position-resume-2026-09-29). Interface
  localization is **no longer** on this list - both editions ship the same 13 languages, see the invariant
  above.
- **Reader features that are JS-only:** heuristic source-language detection ([`lang.js`](../extension/src/lang.js)),
  the collapsible sidebar TOC, the single continuous-scroll document, and the two toolbar downloads -
  "&#8595; File" (the untouched source bytes) and "&#8595; HTML" (the current on-screen view saved as a
  self-contained `.html`). The HTML export serializes the *live* `#content`, so it captures whatever the
  browser's built-in translator has swapped in - the extension's way of "keeping the translation" without
  a translation API. The Go app has no equivalent: it never translates in place and already writes HTML to
  disk, so both downloads are extension-only by design ([`viewer.js`](../extension/src/viewer.js)).
  Consequently "&#8595; HTML" on a chunk-rendered PDF or a scroll-inflated comic says what the file
  would hold *before* writing it (ticket 55): the export dialog names the partial extent ("pages 1-100
  of 150"), offers a **bounded prepare-all-pages pass** - rendering and recognizing the rest in the
  viewer exactly as scrolling would, chunk by chunk, with a Stop button and page/byte budgets
  (`EXPORT_PREPARE_MAX_*` in [`export-html.js`](../extension/src/export-html.js)) - next to a clearly
  named **partial export**, and ends every save with a completeness statement that matches the
  artifact ("Saved - complete, all 150 pages" / "Partial export: pages 1-100 of 150"). A fully
  rendered document skips the dialog and saves through the short direct path. The automatic
  remainder-render stays refused: finishing the render unasked would reimpose the freeze chunking
  removes *and* mix untranslated pages under translated ones - so preparation is always an explicit,
  interruptible choice.
- **Chunked PDF rendering is extension-only.** The viewer renders a PDF forward `PAGE_CHUNK = 100` pages at
  a time, building the next chunk when the reader reaches `CHUNK_LEAD = 5` pages from the edge
  ([`viewer.js`](../extension/src/viewer.js); the two numbers here are held to the code by
  `TestParityDocChunkConstants`). This exists because the extension renders *while the reader
  waits* in a live DOM that Chrome's translator is also mutating: an unbounded render loop both looks hung
  on a large book and breaks a translation requested mid-render. Go writes static HTML to disk in a batch
  job with no translator racing it, so it has no reason to chunk and no counterpart. The scanned /
  image-only banner heuristic therefore judges the **first chunk** in JS but the **whole document** in Go -
  same 30%-of-pages-with-text rule, different sample.
- **Diagnostic report contents by edition (ADR-4).** The desktop archive carries a bounded run-log history,
  the environment summary and the last run's settings. The GUI reviews the archive before local save or mail handoff,
  and the CLI `-report` writes it locally. The browser has no run-log store by default. Its archive wraps the
  diagnostic JSON envelope, with the detailed log beside it when the reader kept one; the envelope which also remains available through Copy diagnostics. A confirmed browser share or download follows
  review. The apps open no network connection for the report. The shared fields are pinned in
  [Report field labels](#report-field-labels).
- **Saving a web page's media file for translation is extension-only.** The right-click *Save media
  file for translation* takes the clicked picture, video or audio - or the frame's own file, or its
  largest one - and saves it into the browser's download folder under the file's own name, with no
  permission beyond the host access the extension already holds: the addresses go to a page of the
  extension ([`save.js`](../extension/src/save.js)) that reads each file and hands it to the browser
  ([`media-save.js`](../extension/src/media-save.js), ticket D2HTML-0171). The desktop app has no live
  page to save from: it is the tool the saved file is then given to, so it needs no counterpart.
- **Whole-page OCR on a live web page is extension-only, and there must not be a desktop
  counterpart.** The reader right-clicks an ordinary page - a webcomic, a scanned archive, a gallery -
  and every picture on it is recognized in place, the plates drawn over the art in the page the reader
  is already on, so the words can be selected, found and translated by the browser along with the rest
  of the page ([`page-ocr.js`](../extension/src/page-ocr.js) broker, [`page-agent.js`](../extension/src/page-agent.js)
  in the page, [`ocr-host.js`](../extension/src/ocr-host.js) engine host). The desktop app converts
  documents it is handed; it has no live page to sit inside, so this is not a gap to close but the
  mirror of the Go-only divergences above. What the two editions **do** share is the plate unit:
  recognition, clustering and plate geometry are the same code the viewer uses
  ([`ocr-plates.js`](../extension/src/ocr-plates.js)), pinned by `TestPlateRulesHaveOneImplementation`,
  so the page agent can never grow a second set of plate rules. Decided in
  `DEV/plan/done/2026-09-19_page-ocr-overlay.md` (ADR-3).
  The layer sits over the picture **as drawn**, not over the `<img>` border box (2026-09-25,
  OCR-OVERLAY rule 4): `ocr-plates.js` `pictureBox` takes border and padding off, applies
  `object-fit` (`fill` / `contain` / `cover` / `none` / `scale-down`) with `object-position` in px or
  %, follows a scaled ancestor, and cuts the layer to what the element shows (`clip-path`). A
  picture the agent cannot place truthfully - rotated, skewed or mirrored by itself or any ancestor
  (`transformRotates`), or an `object-position` it cannot read - gets no layer until it can be
  placed again: cleared, never drawn in the wrong place. Measured in Chromium against the real agent
  (`DEV/research/page_ocr_placement_2026-09-25`).
- **Where the recognition engine runs, in the extension, is decided at runtime.** The engine never
  runs inside the reader's document - a third-party page's content security policy governs what
  compiles there, and a great many sites would refuse the WebAssembly module silently. It runs in an
  extension-owned document instead: the browser's offscreen document where that exists, and an
  extension-origin frame parked inside the page where it does not. The fallback exists because the
  offscreen API is newer than the extension's declared `minimum_chrome_version`, and raising that
  minimum would shrink reach - which a release here never does. Guarded by
  `TestPageOcrKeepsTheDeclaredMinimumBrowser`. The Go app has no counterpart: it runs `tesseract`
  as a process.
- **Progress bar** looks identical (3px accent bar) but means **reading progress** in Go vs
  **load/OCR progress** in the extension.
- **OCR execution:** Go OCRs eagerly at conversion time, across a pool of `tesseract` processes
  (`ocr.ocrWorkers`), because nothing is readable until the whole file is written; the extension
  both **extracts** a PDF page's rasters and OCRs them lazily on scroll (IntersectionObserver),
  on one worker, because a reader only ever needs the page in front of them and the tab is shared
  with the reading itself. Extraction and recognition deliberately ride the same trigger: doing
  either eagerly costs minutes on a scanned book and buys nothing, since the plate that carries
  the readable text arrives on scroll regardless. The extension has two entry points for OCRing a **standalone image**: the
  right-click "OCR & translate this image", and opening a bare image file (PNG/JPEG/GIF/BMP/WebP) with the
  viewer's **Open file** picker (which OCRs it unconditionally, ignoring the "Use OCR for images" toggle).
  The Go app now **also accepts a standalone image as input** ([`internal/img`](../internal/img/extract.go)):
  a bare PNG/JPG/JPEG/WebP/GIF/BMP/TIFF is wrapped in a one-page HTML doc and the OCR overlay is forced on
  (independent of the `-ocr` flag), so `doc-html-translate <image>` shows the picture with translatable
  plates - the same result as the extension's picker. Both editions share the overlay logic; the remaining
  difference is the engine (extension = tesseract.js WASM + `4.0.0_fast`; Go = the local `tesseract` CLI).
  There is deliberately **no** file-type association (DNR redirect) for image URLs on either side - unlike
  PDF/EPUB, image links are never intercepted; only the explicit picker / right-click / CLI paths OCR images.
- **Comic archives CBR/CB7: desktop-only, by capability.** All four comic containers open on the desktop
  app; the extension implements **CBZ (ZIP) and CBT (TAR) only**. On the desktop, CB7 (7z) uses pure-Go
  `github.com/bodgit/sevenzip` (BSD-3-Clause) and CBR (RAR) uses pure-Go `github.com/nwaples/rardecode/v2`
  (BSD-2-Clause, no unRAR restriction), keeping user-installed **7-Zip** (detected on PATH plus known install
  paths) strictly as an optional fallback for rare non-protected, non-budget, non-I/O failures. The browser -
  which cannot shell out or vendor a RAR/7z decoder at acceptable weight - recognizes the RAR/7z signature and
  shows a "use the desktop app" notice instead of a parse error ([`comic.js`](../extension/src/comic.js)
  `DesktopOnlyError`). This is an intentional divergence, not a gap: the desktop side can do what the browser
  cannot. Encrypted CBR/CB7 archives fail fast with `epub.ErrProtected` without invoking 7-Zip.
- **Carried FileDO: Windows desktop only, by capability.** The x64 packages ship `filedo.exe` beside the
  program and use it for `.fd-sec` files and for moving a deleted result to the Recycle Bin. Windows desktop
  bulk file operations (converter-owned manifest cleanup, run-log listing/sizing/trimming/clearing, OCR pack
  removal, on-disk SHA-256 verification and staging copy, and local HTML/Markdown asset copying) also route
  through `internal/filedoengine` over `filedo/engineclient` (`WINDOWS-FILE-ENGINE` v0.1) with isolated
  `FILEDO_STATE_DIR`, `nohist` when advertised, rule 16 non-fallback on operational errors, localized feedback,
  and in-process fallback when disabled or unavailable. An extension cannot ship or start an executable and
  keeps no output folder or local log store. Declined for that edition (D2HTML-0290, D2HTML-0444).
- **FileDO secret file (.fd-sec): desktop-only, by capability.** The desktop app opens a `.fd-sec` by calling
  FileDO on the machine (`internal/fdsec` via `internal/filedoengine`: hybrid shared and carried discovery per `WINDOWS-FILE-ENGINE` v0.1): it asks for the password, hands it to FileDO in the
  child's environment, converts the document or picture that comes out and removes the decrypted copy. The
  extension cannot start a local program (it has no `nativeMessaging`) and deliberately carries no reader of
  the format (one credential mechanism per product, `FDSEC-BEHAVIOUR`), so it **declines**: a `.fd-sec` is not a
  type it converts. `loadFromData` in [`extension/src/viewer.js`](../extension/src/viewer.js) recognises the
  name alone (before any byte signature) and shows a notice that points at the desktop app (`vFdsecTitle` /
  `vFdsecBody`, 13 locales) instead of failing with the PDF reader's generic error. This is an intentional
  divergence, not a gap: the desktop side can do what the browser cannot. Recorded in ticket 94, which covers
  both editions.
- **TIFF: Go transcodes it, the extension refuses it.** Chrome cannot decode TIFF, so both editions must do
  *something* other than show it raw. The extension refuses (its `imageMime` has no TIFF entry, so a `.tif`
  falls through to the PDF reader's clear "cannot read this"), because a browser tab has no decoder. The Go
  app has one (`golang.org/x/image/tiff`), so `internal/img.extractTIFF` **transcodes** each frame to PNG on
  the way in - a multi-page TIFF becomes one PNG page per frame - and honestly supports the format. This is
  an intentional divergence, not drift: the Go side can do what the browser cannot. Keep TIFF out of the
  extension's accepted-image set unless a browser-side TIFF decoder is ever vendored.
- **PDF paths not ported:** Go's PDFium path (`-layout` shaped page text), its double-spaced/ZWSP paragraph merge, and
  its blank-page skip + `hrefForPDFPage` TOC remap have **no JS counterpart**. Conversely the JS reflow
  adds a **font-size dimension** (`FONT_BREAK_RATIO=0.25`, `big`/`veryBig` heading triggers) and
  geometric centering that Go does not have. (ALL-CAPS heading detection is now **aligned**: both sides
  are language-agnostic, so Cyrillic headings like "ГЛАВА ПЕРВАЯ" are detected on both.) JS image
  extraction also normalizes **mirrored image placements** - a negative CTM scale at paint time means
  the raster is stored flipped, so [`pdf-images.js`](../extension/src/pdf-images.js) mirrors the pixels
  back to their rendered orientation; Go's pdfcpu extraction writes raw streams and has no counterpart yet.
- **A vector page with no text and no usable raster is handled differently, by capability.** When a page
  has no text layer and no page-covering image (a vector chart with outlined labels), the Go app copies the
  original PDF beside the output and shows it in an `<embed>` with a "no extractable text layer" note
  ([`buildFallbackPDFHTML`](../internal/pdf/extract.go)) - it never rasterizes a page itself. The extension
  instead **rasterizes the whole page** to one image ([`rasterizePage`](../extension/src/pdf-images.js), the
  `pageChars < 20` fallback), because pdf.js renders vector content in-tab where the Go side has no renderer.
  Same goal - never a blank page or a thumbnail stamp - reached by each edition's available means.
- **Translation target:** the extension has **no target language** - it delegates to the browser's
  built-in "Translate page", so `-dst` is CLI/GUI-only.
- **Storage:** Go uses `localStorage`/`sessionStorage` string keys (`dht_*`); the extension uses
  `chrome.storage.local` objects. Reading preferences are not portable between the two, and neither
  are reading positions (the desktop's `dht_pos:*` vs the extension's `readingPositions` map, see
  [Reading position (resume)](#reading-position-resume-2026-09-29)).
- **MSIX default-handler / right-click:** on the Store/MSIX build the file-type association comes from
  the package manifest ([`AppxManifest.xml`](../publishing/msix/AppxManifest.xml) `windows.fileTypeAssociation`),
  which Windows never force-defaults (it always prompts) and surfaces in "Open with" for both supported
  documents/comics and standalone images (opening `doc-html-ui.exe` so the person chooses parameters before
  converting) - so it is opt-in by OS design. The unpackaged `RegisterContextMenu` / `ApplyShellConfig` /
  `-register` / `-unregister` flows are a no-op there because MSIX **virtualizes HKCU** writes, so the GUI
  hides the Windows integration section (`#integrationSection`) and the first-run prompt when packaged
  ([`isPackaged`](../cmd/doc-html-ui/main.go)), while keeping the Windows page open for Microsoft Defender
  exclusions. A native `IExplorerCommand` context-menu handler (a COM
  component in the package) would add a dedicated "Convert to HTML" verb under MSIX too; it is deferred,
  not "missing". Do not try to write the HKCU verb from the packaged app.
- **Reading a local file is a permission in the browser and nothing at all on the desktop.** The desktop
  editions open a path the user handed them; the extension may not read a `file:` URL until the user turns
  on "Allow access to file URLs", which is off on a store install. So the extension carries two guards the
  Go side has no counterpart for and must not grow one: the viewer's `vLoadFailFile` notice for documents,
  and the image-OCR page's pre-check
  ([`ocr.js`](../extension/src/ocr.js), `fileAccessAllowed` -> `ocrFileBlocked` plus a button onto
  `chrome://extensions/?id=<id>`). A UNC `file://server/share` image is refused outright on both of those
  paths - file-scheme match patterns only cover empty-host URLs, so no toggle can ever grant it. The
  browser context menu is likewise extension-only, including the rule that a title's `&` is a keyboard
  mnemonic and has to be doubled to print ([`background.js`](../extension/src/background.js), `menuTitle`).
- **Toolbar visibility (badge + keyboard commands) is extension-only** (2026-09-29). The desktop app has
  its own window with progress bars and dialogs, so there is no toolbar surface to mirror: the
  extension's per-tab badge ([`badge.js`](../extension/src/badge.js) - job counts, the grey `off` for a
  switched-off site, the red `!` for a failure) and the manifest `commands` (`open-viewer`,
  `toggle-interception`) have no Go counterpart and must not grow one. What may be shared is the
  *wording* (any user-visible badge/shortcut text goes through `_locales`, same as every other chrome
  string) - not the state itself, which is derived from what the worker already knows: job counts the
  viewer and the page-OCR broker report, and the interception options.

## Process: keeping editions in sync

1. **One cross-edition ticket per feature.** A user-facing feature gets a single ticket in `DEV/plan/`
   that covers all affected editions, using the template
   `DEV/plan/_TEMPLATE_cross-edition.md` (never committed). Do **not** open a
   separate ticket per edition (the OCR feature was done as two tickets - that is the anti-pattern this
   replaces).
2. **Parity checklist.** Every such ticket answers, for CLI, GUI, MSIX and Extension: implemented, or
   **intentionally declined with a one-line rationale**. "Not done" is only acceptable as an explicit
   "declined" with a reason recorded here under [Intentional divergences](#intentional-divergences-do-not-fix).
3. **Update this file** whenever you touch a shared invariant (a palette value, a heuristic constant, the
   OCR host/catalog, a default). The invariant tables above are the source of truth; the code must match
   them, not the other way around.
4. **Prefer a single source of truth in code** when practical over manual copy + a "values match"
   comment. The shared appearance is the worked case: `internal/appearance/appearance.json`, a builder
   per edition, and a gate that compares every declaration rather than a chosen few (see
   [Shared appearance](#shared-appearance-ocr-overlay-unit-reader-theme-palette)).
5. **Guard tests** parse both codebases and fail on drift: `tests/appearance_parity_test.go` (the OCR
   overlay CSS and the theme palette, against their single source), `tests/parity_test.go` (OCR
   tessdata version, OCR language catalog, PDF reflow constants) and `tests/ui_cli_parity_test.go` (the
   GUI exposes every CLI flag). They run in the normal `scripts/test.ps1` gate - extend them whenever you
   pin a new invariant here. These guard the **value** invariants. The extension's own DOM path (chapter
   sanitize / image / link / TOC) is covered by `extension/test/epub-dom.test.mjs` +
   `extension/test/sanitize.test.mjs` under `npm test` (a dev-only `linkedom` DOM, never bundled) - these
   assert the JS-side behaviour that mirrors `internal/epub`, complementing the value guards above.
   A **behaviour** both editions must share is pinned by a shared fixture under `tests/testdata/` (a JSON
   case list, or archives with the generator that built them) that a Go package test and an
   `extension/test` file both run - a case added for one edition runs against the other. Each section
   above names its fixture in its Guard line.
6. **Structural drift-check (advisory):** `scripts/parity-check.ps1` (alias `a pc`, and run in the
   `scripts/check.ps1` gate) reads the pairs from `configs/parity-map.json` and *warns* when a Go extractor
   changed without its paired JS module, or vice versa. It never blocks - drift is an advisory (exit 3, named
   on the gate's verdict line), unless `-Strict` makes it a failure. Touching this file (docs/PARITY.md) in
   the same change set silences it, so the escape hatch for an intentional one-sided change is to record it
   here under [Intentional divergences](#intentional-divergences-do-not-fix).
   `tests/parity_map_test.go` fails when `configs/parity-map.json` and the port map table at the top of this
   file disagree, so a row added here must be watched there (or excused under `notWatched` with a reason).

### Canon and contracts sync (ticket 90, 2026-10-02)

**Guard:** Guarded by `TestParityOCRCatalog`, `TestUITranslationLangNamesUseEndonyms`,
`TestDesktopTargetsAndMotionFollowSystem` and the reduced-motion viewer tests.

OCR catalog display names are endonyms in both editions, including Japanese vertical and Chinese script
variants; traineddata codes, host, digests and recognition choices are unchanged. Translation and source
language selectors also use endonyms. Ticket 63's interface-dependent translation names are superseded
by `ICON-EXTERNAL` rule 6.

The GUI window has 28 px Windows mouse/pen targets and 44 px targets whenever a coarse pointer exists.
The converted book and extension viewer follow the web floor decided on 2026-10-07:
28 CSS px for a fine pointer, 44 CSS px under `@media (pointer: coarse)` (the converted book and the extension
viewer moved to 32 / 48 on 2026-10-20, ticket 119 slice R1, see "Reader chrome: sizes, buttons and groups"). The site keeps
44 px for every pointer under `PAGE-STYLE` section 5. Both reader editions and the GUI honour the
system reduced-motion preference; the extension switches scripted scrolling to instant when requested.

### Contract sync (ticket 108, 2026-10-07)

Reader glyph targets follow `ICON-RENDER` section 13 E in both editions: 28 CSS px for
a fine pointer and 44 CSS px for a coarse pointer, including the extension TOC toggles (superseded for the covered
buttons by the 32 / 48 targets of ticket 119, slice R1).
The desktop reader mirrors `media.previous` and `media.next` only inside the RTL document
paging group (section 13 C); the extension has no paging glyph pair and needs no mirror.
The vocabulary files are unchanged. Missing-image replacement and the newly imported names
in further languages remain dated catalog exceptions for both editions.

### JPEG XL pictures (ticket 114, 2026-10-15)

Both editions accept `.jxl` standalone pictures and comic pages, and decode JPEG XL
book resources before rendering or OCR. Raw codestreams and ISO containers are accepted.
Desktop uses the bundled libjxl codec through `github.com/gen2brain/jpegxl`, built with
the `nodynamic` tag so only its WASM decoder exists and no native `libjxl.dll` is ever
looked up (ticket 115, desktop-only: a browser has no DLL search path); the
extension packages `@jsquash/jxl` and its decoder WASM, with no runtime download.
PNG output preserves transparency, remains viewable without a browser JPEG XL codec,
and reaches the existing OCR and export paths. Animation is deliberately represented
by its first displayed frame in both editions; this converter supplies a static,
translatable picture rather than an animation timeline. Browser output is display RGBA8;
desktop PNG also retains a decoder's 16-bit samples. No encoder is exposed to users.
Both check 100 megapixels / 32768 pixels per side before raster decode, and cap a
JPEG XL input at 200 MB (archive readers may impose their stricter entry budget).
Windows offers `.jxl` in the file picker and shell conversion; default image ownership
is unchanged. MSIX declares the new type. CBR/CB7 remain desktop-only.

**Guard:** `internal/jxl` and `extension/test/jxl.test.mjs` decode the same generated
RGBA fixture in codestream and container form and check transparency, bad headers,
size refusal and embedded resource conversion. Existing comic parity checks pin `.jxl`
in both page filters.

### Optional result viewer choice (`D2HTML-0210`, 2026-12-13)

- **Desktop (CLI / GUI / MSIX):** implements `OCR-INVOCATION` 1.3 Part 2 ("A viewer for the result"): execution-class flags `-open-with <browser|viewer>` and `-viewer-path <path>` (`internal/config/flags.go`, excluded from `outputpath.Options` so results are never rebuilt and bare command lines keep opening the browser), `internal/resultviewer` (user path -> `HKCU\Software\Classes\Applications\FastMediaSorter_LITE.exe\shell\open\command` absolute-only discovery, `commands --json` and `page status --json` probes, single-attempt `page open --in <folder>`, and one-sentence localized fallback to the system browser on any error), wired into `internal/pipeline/pipeline.go` and `cmd/doc-html-ui/` (Advanced page `#openWith` + `#viewerPath`, `/api/viewer-status`, `/api/browse-viewer`, `/api/open-output`).
- **Browser extension (`extension/`): intentionally declined.** A sandboxed browser tab has no local output folder on disk and cannot launch desktop executables without `nativeMessaging`. Recorded here as a desktop-only capability, not a gap.

### Windows Defender exclusions (`D2HTML-0484`, 2026-12-28)

- **Desktop (CLI / GUI / MSIX):** implements `APP-COMMANDS` 0.18 section 22 (item AR) and `SECURITY_AND_PRIVACY` section 3: `internal/windowsreg` discovers the program's own present executables (`doc-html-translate.exe`, `doc-html-ui.exe`, and carried `filedo.exe`) with a forbidden-path guard, checks active Microsoft Defender, applies or idempotently removes path and process exclusions via readable `-Command` PowerShell, and verifies every change by reading `Get-MpPreference` back; both executables serve `antivirus status`, `antivirus add --yes`, and `antivirus remove` directly (`forward: never`, no UAC prompt); and GUI Settings > Windows exposes status, Add, and Remove with a target-listing confirmation dialog before elevation in both unpackaged and Microsoft Store (MSIX) builds (`D2HTML-0485`, `D2HTML-0486`, `D2HTML-0487`).
- **Browser extension (`extension/`): intentionally declined.** The browser extension is OS-independent JavaScript running inside a browser sandbox with no local Windows executables and no Microsoft Defender exclusions. Recorded here as a desktop-only capability, not a gap.
- **Desktop-only follow-up (`D2HTML-0492`):** the Remove confirmation has its own wording (`defenderRemoveConfirm`), the antivirus commands write the command log line of `APP-COMMANDS` rule 16, and the wait for the elevated helper ends at 10 s (`APP-BEHAVIOUR` 0.15). The extension has no counterpart.
