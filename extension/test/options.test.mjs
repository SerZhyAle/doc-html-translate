// Behaviour tests for options.js: serialized concurrent edits without storage-sync snap-back,
// rejection recovery, LTR isolation of <html lang> in RTL locales, and re-translation of active
// ".saved.show" flashes on UI language changes.

import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { register } from "node:module";
import { parseHTML } from "linkedom";
import { DEFAULT_OPTIONS } from "../src/defaults.js";
import { OPTIONS_PAGES } from "../src/ui-settings.js";

const HOOKS = `
export async function resolve(specifier, context, next) {
  if (/(^|\\/)vendor\\/fflate\\.js$/.test(specifier)) {
    return {
      url: "data:text/javascript," + encodeURIComponent("export const strToU8 = (s) => new TextEncoder().encode(s); export const zipSync = () => new Uint8Array();"),
      shortCircuit: true,
    };
  }
  if (/(^|\\/)vendor\\//.test(specifier)) {
    return { url: "data:text/javascript," + encodeURIComponent("export default {};"), shortCircuit: true };
  }
  return next(specifier, context);
}
`;
register(`data:text/javascript,${encodeURIComponent(HOOKS)}`, import.meta.url);

const root = path.join(import.meta.dirname, "..");
const OPTIONS_HTML = fs.readFileSync(path.join(root, "src", "options.html"), "utf8")
  .replace(/<script[^>]*src="options\.js"[^>]*><\/script>/, "")
  .replace(/<script[^>]*src="uikit\/sza-uikit\.js"[^>]*><\/script>/, "")
  .replace(/<script[^>]*src="ui-boot\.js"[^>]*><\/script>/, "");

const readLocale = (dir) => JSON.parse(fs.readFileSync(path.join(root, "_locales", dir, "messages.json"), "utf8"));

let caseSeq = 0;

async function flushAsync(rounds = 8) {
  for (let i = 0; i < rounds; i++) await new Promise((r) => setTimeout(r, 5));
}

async function openOptions(initialOptions = {}, { uiLang = "", asyncGetDelayMs = 0, asyncSetDelayMs = 0, onSet = null } = {}) {
  const { document, window } = parseHTML(OPTIONS_HTML);
  for (const sel of document.querySelectorAll("select")) {
    let val = "";
    const firstOpt = sel.querySelector("option");
    if (firstOpt) val = firstOpt.getAttribute("value") ?? firstOpt.textContent;
    Object.defineProperty(sel, "value", {
      configurable: true,
      get() {
        const opts = [...sel.querySelectorAll("option")];
        const match = opts.find((o) => (o.getAttribute("value") ?? o.textContent) === val);
        if (match) return val;
        return opts.length ? (opts[0].getAttribute("value") ?? opts[0].textContent) : "";
      },
      set(v) {
        const s = String(v);
        const opts = [...sel.querySelectorAll("option")];
        val = opts.some((o) => (o.getAttribute("value") ?? o.textContent) === s) ? s : "";
      },
    });
  }
  if (!document.activeElement) {
    Object.defineProperty(document, "activeElement", { value: document.body, configurable: true });
  }
  for (const p of OPTIONS_PAGES) {
    const pageEl = document.getElementById(`page-${p}`);
    if (pageEl) pageEl.getBoundingClientRect = () => ({ top: 0 });
  }
  document.getElementById("pane").getBoundingClientRect = () => ({ top: 0 });

  globalThis.document = document;
  globalThis.window = window;
  globalThis.Event = window.Event;
  globalThis.getComputedStyle = () => ({ display: "none" });

  const store = {
    options: { ...DEFAULT_OPTIONS, ...structuredClone(initialOptions) },
    uiLang,
    uiState: { page: "general", groups: {} },
  };
  const listeners = new Set();
  const enMessages = readLocale("en");
  let setHook = onSet;
  let getDelay = asyncGetDelayMs;
  let setDelay = asyncSetDelayMs;

  function emitChanged(changes) {
    for (const fn of [...listeners]) fn(changes, "local");
  }

  globalThis.chrome = {
    runtime: {
      getURL: (p) => `chrome-extension://test/${p}`,
      getManifest: () => ({ version: "26.1221.0000" }),
    },
    storage: {
      onChanged: {
        addListener: (fn) => listeners.add(fn),
        removeListener: (fn) => listeners.delete(fn),
      },
      local: {
        get: async (keys) => {
          if (getDelay > 0) await new Promise((r) => setTimeout(r, getDelay));
          const out = {};
          for (const k of [].concat(keys)) if (k in store) out[k] = structuredClone(store[k]);
          return out;
        },
        set: async (obj) => {
          if (setHook) await setHook(obj, store);
          if (setDelay > 0) await new Promise((r) => setTimeout(r, setDelay));
          const changes = {};
          for (const [k, v] of Object.entries(obj)) {
            changes[k] = { oldValue: structuredClone(store[k]), newValue: structuredClone(v) };
            store[k] = structuredClone(v);
          }
          emitChanged(changes);
        },
      },
    },
    i18n: {
      getMessage: (key) => (enMessages[key] ? enMessages[key].message : ""),
      getUILanguage: () => "en",
    },
  };

  globalThis.fetch = async (url) => {
    const m = String(url).match(/_locales\/([^/]+)\/messages\.json$/);
    if (!m) return new Response("", { status: 404 });
    const file = path.join(root, "_locales", m[1], "messages.json");
    if (!fs.existsSync(file)) return new Response("", { status: 404 });
    return new Response(fs.readFileSync(file, "utf8"), {
      status: 200,
      headers: { "content-type": "application/json" },
    });
  };

  await import(`../src/options.js?case=${++caseSeq}`);
  await flushAsync(8);

  const setSelect = (id, value) => {
    const el = document.getElementById(id);
    el.value = value;
    el.dispatchEvent(new window.Event("change", { bubbles: true }));
  };
  const setCheckbox = (id, checked) => {
    const el = document.getElementById(id);
    el.checked = checked;
    el.dispatchEvent(new window.Event("change", { bubbles: true }));
  };
  const externalOptionsUpdate = async (patch) => {
    const prev = structuredClone(store.options);
    const next = { ...prev, ...structuredClone(patch) };
    store.options = next;
    emitChanged({ options: { oldValue: prev, newValue: structuredClone(next) } });
    await flushAsync(4);
  };

  return {
    document,
    window,
    store,
    setSelect,
    setCheckbox,
    externalOptionsUpdate,
    setWriteHook: (fn) => { setHook = fn; },
    setDelays: ({ get, set }) => {
      if (get !== undefined) getDelay = get;
      if (set !== undefined) setDelay = set;
    },
  };
}

test("rapid Interface edits persist every value and never snap back during intermediate storage events", async () => {
  const { document, store, setSelect } = await openOptions(
    { uiSize: "ordinary", textSize: "ordinary", inputProfile: "auto" },
    { asyncGetDelayMs: 6, asyncSetDelayMs: 6 },
  );

  setSelect("ui-size", "large");
  setSelect("text-size", "large");
  setSelect("input-profile", "touch");

  await flushAsync(20);
  assert.equal(store.options.uiSize, "large");
  assert.equal(store.options.textSize, "large");
  assert.equal(store.options.inputProfile, "touch");
  assert.equal(document.getElementById("ui-size").value, "large");
  assert.equal(document.getElementById("text-size").value, "large");
  assert.equal(document.getElementById("input-profile").value, "touch");
  assert.equal(document.documentElement.getAttribute("data-size"), "large");
  assert.equal(document.documentElement.getAttribute("data-text"), "large");
  assert.equal(document.documentElement.getAttribute("data-input"), "touch");
});

test("rapid General edits persist chromeTheme, theme, and enabledByDefault together", async () => {
  const { document, store, setSelect, setCheckbox } = await openOptions(
    { chromeTheme: "system", theme: "light", enabledByDefault: false },
    { asyncGetDelayMs: 6, asyncSetDelayMs: 6 },
  );

  setSelect("chrome-theme", "dark");
  setSelect("theme", "sepia");
  setCheckbox("enabled", true);

  await flushAsync(20);
  assert.equal(store.options.chromeTheme, "dark");
  assert.equal(store.options.theme, "sepia");
  assert.equal(store.options.enabledByDefault, true);
  assert.equal(document.getElementById("chrome-theme").value, "dark");
  assert.equal(document.getElementById("theme").value, "sepia");
  assert.equal(document.getElementById("enabled").checked, true);
  assert.equal(document.documentElement.getAttribute("data-chrome-theme"), "dark");
});

test("rapid host removals preserve both removals, recover from a write error, and resume external sync", async () => {
  const { document, window, store, setSelect, setWriteHook, externalOptionsUpdate } = await openOptions(
    { disabledHosts: ["alpha.test", "beta.test", "gamma.test"], theme: "light" },
    { asyncGetDelayMs: 4, asyncSetDelayMs: 4 },
  );

  const buttons = [...document.querySelectorAll("#hosts button")];
  assert.equal(buttons.length, 3);
  buttons[0].dispatchEvent(new window.Event("click", { bubbles: true }));
  buttons[2].dispatchEvent(new window.Event("click", { bubbles: true }));
  await flushAsync(16);
  assert.deepEqual(store.options.disabledHosts, ["beta.test"]);

  // A transient write failure must not poison later edits or suppress Saved from later successful writes.
  let failOnce = true;
  setWriteHook(async (obj) => {
    if ("options" in obj && failOnce) {
      failOnce = false;
      throw new Error("temporary storage failure");
    }
  });
  setSelect("theme", "night");
  setSelect("chrome-theme", "dark");
  await flushAsync(16);
  assert.equal(store.options.theme, "light");
  assert.equal(store.options.chromeTheme, "dark");
  assert.equal(document.getElementById("saved-theme").classList.contains("show"), false);
  assert.equal(document.getElementById("saved-chrome-theme").classList.contains("show"), true);

  // External updates (for example from the popup) still sync once local writes drain.
  await externalOptionsUpdate({ theme: "sepia", disabledHosts: ["beta.test", "delta.test"] });
  assert.equal(document.getElementById("theme").value, "sepia");
  assert.equal(document.querySelectorAll("#hosts button").length, 2);
});

test("switching ui-lang to ar and ur keeps <html lang> code literal LTR under RTL document direction", async () => {
  const { document, setSelect } = await openOptions();

  for (const lang of ["ar", "ur"]) {
    setSelect("ui-lang", lang);
    await flushAsync(12);
    assert.equal(document.documentElement.lang, lang);
    assert.equal(document.documentElement.dir, "rtl");
    const code = document.querySelector("#source-lang-hint code");
    assert.ok(code, `${lang}: #source-lang-hint code exists`);
    assert.equal(code.textContent, "<html lang>");
    assert.equal(code.getAttribute("dir"), "ltr");
  }
});

test("active .saved.show flashes re-translate on ui-lang change while inactive spans stay empty", async () => {
  const ar = readLocale("ar");
  const ur = readLocale("ur");
  const { document, setSelect } = await openOptions({ chromeTheme: "system", theme: "light" });

  setSelect("chrome-theme", "dark");
  setSelect("theme", "sepia");
  await flushAsync(10);

  const savedChrome = document.getElementById("saved-chrome-theme");
  const savedTheme = document.getElementById("saved-theme");
  const savedLang = document.getElementById("saved-ui-lang");
  assert.equal(savedChrome.classList.contains("show"), true);
  assert.equal(savedTheme.classList.contains("show"), true);
  assert.equal(savedChrome.textContent, "Saved");
  assert.equal(savedTheme.textContent, "Saved");

  // Switch language while both theme flashes are still visible.
  setSelect("ui-lang", "ar");
  await flushAsync(10);
  assert.equal(savedChrome.textContent, ar.optSaved.message);
  assert.equal(savedTheme.textContent, ar.optSaved.message);
  assert.equal(savedLang.textContent, ar.optSaved.message);

  // Mark chrome-theme inactive and empty, then switch to Urdu: only active spans re-translate.
  savedChrome.classList.remove("show");
  savedChrome.textContent = "";
  setSelect("ui-lang", "ur");
  await flushAsync(10);
  assert.equal(savedChrome.textContent, "");
  assert.equal(savedTheme.textContent, ur.optSaved.message);
  assert.equal(savedLang.textContent, ur.optSaved.message);
});

test("Sites page marks active vs saved inactive list and updates on mode or language change (D2HTML-0321)", async () => {
  const ru = readLocale("ru");
  const { document, setSelect } = await openOptions({
    siteMode: "all",
    disabledHosts: ["off.example.test"],
    allowedHosts: ["on.example.test"],
  });

  const hint = document.querySelector('#page-sites [data-i18n="siteModeHint"]').textContent;
  assert.match(hint, /General/i);
  assert.doesNotMatch(hint, /\babove\b/i);

  const hostsField = document.getElementById("hosts-field");
  const allowedField = document.getElementById("allowed-hosts-field");
  const hostsState = document.getElementById("hosts-state");
  const allowedState = document.getElementById("allowed-hosts-state");

  assert.equal(hostsField.dataset.listState, "active");
  assert.equal(allowedField.dataset.listState, "inactive");
  assert.equal(hostsState.textContent, "Active");
  assert.equal(allowedState.textContent, "Inactive (saved)");

  setSelect("site-mode", "allowlist");
  await flushAsync(10);
  assert.equal(hostsField.dataset.listState, "inactive");
  assert.equal(allowedField.dataset.listState, "active");
  assert.equal(hostsState.textContent, "Inactive (saved)");
  assert.equal(allowedState.textContent, "Active");

  setSelect("ui-lang", "ru");
  await flushAsync(10);
  assert.equal(hostsState.textContent, ru.optSiteListInactive.message);
  assert.equal(allowedState.textContent, ru.optSiteListActive.message);
});

test("Touch-mode option help uses concise data-touch-label while keeping full aria-label/title, and About tables wrap rows in .res-row (D2HTML-0324)", async () => {
  const ru = readLocale("ru");
  const { document, setSelect } = await openOptions({ inputProfile: "touch" });

  const helpBtns = [...document.querySelectorAll(".opt-help")];
  assert.equal(helpBtns.length, 3);
  for (const btn of helpBtns) {
    assert.equal(btn.dataset.touchLabel, "Help");
    assert.match(btn.getAttribute("aria-label"), /^Help: /);
    assert.equal(btn.title, btn.getAttribute("aria-label"));
  }

  const resRows = [...document.querySelectorAll("#res-table > .res-row")];
  const relRows = [...document.querySelectorAll("#rel-table > .res-row")];
  assert.ok(resRows.length >= 4, "res-table renders items in .res-row wrappers");
  assert.ok(relRows.length >= 2, "rel-table renders items in .res-row wrappers");
  for (const row of [...resRows, ...relRows]) {
    assert.ok(row.querySelector(".res-name"), "row has .res-name");
    assert.ok(row.querySelector(".res-what"), "row has .res-what");
    assert.ok(row.querySelector(".res-link"), "row has .res-link");
  }

  const diagHintEl = document.querySelector('#page-about [data-i18n="diagHint"]');
  assert.ok(diagHintEl, "diagHint element exists on About page");
  assert.match(diagHintEl.textContent, /copy/i);
  assert.match(diagHintEl.textContent, /review/i);
  assert.match(diagHintEl.textContent, /download/i);
  assert.equal(diagHintEl.textContent, readLocale("en").diagHint.message);

  setSelect("ui-lang", "ru");
  await flushAsync(10);
  for (const btn of helpBtns) {
    assert.equal(btn.dataset.touchLabel, ru.helpOptShort.message);
    assert.ok(btn.getAttribute("aria-label").startsWith(`${ru.helpOptShort.message}: `));
  }
});
