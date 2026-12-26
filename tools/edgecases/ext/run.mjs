// Edge-case release run of the packaged extension (D2HTML-0390, cases X01-X13).
//
//   node run.mjs --pkg <package dir> --old <previous package dir> --out <dir> [X01 X07 ..]
//
// It records what each case showed - notices, status line, page errors, storage, screenshots - in
// <out>/<case>.json. It judges nothing: the verdict is read from the records. Run it on a test
// machine only: X10 allocates hundreds of megabytes.
import { chromium } from "playwright-core";
import { createServer } from "node:http";
import { cpSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { pathToFileURL } from "node:url";
import { epub, pdf, png, zip } from "./fixtures.mjs";

const args = process.argv.slice(2);
const opt = (name, fallback) => { const i = args.indexOf(name); if (i < 0) return fallback; const v = args[i + 1]; args.splice(i, 2); return v; };
const PKG = resolve(opt("--pkg", "package"));
const OLD = resolve(opt("--old", "old"));
const OUT = resolve(opt("--out", "out"));
const WORK = join(OUT, "work");
const DOCS = join(WORK, "docs");
mkdirSync(DOCS, { recursive: true });

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const file = (name, data) => { const p = join(DOCS, name); writeFileSync(p, data); return p; };

// ---- the local site --------------------------------------------------------
const site = new Map();
const server = createServer((req, res) => {
  const hit = site.get(decodeURIComponent(req.url.split("?")[0]));
  if (!hit) { res.writeHead(404); res.end("no"); return; }
  res.writeHead(200, { "content-type": hit.type });
  res.end(hit.body);
});
await new Promise((ok) => server.listen(0, "127.0.0.1", ok));
const BASE = `http://127.0.0.1:${server.address().port}`;

// ---- the browser -----------------------------------------------------------
let rec;
function save() { writeFileSync(join(OUT, `${rec.id}.json`), JSON.stringify(rec, null, 1)); }
function note(step, data) { rec.steps.push({ step, ...data }); save(); console.log(rec.id, step, JSON.stringify(data).slice(0, 700)); }

function watch(page) {
  page.on("pageerror", (e) => { rec.errors.push(`pageerror ${page.url().slice(-40)}: ${e.message}`); });
  page.on("crash", () => { rec.errors.push(`CRASH ${page.url().slice(-60)}`); });
  page.on("console", (m) => { if (m.type() === "error" || m.type() === "warning") rec.console.push(m.text().slice(0, 300)); });
}

async function launch(name, { pkg = PKG, extra = [], context = {}, fresh = true } = {}) {
  const profile = join(WORK, `profile-${name}`);
  if (fresh) rmSync(profile, { recursive: true, force: true });
  const ctx = await chromium.launchPersistentContext(profile, {
    // CHROME names an unpacked Chromium when Playwright's own download is not usable.
    ...(process.env.CHROME ? { executablePath: process.env.CHROME } : { channel: "chromium" }),
    headless: true,
    viewport: { width: 1280, height: 800 },
    locale: "en-US",
    args: [`--disable-extensions-except=${pkg}`, `--load-extension=${pkg}`, "--lang=en-US", ...extra],
    ...context,
  });
  ctx.on("page", watch);
  ctx.pages().forEach(watch);
  const sw = ctx.serviceWorkers()[0] || await ctx.waitForEvent("serviceworker", { timeout: 30000 });
  const id = sw.url().split("/")[2];
  await sleep(1500);
  return { ctx, id, url: (p) => `chrome-extension://${id}/${p}` };
}

async function newPage(b, path) {
  const page = await b.ctx.newPage();
  if (path) await page.goto(path.startsWith("src/") ? b.url(path) : path, { waitUntil: "load" }).catch((e) => note("goto failed", { path, error: e.message.split("\n")[0] }));
  return page;
}

const observe = (page) => page.evaluate(() => {
  const txt = (e) => (e ? e.innerText.replace(/\s+/g, " ").trim() : "");
  const st = document.getElementById("status");
  return {
    title: document.title.slice(0, 200),
    lang: document.documentElement.lang,
    status: txt(document.getElementById("status-text")),
    statusShown: st ? !st.classList.contains("done") : null,
    notices: [...document.querySelectorAll(".uk-notice, .notice")].map((n) => txt(n).slice(0, 400)),
    sections: document.querySelectorAll("#content section").length,
    text: txt(document.getElementById("content")).slice(0, 300),
    plates: document.querySelectorAll(".ocr-plate").length,
  };
}).catch((e) => ({ unreadable: e.message.split("\n")[0] }));

// settle waits for a document, a notice or a finished status line.
async function settle(page, timeout = 30000) {
  const start = Date.now();
  await page.waitForFunction(() => {
    const c = document.getElementById("content");
    return c && (c.querySelector("section, .uk-notice, .ocr-overlay, img") || document.querySelector("#content ~ .uk-notice"));
  }, null, { timeout }).catch(() => {});
  await sleep(2000);
  return { ...(await observe(page)), seconds: Math.round((Date.now() - start) / 100) / 10 };
}

// pick opens a file through the viewer's own picker button.
async function pick(page, path) {
  const chooser = page.waitForEvent("filechooser", { timeout: 15000 });
  await page.locator("#content button").first().click();
  await (await chooser).setFiles(path);
}

async function openPicked(b, path, timeout) {
  const page = await newPage(b, "src/viewer.html");
  await page.locator("#content button").first().waitFor({ timeout: 15000 });
  await pick(page, path);
  return { page, seen: await settle(page, timeout) };
}

const shot = (page, name) => page.screenshot({ path: join(OUT, `${rec.id}-${name}.png`) }).catch(() => {});
const storage = (page) => page.evaluate(() => chrome.storage.local.get(null));

// developer runs one chrome.developerPrivate call on the extensions page.
async function developer(b, update) {
  const page = await b.ctx.newPage();
  await page.goto("chrome://extensions/");
  // An unpacked extension stays off after a reload unless developer mode is on.
  await page.evaluate(() => new Promise((ok) => chrome.developerPrivate.updateProfileConfiguration({ inDeveloperMode: true }, ok)));
  await page.evaluate((u) => new Promise((ok, no) => chrome.developerPrivate.updateExtensionConfiguration(u, () => (chrome.runtime.lastError ? no(new Error(chrome.runtime.lastError.message)) : ok()))), { extensionId: b.id, ...update });
  await sleep(2500);
  await page.close();
}

// worker returns a live service worker: after a stop the list still holds the dead one.
async function worker(b) {
  for (const sw of [...b.ctx.serviceWorkers()].reverse()) {
    try { await sw.evaluate(() => 1); return sw; } catch { /* stopped */ }
  }
  const next = b.ctx.waitForEvent("serviceworker", { timeout: 15000 });
  const wake = await b.ctx.newPage();
  await wake.goto(b.url("src/popup.html"));
  await wake.evaluate(() => chrome.runtime.sendMessage({ dht: "badge", t: "reset" })).catch(() => {});
  const sw = await next.catch(() => b.ctx.serviceWorkers().at(-1));
  await wake.close();
  return sw;
}

// textPicture renders words to a PNG with the browser itself.
async function textPicture(b, words) {
  const page = await b.ctx.newPage();
  await page.setViewportSize({ width: 900, height: 500 });
  await page.setContent(`<body style="margin:0;background:#fff;font:44px Arial;padding:40px;line-height:1.5">${words}</body>`);
  const buf = await page.screenshot();
  await page.close();
  return buf;
}

async function ocrSite(b, count) {
  let imgs = "";
  for (let i = 1; i <= count; i++) {
    site.set(`/p${i}.png`, { type: "image/png", body: await textPicture(b, `Picture number ${i}.<br>The quick brown fox jumps over the lazy dog and keeps running through the quiet forest until the evening comes.`) });
    imgs += `<img src="/p${i}.png" width="900" height="500"><br>`;
  }
  site.set("/pictures.html", { type: "text/html", body: `<!doctype html><title>pictures</title>${imgs}` });
}

// startPageOcr fires the context-menu entry the way the browser would.
async function startPageOcr(b, page) {
  for (let attempt = 1; ; attempt++) {
    const sw = await worker(b);
    try {
      await sw.evaluate(async (url) => {
        const [tab] = await chrome.tabs.query({ url });
        chrome.contextMenus.onClicked.dispatch({ menuItemId: "ocr-page", pageUrl: url }, tab);
      }, page.url());
      return;
    } catch (e) {
      if (attempt === 5) { note("menu entry not fired", { error: e.message.split("\n")[0] }); return; }
      await sleep(3000);
    }
  }
}

const bar = (page) => page.evaluate(() => {
  const s = document.querySelector(".dht-ocr-status");
  return { bar: s ? s.textContent : null, buttons: [...document.querySelectorAll(".dht-ocr-actions button")].filter((x) => !x.hidden).map((x) => x.textContent.trim()), plates: document.querySelectorAll(".dht-ocr-layer .ocr-plate").length };
});

async function waitBar(page, pattern, timeout = 90000) {
  const start = Date.now();
  let last = await bar(page);
  while (Date.now() - start < timeout && !(last.bar && pattern.test(last.bar))) { await sleep(1000); last = await bar(page); }
  return last;
}

async function downloadRow(page, name) {
  await page.locator("#tab-ocr").click();
  const row = page.locator("#ocr-langs .ocr-lang").filter({ hasText: name });
  await row.waitFor({ timeout: 15000 });
  return row;
}

const models = (page) => page.evaluate(() => new Promise((ok) => {
  const r = indexedDB.open("keyval-store");
  r.onupgradeneeded = () => r.result.createObjectStore("keyval");
  r.onsuccess = () => {
    const q = r.result.transaction("keyval").objectStore("keyval").getAllKeys();
    q.onsuccess = () => { r.result.close(); ok(q.result.map(String)); };
  };
}));

// The settings open on the Image OCR page after an install, so General is chosen by hand.
const general = async (page) => { await page.locator("#tab-general").click(); await sleep(400); };

// ---- the cases -------------------------------------------------------------
const cases = {};

// X02f: the page run is asked for on a page the extension may not read (a local page, file access off).
cases.X02f = async () => {
  const b = await launch("x02f");
  file("local-picture.png", await textPicture(b, "A local page with one picture to read"));
  const html = file("local-page.html", '<!doctype html><title>local</title><img src="local-picture.png" width="900" height="500">');
  await developer(b, { fileAccess: false });
  const page = await newPage(b, pathToFileURL(html).href);
  await page.bringToFront();
  const sw = await worker(b);
  await sw.evaluate(async (url) => {
    const [tab] = await chrome.tabs.query({ active: true, lastFocusedWindow: true });
    chrome.contextMenus.onClicked.dispatch({ menuItemId: "ocr-page", pageUrl: url }, tab);
  }, page.url());
  await sleep(8000);
  const badge = await sw.evaluate(async (url) => {
    const [tab] = await chrome.tabs.query({ active: true, lastFocusedWindow: true });
    return { url: tab.url ?? null, text: await chrome.action.getBadgeText({ tabId: tab.id }), title: await chrome.action.getTitle({ tabId: tab.id }) };
  }, page.url());
  note("page OCR asked for on a local page, file access off", { ...(await bar(page)), badge, visible: (await page.locator("body").innerText()).slice(0, 200) });
  await shot(page, "local");
  await b.ctx.close();
};

cases.X01 = async () => {
  const b = await launch("x01");
  const doc = file("local.pdf", pdf(3));
  const pic = file("local.png", await textPicture(b, "Local picture"));
  const url = pathToFileURL(doc).href;
  const probe = await newPage(b, "src/options.html");
  note("file access as installed", { allowed: await probe.evaluate(() => new Promise((ok) => chrome.extension.isAllowedFileSchemeAccess(ok))) });
  await probe.close();
  await developer(b, { fileAccess: false });
  const p = await newPage(b, "src/options.html");
  note("file access after switching off", { allowed: await p.evaluate(() => new Promise((ok) => chrome.extension.isAllowedFileSchemeAccess(ok))) });
  const v = await newPage(b, `src/viewer.html?file=${encodeURIComponent(url)}`);
  note("viewer with a file URL", await settle(v));
  await shot(v, "viewer");
  const o = await newPage(b, `src/ocr.html?src=${encodeURIComponent(pathToFileURL(pic).href)}`);
  await sleep(4000);
  note("image OCR page with a file URL", { text: (await o.locator("body").innerText()).replace(/\s+/g, " ").slice(0, 500) });
  await shot(o, "ocr");
  note("picker still works", (await openPicked(b, doc)).seen);
  await b.ctx.close();
};

cases.X02 = async () => {
  const b = await launch("x02");
  await ocrSite(b, 6);
  const page = await newPage(b, `${BASE}/pictures.html`);
  await startPageOcr(b, page);
  note("run started", await waitBar(page, /\d/, 60000));
  await developer(b, { hostAccess: "ON_CLICK" });
  await page.bringToFront();
  note("2 s after site access removed", await bar(page));
  await sleep(45000);
  note("47 s after", await bar(page));
  await shot(page, "removed-mid-run");
  const p2 = await newPage(b, `${BASE}/pictures.html?again`);
  await startPageOcr(b, p2);
  await sleep(8000);
  note("run started with no site access", await bar(p2));
  await shot(p2, "refused");
  const v = await newPage(b, `src/viewer.html?file=${encodeURIComponent(`${BASE}/p1.png`)}`);
  note("viewer on a site without access", await settle(v));
  const o = await newPage(b, `src/ocr.html?src=${encodeURIComponent(`${BASE}/p1.png`)}`);
  await sleep(8000);
  note("image OCR page on a site without access", { text: (await o.locator("body").innerText()).replace(/\s+/g, " ").slice(0, 400) });
  await b.ctx.close();
};

cases.X03 = async () => {
  const b = await launch("x03");
  let mode = "truncate";
  let hits = 0;
  await b.ctx.route(/tessdata\.projectnaptha\.com/, async (route) => {
    hits++;
    if (mode === "abort") return route.abort("internetdisconnected");
    if (mode === "truncate") {
      const real = await route.fetch();
      const body = await real.body();
      return route.fulfill({ status: 200, contentType: "application/gzip", body: body.subarray(0, Math.floor(body.length / 2)) });
    }
    return route.continue();
  });
  const page = await newPage(b, "src/options.html");
  for (const step of ["truncate", "abort", "open"]) {
    mode = step;
    if (step === "abort") await page.reload();
    const row = await downloadRow(page, /German|Deutsch/);
    const err = page.locator(".ocr-error");
    await ((await err.count()) ? err.locator("button") : row.locator("button")).click();
    await sleep(step === "open" ? 20000 : 12000);
    note(`download, network=${step}`, { hits, models: await models(page), error: (await err.allInnerTexts()).join(" "), row: (await row.innerText()).replace(/\s+/g, " ") });
    await shot(page, step);
  }
  await b.ctx.close();
};

cases.X04 = async () => {
  const b = await launch("x04", { extra: ["--host-resolver-rules=MAP * ~NOTFOUND , EXCLUDE 127.0.0.1"] });
  const doc = file("offline.epub", epub({ title: "Offline book" }));
  note("local EPUB, no network", (await openPicked(b, doc)).seen);
  const v = await newPage(b, `src/viewer.html?file=${encodeURIComponent(pathToFileURL(file("offline.pdf", pdf(3))).href)}`);
  note("local PDF by file URL, no network", await settle(v));
  const pic = file("offline.png", await textPicture(b, "Offline words are read here"));
  note("local picture OCR (English), no network", (await openPicked(b, pic, 60000)).seen);
  const w = await newPage(b, `src/viewer.html?file=${encodeURIComponent("https://example.com/book.pdf")}`);
  note("web document, no network", await settle(w));
  await shot(w, "web");
  const page = await newPage(b, "src/options.html");
  const row = await downloadRow(page, /German|Deutsch/);
  await row.locator("button").click();
  await sleep(15000);
  note("language download, no network", { error: (await page.locator(".ocr-error").allInnerTexts()).join(" "), models: await models(page) });
  await shot(page, "download");
  await b.ctx.close();
};

cases.X05 = async () => {
  const b = await launch("x05");
  const page = await newPage(b, "src/options.html");
  const filled = await page.evaluate(async () => {
    let size = 1 << 20;
    let n = 0;
    while (size >= 1) {
      try { await chrome.storage.local.set({ [`junk${n++}`]: "x".repeat(size) }); } catch { size = Math.floor(size / 2); }
    }
    return { bytes: await chrome.storage.local.getBytesInUse(null), quota: chrome.storage.local.QUOTA_BYTES };
  });
  note("storage filled", filled);
  const doc = file("full.pdf", pdf(20));
  const { page: v, seen } = await openPicked(b, doc);
  note("document opens with storage full", seen);
  await v.selectOption("#sel-theme", "sepia").catch((e) => note("theme", { error: e.message.split("\n")[0] }));
  await v.evaluate(() => window.scrollTo(0, document.body.scrollHeight / 2));
  await sleep(6000);
  const stored = await storage(v);
  note("theme changed and scrolled", { ...(await observe(v)), savedPrefs: stored.viewerPrefs ?? null, savedPositions: stored.readingPositions ?? null });
  await shot(v, "viewer");
  await page.reload();
  await sleep(1500);
  await general(page);
  const before = (await storage(page)).options ?? null;
  await page.locator("#enabled").click();
  await sleep(2000);
  note("option switched on the options page", { checked: await page.locator("#enabled").isChecked(), before, after: (await storage(page)).options ?? null, savedMarks: await page.locator(".saved").allInnerTexts(), notices: await page.locator(".uk-notice:visible").allInnerTexts() });
  await shot(page, "options");
  await b.ctx.close();
};

const uiPages = async (b, label) => {
  for (const path of ["src/viewer.html", "src/options.html", "src/popup.html"]) {
    const page = await newPage(b, path);
    await sleep(2000);
    note(`${label}: ${path}`, { text: (await page.locator("body").innerText()).replace(/\s+/g, " ").slice(0, 200), errorsSoFar: rec.errors.length, hidden: await page.evaluate(() => getComputedStyle(document.body).visibility + " " + getComputedStyle(document.documentElement).visibility) });
    await shot(page, `${label}-${path.split("/")[1].split(".")[0]}`);
    await page.close();
  }
};

cases.X06 = async () => {
  const b = await launch("x06");
  const doc = file("settings.epub", epub({ title: "Settings book" }));
  const bad = {
    "text instead of objects": { options: "garbage", viewerPrefs: "garbage", readingPositions: "x", bookmarks: "x", uiState: "x", uiLang: "zz", lastRun: "x" },
    "wrong types inside": { options: { enabledByDefault: "yes", disabledHosts: "abc", allowedHosts: 7, theme: 123, ocrLang: 5, sourceLang: {}, chromeTheme: [], uiSize: {}, textSize: 9, siteMode: 5, ocrImages: "no" }, viewerPrefs: { size: "big", family: {}, theme: 5, leading: {}, width: [], barCollapsed: "x" }, readingPositions: [1, 2], bookmarks: [1], uiState: { page: 7, groups: "x", scroll: 3 }, uiLang: 123 },
    nulls: { options: null, viewerPrefs: null, readingPositions: null, bookmarks: null, uiState: null, uiLang: null },
  };
  for (const [label, value] of Object.entries(bad)) {
    const seed = await newPage(b, "src/options.html");
    await seed.evaluate(async (v) => { await chrome.storage.local.clear(); await chrome.storage.local.set(v); }, value);
    await seed.close();
    await sleep(1000);
    await uiPages(b, label.replace(/ /g, "-"));
    const { page, seen } = await openPicked(b, doc);
    note(`${label}: document`, { ...seen, errorsSoFar: rec.errors.length });
    await page.close();
  }
  await b.ctx.close();

  // Settings left by the previous release, after an update in place (same folder, same profile).
  const live = join(WORK, "live");
  rmSync(live, { recursive: true, force: true });
  cpSync(OLD, live, { recursive: true });
  const stamp = (v) => { const p = join(live, "manifest.json"); const m = JSON.parse(readFileSync(p, "utf8")); m.version = v; writeFileSync(p, JSON.stringify(m)); };
  stamp("26.1222.1236");
  const a = await launch("x06u", { pkg: live });
  const o = await newPage(a, "src/options.html");
  await general(o);
  await o.locator("#enabled").click();
  await o.locator("#theme").selectOption("sepia").catch(() => {});
  const { page: v } = await openPicked(a, file("update.pdf", pdf(30)));
  await v.locator("#btn-night").click();
  await v.evaluate(() => window.scrollTo(0, document.body.scrollHeight / 2));
  await sleep(5000);
  const oldStore = await storage(v);
  note("previous release: settings written", { version: await v.evaluate(() => chrome.runtime.getManifest().version), options: oldStore.options, viewerPrefs: oldStore.viewerPrefs, positions: Object.keys(oldStore.readingPositions || {}).length });
  await a.ctx.close();
  rmSync(live, { recursive: true, force: true });
  cpSync(PKG, live, { recursive: true });
  stamp("26.1225.200");
  const n = await launch("x06u", { pkg: live, fresh: false });
  const { page: nv, seen } = await openPicked(n, join(DOCS, "update.pdf"));
  const newStore = await storage(nv);
  note("after update", { version: await nv.evaluate(() => chrome.runtime.getManifest().version), options: newStore.options, viewerPrefs: newStore.viewerPrefs, seen });
  await shot(nv, "after-update");
  await uiPages(n, "updated");
  await n.ctx.close();
};

async function dropFile(b, path, label) {
  const page = await newPage(b, "src/viewer.html");
  await sleep(1500);
  const cdp = await b.ctx.newCDPSession(page);
  const data = { items: [], files: [path], dragOperationsMask: 1 };
  const before = new Set(b.ctx.pages());
  const downloads = [];
  page.on("download", (d) => downloads.push(d.suggestedFilename()));
  for (const type of ["dragEnter", "dragOver", "drop"]) await cdp.send("Input.dispatchDragEvent", { type, x: 640, y: 400, data }).catch((e) => note("drag", { error: e.message }));
  await sleep(4000);
  const opened = b.ctx.pages().filter((p) => !before.has(p));
  for (const [i, p] of opened.entries()) await shot(p, `dropped-${i}`);
  note(label, { url: page.url().slice(0, 90), newTabs: opened.map((p) => p.url().slice(0, 120)), downloads, notices: (await observe(page)).notices?.map((n) => n.slice(0, 40)) });
  return page;
}

cases.X07 = async () => {
  const b = await launch("x07");
  const goodPdf = pdf(5);
  const goodEpub = epub();
  const picture = await textPicture(b, "x");
  const goodCbz = zip([{ name: "1.png", data: picture }, { name: "2.png", data: picture }]);
  const noise = Buffer.from(Array.from({ length: 4096 }, (_, i) => (i * 131 + 7) & 255));
  const files = {
    "truncated.epub": goodEpub.subarray(0, goodEpub.length >> 1),
    "damaged.epub": Buffer.concat([Buffer.from("PK\u0003\u0004"), noise]),
    "empty.epub": Buffer.alloc(0),
    "truncated.pdf": goodPdf.subarray(0, goodPdf.length >> 1),
    "header-only.pdf": goodPdf.subarray(0, 40),
    "damaged.pdf": Buffer.concat([Buffer.from("%PDF-1.7\n"), noise]),
    "empty.pdf": Buffer.alloc(0),
    "truncated.cbz": goodCbz.subarray(0, goodCbz.length >> 1),
    "damaged.cbz": Buffer.concat([Buffer.from("PK\u0003\u0004"), noise]),
    "broken-picture.cbz": zip([{ name: "1.png", data: picture }, { name: "2.png", data: picture.subarray(0, picture.length >> 1) }, { name: "3.png", data: noise }]),
    "no-pictures.cbz": zip([{ name: "readme.txt", data: "x" }]),
    "password.pdf": pdf(3, "secret"),
    "password.epub": epub({ encryptedFlag: true }),
    "password.cbz": zip([{ name: "1.png", data: noise, encrypted: true }]),
    "pdf-named.epub": goodPdf,
    "epub-named.pdf": goodEpub,
    "pdf-named.cbz": goodPdf,
    "cbz-named.epub": goodCbz,
    "cbz-named.pdf": goodCbz,
    "epub-named.txt": goodEpub,
    "picture-named.pdf": picture,
    "program-named.pdf": Buffer.concat([Buffer.from("MZ"), noise]),
    "program-named.epub": Buffer.concat([Buffer.from("MZ"), noise]),
    "noise-named.txt": noise,
    "text-named.cbz": Buffer.from("just some words"),
  };
  for (const [name, data] of Object.entries(files)) {
    const { page, seen } = await openPicked(b, file(name, data), 20000);
    note(name, seen);
    await shot(page, name);
    await page.close();
  }
  const p = await newPage(b, "src/viewer.html");
  await p.locator("#content button").first().waitFor();
  await pick(p, join(DOCS, "password.pdf"));
  await p.locator("#content input[type=password]").fill("wrong");
  await p.keyboard.press("Enter");
  await sleep(2500);
  note("wrong PDF password", await observe(p));
  await p.locator("#content input[type=password]").fill("secret");
  await p.keyboard.press("Enter");
  await sleep(4000);
  note("right PDF password", await observe(p));
  await dropFile(b, file("drop.pdf", goodPdf), "PDF dropped on the viewer");
  await dropFile(b, join(DOCS, "truncated.epub"), "damaged EPUB dropped on the viewer");
  await b.ctx.close();
};

cases.X07d = async () => {
  const b = await launch("x07d");
  await dropFile(b, file("drop.pdf", pdf(5)), "PDF dropped on the viewer");
  await dropFile(b, file("drop.epub", epub()), "EPUB dropped on the viewer");
  await b.ctx.close();
};

cases.X08 = async () => {
  const b = await launch("x08");
  const books = {
    "drm-aes.epub": epub({ encryption: "http://www.w3.org/2001/04/xmlenc#aes128-cbc", scramble: true }),
    "drm-aes256.epub": epub({ encryption: "http://www.w3.org/2001/04/xmlenc#aes256-cbc", target: "OEBPS/c2.xhtml" }),
    "fonts-only.epub": epub({ encryption: "http://www.idpf.org/2008/embedding", target: "OEBPS/f.otf" }),
  };
  for (const [name, data] of Object.entries(books)) {
    const { page, seen } = await openPicked(b, file(name, data));
    note(name, seen);
    await shot(page, name);
    await page.close();
  }
  await b.ctx.close();
};

cases.X09 = async () => {
  const b = await launch("x09");
  const stem = "Книга ёжик 📚 ═╬═ שלום مرحبا % # & (1) 100% %41 'q'";
  const docs = [file(`${stem}.epub`, epub({ title: stem })), file(`${stem}.pdf`, pdf(3)), file(`${stem}.txt`, "Привет, мир.\n\nשלום עולם.\n\n╔═╗\n")];
  const o = await newPage(b, "src/options.html");
  await general(o);
  await o.locator("#enabled").click();
  await sleep(2000);
  for (const path of docs) {
    const ext = path.split(".").pop();
    const { page, seen } = await openPicked(b, path);
    note(`picked ${ext}`, { ...seen, name: stem, barTitle: await page.locator("#doc-title").innerText() });
    await shot(page, `picked-${ext}`);
    await page.close();
    const u = await newPage(b, `src/viewer.html?file=${encodeURIComponent(pathToFileURL(path).href)}`);
    note(`viewer URL ${ext}`, { ...(await settle(u)), barTitle: await u.locator("#doc-title").innerText() });
    if (ext === "epub") {
      const link = u.locator("#content a", { hasText: "other chapter" }).first();
      await link.click().catch((e) => note("link", { error: e.message.split("\n")[0] }));
      await sleep(1000);
      note("in-book link followed", { url: u.url().slice(-40), scrollY: await u.evaluate(() => Math.round(window.scrollY)) });
    }
    await u.close();
    const n = await newPage(b);
    await n.goto(pathToFileURL(path).href).catch((e) => note(`navigation ${ext}`, { error: e.message.split("\n")[0] }));
    await sleep(3000);
    note(`local file opened in a tab, interception on, ${ext}`, { url: n.url().slice(0, 70), seen: n.url().startsWith("chrome-extension") ? await observe(n) : null });
    await n.close();
  }
  await b.ctx.close();
};

// X09b: which formats lose their type when a picked file's name holds "#".
cases.X09b = async () => {
  const b = await launch("x09b");
  const picture = await textPicture(b, "Comic page words");
  const docs = {
    "Series #1.cbz": zip([{ name: "1.png", data: picture }]),
    "Notes #1.txt": "plain words",
    "Notes #1.md": "# Heading\n\nwords",
    "Page #1.html": "<!doctype html><title>p</title><p>words</p>",
    "Book #1.fb2": '<?xml version="1.0" encoding="utf-8"?><FictionBook><body><section><p>words</p></section></body></FictionBook>',
    "Book #1.epub": epub(),
    "Paper #1.pdf": pdf(2),
    "Plain 1.cbz": zip([{ name: "1.png", data: picture }]),
  };
  for (const [name, data] of Object.entries(docs)) {
    const { page, seen } = await openPicked(b, file(name, data), 15000);
    note(name, { status: seen.status, sections: seen.sections, notices: seen.notices, text: seen.text?.slice(0, 80) });
    await shot(page, name.replace(/[# ]/g, "_"));
    await page.close();
  }
  await b.ctx.close();
};

// X07p: a comic whose middle picture is cut in half - is the reader told?
cases.X07p = async () => {
  const b = await launch("x07p");
  const full = await textPicture(b, "Line one of a full page.<br>".repeat(6));
  const comic = zip([{ name: "1.png", data: full }, { name: "2.png", data: full.subarray(0, full.length >> 1) }, { name: "3.png", data: full }]);
  const { page } = await openPicked(b, file("cut-picture.cbz", comic));
  await page.locator("#comic-page-2").scrollIntoViewIfNeeded();
  await sleep(6000);
  note("page 2", { ...(await page.locator("#comic-page-2").evaluate((s) => ({ text: s.innerText.slice(0, 200), imgs: [...s.querySelectorAll("img")].map((i) => [i.naturalWidth, i.naturalHeight]) }))) });
  await shot(page, "page2");
  await b.ctx.close();
};

// X12b: the way out of a page run whose worker was stopped.
cases.X12b = async () => {
  const b = await launch("x12b");
  await ocrSite(b, 6);
  const page = await newPage(b, `${BASE}/pictures.html`);
  await startPageOcr(b, page);
  note("running", await waitBar(page, /\d/, 60000));
  await stopWorkers(b, page);
  await sleep(180000);
  note("3 min after the stop", await bar(page));
  await startPageOcr(b, page);
  await sleep(20000);
  note("menu entry chosen again", await bar(page));
  await page.locator(".dht-ocr-actions button", { hasText: /Remove/ }).click().catch((e) => note("remove", { error: e.message.split("\n")[0] }));
  await sleep(3000);
  note("after Remove", await bar(page));
  await startPageOcr(b, page);
  await sleep(30000);
  note("run again after Remove", await bar(page));
  await page.reload();
  await startPageOcr(b, page);
  await sleep(30000);
  note("after a page reload", await bar(page));
  await b.ctx.close();
};

cases.X10 = async () => {
  const b = await launch("x10");
  const paragraph = "The quick brown fox jumps over the lazy dog and runs on. ".repeat(20) + "\n\n";
  const text = (mb) => Buffer.from(paragraph.repeat(Math.ceil((mb * 1048576) / paragraph.length))).subarray(0, mb * 1048576);
  for (const [name, data, timeout] of [
    ["101mb.txt", () => text(101), 60000],
    ["99mb.txt", () => text(99), 600000],
    ["picture-101mp.png", () => png(10100, 10000), 420000],
    ["picture-99mp.png", () => png(10000, 9900), 420000],
    ["picture-side-40000.png", () => png(40000, 200), 120000],
  ]) {
    const path = file(name, data());
    const page = await newPage(b, "src/viewer.html");
    await page.locator("#content button").first().waitFor();
    const start = Date.now();
    await pick(page, path);
    await page.waitForFunction(() => {
      const c = document.getElementById("content");
      return c.querySelector(".uk-notice") || c.querySelector("section p") || c.querySelector(".ocr-overlay");
    }, null, { timeout, polling: 2000 }).catch((e) => note("wait", { name, error: e.message.split("\n")[0] }));
    await sleep(5000);
    const t0 = Date.now();
    const seen = await Promise.race([observe(page), sleep(60000).then(() => ({ unresponsive: "no answer in 60 s" }))]);
    note(name, { ...seen, seconds: Math.round((Date.now() - start) / 1000), answerMs: Date.now() - t0, errorsSoFar: rec.errors.length });
    await shot(page, name);
    await page.close().catch(() => {});
  }
  await b.ctx.close();
};

cases.X11 = async () => {
  const b = await launch("x11");
  const big = file("long.pdf", pdf(1500));
  const small = file("twice.epub", epub({ title: "Twice" }));
  const url = `src/viewer.html?file=${encodeURIComponent(pathToFileURL(big).href)}`;

  const page = await newPage(b, "src/viewer.html");
  await page.locator("#content button").first().waitFor();
  const chooser = page.waitForEvent("filechooser");
  await page.locator("#content button").first().click();
  await (await chooser).setFiles(small);
  await page.locator("#file-input").setInputFiles(small);
  await page.locator("#file-input").dispatchEvent("change");
  note("same file picked twice at once", { ...(await settle(page)), errorsSoFar: rec.errors.length });

  const r = await newPage(b, url);
  await sleep(700);
  note("before reload", await observe(r));
  for (let i = 0; i < 4; i++) { await r.reload({ waitUntil: "commit" }); await sleep(250); }
  await sleep(12000);
  note("after four reloads mid-conversion", { ...(await observe(r)), pages: await r.locator("#page-total").innerText(), errorsSoFar: rec.errors.length });

  const c = await newPage(b, url);
  await sleep(700);
  await c.close();
  const again = await newPage(b, url);
  note("closed mid-conversion, opened again", { ...(await settle(again)), errorsSoFar: rec.errors.length });

  const v = await newPage(b, url);
  await sleep(500);
  const o = await newPage(b, "src/options.html");
  await general(o);
  await o.locator("#enabled").click();
  await o.locator("#theme").selectOption("dark").catch(() => {});
  await o.locator("#tab-ocr").click();
  await o.locator("#ocr-images").click();
  await v.bringToFront();
  note("options changed while converting", { ...(await settle(v)), dataTheme: await v.evaluate(() => document.documentElement.dataset.theme), errorsSoFar: rec.errors.length });
  await sleep(8000);
  note("8 s later", await observe(v));
  await b.ctx.close();
};

async function stopWorkers(b, page) {
  const cdp = await b.ctx.newCDPSession(page);
  const alive = async () => (await cdp.send("Target.getTargets", { filter: [{ type: "service_worker" }] })).targetInfos.length;
  const before = await alive();
  await cdp.send("ServiceWorker.enable");
  await cdp.send("ServiceWorker.stopAllWorkers");
  await sleep(1000);
  note("service worker stopped", { before, after: await alive() });
}

cases.X12 = async () => {
  let b = await launch("x12");
  await ocrSite(b, 6);
  const page = await newPage(b, `${BASE}/pictures.html`);
  await startPageOcr(b, page);
  note("page OCR running", await waitBar(page, /\d/, 60000));
  await stopWorkers(b, page);
  await sleep(45000);
  note("45 s after the worker stopped mid page OCR", await bar(page));
  await shot(page, "page-ocr");
  const stop = page.locator(".dht-ocr-actions button:visible").first();
  if (await stop.count()) {
    await stop.click();
    await sleep(5000);
    note("after pressing the first bar button", await bar(page));
    await shot(page, "page-ocr-button");
  }

  const doc = file("restore.pdf", pdf(400));
  const url = b.url(`src/viewer.html?file=${encodeURIComponent(pathToFileURL(doc).href)}`);
  const v = await newPage(b, url);
  await sleep(400);
  await stopWorkers(b, v);
  note("viewer load with the worker stopped mid-task", await settle(v));
  await v.evaluate(() => window.scrollTo(0, document.body.scrollHeight / 3));
  await sleep(5000);
  await page.close();
  await b.ctx.close();

  b = await launch("x12", { fresh: false, extra: ["--restore-last-session"] });
  await sleep(6000);
  let restored = b.ctx.pages().find((p) => p.url().includes("viewer.html"));
  note("browser restarted", { tabs: b.ctx.pages().map((p) => p.url().slice(0, 60)), restored: Boolean(restored) });
  if (!restored) restored = await newPage(b, url);
  note("viewer tab after the restart", { ...(await settle(restored)), errorsSoFar: rec.errors.length });
  await shot(restored, "restored");
  await b.ctx.close();
};

const layout = (page) => page.evaluate(() => {
  const clipped = [];
  for (const e of document.querySelectorAll("button, label, select, .uk-nav-caption, .title, p, h1, h2, h3, a.uk-btn, .opt, .ocr-lang")) {
    const r = e.getBoundingClientRect();
    if (!r.width || !r.height || getComputedStyle(e).visibility === "hidden") continue;
    const over = e.scrollWidth - e.clientWidth;
    const out = Math.max(Math.round(r.right - document.documentElement.clientWidth), Math.round(-r.left));
    if ((over > 1 && getComputedStyle(e).overflow !== "visible") || out > 1) clipped.push(`${e.tagName}#${e.id}.${String(e.className).split(" ")[0]} "${e.textContent.trim().slice(0, 30)}" over=${over} outside=${out}`);
  }
  return { dir: document.documentElement.dir, sideScroll: document.documentElement.scrollWidth - document.documentElement.clientWidth, clipped: clipped.slice(0, 15) };
});

// X13p: where the start of a book sits under the toolbar at 200% zoom.
cases.X13p = async () => {
  const where = (page) => page.evaluate(() => ({ scrollY: Math.round(scrollY), viewport: innerHeight, toolbarBottom: Math.round(document.getElementById("toolbar").getBoundingClientRect().bottom), headingTop: Math.round(document.querySelector("#content h1").getBoundingClientRect().top), position: getComputedStyle(document.getElementById("toolbar")).position }));
  for (const [label, scale, lang] of [["en-100", 1, ""], ["en-200", 2, ""], ["ar-200", 2, "ar"]]) {
    const b = await launch(`x13p-${label}`, { context: { viewport: { width: 1280 / scale, height: 800 / scale }, deviceScaleFactor: scale } });
    const seed = await newPage(b, "src/options.html");
    if (lang) await seed.evaluate((l) => chrome.storage.local.set({ uiLang: l }), lang);
    await seed.close();
    const { page } = await openPicked(b, file("layout.epub", epub({ title: "Layout" })));
    note(label, await where(page));
    await shot(page, label);
    await page.evaluate(() => scrollTo(0, 0));
    await sleep(500);
    note(`${label} scrolled to the top`, await where(page));
    await shot(page, `${label}-top`);
    await b.ctx.close();
  }
};

// X13q: does a document opened from the middle of another one start at its beginning?
cases.X13q = async () => {
  const b = await launch("x13q");
  const { page } = await openPicked(b, file("first.pdf", pdf(30)));
  for (const [i, next] of [file("second.pdf", pdf(40)), file("third.epub", epub())].entries()) {
    await page.evaluate(() => scrollTo(0, 6000));
    await sleep(1000);
    const before = await page.evaluate(() => Math.round(scrollY));
    const chooser = page.waitForEvent("filechooser");
    await page.locator("#btn-open").click();
    await (await chooser).setFiles(next);
    await sleep(4000);
    note(`opened ${i + 2} from the middle`, { before, after: await page.evaluate(() => Math.round(scrollY)), title: await page.title() });
    await shot(page, `next-${i + 2}`);
  }
  await b.ctx.close();
};

cases.X13 = async () => {
  for (const [label, lang, scale, dark] of [["ar-200-dark", "ar", 2, true], ["ur-200-dark", "ur", 2, true], ["ar-200-light", "ar", 2, false]]) {
    const b = await launch(`x13-${label}`, {
      context: { viewport: { width: 1280 / scale, height: 800 / scale }, deviceScaleFactor: scale, colorScheme: dark ? "dark" : "light" },
      extra: dark ? ["--force-dark-mode", "--enable-features=WebContentsForceDark"] : [],
    });
    const seed = await newPage(b, "src/options.html");
    await seed.evaluate((l) => chrome.storage.local.set({ uiLang: l }), lang);
    await seed.close();
    const { page: v, seen } = await openPicked(b, file("layout.epub", epub({ title: "A rather long book title that has to fit a narrow toolbar somehow" })));
    note(`${label} viewer with a book`, { ...(await layout(v)), status: seen.status });
    await shot(v, `${label}-viewer`);
    const e = await newPage(b, "src/viewer.html");
    await sleep(1500);
    note(`${label} empty viewer`, await layout(e));
    await shot(e, `${label}-empty`);
    const o = await newPage(b, "src/options.html");
    await sleep(1500);
    for (const tab of ["general", "ocr", "sites", "data", "interface", "about"]) {
      // A narrow window folds the rail into a drawer behind the Pages button.
      if (await o.locator("#btnPages").isVisible()) await o.locator("#btnPages").click();
      await o.locator(`#tab-${tab}`).click();
      await sleep(500);
      note(`${label} options ${tab}`, await layout(o));
      await shot(o, `${label}-options-${tab}`);
    }
    const pop = await newPage(b, "src/popup.html");
    await pop.setViewportSize({ width: 360, height: 400 });
    await sleep(1500);
    note(`${label} popup`, await layout(pop));
    await shot(pop, `${label}-popup`);
    await b.ctx.close();
  }
};

// ---- run -------------------------------------------------------------------
const wanted = args.length ? args : Object.keys(cases);
for (const id of wanted) {
  rec = { id, started: new Date().toISOString(), steps: [], errors: [], console: [] };
  save();
  try { await cases[id](); } catch (e) { rec.failed = e.stack; console.log(id, "HARNESS FAILED", e.stack); }
  rec.ended = new Date().toISOString();
  save();
  console.log(id, "done", rec.errors.length ? rec.errors.slice(0, 6) : "no page errors");
}
server.close();
process.exit(0);
