// Behaviour tests for background.js - the MV3 service worker. It has no exports: everything it
// does hangs off chrome.* event listeners registered on import. So the fake `chrome` below records
// every listener and every API call, and each test fires the event a browser would fire and checks
// what the worker asked the browser to do in return.

import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";

const VIEWER = "chrome-extension://test/src/viewer.html";
const on = {};                   // event name -> listeners
const calls = {
  dynamicRules: [], sessionRules: [], menus: [], tabsCreated: [], tabsUpdated: [], insertCSS: [],
  badgeTexts: [], badgeColors: [], uncheckedMenuErrors: [], optionsOpened: 0,
};
let storedOptions;               // what chrome.storage.local holds under "options"
let storedUiState;               // ... and under "uiState", the options page's remembered page
let failSessionRules = false;
let failDynamicRules = false;
let activeTabValue = null;       // what chrome.tabs.query hands the command handler
const tabUrlById = new Map();    // what chrome.tabs.get hands the navigation listener

const event = (name) => ({ addListener: (fn) => { (on[name] ||= []).push(fn); } });
const fire = (name, ...args) => (on[name] || []).map((fn) => fn(...args));

// The menu fake behaves like Chrome's: a call is applied in order but its callback runs later, a
// create with an id already registered is refused through runtime.lastError, and a refusal no
// callback reads is what Chrome reports as "Unchecked runtime.lastError".
function menuReply(cb, error) {
  queueMicrotask(() => {
    if (!cb) {
      if (error) calls.uncheckedMenuErrors.push(error);
      return;
    }
    globalThis.chrome.runtime.lastError = error ? { message: error } : undefined;
    try { cb(); } finally { globalThis.chrome.runtime.lastError = undefined; }
  });
}

globalThis.chrome = {
  runtime: {
    getURL: (p) => `chrome-extension://test/${p}`,
    sendMessage: async () => {},
    openOptionsPage: async () => { calls.optionsOpened += 1; },
    onInstalled: event("installed"),
    onStartup: event("startup"),
    onMessage: event("message"),
  },
  storage: {
    local: {
      get: async () => (storedOptions ? { options: storedOptions } : {}),
      set: async (obj) => {
        if ("options" in obj) storedOptions = obj.options;
        if ("uiState" in obj) storedUiState = obj.uiState;
      },
    },
    onChanged: event("storageChanged"),
  },
  action: {
    setBadgeText: (a) => { calls.badgeTexts.push(a); },
    setBadgeBackgroundColor: (a) => { calls.badgeColors.push(a); },
  },
  commands: { onCommand: event("command") },
  declarativeNetRequest: {
    updateDynamicRules: async (arg) => {
      if (failDynamicRules) throw new Error("Rule with id 1 specifies an incorrect value for the \"excludedRequestDomains\" key.");
      calls.dynamicRules.push(arg);
    },
    updateSessionRules: async (arg) => {
      if (failSessionRules) throw new Error("quota");
      calls.sessionRules.push(arg);
    },
  },
  contextMenus: {
    removeAll: (cb) => { calls.menus.length = 0; menuReply(cb); },
    create: (item, cb) => {
      if (calls.menus.some((m) => m.id === item.id)) {
        menuReply(cb, `Cannot create item with duplicate id ${item.id}`);
      } else {
        calls.menus.push(item);
        menuReply(cb);
      }
      return item.id;
    },
    onClicked: event("menuClicked"),
  },
  tabs: {
    create: (arg) => { calls.tabsCreated.push(arg); },
    update: async (tabId, arg) => { calls.tabsUpdated.push({ tabId, ...arg }); },
    get: async (tabId) => ({ id: tabId, url: tabUrlById.get(tabId) }),
    query: async () => (activeTabValue ? [activeTabValue] : []),
    sendMessage: async () => null,
    onRemoved: event("tabRemoved"),
    onUpdated: event("tabUpdated"),
  },
  scripting: {
    insertCSS: async (arg) => { calls.insertCSS.push(arg); },
    executeScript: async () => {},
  },
  i18n: { getMessage: () => "" },
};

await import("../src/background.js");

// The rule sync is fire-and-forget from the listeners, so let its awaits drain before asserting.
const settle = () => new Promise((r) => setImmediate(r));

// badgeText reads what a tab's cell wears now (paints accumulate; the last one wins).
function badgeText(tabId) {
  for (let i = calls.badgeTexts.length - 1; i >= 0; i--) {
    if (calls.badgeTexts[i].tabId === tabId) return calls.badgeTexts[i].text;
  }
  return undefined;
}

// sendMessage runs the worker's message listener the way the runtime does and resolves with the
// async response, if the listener promised one.
function sendMessage(msg, sender = {}) {
  return new Promise((resolve) => {
    const kept = fire("message", msg, sender, resolve);
    if (!kept.includes(true)) resolve(undefined);
  });
}

test("install with default options clears interception and builds the context menu", async () => {
  storedOptions = undefined;
  fire("installed");
  await settle();

  // Interception is opt-in, so the defaults must remove both redirect rules and add none.
  assert.deepEqual(calls.dynamicRules.at(-1), { removeRuleIds: [1, 2, 3], addRules: [] });

  // One root and every action hangs off it - two top-level entries would make Chrome print its
  // own long group header.
  const roots = calls.menus.filter((m) => !m.parentId);
  assert.deepEqual(roots.map((m) => m.id), ["sza-root"]);
  assert.deepEqual(calls.menus.filter((m) => m.parentId === "sza-root").map((m) => m.id).sort(),
    ["convert-doc-link", "convert-doc-page", "ocr-image", "ocr-page", "save-media"]);
  // The save action is offered wherever the root is, so the root never opens an empty submenu -
  // on a video, an audio player or inside a frame too.
  const root = calls.menus.find((m) => m.id === "sza-root");
  const save = calls.menus.find((m) => m.id === "save-media");
  assert.deepEqual(save.contexts, root.contexts);
  assert.deepEqual(save.documentUrlPatterns, root.documentUrlPatterns);
  for (const ctx of ["page", "image", "video", "audio", "frame"]) assert.ok(root.contexts.includes(ctx), ctx);
  assert.equal(save.title, "Save media file for translation");
  // A lone "&" is a mnemonic marker in a menu title; the worker has to double it to print one.
  assert.equal(calls.menus.find((m) => m.id === "ocr-image").title, "OCR && translate this image");
});

// A fresh install runs on the defaults and nothing says image OCR is off, so the worker opens the settings
// once, on the Image OCR page. An update and a browser start never do: a tab must not appear at every launch.
test("only a first install opens the settings, on the Image OCR page", async () => {
  calls.optionsOpened = 0;
  storedUiState = undefined;

  fire("installed", { reason: "update" });
  fire("startup");
  await settle();
  assert.equal(calls.optionsOpened, 0, "an update and a browser start leave the reader alone");
  assert.equal(storedUiState, undefined);

  fire("installed", { reason: "install" });
  await settle();
  assert.equal(calls.optionsOpened, 1);
  assert.equal(storedUiState.page, "ocr", "the options page opens where the OCR switch is");
});

// onInstalled and onStartup can both fire in one worker start. Two interleaved rebuilds ran
// removeAll, removeAll, then both create batches, and the second batch failed on every id with
// "Unchecked runtime.lastError: Cannot create item with duplicate id".
test("install and startup in one worker start leave one menu and no unchecked menu errors", async () => {
  calls.uncheckedMenuErrors.length = 0;
  const warned = [];
  const warn = console.warn;
  console.warn = (...a) => { warned.push(a.join(" ")); };
  try {
    fire("installed");
    fire("startup");
    await settle();
  } finally {
    console.warn = warn;
  }
  assert.deepEqual(calls.menus.map((m) => m.id),
    ["sza-root", "ocr-image", "ocr-page", "save-media", "convert-doc-link", "convert-doc-page"]);
  assert.deepEqual(calls.uncheckedMenuErrors, []);
  assert.deepEqual(warned.filter((w) => w.includes("context menu")), []);
});

test("enabling interception installs redirect rules that honour disabled hosts", async () => {
  storedOptions = { enabledByDefault: true, disabledHosts: ["intranet.example"] };
  fire("storageChanged", { options: { newValue: storedOptions } }, "local");
  await settle();

  const { addRules } = calls.dynamicRules.at(-1);
  assert.equal(addRules.length, 2);
  const [https, file] = addRules;
  assert.deepEqual(https.condition.excludedRequestDomains, ["intranet.example"]);
  assert.equal(https.action.redirect.regexSubstitution, `${VIEWER}?file=\\1`);

  // DNR evaluates these as RE2; the subset used here reads the same in JS, so the match behaviour
  // the comments promise can be checked directly.
  const httpsRe = new RegExp(https.condition.regexFilter);
  assert.equal(httpsRe.exec("https://x.test/a/book.pdf?dl=1")[1], "https://x.test/a/book.pdf?dl=1");
  assert.ok(httpsRe.test("http://x.test/book.epub"));
  assert.ok(!httpsRe.test("https://x.test/page.html"), "html is converted on demand, never intercepted");
  const fileRe = new RegExp(file.condition.regexFilter);
  assert.ok(fileRe.test("file:///C:/books/a.fb2"));
  assert.ok(!fileRe.test("file://server/share/a.pdf"), "UNC paths are left to the browser");
});

// B59: the switch excluded only the request's domain, so a PDF on a CDN linked from a switched-off
// site was still taken over.
test("a switched-off site's documents are left alone wherever they are served from", async () => {
  storedOptions = { enabledByDefault: true, disabledHosts: ["books.test"] };
  fire("storageChanged", { options: { newValue: storedOptions } }, "local");
  await settle();

  const [https] = calls.dynamicRules.at(-1).addRules;
  assert.deepEqual(https.condition.excludedRequestDomains, ["books.test"], "a document on the site itself");
  assert.deepEqual(https.condition.excludedInitiatorDomains, ["books.test"], "a document opened from the site's pages");
});

test("allowlist rules cover the document host and its initiator without changing either stored list", async () => {
  const disabledHosts = ["old.test"];
  const allowedHosts = Array.from({ length: 500 }, (_, i) => `site${i}.test`);
  storedOptions = { enabledByDefault: true, siteMode: "allowlist", disabledHosts, allowedHosts };
  fire("storageChanged", { options: { newValue: storedOptions } }, "local");
  await settle();
  const { removeRuleIds, addRules } = calls.dynamicRules.at(-1);
  assert.deepEqual(removeRuleIds, [1, 2, 3]);
  assert.equal(addRules.length, 3, "file URLs keep their existing rule in both modes");
  assert.deepEqual(addRules[0].condition.requestDomains, allowedHosts);
  assert.deepEqual(addRules[2].condition.initiatorDomains, allowedHosts);
  assert.equal(addRules[0].condition.excludedRequestDomains, undefined);
  assert.equal(addRules[2].condition.excludedInitiatorDomains, undefined);
  assert.equal(addRules[1].id, 2);
  assert.deepEqual(storedOptions.disabledHosts, disabledHosts);
  assert.deepEqual(storedOptions.allowedHosts, allowedHosts);

  storedOptions.siteMode = "all";
  fire("storageChanged", { options: { newValue: storedOptions } }, "local");
  await settle();
  assert.equal(calls.dynamicRules.at(-1).addRules.length, 2);
  assert.deepEqual(calls.dynamicRules.at(-1).addRules[0].condition.excludedRequestDomains, disabledHosts);
  storedOptions.siteMode = "allowlist";
  storedOptions.allowedHosts = [];
  fire("storageChanged", { options: { newValue: storedOptions } }, "local");
  await settle();
  assert.deepEqual(calls.dynamicRules.at(-1).addRules.map((r) => r.id), [2]);
});

test("interception matches the document extension in the URL path only", async () => {
  const { HTTPS_INTERCEPT_REGEX, FILE_INTERCEPT_REGEX } = await import("../src/background.js");
  const https = new RegExp(HTTPS_INTERCEPT_REGEX);
  const file = new RegExp(FILE_INTERCEPT_REGEX);
  const table = [
    // [url, intercepted]
    ["https://site/a.pdf", true],
    ["https://site/dir/book.epub?token=1&x=2", true],
    ["https://site/a.cbz#p=3", true],
    ["https://site/viewer?file=a.pdf", false],
    ["https://site/viewer?next=/x/book.epub#top", false],
    ["https://site/page#a.pdf", false],
    ["https://site/a.pdf.html", false],
    ["https://site/a.pdfx", false],
    ["https://site/pdf", false],
  ];
  for (const [url, want] of table) assert.equal(https.test(url), want, url);
  assert.equal(file.test("file:///C:/b/a.azw3?x"), true);
  assert.equal(file.test("file:///C:/b/viewer.html?f=a.pdf"), false);
});

test("a storage change outside the options leaves the rules alone", async () => {
  const before = calls.dynamicRules.length;
  fire("storageChanged", { uiLang: { newValue: "de" } }, "local");
  fire("storageChanged", { options: { newValue: {} } }, "sync");
  await settle();
  assert.equal(calls.dynamicRules.length, before);
});

test("context menu clicks open the viewer, the OCR page or the page run", async () => {
  fire("menuClicked", { menuItemId: "convert-doc-link", linkUrl: "https://x.test/a b.pdf?x=1&y=2" }, { id: 3 });
  assert.equal(calls.tabsCreated.at(-1).url,
    `${VIEWER}?file=${encodeURIComponent("https://x.test/a b.pdf?x=1&y=2")}`);

  fire("menuClicked", { menuItemId: "ocr-image", srcUrl: "https://x.test/p.png" }, { id: 3 });
  assert.equal(calls.tabsCreated.at(-1).url,
    `chrome-extension://test/src/ocr.html?src=${encodeURIComponent("https://x.test/p.png")}`);

  fire("menuClicked", { menuItemId: "ocr-page" }, { id: 42 });
  await settle();
  assert.equal(calls.insertCSS.at(-1).target.tabId, 42, "the page run injects into the clicked tab");
});

test("context menu clicks without a target open nothing", () => {
  const before = calls.tabsCreated.length;
  fire("menuClicked", { menuItemId: "ocr-image" }, { id: 3 });
  fire("menuClicked", { menuItemId: "convert-doc-link" }, { id: 3 });
  fire("menuClicked", { menuItemId: "ocr-page" }, undefined);
  assert.equal(calls.tabsCreated.length, before);
});

test("open-original adds a tab-scoped allow rule, navigates, then drops the rule", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const res = await sendMessage({ type: "open-original", url: "https://x.test/a.pdf" }, { tab: { id: 7 } });
  assert.deepEqual(res, { ok: true });

  const added = calls.sessionRules.at(-1);
  const rule = added.addRules[0];
  assert.deepEqual(added.removeRuleIds, [rule.id]);
  assert.deepEqual(rule.action, { type: "allow" });
  assert.deepEqual(rule.condition.tabIds, [7]);
  assert.ok(rule.priority > 1, "the allow rule must outrank the redirect rules");
  assert.deepEqual(calls.tabsUpdated.at(-1), { tabId: 7, url: "https://x.test/a.pdf" });

  t.mock.timers.tick(5000);
  assert.deepEqual(calls.sessionRules.at(-1), { removeRuleIds: [rule.id] });
});

test("open-original refuses a non-document URL and survives a rule failure", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const rulesBefore = calls.sessionRules.length;
  const navBefore = calls.tabsUpdated.length;

  // The viewer is web-accessible, so the URL is opener-controlled and must never be navigated to
  // unless it is a document scheme.
  assert.deepEqual(await sendMessage({ type: "open-original", url: "javascript:alert(1)", tabId: 7 }), { ok: true });
  assert.equal(calls.sessionRules.length, rulesBefore);
  assert.equal(calls.tabsUpdated.length, navBefore);

  failSessionRules = true;
  const warn = console.warn;
  console.warn = () => {};
  try {
    assert.deepEqual(await sendMessage({ type: "open-original", url: "https://x.test/a.pdf", tabId: 8 }), { ok: true });
  } finally {
    console.warn = warn;
    failSessionRules = false;
  }
  assert.equal(calls.tabsUpdated.length, navBefore, "no navigation when the bypass could not be set");
  t.mock.timers.tick(5000);
});

test("sync-rules answers after resyncing, and unrelated messages get no response", async () => {
  const before = calls.dynamicRules.length;
  assert.deepEqual(await sendMessage({ type: "sync-rules" }), { ok: true });
  assert.equal(calls.dynamicRules.length, before + 1);

  assert.equal(await sendMessage({ type: "nope" }), undefined);
  assert.equal(await sendMessage(null), undefined);
});

test("disabled hosts DNR would reject are dropped, so one bad entry cannot fail the whole update", async () => {
  const { ruleDomains } = await import("../src/background.js");
  assert.deepEqual(
    ruleDomains(["Example.COM", "[::1]", "bad host", "xn--bcher-kva.example", "example.com", "", "10.0.0.1", "a..b"]),
    ["example.com", "xn--bcher-kva.example", "10.0.0.1"],
  );
});

test("a rule update that fails is reported, and the next sync still runs", async () => {
  storedOptions = { enabledByDefault: true };
  const warn = console.warn;
  console.warn = () => {};
  failDynamicRules = true;
  try {
    const res = await sendMessage({ type: "sync-rules" });
    assert.equal(res.ok, false);
    assert.match(res.error, /excludedRequestDomains/);
  } finally {
    failDynamicRules = false;
    console.warn = warn;
  }
  assert.deepEqual(await sendMessage({ type: "sync-rules" }), { ok: true });
});

test("rule syncs apply in order, each with the options current at its turn", async () => {
  const before = calls.dynamicRules.length;
  storedOptions = { enabledByDefault: true };
  const first = sendMessage({ type: "sync-rules" });
  storedOptions = { enabledByDefault: false };
  const second = sendMessage({ type: "sync-rules" });
  await Promise.all([first, second]);
  const applied = calls.dynamicRules.slice(before);
  assert.equal(applied.length, 2);
  // The later sync ran last, so the rules left in place are the latest options' (off: none).
  assert.equal(applied.at(-1).addRules.length, 0);
});

// ---- Keyboard commands ------------------------------------------------------

test("the open-viewer command mirrors the popup: a document tab opens in the viewer, anything else in the empty viewer", async () => {
  activeTabValue = { id: 5, url: "https://x.test/nested/book.epub?x=1" };
  fire("command", "open-viewer");
  await settle();
  assert.equal(calls.tabsCreated.at(-1).url,
    `${VIEWER}?file=${encodeURIComponent("https://x.test/nested/book.epub?x=1")}`);

  // A local document too - file URLs are the shape the file-access toggle exists for.
  activeTabValue = { id: 5, url: "file:///C:/b/a.pdf" };
  fire("command", "open-viewer");
  await settle();
  assert.equal(calls.tabsCreated.at(-1).url, `${VIEWER}?file=${encodeURIComponent("file:///C:/b/a.pdf")}`);

  // An ordinary page opens the viewer's empty state with its file picker - never a silent conversion.
  activeTabValue = { id: 5, url: "https://x.test/page.html" };
  fire("command", "open-viewer");
  await settle();
  assert.equal(calls.tabsCreated.at(-1).url, VIEWER);

  // No tab to act on (no focused window): nothing opens.
  activeTabValue = null;
  const before = calls.tabsCreated.length;
  fire("command", "open-viewer");
  await settle();
  assert.equal(calls.tabsCreated.length, before);
});

test("the toggle-interception command flips the current site in the options and repaints the badge", async () => {
  storedOptions = { enabledByDefault: true, disabledHosts: [] };
  activeTabValue = { id: 7, url: "https://www.books.test/shelf/a.pdf" };

  fire("command", "toggle-interception");
  await settle();
  assert.deepEqual(storedOptions.disabledHosts, ["www.books.test"]);
  assert.equal(badgeText(7), "off", "the tab's cell says its site is now left alone");

  fire("command", "toggle-interception");
  await settle();
  assert.deepEqual(storedOptions.disabledHosts, [], "a second press re-enables the site");
  assert.equal(badgeText(7), "");
});

test("the shortcut toggles allowlist membership and preserves the disable list", async () => {
  storedOptions = { enabledByDefault: true, siteMode: "allowlist", allowedHosts: [], disabledHosts: ["books.test"] };
  activeTabValue = { id: 71, url: "https://books.test/shelf/" };
  fire("command", "toggle-interception");
  await settle();
  assert.deepEqual(storedOptions.allowedHosts, ["books.test"]);
  assert.deepEqual(storedOptions.disabledHosts, ["books.test"]);
  assert.equal(badgeText(71), "");
  fire("command", "toggle-interception");
  await settle();
  assert.deepEqual(storedOptions.allowedHosts, []);
  assert.equal(badgeText(71), "off");
});

test("the toggle-interception command is a no-op on browser pages and while interception is globally off", async () => {
  storedOptions = { enabledByDefault: false, disabledHosts: [] };
  activeTabValue = { id: 8, url: "https://www.books.test/shelf/" };
  fire("command", "toggle-interception");
  await settle();
  assert.deepEqual(storedOptions.disabledHosts, [], "globally off: nothing per-site to toggle");

  storedOptions = { enabledByDefault: true, disabledHosts: [] };
  activeTabValue = { id: 8, url: "chrome://newtab/" };
  fire("command", "toggle-interception");
  await settle();
  assert.deepEqual(storedOptions.disabledHosts, [], "no site, no toggle");
  assert.equal(badgeText(8), undefined, "and nothing is painted for a browser page");
});

// ---- The toolbar badge ------------------------------------------------------

test("badge messages from a viewer tab paint that tab's cell and no other's", async () => {
  await sendMessage({ dht: "badge", t: "job", kind: "convert", phase: "begin" }, { tab: { id: 9 } });
  assert.equal(badgeText(9), "..");
  await sendMessage({ dht: "badge", t: "job", kind: "convert", phase: "progress", done: 3, total: 7 }, { tab: { id: 9 } });
  assert.equal(badgeText(9), "3/7");
  await sendMessage({ dht: "badge", t: "job", kind: "convert", phase: "end" }, { tab: { id: 9 } });
  assert.equal(badgeText(9), "✓", "the conversion's own end is worth a check mark");
  await sendMessage({ dht: "badge", t: "job", kind: "ocr", phase: "begin", done: 0, total: 2 }, { tab: { id: 9 } });
  assert.equal(badgeText(9), "..", "the OCR pass takes the cell over from the finished conversion");
  await sendMessage({ dht: "badge", t: "job", kind: "ocr", phase: "end" }, { tab: { id: 9 } });
  assert.equal(badgeText(9), "✓");
  await sendMessage({ dht: "badge", t: "error" }, { tab: { id: 9 } });
  assert.equal(badgeText(9), "!");

  // A page cannot move another tab's badge, and a message without a sending tab is ignored.
  await sendMessage({ dht: "badge", t: "error" }, { tab: { id: 10 } });
  assert.equal(badgeText(10), "!");
  assert.equal(badgeText(9), "!");
  await sendMessage({ dht: "badge", t: "reset" }, {});
  assert.equal(badgeText(9), "!");
});

test("a navigation drops the tab's badge state and recomputes the passive off-state from the new URL", async () => {
  storedOptions = { enabledByDefault: true, disabledHosts: ["quiet.test"] };

  tabUrlById.set(9, "https://quiet.test/shelf/");
  fire("tabUpdated", 9, { status: "loading" });
  await settle();
  assert.equal(badgeText(9), "off");

  // The same tab lands on an ordinary site: nothing to announce.
  tabUrlById.set(9, "https://x.test/page.html");
  fire("tabUpdated", 9, { url: "https://x.test/page.html" });
  await settle();
  assert.equal(badgeText(9), "");

  // And a tab that goes away drops its state without a paint: the browser refuses a call aimed at
  // a closed tab with "No tab with id".
  const paintsBefore = calls.badgeTexts.length;
  fire("tabRemoved", 9);
  assert.equal(calls.badgeTexts.length, paintsBefore);
});

test("manifest and README use Alt+Shift+L for toggle-interception (D2HTML-0320)", () => {
  const extRoot = path.join(import.meta.dirname, "..");
  const manifest = JSON.parse(fs.readFileSync(path.join(extRoot, "manifest.json"), "utf8"));
  const readme = fs.readFileSync(path.join(extRoot, "README.md"), "utf8");
  assert.equal(manifest.commands["open-viewer"].suggested_key.default, "Alt+Shift+O");
  assert.equal(manifest.commands["toggle-interception"].suggested_key.default, "Alt+Shift+L");
  assert.notEqual(manifest.commands["toggle-interception"].suggested_key.default, "Alt+Shift+R");
  assert.match(readme, /\*\*Alt\+Shift\+L\*\*/);
  assert.doesNotMatch(readme, /Alt\+Shift\+R/);
});

test("the whole-page OCR entry on a local page without file access explains itself", async () => {
  let allowed = false;
  chrome.extension = { isAllowedFileSchemeAccess: (cb) => cb(allowed) };
  const before = calls.tabsCreated.length;
  const cssBefore = calls.insertCSS.length;
  const info = { menuItemId: "ocr-page", pageUrl: "file:///C:/pages/a.html" };

  fire("menuClicked", info, { id: 71 });
  await settle();
  assert.deepEqual(calls.tabsCreated.slice(before), [{ url: "chrome-extension://test/src/ocr.html?blocked=page" }]);
  assert.equal(calls.insertCSS.length, cssBefore, "no run is started");
  assert.notEqual(badgeText(71), "!");

  allowed = true;
  fire("menuClicked", info, { id: 72 });
  await settle();
  assert.equal(calls.tabsCreated.length, before + 1);
  assert.equal(calls.insertCSS.length, cssBefore + 1, "with access the run starts");
});

