// Behaviour tests for viewer.js - the reflow viewer page. The module has no exports: on import it
// reads `?file=` from its own URL, decides whether it may load it, fetches it and renders it into
// viewer.html. So each case builds a fresh viewer.html document, sets the page URL and the network,
// imports a fresh copy of the module and reads what the reader would see.
//
// viewer.js statically imports the vendored libraries (pdf.js, foliate, marked, tesseract), which
// `npm run vendor` fetches and which may be absent. None of them is on the paths tested here, so a
// module hook swaps every ../vendor/ import for an inert stub instead of depending on them.

import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { register } from "node:module";
import { parseHTML, DOMParser } from "linkedom";
import { readerKey } from "../src/reading-position.js";

const VENDOR_STUB = `
export const GlobalWorkerOptions = {};
export const PasswordResponses = {};
export const OPS = { save: 10, restore: 11, transform: 12, paintImageXObject: 85, paintInlineImageXObject: 86 };
export function getDocument(src) {
  if (globalThis.__getDocument) return globalThis.__getDocument(src);
  throw new Error("pdf.js is stubbed in this test");
}
export class MOBI {}
export function unzlibSync() { throw new Error("fflate is stubbed in this test"); }
export function strToU8() { throw new Error("fflate is stubbed in this test"); }
export function zipSync() { throw new Error("fflate is stubbed in this test"); }
export const marked = { parse: () => "", use: () => {} };
export default {
  createWorker: async (...args) => {
    if (globalThis.__createWorker) return globalThis.__createWorker(...args);
    throw new Error("tesseract is stubbed in this test");
  },
};
`;
const HOOKS = `
export async function resolve(specifier, context, next) {
  if (/(^|\\/)vendor\\//.test(specifier)) {
    return { url: "data:text/javascript," + encodeURIComponent(${JSON.stringify(VENDOR_STUB)}), shortCircuit: true };
  }
  return next(specifier, context);
}
`;
register(`data:text/javascript,${encodeURIComponent(HOOKS)}`, import.meta.url);

const root = path.join(import.meta.dirname, "..");
// The page's own markup, minus its module script: the test imports the module itself.
const VIEWER_HTML = fs.readFileSync(path.join(root, "src", "viewer.html"), "utf8")
  .replace(/<script[^>]*src="viewer\.js"[^>]*><\/script>/, "");

const recorded = [];
// storedData stands in for chrome.storage.local: a test can seed it (a saved reading
// position, ticket 53) before the viewer runs, and everything the viewer writes lands in
// it, so a later module instance reads back what an earlier one saved - one shared
// profile store, which is exactly the scope the resume feature lives in.
const storedData = {};
globalThis.chrome = {
  runtime: {
    getURL: (p) => `chrome-extension://test/${p}`,
    sendMessage: async () => {},
  },
  storage: {
    local: {
      get: async (keys) => {
        const out = {};
        for (const k of (Array.isArray(keys) ? keys : [keys])) {
          if (k in storedData) out[k] = storedData[k];
        }
        return out;
      },
      set: async (obj) => { Object.assign(storedData, obj); recorded.push(obj); },
    },
  },
  tabs: { getCurrent: async () => ({ id: 1 }) },
  i18n: { getMessage: () => "", getUILanguage: () => "en" },
};
globalThis.requestAnimationFrame = (fn) => setTimeout(fn, 0);

// Two linkedom gaps the page setup runs into, filled with the browser's behaviour: a <select>'s
// `value` has no setter (applyPrefs assigns it), and a DocumentFragment's textContent is null
// (renderBook counts a section's characters from it, and would otherwise report every book as
// having no text).
{
  const { document } = parseHTML("<!doctype html><html><body><select></select></body></html>");
  const selectProto = Object.getPrototypeOf(document.querySelector("select"));
  const get = Object.getOwnPropertyDescriptor(selectProto, "value").get;
  Object.defineProperty(selectProto, "value", {
    configurable: true,
    get() {
      // linkedom's own getter cannot read a selected option, so the setter records the
      // assigned value and this getter returns it.
      if (this.__value !== undefined) return this.__value;
      return get.call(this);
    },
    set(v) {
      this.__value = String(v);
      for (const o of this.querySelectorAll("option")) o.selected = o.getAttribute("value") === String(v);
    },
  });
  const fragProto = Object.getPrototypeOf(document.createDocumentFragment());
  Object.defineProperty(fragProto, "textContent", {
    configurable: true,
    get() { return [...this.childNodes].map((n) => n.textContent || "").join(""); },
  });
}

let caseSeq = 0;

// openViewer loads a fresh viewer for `search` with `network` standing in for fetch(), and resolves
// once the page has settled on a notice or on rendered sections. `framed` puts the page inside
// another window, as an embedding site would.
async function openViewer(search, network, { framed = false } = {}) {
  const { document, window } = parseHTML(VIEWER_HTML);
  window.top = framed ? {} : window;
  window.self = window;
  window.matchMedia = window.matchMedia || (() => ({ matches: false }));
  globalThis.document = document;
  globalThis.window = window;
  globalThis.location = { search, href: `chrome-extension://test/src/viewer.html${search}` };
  const fetched = [];
  globalThis.fetch = async (url) => {
    fetched.push(String(url));
    // The interface-language table is optional; a miss leaves the English fallbacks in place.
    if (String(url).startsWith("chrome-extension://")) return new Response("", { status: 404 });
    return network(String(url));
  };
  // A query string makes a new module instance, so every case runs main() against its own page.
  await import(`../src/viewer.js?case=${++caseSeq}`);
  const content = document.getElementById("content");
  for (let i = 0; i < 200 && !content.querySelector(".notice, section"); i++) {
    await new Promise((r) => setTimeout(r, 5));
  }
  const pageFetches = fetched.filter((u) => !u.startsWith("chrome-extension://"));
  return { document, content, pageFetches };
}

test("a text document from a URL is fetched and rendered as translatable sections", async () => {
  const body = "Chapter One\n\nIt was a bright cold day in April.\n\nThe clocks were striking thirteen.\n";
  const { document, content, pageFetches } = await openViewer(
    "?file=https%3A%2F%2Fbooks.test%2Flib%2F1984.txt",
    async () => new Response(body, { status: 200 }),
  );

  // The manual entry point percent-encodes the URL; the viewer has to decode it before fetching.
  assert.deepEqual(pageFetches, ["https://books.test/lib/1984.txt"]);
  // Asserted as booleans: a failing deepEqual on a linkedom node tries to print the whole tree.
  assert.ok(!content.querySelector(".notice"), content.innerHTML);
  const text = content.textContent;
  assert.match(text, /bright cold day in April/);
  assert.match(text, /striking thirteen/);
  // The title comes from the file name, without its extension.
  assert.equal(document.getElementById("doc-title").textContent, "1984");
  assert.equal(document.title, "1984");
  // Detected language on <html> is what makes the browser offer to translate the page.
  assert.equal(document.documentElement.lang, "en");
  // A non-PDF has no "original PDF" to fall back to, and a rendered book can be saved as HTML.
  assert.ok(document.getElementById("btn-original").classList.contains("hidden"));
  assert.ok(!document.getElementById("btn-save-html").classList.contains("hidden"));
  assert.match(document.getElementById("page-total").textContent, /^\/ \d+$/);
});

test("viewer controls and notices use the interface language while book text keeps its language", async () => {
  const previous = storedData.uiLang;
  storedData.uiLang = "ru";
  try {
    const { document, content } = await openViewer(
      "?file=https://books.test/english.txt",
      async () => new Response("The morning was bright and the streets were quiet.\n\nThe book begins here."),
    );
    assert.equal(document.documentElement.lang, "en");
    for (const id of ["toolbar", "status", "toc", "search-panel", "bookmarks-panel"]) {
      assert.equal(document.getElementById(id).lang, "ru", `${id} language`);
    }
    assert.equal(content.getAttribute("lang"), null, "the book inherits the document language");
    assert.equal(content.querySelector("section").closest("[lang]"), document.documentElement);

    const failure = await openViewer(
      "?file=https://books.test/missing.pdf",
      async () => new Response("missing", { status: 404 }),
    );
    assert.equal(failure.content.querySelector(".notice").lang, "ru");
  } finally {
    if (previous === undefined) delete storedData.uiLang;
    else storedData.uiLang = previous;
  }
});

test("a download that fails shows the reason and offers the file picker", async () => {
  const { content } = await openViewer(
    "?file=https://books.test/missing.pdf",
    async () => new Response("gone", { status: 404 }),
  );

  const notice = content.querySelector(".notice");
  assert.ok(notice, "a failed download must end on a notice, not a blank page");
  assert.equal(notice.querySelector("h1").textContent, "Couldn't load this document");
  assert.match(notice.textContent, /Reason: HTTP 404/);
  assert.ok([...notice.querySelectorAll("button")].some((b) => b.textContent === "Open a document"));
  assert.ok(!content.querySelector("section"));
  // The failure is what a diagnostics report has to carry.
  assert.ok(recorded.some((r) => r.lastRun && r.lastRun.error === "Couldn't load this document"),
    JSON.stringify(recorded));
});

test("a non-document URL is refused before anything is fetched", async () => {
  let fetchedDoc = false;
  const { content, pageFetches } = await openViewer(
    "?file=javascript%3Aalert(1)",
    async () => { fetchedDoc = true; return new Response(""); },
  );

  assert.equal(fetchedDoc, false);
  assert.deepEqual(pageFetches, []);
  assert.equal(content.querySelector(".notice h1").textContent, "Unsupported URL");
});

test("a viewer loaded inside a frame refuses to run", async () => {
  let fetchedDoc = false;
  const { content, pageFetches } = await openViewer(
    "?file=https://books.test/a.txt",
    async () => { fetchedDoc = true; return new Response("text"); },
    { framed: true },
  );

  // A page that frames the viewer must not get it to fetch a URL with the extension's host access.
  assert.equal(content.querySelector(".notice h1").textContent, "Cannot run in a frame");
  assert.equal(fetchedDoc, false);
  assert.deepEqual(pageFetches, []);
});

test("a local file picked during a slow URL load is the document that stays shown", async () => {
  let release;
  const slow = new Promise((r) => { release = r; });
  const { document, window } = parseHTML(VIEWER_HTML);
  window.top = window;
  window.self = window;
  globalThis.document = document;
  globalThis.window = window;
  globalThis.location = { search: "?file=https://books.test/slow.txt", href: "chrome-extension://test/src/viewer.html" };
  globalThis.fetch = async (url) => {
    if (String(url).startsWith("chrome-extension://")) return new Response("", { status: 404 });
    await slow;
    return new Response("The remote book that arrived too late.\n", { status: 200 });
  };
  await import(`../src/viewer.js?case=${++caseSeq}`);
  const content = document.getElementById("content");
  // Let main() reach the pending download.
  for (let i = 0; i < 20; i++) await new Promise((r) => setTimeout(r, 5));

  // The reader picks a local file through the toolbar while the download is still pending.
  const input = document.getElementById("file-input");
  input.click = () => {};
  document.getElementById("btn-open").dispatchEvent(new window.Event("click"));
  const bytes = new TextEncoder().encode("The local book the reader chose.\n");
  Object.defineProperty(input, "files", { configurable: true, value: [{ name: "local.txt", arrayBuffer: async () => bytes.buffer }] });
  await input.onchange();
  assert.match(content.textContent, /local book the reader chose/);

  // The stale download finishes afterwards; it must neither replace nor join the local document.
  release();
  for (let i = 0; i < 20; i++) await new Promise((r) => setTimeout(r, 5));
  assert.match(content.textContent, /local book the reader chose/);
  assert.doesNotMatch(content.textContent, /arrived too late/);
  assert.equal(document.getElementById("doc-title").textContent, "local");
});

// bootViewer loads a fresh viewer for `search` without waiting for it to settle, for the cases
// that interleave a second document with a first one still loading. `hash` puts a fragment on
// the viewer URL - an explicit destination (ticket 53's direct-link exception).
async function bootViewer(search, fetchDoc, { hash = "", fetchExt = null } = {}) {
  const { document, window } = parseHTML(VIEWER_HTML);
  window.top = window;
  window.self = window;
  window.matchMedia = window.matchMedia || (() => ({ matches: false }));
  globalThis.document = document;
  globalThis.window = window;
  globalThis.DOMParser = DOMParser;
  globalThis.location = { search, href: `chrome-extension://test/src/viewer.html${search}`, hash };
  globalThis.fetch = async (url) => {
    const s = String(url);
    if (s.startsWith("chrome-extension://")) {
      if (fetchExt) {
        const res = await fetchExt(s);
        if (res) return res;
      }
      return new Response("", { status: 404 });
    }
    return fetchDoc(s);
  };
  await import(`../src/viewer.js?case=${++caseSeq}`);
  for (let i = 0; i < 20; i++) await new Promise((r) => setTimeout(r, 5));
  return { document, window, content: document.getElementById("content") };
}

// pickLocalFile opens `text` as a local file named `name` through the toolbar's file picker.
async function pickLocalFile(document, window, name, text) {
  const input = document.getElementById("file-input");
  input.click = () => {};
  document.getElementById("btn-open").dispatchEvent(new window.Event("click"));
  const bytes = new TextEncoder().encode(text);
  Object.defineProperty(input, "files", { configurable: true, value: [{ name, arrayBuffer: async () => bytes.buffer }] });
  await input.onchange();
}

// dragFile dispatches a drag event carrying `file` the way the browser does for a file from the OS.
function dragFile(document, window, type, file, types = ["Files"]) {
  const e = new window.Event(type, { bubbles: true, cancelable: true });
  Object.defineProperty(e, "dataTransfer", { value: { types, files: file ? [file] : [] } });
  document.getElementById("content").dispatchEvent(e);
  return e;
}

// D2HTML-0416: the viewer had no drop handler, so the browser took a dropped file itself.
test("a file dropped on the viewer opens like a picked one", async () => {
  const { document, window, content } = await bootViewer("", async () => new Response("", { status: 404 }));
  const bytes = new TextEncoder().encode("The book that was dropped.\n");
  const file = { name: "dropped.txt", arrayBuffer: async () => bytes.buffer };

  assert.equal(dragFile(document, window, "dragover", file).defaultPrevented, true);
  assert.equal(dragFile(document, window, "drop", file).defaultPrevented, true);
  for (let i = 0; i < 20; i++) await new Promise((r) => setTimeout(r, 5));
  assert.match(content.textContent, /book that was dropped/);
  assert.equal(document.getElementById("doc-title").textContent, "dropped");

  // Dragged text, and a picture dragged within the page, stay the browser's business.
  assert.equal(dragFile(document, window, "drop", null, ["text/plain"]).defaultPrevented, false);
  content.dispatchEvent(new window.Event("dragstart", { bubbles: true }));
  assert.equal(dragFile(document, window, "drop", file).defaultPrevented, false);
});

// B39: renderDocument checked the load token once, after the TOC; a PDF superseded while its
// metadata was still being read went on to set its own language on the newer document.
test("a PDF superseded while its language is being read leaves the newer document's language alone", async () => {
  let releaseMeta;
  const meta = new Promise((r) => { releaseMeta = r; });
  let destroyed = false;
  const page = {
    getTextContent: async () => ({ items: [{ str: "Ein Satz auf Deutsch" }] }),
    getViewport: () => ({ width: 600, height: 800 }),
    cleanup() {},
  };
  const pdf = {
    numPages: 1,
    getPage: async () => page,
    getMetadata: () => meta,
    getOutline: async () => [],
    destroy() { destroyed = true; },
  };
  globalThis.__getDocument = () => ({ promise: Promise.resolve(pdf), destroy() {} });
  try {
    const pdfBytes = new TextEncoder().encode("%PDF-1.7\n");
    const { document, window, content } = await bootViewer(
      "?file=https://books.test/slow.pdf",
      async () => new Response(pdfBytes, { status: 200 }),
    );
    // The PDF load now waits on its metadata; the reader opens an English text meanwhile.
    await pickLocalFile(document, window, "local.txt", "It was a bright cold day in April, and the clocks were striking thirteen.\n");
    assert.equal(document.documentElement.lang, "en");

    releaseMeta({ info: { Language: "de" } });
    for (let i = 0; i < 20; i++) await new Promise((r) => setTimeout(r, 5));
    assert.equal(document.documentElement.lang, "en", "the stale PDF must not relabel the text's language");
    assert.equal(document.querySelector('meta[http-equiv="content-language"]').content, "en");
    assert.ok(destroyed, "the superseded PDF is released");
    assert.match(content.textContent, /bright cold day/);
  } finally {
    delete globalThis.__getDocument;
  }
});

// B41: the TOC button was hidden for a document without a TOC and never shown again, and the
// OCR layer control, once revealed, stayed on screen for every later document.
test("toolbar state is reset for each document", async () => {
  const fb2 = `<?xml version="1.0" encoding="UTF-8"?>
<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0"><body>
<section><title><p>Chapter One</p></title><p>It was a bright cold day in April.</p></section>
<section><title><p>Chapter Two</p></title><p>The clocks were striking thirteen.</p></section>
</body></FictionBook>`;
  const { document, window } = await bootViewer("", async () => new Response("", { status: 404 }));
  const tocBtn = document.getElementById("btn-toc");
  const ocrGroup = document.getElementById("grp-ocr");

  await pickLocalFile(document, window, "plain.txt", "Just a line of prose without chapters.\n");
  assert.ok(tocBtn.classList.contains("hidden"), "a document without a TOC hides the button");
  // The previous document's plates revealed the OCR layer control.
  ocrGroup.hidden = false;

  await pickLocalFile(document, window, "book.fb2", fb2);
  assert.match(document.getElementById("content").textContent, /Chapter Two/);
  assert.ok(!tocBtn.classList.contains("hidden"), "a document with a TOC shows the button again");
  assert.ok(document.querySelectorAll("#toc-tree a").length >= 2, "and its entries");
  assert.equal(ocrGroup.hidden, true, "no plates in this document, so no OCR layer control");

  await pickLocalFile(document, window, "plain.txt", "Another line of prose.\n");
  assert.ok(tocBtn.classList.contains("hidden"));
  assert.equal(document.querySelectorAll("#toc-tree a").length, 0, "no stale entries from the last book");
});

// ---- Ticket 55: the export states what it holds ------------------------------
// Every lazy surface the export touches - comic page inflation, page-image OCR, the PDF
// chunk sentinel - rides IntersectionObservers that a real reading scroll would fire.
// linkedom has none, so this stub stands in; whether it fires on observe() is decided by
// ioAutoFire, because the comic tests want "the reader is looking at everything" while the
// PDF test wants chunk two to wait for its preparation.
class StubIO {
  constructor(cb) { this.cb = cb; }
  observe(target) { if (ioAutoFire) this.cb([{ isIntersecting: true, target }], this); }
  unobserve() {}
  disconnect() {}
}
let ioAutoFire = true;
globalThis.IntersectionObserver = globalThis.IntersectionObserver || StubIO;

// The saved file leaves through an object URL; node's own createObjectURL is replaced so
// the tests can see every download (comic page images included - they go through it too).
const savedExports = [];
URL.createObjectURL = (blob) => { savedExports.push(blob); return `blob:export-${savedExports.length}`; };
URL.revokeObjectURL = () => {};

// letOcrSettle waits out the forced comic-page recognition attempts (they fail fast under
// the vendored stub, but land as status ticks a moment after their image is restored), so a
// test's own status assertion is not overwritten mid-flight.
async function letOcrSettle(content) {
  await waitFor(() => !content.querySelector(".ocr-pending"));
  await new Promise((r) => setTimeout(r, 300));
}

// cbzBytes builds a minimal stored CBZ. comic.js's reader only walks the central directory,
// so a blank checksum is fine; a page with broken: true carries a compression method the
// reader refuses, which is how a page fails to inflate in the wild.
const VALID_JPEG = Buffer.from([0xff, 0xd8, 0x4f, 0x4b, 0xff, 0xd9]);

function makeTestPng(idatLen = 40) {
  const sig = Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]);
  const chunk = (type, data) => {
    const buf = Buffer.alloc(12 + data.length);
    buf.writeUInt32BE(data.length, 0);
    buf.write(type, 4, "ascii");
    data.copy(buf, 8);
    return buf;
  };
  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(1, 0);
  ihdr.writeUInt32BE(1, 4);
  ihdr[8] = 8;
  ihdr[9] = 2;
  return Buffer.concat([sig, chunk("IHDR", ihdr), chunk("IDAT", Buffer.alloc(idatLen, 0xab)), chunk("IEND", Buffer.alloc(0))]);
}

function cbzBytes(pages) {
  const locals = [];
  const central = [];
  let offset = 0;
  for (const p of pages) {
    const data = Buffer.isBuffer(p.data) ? p.data : p.data instanceof Uint8Array ? Buffer.from(p.data) : Buffer.from(p.data || "PG", "utf8");
    const method = p.broken ? 5 : 0;
    const lh = Buffer.alloc(30);
    lh.writeUInt32LE(0x04034b50, 0);
    lh.writeUInt16LE(20, 4);
    lh.writeUInt16LE(method, 8);
    lh.writeUInt32LE(data.length, 18);
    lh.writeUInt32LE(data.length, 22);
    lh.writeUInt16LE(p.name.length, 26);
    locals.push(lh, Buffer.from(p.name, "utf8"), data);
    const ch = Buffer.alloc(46);
    ch.writeUInt32LE(0x02014b50, 0);
    ch.writeUInt16LE(20, 4);
    ch.writeUInt16LE(20, 6);
    ch.writeUInt16LE(method, 10);
    ch.writeUInt32LE(data.length, 20);
    ch.writeUInt32LE(data.length, 24);
    ch.writeUInt16LE(p.name.length, 28);
    ch.writeUInt32LE(offset, 42);
    central.push(ch, Buffer.from(p.name, "utf8"));
    offset += 30 + p.name.length + data.length;
  }
  const cd = Buffer.concat(central);
  const eocd = Buffer.alloc(22);
  eocd.writeUInt32LE(0x06054b50, 0);
  eocd.writeUInt16LE(pages.length, 8);
  eocd.writeUInt16LE(pages.length, 10);
  eocd.writeUInt32LE(cd.length, 12);
  eocd.writeUInt32LE(offset, 16);
  return Buffer.concat([...locals, cd, eocd]);
}

// pickComic hands the archive to the toolbar's file picker the way a reader would.
async function pickComic(document, window, name, buf) {
  const input = document.getElementById("file-input");
  input.click = () => {};
  document.getElementById("btn-open").dispatchEvent(new window.Event("click"));
  const ab = buf.buffer.slice(buf.byteOffset, buf.byteOffset + buf.byteLength);
  Object.defineProperty(input, "files", { configurable: true, value: [{ name, arrayBuffer: async () => ab }] });
  await input.onchange();
}

async function waitFor(fn, ms = 5000) {
  for (let i = 0; i < Math.ceil(ms / 5); i++) {
    const v = fn();
    if (v) return v;
    await new Promise((r) => setTimeout(r, 5));
  }
  return null;
}

const comicImages = (content) => content.querySelectorAll('section[id^="comic-page-"] img').length;

test("a fully inflated comic exports at once through the short direct path", async () => {
  const { document, window, content } = await bootViewer("", async () => new Response("", { status: 404 }));
  await pickComic(document, window, "book.cbz", cbzBytes([
    { name: "page1.jpg", data: VALID_JPEG },
    { name: "page2.jpg", data: VALID_JPEG },
  ]));
  assert.ok(await waitFor(() => comicImages(content) === 2), "both pages inflate");
  await letOcrSettle(content);

  const before = savedExports.length;
  document.getElementById("btn-save-html").dispatchEvent(new window.Event("click"));
  // No dialog: every page is on screen, so the export goes straight to the file.
  assert.equal(document.querySelector(".export-dialog"), null);
  const blob = await waitFor(() => savedExports.length > before && savedExports[savedExports.length - 1]);
  assert.ok(blob, "the export downloaded");
  assert.match(document.getElementById("status-text").textContent, /Saved - complete, all 2 pages/);
});

test("a comic with a page that will not inflate is labeled partial before and after the export", async () => {
  const { document, window, content } = await bootViewer("", async () => new Response("", { status: 404 }));
  await pickComic(document, window, "book.cbz", cbzBytes([
    { name: "page1.jpg", data: VALID_JPEG },
    { name: "page2.jpg", data: VALID_JPEG, broken: true },
    { name: "page3.jpg", data: VALID_JPEG },
  ]));
  assert.ok(await waitFor(() => comicImages(content) === 2), "the sound pages inflate, the broken one leaves its box");
  await letOcrSettle(content);

  document.getElementById("btn-save-html").dispatchEvent(new window.Event("click"));
  const dialog = await waitFor(() => document.querySelector(".export-dialog"));
  assert.ok(dialog, "a partial view asks before writing anything");
  assert.match(dialog.textContent, /Partial export: the file would hold 2 of 3 pages/);
  const buttons = [...dialog.querySelectorAll("button")].map((b) => b.textContent);
  assert.ok(buttons.some((t) => t === "Prepare all 3 pages"), "preparation is offered within the budget");
  assert.ok(buttons.some((t) => t === "Export partial (2 pages)"), "the partial export keeps its explicit name");
  assert.ok(buttons.includes("Cancel"));

  // Cancel decides nothing: the dialog goes, no file is written.
  const before = savedExports.length;
  [...dialog.querySelectorAll("button")].find((b) => b.textContent === "Cancel").dispatchEvent(new window.Event("click"));
  assert.equal(document.querySelector(".export-dialog"), null);
  assert.equal(savedExports.length, before);

  // The named partial export writes exactly what is on screen and says so.
  document.getElementById("btn-save-html").dispatchEvent(new window.Event("click"));
  const again = await waitFor(() => document.querySelector(".export-dialog"));
  [...again.querySelectorAll("button")].find((b) => b.textContent === "Export partial (2 pages)").dispatchEvent(new window.Event("click"));
  await waitFor(() => savedExports.length > before);
  assert.match(document.getElementById("status-text").textContent,
    /Partial export: 2 of 3 pages - prepare the remaining pages to add them/);
});

// INPUT-PARITY `cancel`: Esc on the card is its Cancel - nothing is decided - and focus goes back
// to Export rather than to <body>. The card carries the interface language and direction.
test("Esc on the partial-export card cancels it and hands focus back to Export", async () => {
  const previous = storedData.uiLang;
  storedData.uiLang = "ar";
  try {
    const { document, window, content } = await bootViewer("", async () => new Response("", { status: 404 }));
    await pickComic(document, window, "book.cbz", cbzBytes([
      { name: "page1.jpg", data: VALID_JPEG },
      { name: "page2.jpg", data: VALID_JPEG, broken: true },
    ]));
    assert.ok(await waitFor(() => comicImages(content) === 1));
    await letOcrSettle(content);

    const exportBtn = document.getElementById("btn-save-html");
    let refocused = 0;
    exportBtn.focus = () => { refocused++; };
    exportBtn.dispatchEvent(new window.Event("click"));
    const dialog = await waitFor(() => document.querySelector(".export-dialog"));
    assert.ok(dialog, "a partial view asks first");
    assert.equal(dialog.getAttribute("lang"), "ar");
    assert.equal(dialog.getAttribute("dir"), "rtl", "an Arabic interface lays the card out right to left");

    const before = savedExports.length;
    const esc = new window.Event("keydown", { bubbles: true, cancelable: true });
    esc.key = "Escape";
    dialog.querySelector("button").dispatchEvent(esc);
    assert.equal(document.querySelector(".export-dialog"), null, "Esc closes the card");
    assert.equal(esc.defaultPrevented, true);
    assert.equal(savedExports.length, before, "and writes nothing");
    assert.equal(refocused, 1, "focus returns to Export");
  } finally {
    if (previous === undefined) delete storedData.uiLang;
    else storedData.uiLang = previous;
  }
});

// makePdfStub answers a PDF of `total` text pages; page `stallAt` blocks on `gate` so a
// test can hold a preparation mid-chunk and stop it there. `language` puts a /Lang value
// in the metadata and `text` replaces the page's text layer, so a test can stage the
// declaration-vs-text conflicts of ticket 76.
function makePdfStub(total, { stallAt = 0, gate, language = "", text = "Ordinary prose on a text page, plenty of it." } = {}) {
  const page = {
    getTextContent: async () => ({ items: [{ str: text }] }),
    getViewport: () => ({ width: 600, height: 800 }),
    cleanup() {},
  };
  return {
    numPages: total,
    getPage: async (n) => {
      if (stallAt && n >= stallAt) await gate;
      return page;
    },
    getMetadata: async () => ({ info: language ? { Language: language } : {} }),
    getOutline: async () => [],
    destroy() {},
  };
}

// Ticket 76: a PDF whose /Lang is its authoring template's "en-GB" over Simplified Chinese
// text must not label the page English - the contradicted declaration is dropped and the
// script heuristic decides.
test("a PDF whose /Lang contradicts its text is labelled by the text", async () => {
  globalThis.__getDocument = () => ({
    promise: Promise.resolve(makePdfStub(1, { language: "en-GB", text: "消除贫穷和饥饿，确保所有人享有尊严。大会通过了一项方案，并呼吁各国政府采取具体措施。" })),
    destroy() {},
  });
  try {
    const { document } = await bootViewer(
      "?file=https://books.test/zh-un.pdf",
      async () => new Response(new TextEncoder().encode("%PDF-1.7\n").buffer, { status: 200 }),
    );
    assert.ok(await waitFor(() => document.documentElement.lang === "zh"), "the Han text decides the language");
    assert.equal(document.querySelector('meta[http-equiv="content-language"]').content, "zh");
  } finally {
    delete globalThis.__getDocument;
  }
});

// Ticket 76: an image-only scan has no text layer and no /Lang, so the page must state no
// language at all - not the viewer's static lang="en" standing in as a false declaration.
test("a scanned PDF with no text layer and no /Lang states no language", async () => {
  globalThis.__getDocument = () => ({
    promise: Promise.resolve(makePdfStub(1, { text: "" })),
    destroy() {},
  });
  try {
    const { document, content } = await bootViewer(
      "?file=https://books.test/scan.pdf",
      async () => new Response(new TextEncoder().encode("%PDF-1.7\n").buffer, { status: 200 }),
    );
    assert.ok(await waitFor(() => content.querySelector("section")), "the page renders");
    assert.equal(document.documentElement.hasAttribute("lang"), false, "no lang is claimed");
    assert.equal(document.querySelector('meta[http-equiv="content-language"]'), null);
  } finally {
    delete globalThis.__getDocument;
  }
});

test("a chunk-rendered PDF offers to prepare the rest, and preparing saves a complete file", async () => {
  ioAutoFire = false; // chunk two must wait for the preparation, not for the stubbed scroll
  try {
    const pdf = makePdfStub(150);
    globalThis.__getDocument = () => ({ promise: Promise.resolve(pdf), destroy() {} });
    const { document, window, content } = await bootViewer(
      "?file=https://books.test/big.pdf",
      async () => new Response(new TextEncoder().encode("%PDF-1.7\n").buffer, { status: 200 }),
    );
    try {
      // reportRenderIdle's line is the honest "chunk landed" signal - the sections stream
      // into the DOM a macrotask before pdfRendered catches up, so counting them races.
      assert.ok(await waitFor(() => /Pages 1-100 of 150/.test(document.getElementById("status-text").textContent)), "the first chunk renders");
      assert.equal(document.getElementById("page-total").textContent, "/ 150");

      document.getElementById("btn-save-html").dispatchEvent(new window.Event("click"));
      const dialog = await waitFor(() => document.querySelector(".export-dialog"));
      assert.ok(dialog, "100 of 150 pages is partial, and the reader is told before any file");
      assert.match(dialog.textContent, /pages 1-100/);
      assert.match(dialog.textContent, /150/);

      // Prepare: the remaining chunks render right here, then the complete file saves itself.
      [...dialog.querySelectorAll("button")].find((b) => b.textContent === "Prepare all 150 pages")
        .dispatchEvent(new window.Event("click"));
      const done = await waitFor(() => /Saved - complete, all 150 pages/.test(document.getElementById("status-text").textContent), 20000);
      assert.ok(done, "the preparation ends in a complete save");
      assert.equal(content.querySelectorAll("section").length, 150, "every declared page is in the artifact");
    } finally {
      delete globalThis.__getDocument;
    }
  } finally {
    ioAutoFire = true;
  }
});

test("a stopped preparation writes nothing, labels no file, and leaves the reader usable", async () => {
  ioAutoFire = false;
  try {
    let release;
    const gate = new Promise((r) => { release = r; });
    const pdf = makePdfStub(150, { stallAt: 130, gate });
    globalThis.__getDocument = () => ({ promise: Promise.resolve(pdf), destroy() {} });
    const { document, window, content } = await bootViewer(
      "?file=https://books.test/stall.pdf",
      async () => new Response(new TextEncoder().encode("%PDF-1.7\n").buffer, { status: 200 }),
    );
    try {
      assert.ok(await waitFor(() => /Pages 1-100 of 150/.test(document.getElementById("status-text").textContent)));
      document.getElementById("btn-save-html").dispatchEvent(new window.Event("click"));
      const dialog = await waitFor(() => document.querySelector(".export-dialog"));
      [...dialog.querySelectorAll("button")].find((b) => b.textContent === "Prepare all 150 pages")
        .dispatchEvent(new window.Event("click"));

      // Hold the chunk mid-render and stop the preparation there, then let the pages through.
      // The chunk in flight always finishes - only the gaps between pages are interruptible -
      // so this lands after it completes; the outcome is still "stopped, nothing written".
      assert.ok(await waitFor(() => !document.getElementById("status-stop").hidden), "the status bar carries a Cancel control");
      // Ending a running task is action.cancel (ICON-SET decision (c)), never media.stop's word.
      assert.equal(document.getElementById("status-stop").textContent, "Cancel");
      const before = savedExports.length;
      document.getElementById("status-stop").dispatchEvent(new window.Event("click"));
      release();
      for (let i = 0; i < 10; i++) {
        await new Promise((r) => setTimeout(r, 100));
        console.log("POLL", i, "sections:", content.querySelectorAll("section").length,
          "status:", JSON.stringify(document.getElementById("status-text").textContent),
          "stopHidden:", document.getElementById("status-stop").hidden);
      }
      const stopped = await waitFor(() => /Preparation stopped - nothing was saved/.test(document.getElementById("status-text").textContent), 15000);
      assert.ok(stopped, "the stop is named, and no completeness is claimed");
      assert.equal(savedExports.length, before, "no file was written by the stopped preparation");
      assert.equal(content.querySelectorAll("section").length, 150, "the reader keeps what rendered");
      assert.equal(document.querySelector(".export-dialog"), null, "a fully rendered document needs no partial decision");

      // Exporting again takes the direct path - the stop lost nothing.
      document.getElementById("btn-save-html").dispatchEvent(new window.Event("click"));
      const saved = await waitFor(() => /Saved - complete, all 150 pages/.test(document.getElementById("status-text").textContent), 15000);
      assert.ok(saved, "the follow-up export goes straight to the file and says complete");
    } finally {
      delete globalThis.__getDocument;
    }
  } finally {
    ioAutoFire = true;
  }
});

// ---- Ticket 53: resume reading ------------------------------------------------
// A one-paragraph text renders exactly one section (txt.js PARAS_PER_SECTION = 30), so the
// resume key of a picked file is computable here: name, byte size, title (the file name
// without its extension) and the section count - the four inputs the viewer binds in
// setPageTotal, the same four the desktop's ReaderKey hashes.
const BOOK_TEXT = "It was a bright cold day in April, and the clocks were striking thirteen.\n";

function seedPosition(name, pos) {
  const bytes = new TextEncoder().encode(BOOK_TEXT);
  const key = readerKey(name, bytes.length, name.replace(/\.txt$/, ""), 1);
  storedData.readingPositions = {
    ...(storedData.readingPositions || {}),
    [key]: { page: 1, frag: "", off: 800, secoff: 800, at: 1, ...pos },
  };
  return key;
}

const resumeButtons = (bar) => [...bar.querySelectorAll("button")].map((b) => b.textContent.trim());

test("scrolling a document saves a bounded reading position locally", async () => {
  const { document, window } = await bootViewer("", async () => new Response("", { status: 404 }));
  window.innerHeight = 900;
  await pickLocalFile(document, window, "book.txt", BOOK_TEXT);
  assert.match(document.getElementById("content").textContent, /bright cold day/);
  assert.equal(document.querySelector(".resume-notice"), null, "a fresh document offers nothing");
  assert.equal(storedData.readingPositions, undefined, "nothing is written before the reader moves");

  window.scrollTo = () => {};
  document.dispatchEvent(new window.Event("scroll"));
  const stored = await waitFor(() => {
    const map = storedData.readingPositions;
    return map ? map[Object.keys(map)[0]] : null;
  });
  assert.ok(stored, "the throttled save landed in storage");
  assert.equal(stored.page, 1);
  assert.equal(stored.frag, "", "a text page has no inner anchors, the section offset carries it");
  // linkedom lays nothing out, so every offset reads 0 here; the anchor/offset math itself is
  // asserted with real numbers in reading-position.test.mjs.
  assert.equal(typeof stored.secoff, "number");
});

test("reopening the same document offers Continue reading, which jumps to the saved place", async () => {
  seedPosition("book.txt");
  const { document, window } = await bootViewer("", async () => new Response("", { status: 404 }));
  await pickLocalFile(document, window, "book.txt", BOOK_TEXT);
  const bar = await waitFor(() => document.querySelector(".resume-notice"));
  assert.ok(bar, "the saved place is offered on a plain reopen");
  assert.match(bar.textContent, /Continue reading from page 1\?/);
  const buttons = resumeButtons(bar);
  assert.ok(buttons.includes("Continue reading"));
  assert.ok(buttons.includes("Start over"));

  const jumps = [];
  window.scrollTo = (x, y) => jumps.push(y);
  [...bar.querySelectorAll("button")].find((b) => b.textContent.trim() === "Continue reading")
    .dispatchEvent(new window.Event("click"));
  assert.ok(await waitFor(() => jumps.length > 0), "Continue scrolls to the saved place");
  assert.equal(document.querySelector(".resume-notice"), null, "the offer is spent once acted on");
});

test("Start over clears the saved position for that document only", async () => {
  const key = seedPosition("book.txt");
  seedPosition("other.txt", { page: 1, frag: "", off: 5, secoff: 5 });
  const { document, window } = await bootViewer("", async () => new Response("", { status: 404 }));
  await pickLocalFile(document, window, "book.txt", BOOK_TEXT);
  const bar = await waitFor(() => document.querySelector(".resume-notice"));
  window.scrollTo = () => {};
  [...bar.querySelectorAll("button")].find((b) => b.textContent.trim() === "Start over")
    .dispatchEvent(new window.Event("click"));
  assert.ok(await waitFor(() => !document.querySelector(".resume-notice")));
  const cleared = await waitFor(() => storedData.readingPositions[key] === undefined);
  assert.ok(cleared, "the entry is gone from storage");
  assert.ok(storedData.readingPositions[Object.keys(storedData.readingPositions).find((k) => k !== key)],
    "another document's position is untouched");
});

test("a direct link to a section wins over the saved position", async () => {
  seedPosition("book.txt");
  const { document, window } = await bootViewer("", async () => new Response("", { status: 404 }), { hash: "#txt-0" });
  await pickLocalFile(document, window, "book.txt", BOOK_TEXT);
  for (let i = 0; i < 20; i++) await new Promise((r) => setTimeout(r, 5));
  assert.equal(document.querySelector(".resume-notice"), null, "an explicit destination gets no offer");
});

test("an unrelated file with the same title does not reuse the position", async () => {
  seedPosition("book.txt");
  const { document, window } = await bootViewer("", async () => new Response("", { status: 404 }));
  // Same displayed title ("book"), different bytes: the size differs, so the identity differs.
  await pickLocalFile(document, window, "book.txt", "A different little book entirely, of a different byte size.\n");
  for (let i = 0; i < 20; i++) await new Promise((r) => setTimeout(r, 5));
  assert.equal(document.querySelector(".resume-notice"), null, "no offer for a document this key never saw");
});

test("a saved place past the rendered edge is still offered for a chunked PDF", async () => {
  ioAutoFire = false; // chunk two must wait for the reader's Continue, not for the stubbed scroll
  try {
    // The URL document is 9 bytes ("%PDF-1.7\n"), titled "long", 150 pages.
    seedPositionKey(readerKey("long.pdf", 9, "long", 150), { page: 120, frag: "", off: 400, secoff: 400 });
    globalThis.__getDocument = () => ({ promise: Promise.resolve(makePdfStub(150)), destroy() {} });
    const { document, window } = await bootViewer(
      "?file=https://books.test/long.pdf",
      async () => new Response(new TextEncoder().encode("%PDF-1.7\n").buffer, { status: 200 }),
    );
    try {
      assert.ok(await waitFor(() => /Pages 1-100 of 150/.test(document.getElementById("status-text").textContent)),
        "the first chunk renders");
      const bar = document.querySelector(".resume-notice");
      assert.ok(bar, "page 120 is offered before it is rendered");
      assert.match(bar.textContent, /page 120\?/);

      const jumps = [];
      window.scrollTo = (x, y) => jumps.push(y);
      [...bar.querySelectorAll("button")].find((b) => b.textContent.trim() === "Continue reading")
        .dispatchEvent(new window.Event("click"));
      assert.ok(await waitFor(() => jumps.length > 0, 20000), "the jump renders forward first");
      assert.equal(document.querySelectorAll("#content section").length, 150, "the jump rendered the rest");
    } finally {
      delete globalThis.__getDocument;
    }
  } finally {
    ioAutoFire = true;
  }
});

function seedPositionKey(key, pos) {
  storedData.readingPositions = { [key]: { at: 1, ...pos } };
}

test("reading-comfort choices persist and a reopen applies them (ticket 59)", async () => {
  const body = "Chapter One\n\nIt was a bright cold day in April.\n\nThe clocks were striking thirteen.\n";
  const first = await openViewer(
    "?file=https%3A%2F%2Fbooks.test%2Flib%2Fcomfort.txt",
    async () => new Response(body, { status: 200 }),
  );
  const w1 = globalThis.window;
  // Pick a line spacing, a column width and a night theme, and nudge the size off default.
  const leading = first.document.getElementById("sel-leading");
  leading.value = "1.9";
  leading.dispatchEvent(new w1.Event("change"));
  const width = first.document.getElementById("sel-width");
  width.value = "64em";
  width.dispatchEvent(new w1.Event("change"));
  first.document.getElementById("btn-night").dispatchEvent(new w1.Event("click"));
  first.document.getElementById("btn-font-inc").dispatchEvent(new w1.Event("click"));
  assert.ok(await waitFor(() => storedData.viewerPrefs && storedData.viewerPrefs.leading === "1.9"),
    "the spacing choice is saved");
  assert.equal(storedData.viewerPrefs.width, "64em");
  assert.equal(storedData.viewerPrefs.theme, "night", "the toggle switches to the night family");
  assert.equal(storedData.viewerPrefs.nightTheme, "night", "the family's last theme is remembered");
  assert.equal(storedData.viewerPrefs.size, 29);
  assert.equal(first.document.documentElement.getAttribute("data-theme"), "night");

  // A fresh module instance is the close-and-reopen: same profile store, choices applied.
  const second = await openViewer(
    "?file=https%3A%2F%2Fbooks.test%2Flib%2Fcomfort2.txt",
    async () => new Response(body, { status: 200 }),
  );
  assert.equal(second.document.getElementById("sel-leading").value, "1.9");
  assert.equal(second.document.getElementById("sel-width").value, "64em");
  assert.equal(second.document.documentElement.getAttribute("data-theme"), "night");
  assert.equal(second.document.getElementById("btn-night").getAttribute("aria-pressed"), "true",
    "pressed names the night family the reader is in");

  // The reset returns the shipped size; Default hands the measures back to the shipped ones.
  const w2 = globalThis.window;
  second.document.getElementById("btn-font-reset").dispatchEvent(new w2.Event("click"));
  assert.ok(await waitFor(() => storedData.viewerPrefs.size === 28), "the size reset lands in storage");
  const width2 = second.document.getElementById("sel-width");
  width2.value = "";
  width2.dispatchEvent(new w2.Event("change"));
  assert.ok(await waitFor(() => storedData.viewerPrefs.width === null), "Default clears the width choice");
});

// ---- Notices, offers and the export card against BUTTONS 2.0 (ticket 119, slice X1) ----
// Section 4 rule 4: product-owned answers read in reading order - Cancel (or the dismissing answer) first, any helping
// action, then the final affirmative. Section 2 rule 2: at most one primary per surface. Section 3 rule 5: faces are
// neutral, only the recommended answer is accented. Geometry, focus and the neutral faces are measured in a real
// browser by `node tools/uicheck/run.mjs --only reader`; these pins hold the structure that measurement relies on.
const answerLabels = (root) => [...root.querySelectorAll("button")].map((b) => b.textContent.trim());
const primaries = (root) => [...root.querySelectorAll("button.primary")].map((b) => b.textContent.trim());

// A spy on focus(): linkedom lays nothing out and keeps no focus, so the call itself is the evidence.
function spyFocus(document) {
  const proto = Object.getPrototypeOf(document.createElement("button"));
  const original = proto.focus;
  const calls = [];
  proto.focus = function focus() { calls.push(this.textContent.trim()); };
  return { calls, restore: () => { proto.focus = original; } };
}

test("the export card reads Cancel, the partial export, then the complete export - one primary, Cancel focused", async () => {
  const { document, window, content } = await bootViewer("", async () => new Response("", { status: 404 }));
  await pickComic(document, window, "book.cbz", cbzBytes([
    { name: "page1.jpg", data: VALID_JPEG },
    { name: "page2.jpg", data: VALID_JPEG, broken: true },
    { name: "page3.jpg", data: VALID_JPEG },
  ]));
  assert.ok(await waitFor(() => comicImages(content) === 2));
  await letOcrSettle(content);
  const focus = spyFocus(document);
  try {
    document.getElementById("btn-save-html").dispatchEvent(new window.Event("click"));
    const card = await waitFor(() => document.querySelector(".export-dialog"));
    assert.deepEqual(answerLabels(card), ["Cancel", "Export partial (2 pages)", "Prepare all 3 pages"], "BUTTONS 4.4: Cancel first, the final affirmative last");
    assert.deepEqual(primaries(card), ["Prepare all 3 pages"], "exactly one accent-filled answer, the complete export");
    assert.ok([...card.querySelectorAll("button")].every((b) => b.querySelector("svg")), "each answer carries its glyph before the caption");
    assert.equal(card.querySelector(".export-actions").children.length, 3, "the answers sit in one wrapping row");
    assert.deepEqual(focus.calls, ["Cancel"], "the safe answer holds the focus when the card opens");
  } finally { focus.restore(); }
});

test("the resume offer reads Start over, then Continue reading - the final affirmative is its one primary", async () => {
  seedPosition("book.txt");
  const { document, window } = await bootViewer("", async () => new Response("", { status: 404 }));
  await pickLocalFile(document, window, "book.txt", BOOK_TEXT);
  const bar = await waitFor(() => document.querySelector(".resume-notice"));
  assert.deepEqual(answerLabels(bar), ["Start over", "Continue reading"], "BUTTONS 4.4: the dismissing answer first");
  assert.deepEqual(primaries(bar), ["Continue reading"]);
  assert.ok([...bar.querySelectorAll("button")].every((b) => b.querySelector("svg")));
  assert.equal(bar.querySelector(".notice-actions").children.length, 2);
  // The offer does not take the focus from the reader: it is an inline status, not a modal question.
  assert.equal(bar.getAttribute("role"), "status");
});

test("an error notice has one primary, and its buttons share one row", async () => {
  const { document, content } = await bootViewer("?file=" + encodeURIComponent("https://x.test/a.pdf"), async () => new Response("<html></html>", { status: 200, headers: { "content-type": "text/html" } }));
  const notice = await waitFor(() => content.querySelector(".notice .notice-actions"));
  assert.ok(notice, content.innerHTML.slice(0, 300));
  const all = [...content.querySelectorAll(".notice button")];
  assert.ok(all.length >= 1);
  assert.equal(all.filter((b) => b.classList.contains("primary")).length, 1, "at most one accent face per surface");
  assert.ok(all[0].classList.contains("primary"), "the first recovery is the one offered as primary");
  assert.equal(content.querySelector(".notice").children.length, content.querySelectorAll(".notice > *").length);
  assert.ok(document.querySelector(".notice-actions button"), "the buttons live in the answers row");
});

test("the status bar's Cancel carries its glyph and keeps its caption", async () => {
  const { document } = await bootViewer("", async () => new Response("", { status: 404 }));
  const stop = document.getElementById("status-stop");
  assert.ok(stop.querySelector("svg"), "action.cancel is drawn before the caption");
  assert.equal(stop.textContent, "Cancel");
  assert.equal(stop.hidden, true, "it is shown only while a preparation runs");
});

test("every glyph-only toolbar button carries its localized title and coarse-pointer caption rule", async () => {
  const { document } = await bootViewer("", async () => new Response("", { status: 404 }));
  const buttons = [...document.querySelectorAll("#toolbar button.ico")];
  assert.equal(buttons.length, 5);
  for (const btn of buttons) {
    assert.ok(btn.getAttribute("aria-label"), `${btn.id} lacks aria-label`);
    assert.equal(btn.getAttribute("title"), btn.getAttribute("aria-label"), `${btn.id} title differs from aria-label`);
  }
  const css = fs.readFileSync(new URL("../src/viewer.css", import.meta.url), "utf8");
  assert.match(css, /@media\s*\(pointer:\s*coarse\)[\s\S]*?#toolbar button\.ico::after\s*\{\s*content:\s*attr\(title\);\s*content:\s*attr\(title\)\s*\/\s*"";\s*\}/);
});

test("btn-ocr swaps Hide text / Show text caption, tooltip, reserve, and glyph without aria-pressed", async () => {
  const { GLYPHS } = await import("../src/glyphs.js");
  const { document } = await bootViewer("", async () => new Response("", { status: 404 }));
  const btn = document.getElementById("btn-ocr");
  const cap = document.getElementById("btn-ocr-label");
  assert.equal(btn.classList.contains("ico"), false);
  assert.equal(btn.classList.contains("uk-btn-icon"), false);
  assert.equal(btn.hasAttribute("aria-pressed"), false);
  assert.equal(cap.textContent, "Hide text");
  assert.equal(cap.dataset.reserve, "Show text");
  assert.equal(btn.getAttribute("title"), "Hide text");
  assert.equal(btn.getAttribute("aria-label"), "Hide text");
  assert.equal(btn.querySelector("path").getAttribute("d"), GLYPHS["view.text-layer"]);
  btn.click();
  assert.equal(btn.hasAttribute("aria-pressed"), false);
  assert.equal(cap.textContent, "Show text");
  assert.equal(cap.dataset.reserve, "Hide text");
  assert.equal(btn.getAttribute("title"), "Show text");
  assert.equal(btn.getAttribute("aria-label"), "Show text");
  assert.equal(btn.querySelector("path").getAttribute("d"), GLYPHS["view.text-layer--off"]);
  btn.click();
  assert.equal(cap.textContent, "Hide text");
  assert.equal(cap.dataset.reserve, "Show text");
  assert.equal(btn.getAttribute("title"), "Hide text");
  assert.equal(btn.getAttribute("aria-label"), "Hide text");
  assert.equal(btn.querySelector("path").getAttribute("d"), GLYPHS["view.text-layer"]);
  const css = fs.readFileSync(new URL("../src/viewer.css", import.meta.url), "utf8");
  assert.match(css, /#toolbar \.ocr-toggle-cap\[data-reserve\]::after/);
});

test("macOS search shortcut tooltip isolates ⌘+F left-to-right (INPUT-CHORD 0.7 item Q)", () => {
  const src = fs.readFileSync(new URL("../src/viewer.js", import.meta.url), "utf8");
  assert.match(src, /\\u2066\\u2318\+F\\u2069/);
});

test("local bookmarks persist across reloads, isolate across books, and stay deleted after remove", async () => {
  delete storedData.bookBookmarks;
  const bookA = "Chapter One\n\nAlpha passage worth remembering.\n";
  const bookB = "Chapter One\n\nBeta book has its own shelf.\n";

  // Open Book A, add a bookmark with custom label.
  const first = await openViewer(
    "?file=https%3A%2F%2Fbooks.test%2Fbook-a.txt",
    async () => new Response(bookA, { status: 200 }),
  );
  first.document.getElementById("btn-bookmarks").click();
  assert.equal(first.document.getElementById("bookmarks-empty").hidden, false);
  first.document.getElementById("bookmarks-input").value = "Alpha note";
  first.document.getElementById("bookmarks-add-form").dispatchEvent(new window.Event("submit", { cancelable: true }));
  await new Promise((r) => setTimeout(r, 10));
  assert.equal(first.document.querySelectorAll("#bookmarks-list .bm-item").length, 1);

  // Reopen Book A in a fresh viewer -> bookmark survives reload.
  const reopened = await openViewer(
    "?file=https%3A%2F%2Fbooks.test%2Fbook-a.txt",
    async () => new Response(bookA, { status: 200 }),
  );
  reopened.document.getElementById("btn-bookmarks").click();
  assert.equal(reopened.document.querySelectorAll("#bookmarks-list .bm-item").length, 1);
  assert.equal(reopened.document.querySelector("#bookmarks-list .bm-jump span").textContent, "Alpha note");

  // Open Book B -> none of Book A's bookmarks appear there.
  const other = await openViewer(
    "?file=https%3A%2F%2Fbooks.test%2Fbook-b.txt",
    async () => new Response(bookB, { status: 200 }),
  );
  other.document.getElementById("btn-bookmarks").click();
  assert.equal(other.document.querySelectorAll("#bookmarks-list .bm-item").length, 0);
  assert.equal(other.document.getElementById("bookmarks-empty").hidden, false);

  // Reopen Book A, remove the bookmark, reload -> stays removed.
  const delPass = await openViewer(
    "?file=https%3A%2F%2Fbooks.test%2Fbook-a.txt",
    async () => new Response(bookA, { status: 200 }),
  );
  delPass.document.getElementById("btn-bookmarks").click();
  const rmBtn = [...delPass.document.querySelectorAll("#bookmarks-list button")].find((b) => b.textContent === "Remove");
  rmBtn.click();
  await new Promise((r) => setTimeout(r, 10));
  assert.equal(delPass.document.querySelectorAll("#bookmarks-list .bm-item").length, 0);

  const afterDel = await openViewer(
    "?file=https%3A%2F%2Fbooks.test%2Fbook-a.txt",
    async () => new Response(bookA, { status: 200 }),
  );
  afterDel.document.getElementById("btn-bookmarks").click();
  assert.equal(afterDel.document.querySelectorAll("#bookmarks-list .bm-item").length, 0);
  delete storedData.bookBookmarks;
});

test("viewer toolbar title is keyboard-focusable and expands without hover (INPUT-PARITY rule 1)", () => {
  const { document } = parseHTML(VIEWER_HTML);
  const titleEl = document.getElementById("doc-title");
  assert.ok(titleEl, "missing #doc-title");
  assert.equal(titleEl.getAttribute("tabindex"), "0");
  const css = fs.readFileSync(path.join(root, "src", "viewer.css"), "utf8");
  assert.match(css, /#toolbar \.title:focus-visible/);
  assert.match(css, /overflow-wrap:\s*anywhere/);
  assert.match(css, /\.ocr-pending\s*\{[^}]*width:\s*fit-content/);
});

test("export dialog gives desktop action row room on one line and shows focus ring on pointer-opened focus", () => {
  const css = fs.readFileSync(path.join(root, "src", "viewer.css"), "utf8");
  const ruleMatch = css.match(/\.uk-dialog\.export-dialog,\s*\.export-dialog\s*\{([^}]*)\}/);
  assert.ok(ruleMatch, "missing .export-dialog layout rule");
  const widthMatch = ruleMatch[1].match(/width:\s*min\((\d+(?:\.\d+)?)em,\s*calc\(100vw\s*-\s*2em\)\)/);
  assert.ok(widthMatch, "export dialog width must use min(<N>em, calc(100vw - 2em))");
  assert.ok(Number(widthMatch[1]) >= 46, `expected export dialog width >= 46em, got ${widthMatch[1]}em`);
  assert.match(css, /\.export-dialog\s+:focus\s*\{[^}]*outline:\s*2px\s+solid\s+var\(--accent\)/);
  assert.match(css, /\.export-dialog\s+:focus\s*\{[^}]*outline-offset:\s*2px/);
});

test("idle viewer without ?file= shows viewer title instead of Loading..", async () => {
  const { document, content } = await openViewer("", async () => new Response("", { status: 404 }));
  assert.equal(content.querySelector(".notice h1").textContent, "Open a document");
  assert.ok(document.getElementById("status").classList.contains("done"));
  assert.equal(document.getElementById("doc-title").textContent, "Reflow viewer");
});

test("standalone image resets stale page counter and reveals OCR toggle only when plates exist", async () => {
  const fb2 = `<?xml version="1.0" encoding="UTF-8"?>
<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0"><body>
<section><title><p>One</p></title><p>Page one prose.</p></section>
<section><title><p>Two</p></title><p>Page two prose.</p></section>
</body></FictionBook>`;
  const pngBytes = new Uint8Array([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 0]);
  let ocrBlocks = [];
  const prevCreateImageBitmap = globalThis.createImageBitmap;
  globalThis.createImageBitmap = async () => ({ width: 409, height: 609, close() {} });
  globalThis.__createWorker = async () => ({
    setParameters: async () => {},
    recognize: async () => ({ data: { blocks: ocrBlocks } }),
    terminate: async () => {},
  });
  try {
    const { document, window, content } = await bootViewer("", async (url) => {
      if (url.startsWith("blob:")) return new Response(pngBytes, { status: 200, headers: { "content-type": "image/png" } });
      return new Response("", { status: 404 });
    });

    await pickLocalFile(document, window, "book.fb2", fb2);
    document.getElementById("page-jump").value = "6";

    // Open a standalone image that yields recognized OCR plates.
    ocrBlocks = [{
      bbox: { x0: 20, y0: 30, x1: 220, y1: 70 },
      paragraphs: [{
        bbox: { x0: 20, y0: 30, x1: 220, y1: 70 },
        lines: [{
          bbox: { x0: 20, y0: 30, x1: 220, y1: 70 },
          text: "Hello world",
          confidence: 95,
          words: [
            { text: "Hello", confidence: 95, bbox: { x0: 20, y0: 30, x1: 110, y1: 70 } },
            { text: "world", confidence: 95, bbox: { x0: 120, y0: 30, x1: 220, y1: 70 } },
          ],
        }],
      }],
    }];
    const input = document.getElementById("file-input");
    input.click = () => {};
    document.getElementById("btn-open").dispatchEvent(new window.Event("click"));
    Object.defineProperty(input, "files", { configurable: true, value: [{ name: "cover.png", arrayBuffer: async () => pngBytes.buffer }] });
    await input.onchange();

    assert.equal(document.getElementById("page-jump").value, "1");
    assert.equal(document.getElementById("page-jump").max, "1");
    assert.equal(document.getElementById("page-total").textContent, "/ 1");
    assert.ok(content.querySelector(".ocr-plate"), "standalone image should render OCR plates");
    assert.equal(document.getElementById("grp-ocr").hidden, false, "standalone image with plates must show #grp-ocr");
    const overlay = content.querySelector(".ocr-overlay");
    assert.equal(overlay.style.width, "min(100%, 409px)");

    // Open a standalone image with zero recognized plates: #grp-ocr stays hidden.
    ocrBlocks = [];
    document.getElementById("btn-open").dispatchEvent(new window.Event("click"));
    Object.defineProperty(input, "files", { configurable: true, value: [{ name: "blank.png", arrayBuffer: async () => pngBytes.buffer }] });
    await input.onchange();

    assert.equal(document.getElementById("page-jump").value, "1");
    assert.equal(document.getElementById("page-total").textContent, "/ 1");
    assert.ok(content.querySelector(".ocr-overlay.ocr-empty"));
    assert.equal(document.getElementById("grp-ocr").hidden, true, "empty OCR image keeps #grp-ocr hidden");
  } finally {
    delete globalThis.__createWorker;
    if (prevCreateImageBitmap === undefined) delete globalThis.createImageBitmap;
    else globalThis.createImageBitmap = prevCreateImageBitmap;
  }
});

// D2HTML-0317 (1): nested TOC disclosure chevron must stay inline beside its chapter title,
// with nested child <ul> on its own row below.
test("nested TOC CSS keeps disclosure chevron inline beside its link (D2HTML-0317)", () => {
  const css = fs.readFileSync(path.join(root, "src", "viewer.css"), "utf8");
  assert.match(css, /#toc\s+li\s*\{[^}]*display:\s*flex[^}]*flex-wrap:\s*wrap/s);
  assert.match(css, /#toc\s+li\s*>\s*a,\s*#toc\s+li\s*>\s*span\s*\{[^}]*flex:\s*1\s+1\s+0[^}]*min-width:\s*0/s);
  assert.match(css, /#toc\s+li\s*>\s*ul\s*\{[^}]*flex:\s*1\s+0\s+100%/s);
  assert.match(css, /#toc\s+\.toc-toggle\s*\{[^}]*flex:\s*0\s+0\s+auto/s);
});

// D2HTML-0317 (2): opening an unsupported comic (CB7/CBR) or FileDO secret file (.fd-sec)
// after a multi-section document with TOC and Save controls must clear all stale toolbar
// and status state cleanly.
test("unsupported comic and secret file reset prior toolbar and status state (D2HTML-0317)", async () => {
  const fb2 = `<?xml version="1.0" encoding="UTF-8"?>
<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0"><body>
<section><title><p>Chapter One</p></title><p>First paragraph of prose.</p></section>
<section><title><p>Chapter Two</p></title><p>Second paragraph of prose.</p></section>
</body></FictionBook>`;
  const { document, window } = await bootViewer("", async () => new Response("", { status: 404 }));

  // Load a multi-section document with a TOC and open the TOC drawer.
  await pickLocalFile(document, window, "book.fb2", fb2);
  assert.ok(!document.getElementById("btn-toc").classList.contains("hidden"));
  assert.ok(!document.getElementById("btn-save-src").classList.contains("hidden"));
  assert.ok(!document.getElementById("btn-save-html").classList.contains("hidden"));
  document.getElementById("btn-toc").dispatchEvent(new window.Event("click"));
  assert.equal(document.getElementById("btn-toc").getAttribute("aria-expanded"), "true");
  assert.ok(!document.getElementById("toc").classList.contains("hidden"));

  // Decline an unsupported .cb7 comic: page total, TOC button/drawer, save/export controls,
  // and status text must all reset cleanly.
  await pickLocalFile(document, window, "Nyoka-071.cb7", "7z\xbc\xaf\x27\x1c");
  assert.match(document.getElementById("content").textContent, /desktop app/i);
  assert.equal(document.getElementById("page-total").textContent, "/ ?");
  assert.equal(document.getElementById("page-jump").value, "1");
  assert.equal(document.getElementById("page-jump").hasAttribute("max"), false);
  assert.ok(document.getElementById("btn-toc").classList.contains("hidden"));
  assert.ok(document.getElementById("toc").classList.contains("hidden"));
  assert.equal(document.getElementById("btn-toc").getAttribute("aria-expanded"), "false");
  assert.equal(document.querySelectorAll("#toc-tree a").length, 0);
  assert.ok(document.getElementById("btn-save-src").classList.contains("hidden"));
  assert.ok(document.getElementById("btn-save-html").classList.contains("hidden"));
  assert.ok(document.getElementById("status").classList.contains("done"));
  assert.equal(document.getElementById("status-text").textContent, "");

  // Reload book.fb2, then decline a .fd-sec secret file: same clean reset.
  await pickLocalFile(document, window, "book.fb2", fb2);
  assert.ok(!document.getElementById("btn-toc").classList.contains("hidden"));
  await pickLocalFile(document, window, "vault.fd-sec", "FDSEC");
  assert.match(document.getElementById("content").textContent, /FileDO secret/i);
  assert.equal(document.getElementById("page-total").textContent, "/ ?");
  assert.ok(document.getElementById("btn-toc").classList.contains("hidden"));
  assert.ok(document.getElementById("btn-save-src").classList.contains("hidden"));
  assert.ok(document.getElementById("btn-save-html").classList.contains("hidden"));
  assert.equal(document.getElementById("status-text").textContent, "");
});

// D2HTML-0317 (3): high-DPI small graphic in a text PDF uses its CTM display box instead of
// raw pixel dimensions (1200x580 placed at 18.1x8.8 pt -> 24x12 CSS px, skipped for OCR).
test("text PDF reflow sizes embedded graphics to their PDF display size (D2HTML-0317)", async () => {
  const { OPS } = await import("../vendor/pdf.mjs");
  const prevOffscreen = globalThis.OffscreenCanvas;
  const prevImageData = globalThis.ImageData;
  globalThis.OffscreenCanvas = class {
    constructor(w, h) { this.width = w; this.height = h; }
    getContext() { return { translate() {}, scale() {}, drawImage() {}, putImageData() {} }; }
    convertToBlob() { return Promise.resolve(new Blob([new Uint8Array(64)], { type: "image/png" })); }
  };
  globalThis.ImageData = class { constructor(d, w, h) { this.data = d; this.width = w; this.height = h; } };
  const icon = { data: new Uint8Array(1200 * 580 * 3), width: 1200, height: 580 };
  const pdf = {
    numPages: 1,
    getOutline: async () => null,
    getMetadata: async () => ({ info: { Title: "UN Resolution" } }),
    destroy() {},
    getPage: async () => ({
      getViewport: () => ({ width: 612, height: 792 }),
      getTextContent: async () => ({
        items: [{ str: "15-16301 (E) *1516301* Please recycle", transform: [10, 0, 0, 10, 72, 60], width: 200, height: 10, hasEOL: true }],
      }),
      getOperatorList: async () => ({
        fnArray: [OPS.save, OPS.transform, OPS.paintImageXObject, OPS.restore],
        argsArray: [[], [18.1, 0, 0, 8.8, 472.7, 63.1], ["img_p0_1", 1200, 580], []],
      }),
      objs: { get: (name, cb) => cb(name === "img_p0_1" ? icon : null) },
      commonObjs: { get: (_name, cb) => cb(null) },
      cleanup() {},
    }),
  };
  globalThis.__getDocument = () => ({ promise: Promise.resolve(pdf), destroy() {} });
  try {
    const { document, window } = await bootViewer("", async () => new Response("", { status: 404 }));
    await pickLocalFile(document, window, "un-res.pdf", "%PDF-1.4\n");
    await new Promise((r) => setTimeout(r, 20));
    const img = document.querySelector("#content img");
    assert.ok(img, "embedded PDF graphic should be rendered");
    assert.equal(img.width, 24);
    assert.equal(img.height, 12);
    assert.equal(img.hasAttribute("data-dht-no-ocr"), true);
  } finally {
    delete globalThis.__getDocument;
    if (prevOffscreen === undefined) delete globalThis.OffscreenCanvas;
    else globalThis.OffscreenCanvas = prevOffscreen;
    if (prevImageData === undefined) delete globalThis.ImageData;
    else globalThis.ImageData = prevImageData;
  }
});

// D2HTML-0320 (2): empty viewer hides document-only toolbar controls, shows applicable ones once
// a document loads (including URL-backed PDFs and password-protected PDF unlock), and re-hides
// them cleanly when a notice replaces the document.
test("empty viewer hides document-only toolbar controls and restores them per document (D2HTML-0320)", async () => {
  const { document, content } = await openViewer("", async () => new Response("", { status: 404 }));
  assert.equal(content.querySelector(".notice h1").textContent, "Open a document");
  assert.equal(document.getElementById("doc-title").textContent, "Reflow viewer");
  assert.ok(document.getElementById("status").classList.contains("done"));
  assert.equal(document.getElementById("status-text").textContent, "");
  assert.ok(document.getElementById("btn-original").classList.contains("hidden"));
  assert.ok(document.getElementById("btn-toc").classList.contains("hidden"));
  for (const id of ["grp-toc", "grp-doc-tools", "grp-page", "grp-ocr"]) {
    assert.equal(document.getElementById(id).hidden, true, `${id} should be hidden on empty viewer`);
  }
  assert.ok(document.getElementById("btn-save-src").classList.contains("hidden"));
  assert.ok(document.getElementById("btn-save-html").classList.contains("hidden"));
  assert.ok(!document.getElementById("btn-open").classList.contains("hidden"));

  // Loading a local text document from the empty viewer reveals doc tools & page jump, while
  // Original PDF remains hidden.
  await pickLocalFile(document, globalThis.window, "note.txt", "Hello reader.\n\nSecond paragraph.");
  assert.equal(document.getElementById("grp-doc-tools").hidden, false);
  assert.equal(document.getElementById("grp-page").hidden, false);
  assert.ok(document.getElementById("btn-original").classList.contains("hidden"));

  // Declining an unsupported file re-hides document-only controls and resets the toolbar title.
  await pickLocalFile(document, globalThis.window, "vault.fd-sec", "FDSEC");
  assert.equal(document.getElementById("doc-title").textContent, "Reflow viewer");
  assert.equal(document.getElementById("grp-toc").hidden, true);
  assert.equal(document.getElementById("grp-doc-tools").hidden, true);
  assert.equal(document.getElementById("grp-page").hidden, true);
  assert.ok(document.getElementById("btn-original").classList.contains("hidden"));

  // Loading a URL-backed PDF reveals Original PDF, doc tools, and page jump.
  const makePdf = () => ({
    numPages: 1,
    getPage: async () => ({
      getTextContent: async () => ({ items: [{ str: "Sample PDF text." }] }),
      getViewport: () => ({ width: 600, height: 800 }),
      cleanup() {},
    }),
    getMetadata: async () => ({ info: { Title: "URL PDF" } }),
    getOutline: async () => [],
    destroy() {},
  });
  globalThis.__getDocument = () => ({ promise: Promise.resolve(makePdf()), destroy() {} });
  try {
    const pdfBytes = new TextEncoder().encode("%PDF-1.7\n");
    const urlPdf = await openViewer("?file=https%3A%2F%2Fbooks.test%2Fdoc.pdf", async () => new Response(pdfBytes, { status: 200 }));
    assert.ok(!urlPdf.document.getElementById("btn-original").classList.contains("hidden"));
    assert.equal(urlPdf.document.getElementById("grp-doc-tools").hidden, false);
    assert.equal(urlPdf.document.getElementById("grp-page").hidden, false);

    // Unlocking a password-protected URL PDF restores Original PDF, doc tools, and page jump
    // after askPassword's notice hid them.
    let resolvePdf;
    const taskPromise = new Promise((r) => { resolvePdf = r; });
    const fakeTask = { promise: taskPromise, destroy() {} };
    globalThis.__getDocument = () => fakeTask;
    const locked = await bootViewer("?file=https%3A%2F%2Fbooks.test%2Fsecret.pdf", async () => new Response(pdfBytes, { status: 200 }));
    fakeTask.onPassword(() => resolvePdf(makePdf()), 1);
    assert.ok(locked.document.getElementById("btn-original").classList.contains("hidden"), "password prompt hides Original PDF");
    assert.equal(locked.document.getElementById("grp-doc-tools").hidden, true);
    assert.equal(locked.document.getElementById("grp-page").hidden, true);
    const pwInput = locked.document.querySelector('input[type="password"]');
    pwInput.value = "pw";
    locked.document.querySelector(".pw-row button").dispatchEvent(new locked.window.Event("click"));
    await waitFor(() => !locked.document.getElementById("btn-save-html").classList.contains("hidden"));
    assert.ok(!locked.document.getElementById("btn-original").classList.contains("hidden"), "unlocked URL PDF restores Original PDF");
    assert.equal(locked.document.getElementById("grp-doc-tools").hidden, false);
    assert.equal(locked.document.getElementById("grp-page").hidden, false);
  } finally {
    delete globalThis.__getDocument;
  }
});

// D2HTML-0320 (3): sanitized <a> elements without href must not inherit clickable link color.
test("viewer CSS scopes link color to a[href] (D2HTML-0320)", () => {
  const css = fs.readFileSync(path.join(root, "src", "viewer.css"), "utf8");
  assert.match(css, /#content\s+a\[href\]\s*\{\s*color:\s*var\(--link\)/);
  assert.doesNotMatch(css, /#content\s+a\s*\{/);
});

// D2HTML-0319 (1): line-spacing and column-width selects carry visible paired labels so the
// two "Default" dropdowns are immediately distinguishable on the viewer toolbar.
test("viewer toolbar pairs line-spacing and column-width selects with visible labels (D2HTML-0319)", () => {
  const { document } = parseHTML(VIEWER_HTML);
  for (const [id, key] of [["sel-leading", "ariaLineSpacing"], ["sel-width", "ariaColumnWidth"]]) {
    const sel = document.getElementById(id);
    assert.ok(sel, `missing #${id}`);
    const field = sel.closest(".toolbar-field");
    assert.ok(field, `#${id} must sit inside .toolbar-field so label and select wrap together`);
    const label = field.querySelector(`label[for="${id}"]`);
    assert.ok(label, `missing <label for="${id}">`);
    assert.equal(label.getAttribute("data-i18n"), key);
    assert.ok(label.textContent.trim().length > 0, `label for #${id} must have visible text`);
  }
});

// D2HTML-0319 (2): unsupported comic notice turns the desktop app URL into a clickable external link.
test("unsupported comic notice renders desktop app URL as a clickable external link (D2HTML-0319)", async () => {
  const { document, window } = await bootViewer("", async () => new Response("", { status: 404 }));
  await pickLocalFile(document, window, "issue-01.cb7", "7z\xbc\xaf\x27\x1c");
  const link = document.querySelector(".notice a.notice-link");
  assert.ok(link, "unsupported comic notice must contain a clickable a.notice-link");
  assert.equal(link.getAttribute("href"), "https://serzhyale.github.io/doc-html-translate/");
  assert.equal(link.getAttribute("target"), "_blank");
  assert.equal(link.getAttribute("rel"), "noopener");
  assert.ok(link.querySelector("svg.glyph"), "external link carries nav.open-external glyph");
  assert.match(document.querySelector(".notice").textContent, /CBR and CB7/);
  assert.equal(document.querySelectorAll(".notice button.primary").length, 1);
});

// D2HTML-0319 (3): scanned-PDF notice offers a direct Settings button targeting the OCR page when
// image OCR is off, and omits it when image OCR is already on.
test("scanned PDF notice offers a Settings shortcut to the OCR page when OCR is off (D2HTML-0319)", async () => {
  let openedOptions = 0;
  const prevOpen = globalThis.chrome.runtime.openOptionsPage;
  globalThis.chrome.runtime.openOptionsPage = async () => { openedOptions += 1; };
  globalThis.__getDocument = () => ({
    promise: Promise.resolve(makePdfStub(1, { text: "" })),
    destroy() {},
  });
  try {
    storedData.options = { ocrImages: false };
    delete storedData.uiState;
    const { document, window, content } = await bootViewer(
      "?file=https://books.test/scan.pdf",
      async () => new Response(new TextEncoder().encode("%PDF-1.7\n").buffer, { status: 200 }),
    );
    assert.ok(await waitFor(() => content.querySelector(".notice")), "no-text banner renders");
    const buttons = [...content.querySelectorAll(".notice .notice-actions button")];
    assert.equal(buttons.length, 2, "Settings and Open original PDF share one notice-actions row");
    assert.equal(buttons[0].textContent.trim(), "Settings");
    assert.ok(buttons[0].querySelector("svg.glyph"), "Settings button carries app.settings glyph");
    assert.ok(buttons[0].classList.contains("primary"), "Settings is the single primary action");
    assert.equal(content.querySelectorAll(".notice button.primary").length, 1);

    buttons[0].dispatchEvent(new window.Event("click"));
    assert.ok(await waitFor(() => openedOptions === 1), "clicking Settings calls chrome.runtime.openOptionsPage");
    assert.equal(storedData.uiState?.page, "ocr", "Settings shortcut targets the OCR options page");

    // When image OCR is already enabled, scanned pages are queued for OCR and the banner is suppressed.
    storedData.options = { ocrImages: true };
    const second = await bootViewer(
      "?file=https://books.test/empty-no-img.pdf",
      async () => new Response(new TextEncoder().encode("%PDF-1.7\n").buffer, { status: 200 }),
    );
    assert.ok(await waitFor(() => second.content.querySelector("section")), "scanned page renders with OCR on");
    assert.equal(second.content.querySelector(".notice"), null, "no-text banner is suppressed when ocrImages is already on");
  } finally {
    delete globalThis.__getDocument;
    delete storedData.options;
    delete storedData.uiState;
    if (prevOpen === undefined) delete globalThis.chrome.runtime.openOptionsPage;
    else globalThis.chrome.runtime.openOptionsPage = prevOpen;
  }
});

// D2HTML-0321: blocked remote-content banner uses singular phrasing when 1 item is blocked
// and plural phrasing when multiple items are blocked.
test("blocked remote-content banner uses singular phrasing for 1 item and plural for multiple (D2HTML-0321)", async () => {
  storedData.options = { allowRemoteContent: false };
  const PrevDOMParser = globalThis.DOMParser;
  // linkedom's DOMParser does not synthesize <html><body> for fragments like a browser does;
  // wrap bare HTML fragments so sanitizeToFragment sees parsed.body during this test.
  class BrowserLikeDOMParser extends DOMParser {
    parseFromString(str, type) {
      if (type === "text/html" && !/<body[\s>]/i.test(str)) {
        return super.parseFromString(`<!doctype html><html><body>${str}</body></html>`, type);
      }
      return super.parseFromString(str, type);
    }
  }
  try {
    const one = await bootViewer("", async () => new Response("", { status: 404 }));
    globalThis.DOMParser = BrowserLikeDOMParser;
    await pickLocalFile(
      one.document,
      one.window,
      "one-remote.html",
      "<html><body><p>Text</p><img src=\"https://cdn.example.test/one.png\"></body></html>",
    );
    const oneBar = one.document.querySelector(".remote-notice");
    assert.ok(oneBar, "remote notice renders for 1 blocked image");
    const oneText = oneBar.querySelector(".notice-text").textContent;
    assert.match(oneText, /load 1 item from the internet\. It is blocked/);
    assert.doesNotMatch(oneText, /item\(s\)/);
    assert.equal(oneBar.querySelectorAll("button")[0].textContent.trim(), "Load it");

    const two = await bootViewer("", async () => new Response("", { status: 404 }));
    globalThis.DOMParser = BrowserLikeDOMParser;
    await pickLocalFile(
      two.document,
      two.window,
      "two-remote.html",
      "<html><body><p>Text</p><img src=\"https://cdn.example.test/a.png\"><img src=\"https://cdn.example.test/b.png\"></body></html>",
    );
    const twoBar = two.document.querySelector(".remote-notice");
    assert.ok(twoBar, "remote notice renders for 2 blocked images");
    const twoText = twoBar.querySelector(".notice-text").textContent;
    assert.match(twoText, /load 2 items from the internet\. They are blocked/);
    assert.equal(twoBar.querySelectorAll("button")[0].textContent.trim(), "Load them");
  } finally {
    globalThis.DOMParser = PrevDOMParser;
    delete storedData.options;
  }
});

// D2HTML-0404: failed comic pages replace the pending placeholder (or broken <img>) with a
// localized failure notice naming page number and archive entry, and loaded pages set alt text.
test("comic page inflate failure shows localized notice and loaded pages set alt text (D2HTML-0404)", async () => {
  const previous = storedData.uiLang;
  storedData.uiLang = "ar";
  const arMessages = fs.readFileSync(path.join(root, "_locales", "ar", "messages.json"), "utf8");
  try {
    const { document, window, content } = await bootViewer("", async () => new Response("", { status: 404 }), {
      fetchExt: (url) => (
        url.includes("_locales/ar/messages.json")
          ? new Response(arMessages, { status: 200, headers: { "content-type": "application/json" } })
          : null
      ),
    });
    await pickComic(document, window, "issue-1.cbz", cbzBytes([
      { name: "ch1/01.jpg", data: VALID_JPEG },
      { name: "ch1/02.jpg", data: VALID_JPEG, broken: true },
      { name: "ch1/03.jpg", data: VALID_JPEG },
    ]));
    assert.ok(await waitFor(() => comicImages(content) === 2), "sound pages inflate");
    await letOcrSettle(content);

    const sec1 = content.querySelector("#comic-page-1");
    const img1 = sec1.querySelector("img");
    assert.equal(img1.getAttribute("data-comic-page"), "1");
    assert.equal(img1.alt, "issue-1.cbz - صفحة 1 من 3");

    const sec2 = content.querySelector("#comic-page-2");
    assert.ok(!sec2.querySelector(".comic-page-pending"), "placeholder box removed");
    assert.ok(!sec2.querySelector("img"), "failed page leaves no img");
    const notice = sec2.querySelector(".comic-page-error");
    assert.ok(notice, "failure notice rendered");
    assert.equal(notice.getAttribute("role"), "note");
    assert.equal(notice.getAttribute("lang"), "ar");
    assert.equal(notice.getAttribute("dir"), "rtl");
    assert.ok(notice.textContent.includes("تعذر تحميل الصفحة 2."), "notice uses localized Arabic message");
    const bdi = notice.querySelector("bdi");
    assert.ok(bdi, "entry name is isolated in <bdi>");
    assert.equal(bdi.getAttribute("dir"), "auto");
    assert.equal(bdi.textContent, "ch1/02.jpg");
  } finally {
    if (previous === undefined) delete storedData.uiLang;
    else storedData.uiLang = previous;
  }
});

test("comic page image load error replaces img with failure notice (D2HTML-0404)", async () => {
  const { document, window, content } = await bootViewer("", async () => new Response("", { status: 404 }));
  await pickComic(document, window, "broken-img.cbz", cbzBytes([
    { name: "page1.jpg", data: VALID_JPEG },
    { name: "page2.jpg", data: VALID_JPEG },
  ]));
  assert.ok(await waitFor(() => comicImages(content) === 2));
  await letOcrSettle(content);

  const sec2 = content.querySelector("#comic-page-2");
  const img2 = sec2.querySelector("img");
  assert.ok(img2);
  img2.dispatchEvent(new window.Event("error"));

  assert.ok(!sec2.querySelector("img"), "broken img removed");
  assert.ok(!sec2.querySelector(".ocr-pending"), "ocr wrapper removed if present");
  assert.ok(!sec2.querySelector(".comic-page-pending"), "placeholder removed");
  const notice = sec2.querySelector(".comic-page-error");
  assert.ok(notice, "decode error shows failure notice");
  assert.match(notice.textContent, /Page 2 could not be loaded\./);
  assert.equal(notice.querySelector("bdi").textContent, "page2.jpg");
  assert.equal(comicImages(content), 1, "partial export counts only surviving img");
});

test("truncated PNG comic page shows failure notice instead of partial image (D2HTML-0415)", async () => {
  const { document, window, content } = await bootViewer("", async () => new Response("", { status: 404 }));
  const fullPng = makeTestPng(64);
  const halfPng = fullPng.subarray(0, Math.floor(fullPng.length / 2));
  await pickComic(document, window, "truncated.cbz", cbzBytes([
    { name: "page1.png", data: fullPng },
    { name: "page2.png", data: halfPng },
    { name: "page3.jpg", data: VALID_JPEG },
  ]));
  assert.ok(await waitFor(() => comicImages(content) === 2), "sound pages render while truncated page does not");
  await letOcrSettle(content);

  const sec2 = content.querySelector("#comic-page-2");
  assert.ok(!sec2.querySelector("img"), "truncated PNG must not render as a partial image");
  assert.ok(!sec2.querySelector(".comic-page-pending"), "placeholder box removed");
  const notice = sec2.querySelector(".comic-page-error");
  assert.ok(notice, "failure notice rendered for truncated PNG");
  assert.equal(notice.getAttribute("role"), "note");
  assert.match(notice.textContent, /Page 2 could not be loaded\./);
  assert.equal(notice.querySelector("bdi").getAttribute("dir"), "auto");
  assert.equal(notice.querySelector("bdi").textContent, "page2.png");
});

// D2HTML-0411: picked local files with "#" or "?" in their names keep their full extension
// and full source name (including reading-position and bookmark keys); URLs still strip query
// and fragment components and percent-decode their filename.
test("picked files with # or ? in their name open by real extension and keep full resume keys (D2HTML-0411)", async () => {
  const prevPositions = storedData.readingPositions;
  const PrevDOMParser = globalThis.DOMParser;
  class BrowserLikeDOMParser extends DOMParser {
    parseFromString(str, type) {
      if (type === "text/html" && !/<body[\s>]/i.test(str)) {
        return super.parseFromString(`<!doctype html><html><body>${str}</body></html>`, type);
      }
      return super.parseFromString(str, type);
    }
  }
  try {
    // One viewer instance exercises every picked-file format sequentially.
    const { document, window, content } = await bootViewer("", async () => new Response("", { status: 404 }));
    globalThis.DOMParser = BrowserLikeDOMParser;

    // 1. CBZ comic with # in name routes to comic reader, not EPUB.
    await pickComic(document, window, "Series #1.cbz", cbzBytes([
      { name: "page1.jpg", data: VALID_JPEG },
    ]));
    assert.ok(await waitFor(() => comicImages(content) === 1), "Series #1.cbz opens as comic");
    assert.ok(!content.querySelector(".notice"), "Series #1.cbz must not show an error notice");
    await letOcrSettle(content);

    // 2. Text/Markdown/HTML/FB2 with # or ? in name open by their real extension, not PDF.
    const cases = [
      { name: "Notes #1.txt", body: "Alpha text line.\n", check: () => { assert.ok(!content.querySelector(".notice")); assert.match(content.textContent, /Alpha text line/); }, title: "Notes #1" },
      // The viewer test stubs marked.parse to "", so verify the Markdown section id and the absence of a PDF error.
      {
        name: "Notes #1.md",
        body: "# Heading\n\nMarkdown body.\n",
        check: () => {
          assert.ok(content.querySelector("#md-sec-0"), "Notes #1.md routes to parseMarkdown");
          assert.equal(content.querySelector(".notice h1")?.textContent, "Little or no text found");
        },
        title: "Notes #1",
      },
      { name: "Page #1.html", body: "<html><body><p>HTML body.</p></body></html>", check: () => { assert.ok(!content.querySelector(".notice")); assert.match(content.textContent, /HTML body/); }, title: "Page #1" },
      {
        name: "Book #1.fb2",
        body: `<?xml version="1.0" encoding="UTF-8"?><FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0"><body><section><p>FB2 body.</p></section></body></FictionBook>`,
        check: () => { assert.ok(!content.querySelector(".notice")); assert.match(content.textContent, /FB2 body/); },
        title: "Book #1",
      },
      { name: "What?.txt", body: "Question mark file.\n", check: () => { assert.ok(!content.querySelector(".notice")); assert.match(content.textContent, /Question mark file/); }, title: "What?" },
    ];
    for (const c of cases) {
      await pickLocalFile(document, window, c.name, c.body);
      c.check();
      assert.equal(document.getElementById("doc-title").textContent, c.title);
    }

    // 3. FileDO secret file with # in name still hits the desktop-only notice.
    await pickLocalFile(document, window, "Vault #1.fd-sec", "FDSEC");
    assert.equal(content.querySelector(".notice h1").textContent, "FileDO secret files open in the desktop app");

    // 4. Resume key matches between picked "Notes #1.txt" and URL-encoded "file:///C:/Notes%20%231.txt",
    //    and differs from "Notes #2.txt" of the same byte size.
    //    Picked file with literal "%20" keeps "%20" in its reading-position key (no URL-decoding).
    const body1 = "Same body length 1.\n";
    const body2 = "Same body length 2.\n";
    assert.equal(body1.length, body2.length);
    const bytes1 = new TextEncoder().encode(body1);
    const key1 = readerKey("Notes #1.txt", bytes1.length, "Notes #1", 1);
    const key2 = readerKey("Notes #2.txt", bytes1.length, "Notes #1", 1);
    assert.notEqual(key1, key2);
    const pctBody = "Percent literal body.\n";
    const pctBytes = new TextEncoder().encode(pctBody);
    const pctKey = readerKey("a%20b.txt", pctBytes.length, "a%20b", 1);
    storedData.readingPositions = {
      [key1]: { page: 1, frag: "", off: 300, secoff: 300, at: 1 },
      [pctKey]: { page: 1, frag: "", off: 200, secoff: 200, at: 1 },
    };

    const picked = await bootViewer("", async () => new Response("", { status: 404 }));
    await pickLocalFile(picked.document, picked.window, "Notes #1.txt", body1);
    assert.ok(await waitFor(() => picked.document.querySelector(".resume-notice")), "picked Notes #1.txt matches full-name reading-position key");

    await pickLocalFile(picked.document, picked.window, "a%20b.txt", pctBody);
    assert.ok(await waitFor(() => picked.document.querySelector(".resume-notice")), "picked a%20b.txt keeps literal %20 in key");

    const byUrl = await bootViewer(
      "?file=file%3A%2F%2F%2FC%3A%2FNotes%2520%25231.txt",
      async () => new Response(body1, { status: 200 }),
    );
    assert.ok(!byUrl.content.querySelector(".notice"));
    assert.match(byUrl.content.textContent, /Same body length 1/);
    assert.ok(await waitFor(() => byUrl.document.querySelector(".resume-notice")), "URL-encoded Notes%20%231.txt matches the same key");

    // 5. HTTP URL with query and fragment still strips them before extension lookup.
    const withQuery = await bootViewer(
      "?file=https%3A%2F%2Fbooks.test%2Fnotes.txt%3Ftoken%3Dabc%23top",
      async () => new Response("Remote query text.\n", { status: 200 }),
    );
    assert.ok(!withQuery.content.querySelector(".notice"));
    assert.match(withQuery.content.textContent, /Remote query text/);
  } finally {
    globalThis.DOMParser = PrevDOMParser;
    if (prevPositions === undefined) delete storedData.readingPositions;
    else storedData.readingPositions = prevPositions;
  }
});

test("opening a new document from a scrolled start screen resets scroll to top", async () => {
  const { document, window } = await bootViewer("", async () => new Response("", { status: 404 }));
  const scrolls = [];
  window.scrollY = 299;
  window.scrollTo = (x, y) => {
    scrolls.push([x, y]);
    window.scrollY = y;
  };
  await pickLocalFile(document, window, "book.txt", BOOK_TEXT);
  assert.match(document.getElementById("content").textContent, /bright cold day/);
  assert.ok(scrolls.length >= 1, "scroll reset ran on document load");
  assert.deepEqual(scrolls[0], [0, 0]);
  assert.equal(window.scrollY, 0);
});