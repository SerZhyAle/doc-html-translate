// txt.js - plain-text reader. Splits text into paragraphs and paginates them into
// sections. Mirrors internal/txt/extract.go: normalize line endings; if the text
// has blank lines use them as paragraph separators (consecutive non-blank lines
// join with a space), otherwise treat each non-empty line as its own paragraph;
// 30 paragraphs per page.

const PARAS_PER_SECTION = 30;

// splitParagraphs turns raw text into paragraphs. Every separator the desktop edition's
// textutil.NormalizeLineSeparators knows is a line break here too (NEL, LS, PS, vertical tab, form
// feed), or the same file splits into different paragraphs - the shared fixture
// tests/testdata/txt_paragraph_cases.json holds both to it. Pure (no DOM) - unit-tested.
export function splitParagraphs(text) {
  const norm = String(text).replace(/\r\n?|[\u0085\u2028\u2029\v\f]/g, "\n");
  if (norm.includes("\n\n")) {
    const paras = [];
    let cur = "";
    for (const line of norm.split("\n")) {
      const t = line.trim();
      if (t === "") {
        if (cur) { paras.push(cur); cur = ""; }
      } else {
        cur = cur ? `${cur} ${t}` : t;
      }
    }
    if (cur) paras.push(cur);
    return paras;
  }
  return norm.split("\n").map((l) => l.trim()).filter((l) => l);
}

// paragraphsToBook chunks paragraphs into sections of PARAS_PER_SECTION and builds
// each as <p> nodes via textContent (no HTML injection). Shared by txt and rtf.
export function paragraphsToBook(paragraphs, idPrefix) {
  const sections = [];
  for (let i = 0; i < paragraphs.length; i += PARAS_PER_SECTION) {
    const chunk = paragraphs.slice(i, i + PARAS_PER_SECTION);
    const frag = document.createDocumentFragment();
    for (const p of chunk) {
      const node = document.createElement("p");
      node.textContent = p;
      frag.appendChild(node);
    }
    sections.push({ id: `${idPrefix}-${sections.length}`, label: "", frag });
  }
  let sampleText = "";
  for (const p of paragraphs) {
    if (sampleText.length >= 8000) break;
    sampleText += ` ${p}`;
  }
  return { title: "", lang: "", sampleText, sections, toc: [], revoke: () => {} };
}

// Relative frequency (percent) of each lowercase Russian letter. Mirrors ruLetterFreq in
// internal/txt/legacy.go - the two MUST stay identical, or the same file decodes to one code
// page here and another there (docs/PARITY.md).
const RU_LETTER_FREQ = {
  о: 10.98, е: 8.45, а: 8.01, и: 7.35, н: 6.7, т: 6.26,
  с: 5.47, р: 4.73, в: 4.54, л: 4.4, к: 3.49, м: 3.21,
  д: 2.98, п: 2.81, у: 2.62, я: 2.01, ы: 1.9, ь: 1.74,
  г: 1.7, з: 1.65, б: 1.59, ч: 1.44, й: 1.21, х: 0.97,
  ж: 0.94, ш: 0.73, ю: 0.64, ц: 0.48, щ: 0.36, э: 0.32,
  ф: 0.26, ъ: 0.04, ё: 0.04,
};

// The candidate code pages, most-likely-first, with their WHATWG TextDecoder labels. CP866 is
// "ibm866". Order and set mirror legacyCandidates in internal/txt/legacy.go.
const LEGACY_CANDIDATES = ["windows-1251", "koi8-r", "ibm866", "iso-8859-5"];

// Confidence floor: Russian letters as a share of all characters. Mirrors minCyrillicFraction
// in legacy.go. Measured: real cp1251 sits at 0.76, French Latin-1 mis-read as KOI8-R at 0.17.
const MIN_CYRILLIC_FRACTION = 0.3;

// DOS box-drawing and block-character detection thresholds. Mirrors internal/txt/legacy.go
// (docs/PARITY.md):
//   - DOS_BOX_MIN_RUN: identical-byte run length in 0xB0..0xDF (3 rejects common 2-letter
//     Russian doubles in KOI8-R/CP1251 while matching horizontal borders and block banners).
//   - DOS_BOX_MIN_RUN_BYTES: minimum total bytes in qualifying runs.
//   - DOS_BOX_MIN_RUN_PERCENT: qualifying run bytes as a percentage of all high bytes (>= 0x80).
//   - DOS_CYR_MIN_LETTERS / DOS_CYR_MIN_RUN / DOS_CYR_MIN_DISTINCT / DOS_CYR_MIN_AVG_FREQ:
//     when DOS box-drawing is detected, choose ibm866 over cp437 only when the non-box high
//     bytes form real Russian text (at least one run of >= 3 Cyrillic letters with >= 2 distinct
//     letters, rejecting repeated CP437 symbols such as "»»»", "«««", or "≡≡≡").
const DOS_BOX_MIN_RUN = 3;
const DOS_BOX_MIN_RUN_BYTES = 6;
const DOS_BOX_MIN_RUN_PERCENT = 10;
const DOS_CYR_MIN_LETTERS = 3;
const DOS_CYR_MIN_RUN = 3;
const DOS_CYR_MIN_DISTINCT = 2;
const DOS_CYR_MIN_AVG_FREQ = 1.5;

// CP437 high-byte table (0x80..0xFF). WHATWG Encoding Standard has no ibm437 label, so both
// editions carry the same single-byte mapping (Go uses x/text/encoding/charmap.CodePage437;
// TestParityLegacyTextTables compares every entry).
const CP437_HIGH =
  "\u00c7\u00fc\u00e9\u00e2\u00e4\u00e0\u00e5\u00e7\u00ea\u00eb\u00e8\u00ef\u00ee\u00ec\u00c4\u00c5" +
  "\u00c9\u00e6\u00c6\u00f4\u00f6\u00f2\u00fb\u00f9\u00ff\u00d6\u00dc\u00a2\u00a3\u00a5\u20a7\u0192" +
  "\u00e1\u00ed\u00f3\u00fa\u00f1\u00d1\u00aa\u00ba\u00bf\u2310\u00ac\u00bd\u00bc\u00a1\u00ab\u00bb" +
  "\u2591\u2592\u2593\u2502\u2524\u2561\u2562\u2556\u2555\u2563\u2551\u2557\u255d\u255c\u255b\u2510" +
  "\u2514\u2534\u252c\u251c\u2500\u253c\u255e\u255f\u255a\u2554\u2569\u2566\u2560\u2550\u256c\u2567" +
  "\u2568\u2564\u2565\u2559\u2558\u2552\u2553\u256b\u256a\u2518\u250c\u2588\u2584\u258c\u2590\u2580" +
  "\u03b1\u00df\u0393\u03c0\u03a3\u03c3\u00b5\u03c4\u03a6\u0398\u03a9\u03b4\u221e\u03c6\u03b5\u2229" +
  "\u2261\u00b1\u2265\u2264\u2320\u2321\u00f7\u2248\u00b0\u2219\u00b7\u221a\u207f\u00b2\u25a0\u00a0";

function isDosBoxByte(b) {
  return b >= 0xb0 && b <= 0xdf;
}

function decodeCp437(data) {
  let out = "";
  for (let i = 0; i < data.length; i++) {
    const b = data[i];
    out += b < 0x80 ? String.fromCharCode(b) : CP437_HIGH[b - 0x80];
  }
  return out;
}

// looksDosBoxDrawing reports whether non-UTF-8 bytes carry DOS box-drawing or block-element
// runs (0xB0..0xDF), separating CP437/CP866 art and framed tables from Cyrillic/Western prose.
// Mirrors looksDOSBoxDrawing in internal/txt/legacy.go.
function looksDosBoxDrawing(data) {
  let highBytes = 0;
  let runBytes = 0;
  for (let i = 0; i < data.length; ) {
    const b = data[i];
    if (b < 0x80) { i++; continue; }
    if (!isDosBoxByte(b)) { highBytes++; i++; continue; }
    let j = i + 1;
    while (j < data.length && data[j] === b) j++;
    const runLen = j - i;
    highBytes += runLen;
    if (runLen >= DOS_BOX_MIN_RUN) runBytes += runLen;
    i = j;
  }
  return runBytes >= DOS_BOX_MIN_RUN_BYTES && runBytes * 100 >= highBytes * DOS_BOX_MIN_RUN_PERCENT;
}

// hasCyrillicWordRun reports whether s contains at least one contiguous run of Russian letters
// with length >= DOS_CYR_MIN_RUN and at least DOS_CYR_MIN_DISTINCT distinct lowercase letters.
// Mirrors hasCyrillicWordRun in internal/txt/legacy.go.
function hasCyrillicWordRun(s) {
  let runLen = 0;
  let seen = new Set();
  for (const ch of s) {
    const low = ch.toLowerCase();
    if (RU_LETTER_FREQ[low] !== undefined) {
      runLen++;
      seen.add(low);
      if (runLen >= DOS_CYR_MIN_RUN && seen.size >= DOS_CYR_MIN_DISTINCT) return true;
    } else if (runLen > 0) {
      runLen = 0;
      seen = new Set();
    }
  }
  return false;
}

// detectDosBoxDrawing chooses ibm866 or cp437 for bytes that carry DOS box-drawing runs.
// Mirrors detectDOSBoxDrawing in internal/txt/legacy.go.
function detectDosBoxDrawing(data) {
  if (!looksDosBoxDrawing(data)) return null;
  let nonBoxHighBytes = 0;
  for (let i = 0; i < data.length; i++) {
    const b = data[i];
    if (b >= 0x80 && !isDosBoxByte(b)) nonBoxHighBytes++;
  }
  if (nonBoxHighBytes >= DOS_CYR_MIN_LETTERS) {
    try {
      const decoded = new TextDecoder("ibm866", { fatal: false }).decode(data);
      const { weight, letters } = cyrillicFit(decoded);
      if (
        letters >= DOS_CYR_MIN_LETTERS &&
        letters * 2 >= nonBoxHighBytes &&
        weight >= letters * DOS_CYR_MIN_AVG_FREQ &&
        hasCyrillicWordRun(decoded)
      ) {
        return decoded;
      }
    } catch {
      // Fall through to cp437.
    }
  }
  return decodeCp437(data);
}

// cyrillicFit scores a decoded string: freqWeight (summed expected frequency of its Russian
// letters) picks the encoding - a wrong code page yields as many Cyrillic letters but the
// wrong, rarer ones - and fraction (Russian letters over all characters) is the confidence
// that the text is Russian at all. Mirrors cyrillicFit in legacy.go.
function cyrillicFit(s) {
  let weight = 0;
  let letters = 0;
  for (const ch of s) {
    const f = RU_LETTER_FREQ[ch.toLowerCase()];
    if (f !== undefined) {
      weight += f;
      letters += 1;
    }
  }
  const runes = [...s].length;
  return { weight, letters, fraction: runes > 0 ? letters / runes : 0 };
}

// detectLegacy decodes non-UTF-8, BOM-less bytes as DOS box-drawing (CP866 or CP437) or the
// most Russian-looking candidate code page, committing only when the result is confidently
// Cyrillic; otherwise null, so the caller falls back to the Western code page. Mirrors
// detectLegacy in internal/txt/legacy.go.
function detectLegacy(data) {
  const dos = detectDosBoxDrawing(data);
  if (dos !== null) return dos;
  let best = null;
  for (const label of LEGACY_CANDIDATES) {
    let decoded;
    try {
      decoded = new TextDecoder(label, { fatal: false }).decode(data);
    } catch {
      continue;
    }
    const { weight, fraction } = cyrillicFit(decoded);
    if (best === null || weight > best.weight) best = { weight, fraction, decoded };
  }
  if (best === null || best.fraction < MIN_CYRILLIC_FRACTION) return null;
  return best.decoded;
}

// The Western default code page: the last rung of the ladder. Mirrors westernLabel in legacy.go.
const WESTERN_LABEL = "windows-1252";

// The BOM-less UTF-16 check reads only the head of the file. Mirrors utf16SniffBytes.
const UTF16_SNIFF_BYTES = 4096;

// sniffUtf16 recognizes UTF-16 saved without a byte-order mark by where its NUL bytes sit: the
// high byte of every Latin letter, digit, space and punctuation mark is zero, so NULs pile up
// on one parity (odd offsets for little-endian) and real 8-bit text has none. The dominant
// parity needs at least 2 NULs covering 5% of the code units, the other at most a tenth as
// many. Returns the TextDecoder label, or null. Mirrors sniffUTF16 in internal/txt/decode.go.
export function sniffUtf16(b) {
  const n = Math.min(b.length, UTF16_SNIFF_BYTES) & ~1;
  const units = n / 2;
  if (units < 2) return null;
  let even = 0;
  let odd = 0;
  for (let i = 0; i < n; i += 2) {
    if (b[i] === 0) even++;
    if (b[i + 1] === 0) odd++;
  }
  const dominates = (hi, lo) => hi >= 2 && hi * 20 >= units && lo * 10 <= hi;
  if (dominates(odd, even)) return "utf-16le";
  if (dominates(even, odd)) return "utf-16be";
  return null;
}

// measureUtf8 counts UTF-8 damage with the WHATWG decoder algorithm - the one TextDecoder
// runs - so it agrees with the replacement characters the decode then emits: well-formed
// multi-byte sequences, bytes that become U+FFFD, the number of U+FFFD, and whether the data
// ends inside an otherwise well-formed sequence. Mirrors textutil.MeasureUTF8.
export function measureUtf8(b) {
  let multi = 0;
  let invalidBytes = 0;
  let errors = 0;
  let needed = 0;
  let seen = 0;
  let lower = 0x80;
  let upper = 0xbf;
  const bad = (size) => { errors++; invalidBytes += size; };
  for (let i = 0; i < b.length; ) {
    const c = b[i];
    if (needed === 0) {
      i++;
      if (c < 0x80) continue;
      if (c >= 0xc2 && c <= 0xdf) needed = 1;
      else if (c >= 0xe0 && c <= 0xef) {
        if (c === 0xe0) lower = 0xa0;
        else if (c === 0xed) upper = 0x9f;
        needed = 2;
      } else if (c >= 0xf0 && c <= 0xf4) {
        if (c === 0xf0) lower = 0x90;
        else if (c === 0xf4) upper = 0x8f;
        needed = 3;
      } else bad(1);
      continue;
    }
    if (c < lower || c > upper) {
      bad(seen + 1);
      needed = 0; seen = 0; lower = 0x80; upper = 0xbf;
      continue;
    }
    i++;
    lower = 0x80; upper = 0xbf;
    seen++;
    if (seen === needed) {
      multi++;
      needed = 0; seen = 0;
    }
  }
  const truncatedTail = needed > 0;
  if (truncatedTail) bad(seen + 1);
  return { multi, invalidBytes, errors, truncatedTail };
}

// acceptAsUtf8: bytes that are not strictly valid UTF-8 are still UTF-8 with a little damage
// when they hold at least one valid multi-byte sequence and the invalid bytes are under 1% of
// those sequences, or when the only invalidity is a sequence cut off by the end of the file
// (ticket 10, section 6.1). Mirrors acceptAsUTF8 in internal/txt/decode.go.
export function acceptAsUtf8(b) {
  const d = measureUtf8(b);
  if (d.errors === 0) return true;
  if (d.errors === 1 && d.truncatedTail) return true;
  return d.multi > 0 && d.invalidBytes * 100 < d.multi;
}

// decodeText turns a text file's bytes into a string, honouring the encoding those bytes
// declare. Mirrors internal/txt/extract.go decodeText - keep the two in step (docs/PARITY.md).
//
// The ladder: a BOM is authoritative; then BOM-less UTF-16 by its NUL pattern; then UTF-8,
// tolerating a little damage; then a Cyrillic legacy code page by detection; then
// windows-1252. Damage shows as U+FFFD, never dropped: one bad byte in a Russian UTF-8 book
// used to send the whole file to the legacy detector and turn it into mojibake.
//
// TextDecoder strips a leading BOM on its own (ignoreBOM defaults to false), for utf-8 and
// utf-16 alike, so the BOM branches only choose the decoder. Exported for the unit test.
export function decodeText(data) {
  const b = new Uint8Array(data);
  if (b.length >= 3 && b[0] === 0xef && b[1] === 0xbb && b[2] === 0xbf) return new TextDecoder("utf-8").decode(b);
  if (b.length >= 2) {
    if (b[0] === 0xff && b[1] === 0xfe) return new TextDecoder("utf-16le").decode(b);
    if (b[0] === 0xfe && b[1] === 0xff) return new TextDecoder("utf-16be").decode(b);
  }
  const utf16 = sniffUtf16(b);
  if (utf16) return new TextDecoder(utf16, { ignoreBOM: true }).decode(b);
  // A fatal decode is the fast path for the common, fully valid file.
  try {
    return new TextDecoder("utf-8", { fatal: true }).decode(b);
  } catch {
    // Not strictly valid: measure the damage below.
  }
  if (acceptAsUtf8(b)) return new TextDecoder("utf-8").decode(b);
  return detectLegacy(b) ?? new TextDecoder(WESTERN_LABEL).decode(b);
}

// looksBinary reports whether the leading bytes look like binary data rather than plain text.
// Mirrors internal/txt/sniff.go LooksBinary for unsigned binaries (such as an EXE renamed .txt)
// that detectFormat does not route by magic. BOM and BOM-less UTF-16 stay accepted as text.
export function looksBinary(data) {
  const b = new Uint8Array(data, 0, Math.min(4096, data.byteLength));
  if (b.length >= 3 && b[0] === 0xef && b[1] === 0xbb && b[2] === 0xbf) return "";
  if (b.length >= 2 && ((b[0] === 0xff && b[1] === 0xfe) || (b[0] === 0xfe && b[1] === 0xff))) return "";
  if (b.length >= 4 && b[0] === 0x7f && b[1] === 0x45 && b[2] === 0x4c && b[3] === 0x46) return "an executable";
  if (b.length >= 4 && b[0] === 0x4d && b[1] === 0x5a && b[2] === 0x90 && b[3] === 0x00) return "an executable";
  if (b.length >= 64 && b[0] === 0x4d && b[1] === 0x5a) {
    const off = b[60] | (b[61] << 8) | (b[62] << 16) | (b[63] << 24);
    if (off >= 64 && off + 4 <= b.length &&
        b[off] === 0x50 && b[off + 1] === 0x45 && b[off + 2] === 0 && b[off + 3] === 0) {
      return "an executable";
    }
  }
  if (sniffUtf16(b)) return "";
  if (b.includes(0)) return "binary data";
  return "";
}

// parseText decodes the bytes and returns the render-ready book shape.
export async function parseText(data) {
  const bin = looksBinary(data);
  if (bin) throw new Error(`this file looks like ${bin}, not a text document`);
  return paragraphsToBook(splitParagraphs(decodeText(data)), "txt-sec");
}
