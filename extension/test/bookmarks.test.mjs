// Unit and DOM tests for bookmarks.js - local per-book bookmarks (D2HTML-0222).

import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { parseHTML } from "linkedom";
import {
  bookmarkKey,
  sortBookmarks,
  nearestBookmarkPage,
  addBookmarkEntry,
  renameBookmarkEntry,
  removeBookmarkEntry,
  getBookBookmarks,
  resolveBookmarkTarget,
  suggestBookmarkLabel,
  setupReaderBookmarks,
  BOOKMARK_BOOKS_MAX,
  BOOKMARKS_PER_BOOK_MAX,
} from "../src/bookmarks.js";

test("bookmarkKey matches desktop BookmarkKey byte for byte", () => {
  // Goldens shared with internal/htmlgen/bookmarks_test.go TestBookmarkKeyGoldenValues.
  assert.equal(bookmarkKey("a.epub", 100, "Title"), "1eaeaf14054b3095");
  assert.equal(bookmarkKey("book.epub", 100, "War and Peace"), "713f60cee68f705a");
  assert.equal(bookmarkKey("1984.txt", 100, "1984"), "c68f35100f8ccb48");
});

test("bookmarkKey isolates books and refuses incomplete identity", () => {
  const a = bookmarkKey("a.epub", 100, "Title");
  assert.notEqual(a, bookmarkKey("b.epub", 100, "Title"));
  assert.notEqual(a, bookmarkKey("a.epub", 101, "Title"));
  assert.notEqual(a, bookmarkKey("a.epub", 100, "Other"));
  assert.equal(bookmarkKey("", 100, "Title"), "");
  assert.equal(bookmarkKey("a.epub", 0, "Title"), "");
  assert.equal(bookmarkKey("a.epub", 100, ""), "");
});

test("sortBookmarks orders by page then scroll offset then creation time", () => {
  const sorted = sortBookmarks([
    { id: "c", page: 3, secoff: 10, createdAt: 1 },
    { id: "b", page: 1, secoff: 400, createdAt: 2 },
    { id: "a2", page: 1, secoff: 100, createdAt: 5 },
    { id: "a1", page: 1, secoff: 100, createdAt: 3 },
  ]);
  assert.deepEqual(sorted.map((x) => x.id), ["a1", "a2", "b", "c"]);
});

test("nearestBookmarkPage maps proportionally on changed splits and clamps out of range", () => {
  assert.equal(nearestBookmarkPage({ page: 6, total: 10 }, 5), 3);
  assert.equal(nearestBookmarkPage({ page: 10, total: 10 }, 5), 5);
  assert.equal(nearestBookmarkPage({ page: 99, total: 5 }, 5), 5);
  assert.equal(nearestBookmarkPage({ page: 4, total: 8 }, 1), 1);
});

test("add, rename, remove and caps stay pure and isolated per book", () => {
  let store = {};
  store = addBookmarkEntry(store, "bookA", { id: "1", label: "Intro", page: 1, total: 5, secoff: 50 }, 10);
  store = addBookmarkEntry(store, "bookA", { id: "2", label: "Table", page: 3, total: 5, secoff: 10 }, 20);
  store = addBookmarkEntry(store, "bookB", { id: "3", label: "Other", page: 2, total: 2, secoff: 0 }, 30);

  assert.deepEqual(getBookBookmarks(store, "bookA").map((x) => x.label), ["Intro", "Table"]);
  assert.deepEqual(getBookBookmarks(store, "bookB").map((x) => x.label), ["Other"]);

  store = renameBookmarkEntry(store, "bookA", "2", "Reference table", 40);
  assert.equal(getBookBookmarks(store, "bookA")[1].label, "Reference table");

  store = removeBookmarkEntry(store, "bookA", "1", 50);
  assert.deepEqual(getBookBookmarks(store, "bookA").map((x) => x.id), ["2"]);
  assert.equal(getBookBookmarks(store, "bookB").length, 1);

  // Per-book cap drops oldest creation time.
  let capped = {};
  for (let i = 0; i < BOOKMARKS_PER_BOOK_MAX + 3; i++) {
    capped = addBookmarkEntry(capped, "big", { id: `b${i}`, label: `L${i}`, page: 1, total: 1, secoff: i, createdAt: 100 + i }, 100 + i);
  }
  assert.equal(getBookBookmarks(capped, "big").length, BOOKMARKS_PER_BOOK_MAX);

  // Cross-book cap prunes oldest untouched book.
  let many = {};
  for (let i = 0; i < BOOKMARK_BOOKS_MAX + 2; i++) {
    many = addBookmarkEntry(many, `k${i}`, { id: "x", label: "X", page: 1, total: 1 }, 1000 + i);
  }
  assert.equal(Object.keys(many).length, BOOKMARK_BOOKS_MAX);
  assert.equal(many.k0, undefined);
});

test("resolveBookmarkTarget resolves anchors and reports recovery on missing or re-split targets", () => {
  const h2 = { id: "sec-2", offsetTop: 300 };
  const sec2 = {
    id: "page-2",
    dataset: { page: "2" },
    offsetTop: 200,
    contains: (n) => n === sec2 || n === h2,
  };
  const doc = {
    querySelectorAll: (sel) => (sel === "#content section[data-page]" ? [sec2] : []),
    getElementById: (id) => (id === "sec-2" ? h2 : null),
  };

  assert.deepEqual(resolveBookmarkTarget({ page: 2, total: 2, frag: "sec-2", off: 12, secoff: 112 }, doc, 2), {
    ok: true, el: h2, off: 12,
  });
  assert.deepEqual(resolveBookmarkTarget({ page: 2, total: 2, frag: "gone", off: 12, secoff: 112 }, doc, 2), {
    ok: false, nearestPage: 2,
  });
  assert.deepEqual(resolveBookmarkTarget({ page: 8, total: 8, frag: "", off: 0, secoff: 0 }, doc, 2), {
    ok: false, nearestPage: 2,
  });
  assert.deepEqual(resolveBookmarkTarget({ page: 2, total: 6, frag: "", off: 0, secoff: 40 }, doc, 2), {
    ok: false, nearestPage: 1,
  });
});

test("setupReaderBookmarks supports add, rename, remove, recovery notice and storage failure", async () => {
  const html = `<!doctype html><html><body>
    <button id="btn-bookmarks" type="button" aria-controls="bookmarks-panel" aria-expanded="false">Bookmarks</button>
    <section id="bookmarks-panel" hidden>
      <div class="bm-head"><strong>Bookmarks</strong><button id="bookmarks-close" type="button">Close</button></div>
      <form id="bookmarks-add-form">
        <input id="bookmarks-input" type="text">
        <button id="bookmarks-add" type="submit">Add bookmark</button>
      </form>
      <p id="bookmarks-status"></p>
      <div id="bookmarks-notice" hidden></div>
      <p id="bookmarks-empty">No bookmarks in this book yet</p>
      <ol id="bookmarks-list"></ol>
    </section>
    <main id="content">
      <section data-page="1"><h2 id="h1">Opening Chapter</h2><p>First paragraph.</p></section>
      <section data-page="2"><h2 id="h2">Second Chapter</h2><p>Second paragraph.</p></section>
    </main>
  </body></html>`;
  const { document, window } = parseHTML(html);
  globalThis.document = document;
  globalThis.window = window;
  let scrolledTo = null;
  window.scrollTo = (x, y) => { scrolledTo = y; };
  window.scrollY = 0;
  window.innerHeight = 600;
  const secs = [...document.querySelectorAll("#content section[data-page]")];
  secs[0].offsetTop = 0;
  secs[1].offsetTop = 1000;
  document.getElementById("h1").offsetTop = 20;
  document.getElementById("h2").offsetTop = 1020;

  let store = {};
  let failPersist = false;
  const ctl = setupReaderBookmarks({
    translate: (_k, fb, ...args) => args.reduce((s, a, i) => s.replace(`{${i + 1}}`, String(a)), fb),
    getContext: () => ({ bookKey: "book-one", totalPages: 2, hasDoc: true }),
    ensurePageRendered: async () => {},
    getStore: () => store,
    setStore: (next) => { store = next; },
    persistStore: async () => { if (failPersist) throw new Error("QuotaExceededError"); },
  });

  // Open panel -> empty state visible, suggested label filled from nearest heading.
  document.getElementById("btn-bookmarks").click();
  assert.equal(document.getElementById("bookmarks-panel").hidden, false);
  assert.equal(document.getElementById("bookmarks-empty").hidden, false);
  assert.equal(document.getElementById("bookmarks-input").value, "Opening Chapter");

  // Add bookmark with custom label.
  document.getElementById("bookmarks-input").value = "Key passage";
  document.getElementById("bookmarks-add-form").dispatchEvent(new window.Event("submit", { cancelable: true }));
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(document.getElementById("bookmarks-empty").hidden, true);
  assert.equal(document.querySelectorAll("#bookmarks-list .bm-item").length, 1);
  assert.equal(document.querySelector(".bm-jump span").textContent, "Key passage");

  // Storage failure leaves existing bookmarks intact and shows calm message.
  failPersist = true;
  document.getElementById("bookmarks-input").value = "Unsaved";
  document.getElementById("bookmarks-add-form").dispatchEvent(new window.Event("submit", { cancelable: true }));
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(document.querySelectorAll("#bookmarks-list .bm-item").length, 1);
  assert.match(document.getElementById("bookmarks-status").textContent, /storage/i);
  failPersist = false;

  // Inline rename updates label.
  const renameBtn = [...document.querySelectorAll("#bookmarks-list button")].find((b) => b.textContent === "Rename");
  renameBtn.click();
  const editInput = document.querySelector("#bookmarks-list .bm-edit input");
  editInput.value = "Renamed passage";
  document.querySelector("#bookmarks-list .bm-edit").dispatchEvent(new window.Event("submit", { cancelable: true }));
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(document.querySelector(".bm-jump span").textContent, "Renamed passage");

  // Out-of-range bookmark triggers recovery notice with Go to nearest page and Remove.
  store = addBookmarkEntry(store, "book-one", { id: "stale", label: "Past end", page: 9, total: 9, secoff: 0 }, 999);
  ctl.refresh();
  const staleJump = [...document.querySelectorAll("#bookmarks-list .bm-jump")].find((b) => b.textContent.includes("Past end"));
  staleJump.click();
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(document.getElementById("bookmarks-notice").hidden, false);
  assert.match(document.getElementById("bookmarks-notice").textContent, /page 9/i);
  const goNearest = document.querySelector("#bookmarks-notice button.primary");
  assert.equal(goNearest.textContent, "Go to page 2");
  goNearest.click();
  await new Promise((r) => setTimeout(r, 0));
  assert.notEqual(scrolledTo, null);

  // Suggest label fallback when no headings exist.
  assert.equal(suggestBookmarkLabel(parseHTML('<main id="content"></main>').document, { scrollY: 0, innerHeight: 500 }, "Page 1"), "Page 1");
});

test("desktop bookmarksRuntime executes add, storage-error, persistence, book isolation, re-split recovery, rename and remove", () => {
  const goSrc = fs.readFileSync(path.join(import.meta.dirname, "..", "..", "internal", "htmlgen", "bookmarks.go"), "utf8");
  const m = goSrc.match(/const bookmarksRuntime = `<script id="dht-bookmarks-script">\/\/<!\[CDATA\[\r?\n([\s\S]*?)\r?\n\/\/\]\]><\/script>`/);
  assert.ok(m, "bookmarksRuntime extracted from internal/htmlgen/bookmarks.go");

  function mountDesktopPage({ bmKey, self, indexHref, idx, total, pages, storage, bodyHtml, search = "" }) {
    const words = [
      "Page {1}", "Rename", "Save", "Cancel", "Remove",
      "Bookmark saved", "Bookmark renamed", "Bookmark removed",
      "Could not save bookmark. Browser storage is full or unavailable.",
      "This bookmark's spot moved after re-conversion (saved on page {1}).",
      "Go to page {1}", "Bookmark label",
    ];
    const script = m[1]
      .replace("__BMKEY__", JSON.stringify(bmKey))
      .replace("__SELF__", JSON.stringify(self))
      .replace("__INDEX__", JSON.stringify(indexHref))
      .replace("__IDX__", String(idx))
      .replace("__TOTAL__", String(total))
      .replace("__PAGES__", JSON.stringify(pages))
      .replace("__WORDS__", JSON.stringify(words));

    const html = `<!doctype html><html><body>
      <div class="dht-navbar">
        <button id="dht-bookmarks-button" type="button" aria-controls="dht-bookmarks-panel" aria-expanded="false">Bookmarks</button>
        <section id="dht-bookmarks-panel" hidden>
          <div class="dht-bm-head"><strong>Bookmarks</strong><button id="dht-bookmarks-close" type="button">Close</button></div>
          <form id="dht-bookmarks-add-form">
            <input id="dht-bookmarks-input" type="text">
            <button id="dht-bookmarks-add" type="submit">Add bookmark</button>
          </form>
          <p id="dht-bookmarks-status"></p>
          <div id="dht-bookmarks-notice" hidden></div>
          <p id="dht-bookmarks-empty">No bookmarks in this book yet</p>
          <ol id="dht-bookmarks-list"></ol>
        </section>
      </div>
      ${bodyHtml}
    </body></html>`;
    const { document, window } = parseHTML(html);
    let scrolledTo = null;
    window.scrollTo = (_x, y) => { scrolledTo = y; };
    window.scrollY = 0;
    window.innerHeight = 600;
    Object.defineProperty(document.documentElement, "scrollHeight", { value: 2000, configurable: true });
    const loc = {
      href: `file:///C:/books/bookA/${self || "index.html"}${search}`,
      search,
      pathname: `/C:/books/bookA/${self || "index.html"}`,
      hash: "",
    };
    const fn = new Function("document", "window", "localStorage", "location", "URL", "URLSearchParams", "history", script);
    fn(document, window, storage, loc, URL, URLSearchParams, { replaceState() {} });
    return { document, window, loc, getScrolled: () => scrolledTo };
  }

  const map = new Map();
  let throwOnSet = false;
  const storage = {
    getItem: (k) => (map.has(k) ? map.get(k) : null),
    setItem: (k, v) => { if (throwOnSet) throw new Error("QuotaExceededError"); map.set(k, String(v)); },
  };

  // 1. Add bookmark on page 2 of 4 in Book A.
  const p2 = mountDesktopPage({
    bmKey: "bookA", self: "ch02.html", indexHref: "index.html", idx: 2, total: 4,
    pages: ["ch01.html", "ch02.html", "ch03.html", "ch04.html"], storage,
    bodyHtml: `<h2 id="sec-2">Chapter Two</h2><p>Body text.</p>`,
  });
  p2.document.getElementById("dht-bookmarks-button").click();
  assert.equal(p2.document.getElementById("dht-bookmarks-empty").hidden, false);
  assert.equal(p2.document.getElementById("dht-bookmarks-input").value, "Chapter Two");
  p2.document.getElementById("dht-bookmarks-input").value = "Fav passage";
  p2.document.getElementById("dht-bookmarks-add-form").dispatchEvent(new p2.window.Event("submit", { cancelable: true }));
  assert.equal(p2.document.querySelectorAll("#dht-bookmarks-list .dht-bm-item").length, 1);

  // 2. Storage error handled calmly without mutating saved list.
  throwOnSet = true;
  p2.document.getElementById("dht-bookmarks-input").value = "Should fail";
  p2.document.getElementById("dht-bookmarks-add-form").dispatchEvent(new p2.window.Event("submit", { cancelable: true }));
  assert.equal(p2.document.querySelectorAll("#dht-bookmarks-list .dht-bm-item").length, 1);
  assert.match(p2.document.getElementById("dht-bookmarks-status").textContent, /storage/i);
  throwOnSet = false;

  // 3. Reopen Book A on page 1 -> bookmark persists, clicking jumps to ch02.html?dhtbm=...#sec-2.
  const p1 = mountDesktopPage({
    bmKey: "bookA", self: "ch01.html", indexHref: "index.html", idx: 1, total: 4,
    pages: ["ch01.html", "ch02.html", "ch03.html", "ch04.html"], storage,
    bodyHtml: `<h2>Chapter One</h2>`,
  });
  p1.document.getElementById("dht-bookmarks-button").click();
  assert.equal(p1.document.querySelectorAll("#dht-bookmarks-list .dht-bm-item").length, 1);
  p1.document.querySelector(".dht-bm-jump").click();
  assert.match(p1.loc.href, /ch02\.html\?dhtbm=bm_.*#sec-2/);

  // 4. Book B isolation.
  const bookB = mountDesktopPage({
    bmKey: "bookB", self: "ch01.html", indexHref: "index.html", idx: 1, total: 2,
    pages: ["ch01.html", "ch02.html"], storage, bodyHtml: `<h2>Other</h2>`,
  });
  bookB.document.getElementById("dht-bookmarks-button").click();
  assert.equal(bookB.document.querySelectorAll("#dht-bookmarks-list .dht-bm-item").length, 0);

  // 5. Re-converted Book A with changed page split (2 pages instead of 4) -> recovery notice.
  const resplit = mountDesktopPage({
    bmKey: "bookA", self: "p1.html", indexHref: "index.html", idx: 1, total: 2,
    pages: ["p1.html", "p2.html"], storage, bodyHtml: `<h2>Resplit</h2>`,
  });
  resplit.document.getElementById("dht-bookmarks-button").click();
  resplit.document.querySelector(".dht-bm-jump").click();
  assert.equal(resplit.document.getElementById("dht-bookmarks-notice").hidden, false);
  assert.match(resplit.document.getElementById("dht-bookmarks-notice").textContent, /page 2/i);
  assert.equal(resplit.document.querySelector("#dht-bookmarks-notice button.dht-bm-primary").textContent, "Go to page 1");

  // 6. Inline rename + remove.
  const renameBtn = [...resplit.document.querySelectorAll("#dht-bookmarks-list button")].find((b) => b.textContent === "Rename");
  renameBtn.click();
  assert.equal(resplit.document.getElementById("dht-bookmarks-panel").hidden, false, "clicking Rename must keep panel open");
  const editInp = resplit.document.querySelector("#dht-bookmarks-list .dht-bm-edit input");
  editInp.value = "Updated label";
  resplit.document.querySelector("#dht-bookmarks-list .dht-bm-edit").dispatchEvent(new resplit.window.Event("submit", { cancelable: true }));
  assert.equal(resplit.document.querySelector(".dht-bm-jump span").textContent, "Updated label");

  const rmBtn = [...resplit.document.querySelectorAll("#dht-bookmarks-list button")].find((b) => b.textContent === "Remove");
  rmBtn.click();
  assert.equal(resplit.document.querySelectorAll("#dht-bookmarks-list .dht-bm-item").length, 0);
});
