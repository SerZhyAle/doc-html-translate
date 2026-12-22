// ocr-plates.js - the plate half of the OCR overlay: block geometry becomes plate geometry,
// a plate spec becomes a DOM node, and a rendered plate is fitted to its box at runtime.
// Split out of ocr-overlay.js so this half can run where the recognition engine must not:
// the page agent draws plates inside a third-party document, and pulling ocr-overlay.js in
// would carry the Tesseract module into that document with it (see
// DEV/plan/done/2026-09-19_page-ocr-overlay.md, ADR-1). ocr-overlay.js re-exports everything here,
// so the viewer and the single-image page import the same names they always did.
//
// There is exactly one implementation of the plate rules, in this file, for every surface -
// tests/parity_test.go pins the constants and the paper carrier against the desktop app's
// overlay.go (see docs/PARITY.md "OCR").

// Shrinks the plate font below the block's raw line height so the recognized text fits
// inside the block box (the opaque box - sized by min-height - is what covers the source,
// independent of the font). Without it a tall title block wraps to more lines than the
// source and the plate grows past its region, colliding with the next plate. Shared with
// the desktop app's overlay.go fontFitFactor (see docs/PARITY.md). 0.92 keeps plate text close to
// the source size while leaving headroom for longer translations and word-wrap slack.
// OCR-OVERLAY rule 13: policy - keeps plate text near the source size with room for wrap slack
// (OCR-PIPELINE 3.1).
export const FONT_FIT = 0.92;

// Ceiling for the runtime grow branch, as a multiple of the compile-time size. Shared with the
// desktop app's ocrScript (see docs/PARITY.md). A block's box is the union of its lines and so
// includes the leading between them: filling it is not the same as matching the source's type, and
// on a loosely leaded block "fill the box" would print the translation larger than the words it
// covers. 1.15 is a little over 1/FONT_FIT, so a plate may reach the measured ink height of the
// source's own lines and no further.
// OCR-OVERLAY rule 13: policy - a little over 1/FONT_FIT, part of the fit ladder (OCR-PIPELINE
// amendment 1.2 L).
export const FONT_GROW_CAP = 1.15;

// plateSpecs is the one place a recognized block becomes plate geometry. Positions and sizes are
// in percent of the source image so they survive responsive scaling, and the font size is in
// container-width units (cqw) derived from the block's type height (fontBasis), scaled by FONT_FIT.
//
// It returns plain data on purpose: the page-OCR broker hands these across a message boundary to
// an agent running in the reader's document, which has no engine and must not compute plate
// geometry of its own. A second implementation of this arithmetic anywhere is the drift that
// docs/PARITY.md exists to prevent.
// fontBasis is the height a plate's font is sized from: the block's type height - the word-height
// median (OCR-OVERLAY rule 5, OCR-PIPELINE amendment 1.4 B) - when it has one, else its line height.
// Mirrors overlay.go fontBasis (docs/PARITY.md).
export function fontBasis(b) {
  return b.typeHeight > 0 ? b.typeHeight : b.lineHeight;
}

export function plateSpecs({ blocks, width, height }) {
  const specs = [];
  if (!width || !height) return specs;
  for (const b of blocks || []) {
    if (!b || !b.text) continue;
    const { x0, y0, x1, y1 } = b.conceal?.bounds || b.bbox;
    const baseCqw = (fontBasis(b) / width) * 100 * FONT_FIT;
    const staticCqw = fitStaticFontCqw(b.text, x1 - x0, y1 - y0, width, baseCqw);
    specs.push({
      text: b.text,
      left: `${(x0 / width) * 100}%`,
      top: `${(y0 / height) * 100}%`,
      width: `${((x1 - x0) / width) * 100}%`,
      minHeight: `${((y1 - y0) / height) * 100}%`,
      fontSize: `${staticCqw.toFixed(2)}cqw`,
      baseFontCqw: baseCqw > 0 ? baseCqw.toFixed(2) : "",
      ink: b.colors ? b.colors.ink : "",
      bg: b.colors ? b.colors.bg : "",
      // The concealment mode (ocr-conceal.js) and the background it paints, "" for the fill.
      mode: b.conceal ? b.conceal.mode : "",
      modeConf: b.conceal ? b.conceal.conf.toFixed(2) : "",
      background: b.conceal ? b.conceal.background : "",
      leftAligned: leftAligned(b),
    });
  }
  return specs;
}

// fitStaticFontCqw shrinks the written cqw font size when needed so the recognized text fits
// inside its plate box even when page scripts do not run (OCR-INVOCATION 1.3 Part 1 item J.3).
// The original baseCqw travels alongside in data-ocr-cqw so fitPlate still fits and grows from
// the exact same baseline when scripts are enabled. Mirrors overlay.go fitStaticFontCqw.
export function fitStaticFontCqw(text, boxW, boxH, imgW, baseCqw) {
  if (!(boxW > 0 && boxH > 0 && imgW > 0 && baseCqw > 0) || !String(text || "").trim()) {
    return baseCqw;
  }
  const basePx = (baseCqw * imgW) / 100;
  if (staticPlateFits(text, boxW, boxH, basePx)) {
    return baseCqw;
  }
  const floorPx = Math.min(basePx, Math.max(4, basePx * 0.25));
  let lo = floorPx;
  let hi = basePx;
  let best = floorPx;
  for (let i = 0; i < 16; i++) {
    const mid = (lo + hi) / 2;
    if (staticPlateFits(text, boxW, boxH, mid)) {
      best = mid;
      lo = mid;
    } else {
      hi = mid;
    }
  }
  return (best / imgW) * 100;
}

function staticPlateFits(text, boxW, boxH, fs) {
  if (!(fs > 0)) return false;
  const availW = boxW - 0.62 * fs;
  const availH = boxH - 0.2 * fs;
  const lineH = 1.16 * fs;
  if (availW <= 0 || availH < lineH) return false;
  const spaceW = 0.32 * fs;
  let lines = 0;
  for (const para of String(text).split("\n")) {
    const words = para.trim().split(/\s+/).filter(Boolean);
    if (words.length === 0) {
      lines++;
      continue;
    }
    lines++;
    let curW = 0;
    for (const word of words) {
      const ww = estimateWordWidth(word, fs);
      if (ww > availW) return false;
      if (curW === 0) {
        curW = ww;
      } else if (curW + spaceW + ww <= availW) {
        curW += spaceW + ww;
      } else {
        lines++;
        curW = ww;
      }
    }
  }
  return lines * lineH <= availH;
}

function estimateWordWidth(word, fs) {
  let total = 0;
  for (const ch of word) {
    total += estimateCharEm(ch) * fs;
  }
  return total;
}

const NARROW_CHARS = new Set([..."ilI1jtfr.,:;!|'\"()[]"]);
const WIDE_CHARS = new Set([..."WMmw@%&ЖШЩЮФЫжшщюфы"]);

function estimateCharEm(ch) {
  if (ch === " ") return 0.32;
  if (NARROW_CHARS.has(ch)) return 0.4;
  if (WIDE_CHARS.has(ch)) return 0.98;
  const cp = ch.codePointAt(0);
  if (
    (cp >= 0x2e80 && cp <= 0x9fff) ||
    (cp >= 0xac00 && cp <= 0xd7af) ||
    (cp >= 0xf900 && cp <= 0xfaff) ||
    (cp >= 0xff00 && cp <= 0xffef)
  ) {
    return 1.05;
  }
  if ((cp >= 48 && cp <= 57) || ch === "#" || ch === "$" || ch === "?" || (ch !== ch.toLowerCase() && ch === ch.toUpperCase())) {
    return 0.76;
  }
  return 0.62;
}

// renderPlates appends one opaque plate per spec to a container that is already sized to the
// picture and is an inline-size container query root (.ocr-overlay does both). It does not fit
// the text - call scheduleFit once the container is in the document.
export function renderPlates(container, specs) {
  for (const s of specs) {
    const plate = document.createElement("div");
    plate.className = "ocr-plate";
    plate.style.left = s.left;
    plate.style.top = s.top;
    plate.style.width = s.width;
    plate.style.minHeight = s.minHeight;
    plate.style.fontSize = s.fontSize;
    if (s.mode === "mask") plate.style.borderRadius = "0";
    if (s.leftAligned) { plate.style.textAlign = "left"; plate.style.justifyContent = "flex-start"; }
    // Paper and ink both land on the plate box: the box is what covers the source region, so it is
    // what has to be opaque. The paper sat on an inline span hugging the string for one day, which
    // gave it the shape of the rendered words but left a mean 93% of the source lettering showing
    // around short strings against 17% for the box - see ocr-overlay.css and docs/PARITY.md for the
    // measurement, and overlay.go for the desktop mirror.
    if (s.ink || s.bg) { plate.style.color = s.ink; plate.style.background = s.background || s.bg; }
    // data-ocr-mode is what the lab's probe records. Mirrors overlay.go wrapImage.
    if (s.mode) { plate.dataset.ocrMode = s.mode; plate.dataset.ocrModeConf = s.modeConf; }
    if (s.baseFontCqw) plate.dataset.ocrCqw = s.baseFontCqw;
    // Keep plate text inside one inner flow wrapper so inline highlights (<mark> from search
    // or <font> from browser translation) stay in normal inline flow instead of becoming
    // sibling flex items inside the display:flex plate box (mirrors overlay.go wrapImage).
    const textSpan = document.createElement("span");
    textSpan.className = "ocr-text";
    textSpan.textContent = s.text;
    plate.append(textSpan);
    container.append(plate);
  }
  return container;
}

// On blocks of 4+ lines, exclude the first line from the left-edge spread so a paragraph
// indent or clustered byline does not force ragged-right prose to center (OCR-PIPELINE 1.11
// item B, policy). Mirrors overlay.go leftAligned (docs/PARITY.md).
function leftAligned(b) {
  if (!(b.lines?.length >= 2)) return false;
  const leftLines = b.lines.length >= 4 ? b.lines.slice(1) : b.lines;
  const left = leftLines.map((l) => l.x0), right = b.lines.map((l) => l.x1);
  return (Math.max(...left) - Math.min(...left)) * 2 <= fontBasis(b) &&
    (Math.max(...right) - Math.min(...right)) * 2 > fontBasis(b);
}

// A container the size of the image (via aspect-ratio) with the image as a base layer
// and one opaque plate per recognized block, positioned/sized in percent so it survives
// responsive scaling. Plates grow downward (min-height) so longer post-translation text
// wraps instead of clipping.
export function buildOverlay({ imageSrc, imageEl, blocks, width, height }) {
  const container = document.createElement("div");
  container.className = "ocr-overlay";
  if (width && height) {
    container.style.aspectRatio = `${width} / ${height}`;
    container.style.width = `min(100%, ${width}px)`;
  }

  const img = imageEl || document.createElement("img");
  if (!imageEl) img.src = imageSrc;
  img.classList.add("ocr-overlay-img");
  container.append(img);

  renderPlates(container, plateSpecs({ blocks, width, height }));
  liveFits.set(container, scheduleFit(container));
  return container;
}

// Every overlay buildOverlay made and has not released yet, with its fit's stop function. The
// viewer swaps documents inside one long-lived page, so an overlay's window listeners and
// observers outlive its image unless someone stops them; this is that someone.
const liveFits = new Map();

// releaseOverlays stops the fit of every overlay under root (root itself included). The viewer
// calls it before replacing a document. A fit also stops itself once it finds its container
// detached, which covers an overlay dropped any other way.
export function releaseOverlays(root) {
  for (const [container, stop] of liveFits) {
    if (root === container || (root && root.contains && root.contains(container))) {
      liveFits.delete(container);
      try { stop(); } catch { /* ignore */ }
    }
  }
}

// fitPlate fits one plate's text to its box: it shrinks the cqw font down to a floor, and if the
// text still overflows there it lets the box grow so nothing is ever clipped. The source region
// height (the inline min-height) is the target the font is fitted to.
//
// It also grows, because the compile-time size is deliberately conservative - the font is the
// median *ink* height times FONT_FIT, and an ink box is shorter than the type that drew it - so a
// plate whose text is no longer than the source's leaves the string floating in white space, which
// reads as an oversized patch rather than as the original lettering. Growth is capped at
// FONT_GROW_CAP x the base and stops one step before the content overflows, so a plate never prints
// larger than the region it covers. Mirrors the desktop app's ocrScript fit() (see docs/PARITY.md
// and overlay.go).
// OCR-OVERLAY rule 13: policy - the fit ladder - shrink 8%, floor 50%, 40 steps; grow 4%, cap 1.15,
// 20 steps; step minimum 0.3 (OCR-PIPELINE amendment 1.2 L).
export function fitPlate(b) {
  // Every fit starts again from the source position, so a lift is undone when the text shrinks back
  // (OCR-PIPELINE amendment 1.4 A).
  if (b.dataset.ocrTop === undefined) b.dataset.ocrTop = b.style.top || "";
  b.style.top = b.dataset.ocrTop;
  maskBackground(b, 0);
  if (!b.dataset.ocrCqw) {
    const m = /([0-9.]+)cqw/.exec(b.style.fontSize || "");
    b.dataset.ocrCqw = m ? m[1] : "0";
  }
  const base = parseFloat(b.dataset.ocrCqw);
  b.style.height = "";
  // The plate's min-height is a percentage of the figure and Chrome reports it unresolved ("34.29%"),
  // so a bare parseFloat would pin the box to 34.29 px - past the bottom of any figure under 100 px.
  const mh = getComputedStyle(b).minHeight;
  const target = /%$/.test(mh)
    ? (parseFloat(mh) / 100 * b.parentNode.getBoundingClientRect().height || 0)
    : (parseFloat(mh) || 0);
  if (target > 0) b.style.height = target + "px";
  if (base > 0) {
    let s = base; const floor = base * 0.5; let g = 0;
    b.style.fontSize = s + "cqw";
    while (b.scrollHeight > b.clientHeight + 1 && s > floor && g < 40) {
      s -= Math.max(0.3, s * 0.08); g++;
      b.style.fontSize = s + "cqw";
    }
    if (b.scrollHeight <= b.clientHeight + 1) {
      const cap = base * FONT_GROW_CAP;
      let prev = s, n = s, gg = 0;
      while (n < cap && gg < 20) {
        n = Math.min(cap, n + Math.max(0.3, n * 0.04)); gg++;
        b.style.fontSize = n + "cqw";
        if (b.scrollHeight > b.clientHeight + 1) { b.style.fontSize = prev + "cqw"; break; }
        prev = n;
      }
    }
  }
  if (b.scrollHeight > b.clientHeight + 1) {
    b.style.height = "auto";
    liftPlate(b);
  }
}

// liftPlate is the written overflow rule of OCR-OVERLAY rule 9 (OCR-PIPELINE amendment 1.4 A), applied
// to a released plate: while its bottom stays inside the picture it grows down from its source line;
// once it would pass the picture's bottom edge, its bottom is pinned there and it grows upward, so it
// covers the picture and not the page text after it. It never rises above the picture's top - a plate
// taller than the whole picture starts at the top and runs on past the bottom, opaque and unclipped.
// Plates are painted in reading order, so where a lifted plate meets another the later one is on top.
// The container is the plate's parent: the picture's own box. Mirrors the desktop ocrScript lift().
export function liftPlate(b) {
  const box = b.parentNode;
  const h = box ? box.clientHeight : 0;
  if (!(h > 0)) return;
  if (b.offsetTop + b.offsetHeight > h) {
    const old = b.offsetTop, top = Math.max(0, h - b.offsetHeight);
    b.style.top = `${top}px`;
    maskBackground(b, old - top);
  }
}

// Keep mask stripes over their source lines when long text lifts at the bottom edge.
function maskBackground(b, delta) {
  if (b.dataset?.ocrMode !== "mask") return;
  if (b.dataset.ocrBgPosition === undefined) b.dataset.ocrBgPosition = b.style.backgroundPosition || "";
  const source = b.dataset.ocrBgPosition;
  b.style.backgroundPosition = source;
  if (delta && source) b.style.backgroundPosition = source.split(",").map((p) => {
    const a = p.trim().split(/\s+/);
    return a.length === 2 ? `${a[0]} calc(${a[1]} + ${delta}px)` : p;
  }).join(",");
}

// scheduleFit fits every plate in a container once it is laid out in the DOM (the caller appends it
// synchronously, so a setTimeout(0) sees it placed), and re-fits when the page translator swaps a
// plate's text or the container resizes - the compile-time font size is computed from the source
// geometry and cannot know the translated length. Mirrors the desktop app's ocrScript scheduling.
//
// Returns a stop function. The page agent needs it: its layers are removed while the document
// lives on, and observers left running on a detached container are a leak the viewer never had to
// care about because its page went away with the overlay.
export function scheduleFit(container) {
  let placed = false;
  let stopped = false;
  const fitAll = () => {
    if (stopped) return;
    if (!container.isConnected) {
      // Detached after having been placed: nothing will ever need fitting again.
      if (placed) stop();
      return;
    }
    placed = true;
    container.querySelectorAll(".ocr-plate").forEach(fitPlate);
  };
  let t;
  const go = () => { clearTimeout(t); t = setTimeout(fitAll, 0); };
  const stops = [];
  const stop = () => {
    if (stopped) return;
    stopped = true;
    clearTimeout(t);
    for (const s of stops) s();
    liveFits.delete(container);
  };
  go();
  if (typeof window !== "undefined") {
    window.addEventListener("load", go);
    window.addEventListener("resize", go);
    stops.push(() => { window.removeEventListener("load", go); window.removeEventListener("resize", go); });
  }
  if (typeof MutationObserver !== "undefined") {
    const mo = new MutationObserver((muts) => {
      for (const mu of muts) {
        let n = mu.target;
        while (n && n !== container) {
          if (n.classList && n.classList.contains("ocr-plate")) { go(); return; }
          n = n.parentNode;
        }
      }
    });
    mo.observe(container, { childList: true, characterData: true, subtree: true });
    stops.push(() => mo.disconnect());
  }
  if (typeof ResizeObserver !== "undefined") {
    try {
      const ro = new ResizeObserver(go);
      ro.observe(container);
      stops.push(() => ro.disconnect());
    } catch { /* ignore */ }
  }
  return stop;
}

// ---- Placement over a picture the extension does not own --------------------------------------
// The page agent lays one plate layer over each picture of a live page. Plates are positioned in
// percent of the picture's natural size, so the layer has to cover the picture as drawn - not the
// <img> element's border box, which also holds its border, its padding and, under object-fit, the
// letterbox or the part cropped away. OCR-OVERLAY rule 4: a plate stays over its text, and where
// that cannot be held - a rotated, skewed or mirrored picture - the layer is cleared rather than
// drawn in the wrong place.

// transformRotates reports whether a computed `transform` / `rotate` / `scale` triple turns, skews
// or mirrors what it applies to. Translation and a positive scale keep the plates' geometry and
// pass; the individual `scale` property mirrors with a negative factor just as a matrix does.
export function transformRotates(transform, rotate, scale = "none") {
  if (rotate && rotate !== "none" && !/^0(deg|rad|turn|grad)?$/.test(rotate.trim())) return true;
  if (scale && scale !== "none" && scale.trim().split(/\s+/).some((v) => !(parseFloat(v) > 0))) return true;
  if (!transform || transform === "none") return false;
  const m = /^matrix(3d)?\(([^)]*)\)$/.exec(transform.trim());
  if (!m) return true; // a form this reading does not know: not safe to place
  const v = m[2].split(",").map(Number);
  const zero = (x) => Math.abs(x) < 1e-6;
  if (!m[1]) {
    if (v.length !== 6 || v.some(Number.isNaN)) return true;
    return !zero(v[1]) || !zero(v[2]) || v[0] <= 0 || v[3] <= 0;
  }
  if (v.length !== 16 || v.some(Number.isNaN)) return true;
  // Only a 2D scale and translation survive: any rotation about any axis, skew or perspective
  // moves the picture's pixels somewhere a rectangle cannot follow.
  return !zero(v[1]) || !zero(v[2]) || !zero(v[3]) || !zero(v[4]) || !zero(v[6]) || !zero(v[7])
    || !zero(v[8]) || !zero(v[9]) || !zero(v[11]) || v[0] <= 0 || v[5] <= 0;
}

const px = (v) => parseFloat(v) || 0;

// positionOffset resolves one object-position component against the free space along its axis.
// Computed values are a length or a percentage; anything else (a calc, an edge offset) returns
// NaN, and the caller then refuses to place rather than guess.
function positionOffset(token, free) {
  if (/^-?[\d.]+%$/.test(token)) return (parseFloat(token) / 100) * free;
  if (/^-?[\d.]+px$/.test(token)) return parseFloat(token);
  return NaN;
}

// pictureBox returns where the picture itself is drawn, in the coordinates of `rect` (the
// element's getBoundingClientRect), plus the part of that box the element actually shows, or null
// when the picture cannot be placed truthfully.
//
// `style` carries the element's computed border and padding widths, objectFit and objectPosition;
// offsetWidth/offsetHeight are its untransformed border-box size, which turns a scaled ancestor or
// element into a factor rather than an error. The object-fit arithmetic is the CSS one: fill
// stretches the picture to the content box, contain and scale-down fit it inside, cover fills and
// crops, none keeps the natural size, and object-position places what does not fill.
export function pictureBox({ rect, style, naturalWidth, naturalHeight, offsetWidth, offsetHeight, rotated }) {
  if (rotated || !rect || rect.width < 1 || rect.height < 1) return null;
  const sx = offsetWidth > 0 ? rect.width / offsetWidth : 1;
  const sy = offsetHeight > 0 ? rect.height / offsetHeight : 1;
  const l = px(style.borderLeftWidth) + px(style.paddingLeft);
  const r = px(style.borderRightWidth) + px(style.paddingRight);
  const t = px(style.borderTopWidth) + px(style.paddingTop);
  const b = px(style.borderBottomWidth) + px(style.paddingBottom);
  const cw = (rect.width / sx) - l - r;
  const ch = (rect.height / sy) - t - b;
  if (cw < 1 || ch < 1) return null;
  const content = { left: rect.left + l * sx, top: rect.top + t * sy, width: cw * sx, height: ch * sy };

  const fit = (style.objectFit || "fill").trim();
  if (fit === "fill" || !(naturalWidth > 0 && naturalHeight > 0)) return { box: content, clip: content };
  let k;
  const containK = Math.min(cw / naturalWidth, ch / naturalHeight);
  if (fit === "contain") k = containK;
  else if (fit === "cover") k = Math.max(cw / naturalWidth, ch / naturalHeight);
  else if (fit === "none") k = 1;
  else if (fit === "scale-down") k = Math.min(1, containK);
  else return null;
  const iw = naturalWidth * k, ih = naturalHeight * k;
  const pos = (style.objectPosition || "50% 50%").trim().split(/\s+/);
  if (pos.length !== 2) return null;
  const ox = positionOffset(pos[0], cw - iw);
  const oy = positionOffset(pos[1], ch - ih);
  if (Number.isNaN(ox) || Number.isNaN(oy)) return null;
  const box = { left: content.left + ox * sx, top: content.top + oy * sy, width: iw * sx, height: ih * sy };
  // What the element shows of the picture: the picture's box cut to the content box. A letterbox
  // leaves it the picture; a crop leaves the content box.
  const x0 = Math.max(box.left, content.left), y0 = Math.max(box.top, content.top);
  const x1 = Math.min(box.left + box.width, content.left + content.width);
  const y1 = Math.min(box.top + box.height, content.top + content.height);
  if (x1 - x0 < 1 || y1 - y0 < 1) return null;
  return { box, clip: { left: x0, top: y0, width: x1 - x0, height: y1 - y0 } };
}

// A progress badge (styled by .ocr-badge) callers overlay on a pending image.
export function makeBadge(text) {
  const badge = document.createElement("div");
  badge.className = "ocr-badge";
  badge.textContent = text;
  return badge;
}
