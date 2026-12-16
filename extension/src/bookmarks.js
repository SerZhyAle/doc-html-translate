// bookmarks.js - local per-book bookmarks for the browser extension viewer (D2HTML-0222).
//
// Bookmarks stay local in chrome.storage.local under BOOKMARKS_KEY, completely separate
// from readingPositions ("Continue reading"). Identity uses a split-independent FNV-1a 64
// hash over (sourceName, sourceSize, originalTitle) matching internal/htmlgen.BookmarkKey.

import { fnv1a64, currentPosition } from "./reading-position.js";

const BOOKMARKS_KEY = "bookBookmarks";
const BOOKMARK_BOOKS_MAX = 100;
const BOOKMARKS_PER_BOOK_MAX = 200;
const LABEL_MAX = 140;
const FRAG_MAX = 128;

// bookmarkKey derives the split-independent document key for bookmarks, matching
// internal/htmlgen.BookmarkKey byte for byte. Returns "" when inputs are incomplete so
// an unidentifiable document never shares another book's bookmarks.
export function bookmarkKey(name, size, title) {
  if (!name || !(size > 0) || !title) return "";
  return fnv1a64(new TextEncoder().encode(`${name}\x00${size}\x00${title}`));
}

export function cleanLabel(raw, limit = LABEL_MAX) {
  const s = String(raw || "").replace(/\s+/g, " ").trim();
  if (!s) return "";
  return s.length > limit ? `${s.slice(0, limit).trim()}..` : s;
}

// sortBookmarks orders bookmarks in reading order: page ascending, then scroll offset
// inside the page ascending, tie-broken by creation time.
export function sortBookmarks(items) {
  return [...(items || [])].sort((a, b) => {
    const pa = Number(a.page) || 1;
    const pb = Number(b.page) || 1;
    if (pa !== pb) return pa - pb;
    const sa = Number.isFinite(a.secoff) ? a.secoff : (Number(a.frac) || 0);
    const sb = Number.isFinite(b.secoff) ? b.secoff : (Number(b.frac) || 0);
    if (sa !== sb) return sa - sb;
    return (Number(a.createdAt) || 0) - (Number(b.createdAt) || 0);
  });
}

// nearestBookmarkPage maps a bookmark whose target moved or points past the end of the
// book onto a valid 1-based page in 1..currentTotal.
export function nearestBookmarkPage(bm, currentTotal) {
  const maxP = currentTotal > 0 ? Math.round(currentTotal) : 1;
  const savedPage = bm && bm.page > 0 ? Math.round(bm.page) : 1;
  const savedTotal = bm && bm.total > 0 ? Math.round(bm.total) : 0;
  if (savedTotal > 1 && maxP > 1 && savedTotal !== maxP && savedPage <= savedTotal) {
    const mapped = Math.round(((savedPage - 1) / (savedTotal - 1)) * (maxP - 1)) + 1;
    return Math.min(maxP, Math.max(1, mapped));
  }
  return Math.min(maxP, Math.max(1, savedPage));
}

export function getBookBookmarks(store, key) {
  if (!key || !store || typeof store !== "object") return [];
  const rec = store[key];
  if (!rec || !Array.isArray(rec.items)) return [];
  return sortBookmarks(rec.items.filter((x) => x && typeof x === "object" && typeof x.id === "string" && x.id));
}

function pruneBookStore(store) {
  const entries = Object.entries(store || {}).filter(([, v]) => v && typeof v === "object" && Array.isArray(v.items) && v.items.length > 0);
  if (entries.length <= BOOKMARK_BOOKS_MAX) return Object.fromEntries(entries);
  entries.sort((a, b) => (b[1].at || 0) - (a[1].at || 0));
  return Object.fromEntries(entries.slice(0, BOOKMARK_BOOKS_MAX));
}

export function addBookmarkEntry(store, key, entry, now) {
  if (!key || !entry || !entry.id) return pruneBookStore(store);
  const next = { ...(store || {}) };
  const existing = getBookBookmarks(store, key);
  const item = {
    id: String(entry.id),
    label: cleanLabel(entry.label, LABEL_MAX),
    page: Math.max(1, Math.round(Number(entry.page) || 1)),
    total: Math.max(1, Math.round(Number(entry.total) || 1)),
    frag: typeof entry.frag === "string" ? entry.frag.slice(0, FRAG_MAX) : "",
    off: Math.max(0, Math.round(Number(entry.off) || 0)),
    secoff: Math.max(0, Math.round(Number(entry.secoff) || 0)),
    frac: typeof entry.frac === "number" && Number.isFinite(entry.frac) ? Math.min(1, Math.max(0, entry.frac)) : 0,
    createdAt: Number(entry.createdAt) || now,
  };
  let items = sortBookmarks([...existing, item]);
  if (items.length > BOOKMARKS_PER_BOOK_MAX) {
    // Drop the oldest by createdAt when over the per-book cap.
    const oldest = [...items].sort((a, b) => (a.createdAt || 0) - (b.createdAt || 0))[0];
    items = items.filter((x) => x.id !== oldest.id);
  }
  next[key] = { at: now, items };
  return pruneBookStore(next);
}

export function renameBookmarkEntry(store, key, id, newLabel, now) {
  const cleaned = cleanLabel(newLabel, LABEL_MAX);
  if (!key || !id || !cleaned) return pruneBookStore(store);
  const existing = getBookBookmarks(store, key);
  let changed = false;
  const items = existing.map((x) => {
    if (x.id !== id) return x;
    changed = true;
    return { ...x, label: cleaned };
  });
  if (!changed) return pruneBookStore(store);
  const next = { ...(store || {}), [key]: { at: now, items: sortBookmarks(items) } };
  return pruneBookStore(next);
}

export function removeBookmarkEntry(store, key, id, now) {
  if (!key || !id) return pruneBookStore(store);
  const existing = getBookBookmarks(store, key);
  const items = existing.filter((x) => x.id !== id);
  const next = { ...(store || {}) };
  if (items.length === 0) delete next[key];
  else next[key] = { at: now, items };
  return pruneBookStore(next);
}

export function captureBookmarkPosition(doc, win, totalPages) {
  const pos = currentPosition(doc, win);
  if (!pos) return null;
  let secHeight = 0;
  for (const s of doc.querySelectorAll("#content section[data-page]")) {
    if (Number(s.dataset.page) === pos.page) {
      secHeight = Number(s.offsetHeight) || 0;
      break;
    }
  }
  const frac = secHeight > 0 ? Math.min(1, Math.max(0, pos.secoff / secHeight)) : 0;
  return {
    page: pos.page,
    total: totalPages > 0 ? Math.round(totalPages) : 1,
    frag: pos.frag,
    off: pos.off,
    secoff: pos.secoff,
    frac,
  };
}

// resolveBookmarkTarget resolves a saved bookmark onto the currently rendered document.
// Returns { ok: true, el, off } when the saved spot is valid, or { ok: false, nearestPage }
// when the saved page is past the end of the book, its section is absent, or pagination/anchors
// shifted after re-conversion.
export function resolveBookmarkTarget(bm, doc, currentTotal) {
  const nearestPage = nearestBookmarkPage(bm, currentTotal);
  if (!bm || !(bm.page >= 1) || !(currentTotal > 0) || bm.page > currentTotal) {
    return { ok: false, nearestPage };
  }
  let sec = null;
  for (const s of doc.querySelectorAll("#content section[data-page]")) {
    if (Number(s.dataset.page) === bm.page) { sec = s; break; }
  }
  if (!sec) return { ok: false, nearestPage };

  const sameTotal = !(bm.total > 0 && bm.total !== currentTotal);
  if (bm.frag) {
    const f = doc.getElementById(bm.frag);
    if (f && sec.contains(f)) {
      return { ok: true, el: f, off: Math.max(0, Math.round(bm.off || 0)) };
    }
    return { ok: false, nearestPage };
  }
  if (!sameTotal) {
    return { ok: false, nearestPage };
  }
  return { ok: true, el: sec, off: Math.max(0, Math.round(bm.secoff || 0)) };
}

export function suggestBookmarkLabel(doc, win, fallbackLabel) {
  const content = doc.getElementById("content");
  if (!content) return fallbackLabel;
  const vh = Number(win.innerHeight) > 0 ? win.innerHeight : 0;
  const line = (win.scrollY || 0) + vh / 3;
  let bestHeading = "";
  for (const h of content.querySelectorAll("h1,h2,h3,h4,h5,h6")) {
    const txt = cleanLabel(h.textContent, 80);
    if (!txt) continue;
    const top = typeof h.offsetTop === "number" ? h.offsetTop : 0;
    if (top <= line) bestHeading = txt;
    else if (bestHeading) break;
  }
  if (bestHeading) return bestHeading;
  for (const b of content.querySelectorAll("p,li,blockquote,figcaption")) {
    if (b.classList && b.classList.contains("page-label")) continue;
    const rect = typeof b.getBoundingClientRect === "function" ? b.getBoundingClientRect() : null;
    if (rect && rect.bottom < 0) continue;
    const snip = cleanLabel(b.textContent, 60);
    if (snip) return snip;
  }
  return fallbackLabel;
}

export function setupReaderBookmarks({
  translate,
  getContext,
  ensurePageRendered,
  getStore,
  setStore,
  persistStore,
}) {
  const $ = (id) => document.getElementById(id);
  const button = $("btn-bookmarks");
  const panel = $("bookmarks-panel");
  const closeBtn = $("bookmarks-close");
  const addForm = $("bookmarks-add-form");
  const addInput = $("bookmarks-input");
  const statusEl = $("bookmarks-status");
  const noticeEl = $("bookmarks-notice");
  const emptyEl = $("bookmarks-empty");
  const listEl = $("bookmarks-list");
  if (!button || !panel || !listEl) return { reset() {}, refresh() {} };

  const tr = (key, fallback, ...args) => translate(key, fallback, ...args);
  let editingId = null;

  function setStatus(msg) {
    if (statusEl) statusEl.textContent = msg || "";
  }
  function clearNotice() {
    if (!noticeEl) return;
    noticeEl.hidden = true;
    noticeEl.replaceChildren();
  }
  function currentSuggestion() {
    const { totalPages } = getContext();
    const pos = currentPosition(document, window);
    const page = pos ? pos.page : (totalPages > 0 ? 1 : 1);
    return suggestBookmarkLabel(document, window, tr("vBookmarkPage", "Page {1}", page));
  }
  async function commitStore(nextStore) {
    try {
      await persistStore(nextStore);
      setStore(nextStore);
      return true;
    } catch {
      setStatus(tr("vBookmarkStorageError", "Could not save bookmark. Browser storage is full or unavailable."));
      return false;
    }
  }
  function scrollToResolved(target) {
    const vh = Number(window.innerHeight) > 0 ? window.innerHeight : 0;
    window.scrollTo(0, Math.max(0, (target.el.offsetTop || 0) + target.off - vh / 3));
  }
  function showRecovery(bm, nearestPage) {
    if (!noticeEl) return;
    noticeEl.replaceChildren();
    const msg = document.createElement("span");
    msg.textContent = tr("vBookmarkMoved", "This bookmark's spot moved after re-conversion (saved on page {1}).", bm.page || 1);
    const actions = document.createElement("div");
    actions.className = "bm-notice-actions";
    const goBtn = document.createElement("button");
    goBtn.type = "button";
    goBtn.className = "uk-btn primary";
    goBtn.textContent = tr("vBookmarkGoNearest", "Go to page {1}", nearestPage);
    goBtn.addEventListener("click", async () => {
      clearNotice();
      await ensurePageRendered(nearestPage);
      let sec = null;
      for (const s of document.querySelectorAll("#content section[data-page]")) {
        if (Number(s.dataset.page) === nearestPage) { sec = s; break; }
      }
      if (sec) {
        const vh = Number(window.innerHeight) > 0 ? window.innerHeight : 0;
        const off = bm.secoff > 0 ? bm.secoff : 0;
        window.scrollTo(0, Math.max(0, (sec.offsetTop || 0) + off - vh / 3));
      }
      setOpen(false, false);
    });
    const rmBtn = document.createElement("button");
    rmBtn.type = "button";
    rmBtn.className = "uk-btn";
    rmBtn.textContent = tr("vBookmarkRemove", "Remove");
    rmBtn.addEventListener("click", async () => {
      const { bookKey } = getContext();
      const next = removeBookmarkEntry(getStore(), bookKey, bm.id, Date.now());
      if (await commitStore(next)) {
        clearNotice();
        setStatus(tr("vBookmarkRemoved", "Bookmark removed"));
        render();
      }
    });
    actions.append(goBtn, rmBtn);
    noticeEl.append(msg, actions);
    noticeEl.hidden = false;
    goBtn.focus();
  }
  async function jumpTo(bm) {
    clearNotice();
    const { totalPages } = getContext();
    if (bm.page >= 1 && bm.page <= totalPages) {
      await ensurePageRendered(bm.page);
    }
    const resolved = resolveBookmarkTarget(bm, document, totalPages);
    if (resolved.ok) {
      scrollToResolved(resolved);
      setOpen(false, false);
      return;
    }
    showRecovery(bm, resolved.nearestPage);
  }
  function render() {
    const { bookKey, hasDoc } = getContext();
    if (addForm) addForm.hidden = !hasDoc || !bookKey;
    const items = getBookBookmarks(getStore(), bookKey);
    listEl.replaceChildren();
    if (emptyEl) emptyEl.hidden = items.length > 0;
    for (const bm of items) {
      const li = document.createElement("li");
      li.className = "bm-item";
      if (editingId === bm.id) {
        const form = document.createElement("form");
        form.className = "bm-edit";
        const inp = document.createElement("input");
        inp.type = "text";
        inp.className = "uk-input";
        inp.maxLength = LABEL_MAX;
        inp.value = bm.label || tr("vBookmarkPage", "Page {1}", bm.page || 1);
        inp.setAttribute("aria-label", tr("vBookmarkLabel", "Bookmark label"));
        const saveBtn = document.createElement("button");
        saveBtn.type = "submit";
        saveBtn.className = "uk-btn primary";
        saveBtn.textContent = tr("vBookmarkSave", "Save");
        const cancelBtn = document.createElement("button");
        cancelBtn.type = "button";
        cancelBtn.className = "uk-btn";
        cancelBtn.textContent = tr("vBookmarkCancel", "Cancel");
        cancelBtn.addEventListener("click", () => { editingId = null; render(); });
        form.addEventListener("submit", async (e) => {
          e.preventDefault();
          const cleaned = cleanLabel(inp.value, LABEL_MAX);
          if (!cleaned) return;
          const next = renameBookmarkEntry(getStore(), bookKey, bm.id, cleaned, Date.now());
          if (await commitStore(next)) {
            editingId = null;
            setStatus(tr("vBookmarkRenamed", "Bookmark renamed"));
            render();
          }
        });
        inp.addEventListener("keydown", (e) => {
          if (e.key === "Escape") {
            e.stopPropagation();
            editingId = null;
            render();
          }
        });
        form.append(inp, saveBtn, cancelBtn);
        li.append(form);
        listEl.append(li);
        inp.focus();
        if (typeof inp.select === "function") inp.select();
        continue;
      }
      const jumpBtn = document.createElement("button");
      jumpBtn.type = "button";
      jumpBtn.className = "bm-jump";
      const lbl = document.createElement("span");
      lbl.textContent = bm.label || tr("vBookmarkPage", "Page {1}", bm.page || 1);
      const meta = document.createElement("span");
      meta.className = "bm-meta";
      meta.textContent = tr("vBookmarkPage", "Page {1}", bm.page || 1);
      jumpBtn.append(lbl, meta);
      jumpBtn.addEventListener("click", () => { jumpTo(bm); });

      const actions = document.createElement("div");
      actions.className = "bm-actions";
      const renameBtn = document.createElement("button");
      renameBtn.type = "button";
      renameBtn.className = "uk-btn";
      renameBtn.textContent = tr("vBookmarkRename", "Rename");
      renameBtn.addEventListener("click", () => {
        editingId = bm.id;
        clearNotice();
        render();
      });
      const removeBtn = document.createElement("button");
      removeBtn.type = "button";
      removeBtn.className = "uk-btn";
      removeBtn.textContent = tr("vBookmarkRemove", "Remove");
      removeBtn.addEventListener("click", async () => {
        const next = removeBookmarkEntry(getStore(), bookKey, bm.id, Date.now());
        if (await commitStore(next)) {
          if (editingId === bm.id) editingId = null;
          setStatus(tr("vBookmarkRemoved", "Bookmark removed"));
          render();
        }
      });
      actions.append(renameBtn, removeBtn);
      li.append(jumpBtn, actions);
      listEl.append(li);
    }
  }
  function setOpen(open, focus) {
    panel.hidden = !open;
    button.setAttribute("aria-expanded", open ? "true" : "false");
    if (open) {
      editingId = null;
      clearNotice();
      setStatus("");
      const { bookKey, hasDoc } = getContext();
      if (addForm) addForm.hidden = !hasDoc || !bookKey;
      if (hasDoc && bookKey && addInput) addInput.value = currentSuggestion();
      render();
      if (focus) {
        if (hasDoc && bookKey && addInput) addInput.focus();
        else if (closeBtn) closeBtn.focus();
      }
    } else if (focus) {
      button.focus();
    }
  }

  if (addForm) {
    addForm.addEventListener("submit", async (e) => {
      e.preventDefault();
      clearNotice();
      const { bookKey, totalPages, hasDoc } = getContext();
      if (!hasDoc || !bookKey) return;
      const pos = captureBookmarkPosition(document, window, totalPages);
      if (!pos) return;
      const label = cleanLabel(addInput ? addInput.value : "", LABEL_MAX) || currentSuggestion();
      const now = Date.now();
      const entry = {
        id: `bm_${now}_${Math.floor(Math.random() * 100000)}`,
        label,
        ...pos,
        createdAt: now,
      };
      const next = addBookmarkEntry(getStore(), bookKey, entry, now);
      if (await commitStore(next)) {
        setStatus(tr("vBookmarkSaved", "Bookmark saved"));
        if (addInput) addInput.value = currentSuggestion();
        render();
      }
    });
  }
  button.addEventListener("click", () => setOpen(panel.hidden, true));
  if (closeBtn) closeBtn.addEventListener("click", () => setOpen(false, true));
  panel.addEventListener("click", (e) => e.stopPropagation());
  document.addEventListener("keydown", (e) => {
    if (e.key === "Escape" && !panel.hidden) {
      if (editingId) { editingId = null; render(); return; }
      setOpen(false, true);
    }
  });
  document.addEventListener("click", (e) => {
    if (!panel.hidden && e.target && e.target.isConnected && !panel.contains(e.target) && !button.contains(e.target)) {
      setOpen(false, false);
    }
  });

  return {
    reset() {
      editingId = null;
      clearNotice();
      setStatus("");
      listEl.replaceChildren();
      if (emptyEl) emptyEl.hidden = false;
      panel.hidden = true;
      button.setAttribute("aria-expanded", "false");
    },
    refresh() {
      if (!panel.hidden) render();
    },
  };
}

export { BOOKMARKS_KEY, BOOKMARK_BOOKS_MAX, BOOKMARKS_PER_BOOK_MAX };
