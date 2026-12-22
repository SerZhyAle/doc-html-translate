import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { parseHTML } from "linkedom";
import { DEFAULT_OPTIONS } from "../src/defaults.js";
import { makeSettingsFile } from "../src/settings-transfer.js";
import { DEFAULT_UI_STATE, OPTIONS_PAGES } from "../src/ui-settings.js";

const optionsHtml = fs.readFileSync(path.join(import.meta.dirname, "..", "src", "options.html"), "utf8");

function setupDom() {
  const { document, window } = parseHTML(optionsHtml);
  // Patch open/close methods onto newly created <sza-dialog> elements for linkedom.
  const origCreateElement = document.createElement.bind(document);
  let showModalError = null;
  document.createElement = (tag, ...rest) => {
    const el = origCreateElement(tag, ...rest);
    if (String(tag).toLowerCase() === "sza-dialog") {
      el.open = () => {
        if (showModalError) throw showModalError;
        el.setAttribute("data-open", "");
      };
      el.close = (val) => {
        if (val !== undefined) el.returnValue = val;
        el.removeAttribute("data-open");
      };
    }
    return el;
  };
  if (!document.activeElement) Object.defineProperty(document, "activeElement", { value: document.body, configurable: true });
  globalThis.document = document;
  globalThis.window = window;
  globalThis.Event = window.Event;
  globalThis.getComputedStyle = () => ({ display: "none" });
  return {
    document,
    setShowModalError: (err) => { showModalError = err; },
  };
}

function setupChromeStorage(initial = {}) {
  const store = structuredClone(initial);
  let getHook = null;
  globalThis.chrome = {
    i18n: {
      getMessage: () => "",
      getUILanguage: () => "en",
    },
    storage: {
      local: {
        get: async (keys) => {
          if (getHook) await getHook(keys);
          const out = {};
          for (const k of [].concat(keys)) if (k in store) out[k] = structuredClone(store[k]);
          return out;
        },
        set: async (obj) => { Object.assign(store, structuredClone(obj)); },
      },
    },
  };
  return {
    store,
    setGetHook: (fn) => { getHook = fn; },
  };
}

const { document, setShowModalError } = setupDom();
const storage = setupChromeStorage({ options: { ...DEFAULT_OPTIONS, theme: "dark" }, uiLang: "ru", uiState: { page: "data", groups: {} } });

const { confirmDialog } = await import("../src/ui-dialog.js");
const { initSettingsTransfer, SETTING_LABELS, settingLabel } = await import("../src/options-data.js");
const { setUiState, getUiState } = await import("../src/options-store.js");
const { initNav, showPage, flushNavState } = await import("../src/options-nav.js");

let appliedCount = 0;
let appliedGroups = [];
initSettingsTransfer({
  groups: { apply: (g) => appliedGroups.push(structuredClone(g)) },
  flushNav: flushNavState,
  onApplied: async () => { appliedCount++; },
});

function click(id) {
  document.getElementById(id).dispatchEvent(new globalThis.Event("click", { bubbles: true }));
}

function pickImportFile(obj, readDelayPromise = null, name = "settings.json") {
  const input = document.getElementById("import-file");
  const text = JSON.stringify(obj);
  const file = {
    name,
    size: text.length,
    text: async () => {
      if (readDelayPromise) await readDelayPromise;
      return text;
    },
  };
  Object.defineProperty(input, "files", { value: [file], configurable: true });
  input.dispatchEvent(new globalThis.Event("change", { bubbles: true }));
}

async function flushMicrotasks(rounds = 8) {
  for (let i = 0; i < rounds; i++) await Promise.resolve();
}

test("confirmDialog resolves overlapping calls to false without stacking or sharing true", async () => {
  const first = confirmDialog({ message: "First?", confirmLabel: "Yes", confirmGlyph: "action.reset", danger: true });
  const second = confirmDialog({ message: "Second?", confirmLabel: "Yes", confirmGlyph: "action.import", danger: true });
  assert.equal(document.querySelectorAll("sza-dialog[data-open]").length, 1);
  assert.equal(await second, false);

  const dlg = document.querySelector("sza-dialog[data-open]");
  dlg.close("yes");
  assert.equal(await first, true);
  assert.equal(document.querySelectorAll("sza-dialog:not(#diag-review)").length, 0);
});

test("confirmDialog clears open lock if open throws", async () => {
  setShowModalError(new Error("dialog failed"));
  await assert.rejects(
    confirmDialog({ message: "Broken?", confirmLabel: "Yes", confirmGlyph: "action.reset" }),
    /dialog failed/,
  );
  setShowModalError(null);

  const next = confirmDialog({ message: "Works?", confirmLabel: "Yes", confirmGlyph: "action.reset" });
  const dlg = document.querySelector("sza-dialog[data-open]");
  assert.ok(dlg);
  dlg.close("no");
  assert.equal(await next, false);
});

test("rapid double-click on reset opens one dialog and applies store once", async () => {
  Object.assign(storage.store, {
    options: { ...DEFAULT_OPTIONS, theme: "sepia" },
    uiLang: "de",
    uiState: { page: "data", groups: { aboutSupport: false }, scroll: { about: { id: "grp", off: 20 } } },
  });
  appliedCount = 0;
  appliedGroups = [];

  let releaseGet;
  let holds = 0;
  storage.setGetHook(async () => {
    if (holds++ === 0) await new Promise((resolve) => { releaseGet = resolve; });
  });

  click("reset-settings");
  click("reset-settings");
  await flushMicrotasks();
  releaseGet();
  storage.setGetHook(null);
  await flushMicrotasks(16);

  const dialogs = document.querySelectorAll("sza-dialog[data-open]");
  assert.equal(dialogs.length, 1);
  dialogs[0].close("yes");
  await flushMicrotasks(20);

  assert.equal(appliedCount, 1);
  assert.deepEqual(appliedGroups, [{}]);
  assert.equal(storage.store.options.theme, DEFAULT_OPTIONS.theme);
  assert.deepEqual(storage.store.uiState, {
    page: DEFAULT_UI_STATE.page,
    groups: {},
    scroll: { about: { id: "grp", off: 20 } },
  });
});

test("overlapping import and reset clicks do not cross-confirm or double-apply", async () => {
  Object.assign(storage.store, {
    options: { ...DEFAULT_OPTIONS, theme: "light" },
    uiLang: "",
    uiState: { page: "data", groups: {} },
  });
  appliedCount = 0;

  let releaseText;
  const textGate = new Promise((resolve) => { releaseText = resolve; });
  const imported = makeSettingsFile({ ...DEFAULT_OPTIONS, theme: "night" }, "fr", { page: "about", groups: { aboutRelated: true } });

  pickImportFile(imported, textGate, "night.json");
  click("reset-settings");
  await flushMicrotasks();
  releaseText();
  await flushMicrotasks(16);

  const dialogs = document.querySelectorAll("sza-dialog[data-open]");
  assert.equal(dialogs.length, 1);
  assert.match(dialogs[0].querySelector("#dlgMessage").textContent, /night\.json/);
  dialogs[0].close("yes");
  await flushMicrotasks(20);

  assert.equal(appliedCount, 1);
  assert.equal(storage.store.options.theme, "night");
  assert.equal(storage.store.uiLang, "fr");
  assert.deepEqual(storage.store.uiState, { page: "about", groups: { aboutRelated: true } });
});

test("import/reset flushes debounced navigation timer and serializes with setUiState", async () => {
  Object.assign(storage.store, {
    options: { ...DEFAULT_OPTIONS, theme: "light" },
    uiLang: "",
    uiState: { page: "general", groups: {}, scroll: { about: { id: "about-ver", off: 12 } } },
  });
  appliedCount = 0;
  for (const p of OPTIONS_PAGES) {
    const pageEl = document.getElementById(`page-${p}`);
    if (pageEl) pageEl.getBoundingClientRect = () => ({ top: 0 });
  }
  document.getElementById("pane").getBoundingClientRect = () => ({ top: 0 });
  await initNav();

  // Switch page (arms 250ms debounce timer in options-nav.js), then import a file with no meaningful changes
  // (only ui.page/groups differ, so it writes immediately without a dialog) and queue a concurrent setUiState.
  showPage("data");
  const imported = makeSettingsFile({ ...DEFAULT_OPTIONS, theme: "light" }, "", { page: "about", groups: { aboutSupport: false } });
  const unawaitedGroupWrite = setUiState({ groups: { popupOcrLangs: true } });
  pickImportFile(imported);
  await unawaitedGroupWrite;
  await new Promise((resolve) => setTimeout(resolve, 320));

  const finalState = await getUiState();
  assert.equal(finalState.page, "about", "debounced nav timer was flushed and did not overwrite imported page");
  assert.deepEqual(finalState.groups, { aboutSupport: false });
  assert.deepEqual(finalState.scroll, { about: { id: "about-ver", off: 12 } });
});

test("settings import confirmation and status show human-readable labels for every setting key (D2HTML-0324)", async () => {
  const enMessages = JSON.parse(fs.readFileSync(path.join(import.meta.dirname, "..", "_locales", "en", "messages.json"), "utf8"));
  const allKeys = [...Object.keys(DEFAULT_OPTIONS), "uiLang"];
  for (const key of allKeys) {
    assert.ok(key in SETTING_LABELS, `SETTING_LABELS missing key: ${key}`);
    const [msgKey, fallback] = SETTING_LABELS[key];
    assert.ok(msgKey in enMessages, `en/messages.json missing key: ${msgKey} (for ${key})`);
    assert.ok(fallback && fallback !== key, `fallback for ${key} must be human-readable`);
    assert.equal(settingLabel(key), fallback);
  }

  Object.assign(storage.store, {
    options: { ...DEFAULT_OPTIONS },
    uiLang: "",
    uiState: { page: "data", groups: {} },
  });
  const imported = makeSettingsFile({
    ...DEFAULT_OPTIONS,
    enabledByDefault: true,
    theme: "dark",
    ocrLang: "rus",
    uiSize: "large",
    textSize: "large",
    inputProfile: "touch",
    chromeTheme: "dark",
  }, "ru", { page: "data", groups: {} });

  pickImportFile(imported, null, "backup.json");
  await flushMicrotasks(16);

  const dlg = document.querySelector("sza-dialog[data-open]");
  assert.ok(dlg, "confirmation dialog opened");
  const confirmText = dlg.querySelector("#dlgMessage").textContent;
  const expectedLabels = [
    "Reflow documents automatically",
    "Reading theme",
    "Recognition language",
    "Interface size",
    "Text size",
    "Controls",
    "Interface theme",
    "Interface language",
  ];
  for (const label of expectedLabels) {
    assert.ok(confirmText.includes(label), `confirm message missing "${label}": ${confirmText}`);
  }
  for (const rawKey of ["enabledByDefault", "ocrLang", "uiSize", "textSize", "inputProfile", "chromeTheme", "uiLang"]) {
    assert.ok(!confirmText.includes(rawKey), `confirm message leaked raw key "${rawKey}": ${confirmText}`);
  }

  dlg.close("yes");
  await flushMicrotasks(20);

  const statusText = document.getElementById("settings-status").textContent;
  for (const label of expectedLabels) {
    assert.ok(statusText.includes(label), `status message missing "${label}": ${statusText}`);
  }
  for (const rawKey of ["enabledByDefault", "ocrLang", "uiSize", "textSize", "inputProfile", "chromeTheme", "uiLang"]) {
    assert.ok(!statusText.includes(rawKey), `status message leaked raw key "${rawKey}": ${statusText}`);
  }
});
