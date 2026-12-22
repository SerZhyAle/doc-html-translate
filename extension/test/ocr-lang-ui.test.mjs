// Behaviour tests for ocr-lang-ui.js - the OCR-language picker the popup and the options page
// both render. The ocr-lang.js dependency is stubbed at resolution (as vendor is in the popup
// tests), so a download can be made to fail and then succeed on retry. What matters here is the
// failure story: it used to vanish into the console while the button silently snapped back.

import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { register } from "node:module";
import { parseHTML } from "linkedom";

const STUB = `
export const LANGS = [
  { code: "eng", name: "English" },
  { code: "deu", name: "German" },
  { code: "rus", name: "Russian" },
];
export const getInstalledLangs = async () => globalThis.__stubInstalled || ["eng"];
export const downloadLang = (...a) => globalThis.__stubDownload(...a);
`;

const HOOKS = `
export async function resolve(specifier, context, next) {
  if (/(^|\\/)ocr-lang\\.js/.test(specifier)) {
    return { url: "data:text/javascript," + encodeURIComponent(${JSON.stringify(STUB)}), shortCircuit: true };
  }
  return next(specifier, context);
}
`;
register(`data:text/javascript,${encodeURIComponent(HOOKS)}`, import.meta.url);

let caseSeq = 0;

async function render({ ocrImages = true, ocrLang = "eng", installed = ["eng"] } = {}) {
  const { document, window } = parseHTML("<!DOCTYPE html><html><body></body></html>");
  globalThis.document = document;
  globalThis.__stubInstalled = installed;
  globalThis.chrome = {
    runtime: { getURL: (p) => `chrome-extension://test/${p}` },
    storage: {
      local: {
        get: async () => ({ options: { ocrImages, ocrLang } }),
        set: async () => {},
      },
    },
    i18n: { getMessage: () => "", getUILanguage: () => "en" },
  };
  const el = document.createElement("div");
  document.body.append(el);
  const { renderOcrLangs } = await import(`../src/ocr-lang-ui.js?case=${++caseSeq}`);
  await renderOcrLangs(el);
  return { el, window };
}

// the row holding lang's name, or null
function rowFor(el, name) {
  return [...el.querySelectorAll(".ocr-lang")].find((r) => r.textContent.includes(name)) || null;
}

test("installed languages are radios, the rest offer a Download button", async () => {
  const { el } = await render();
  assert.ok(rowFor(el, "English").querySelector("input[type=radio]"));
  const deu = rowFor(el, "German");
  assert.ok(!deu.querySelector("input"));
  assert.equal(deu.querySelector("button").textContent, "Download");
});

test("while automatic book OCR is off the language picker and download controls stay available", async () => {
  const { el } = await render({ ocrImages: false });
  assert.ok(rowFor(el, "English").querySelector("input[type=radio]"), "installed language remains selectable");
  const deu = rowFor(el, "German");
  assert.ok(deu, "non-installed languages remain listed");
  assert.equal(deu.querySelector("button").textContent, "Download");
});

test("a failed download is reported inline, next to its button, with a retry that works", async () => {
  const { el, window } = await render();
  let fail = true;
  globalThis.__stubDownload = async () => {
    if (fail) throw new Error("offline");
    globalThis.__stubInstalled = ["eng", "deu"];
  };
  const deu = rowFor(el, "German");
  const btn = deu.querySelector("button");
  btn.dispatchEvent(new window.Event("click"));
  await new Promise((r) => setTimeout(r, 5));

  const err = el.querySelector(".ocr-error");
  assert.ok(err, "the failure is visible on the page, not only in the console");
  assert.match(err.textContent, /Couldn't download German/);
  assert.match(err.textContent, /Check your internet connection and try again/);
  assert.equal(err.getAttribute("role"), "alert");
  assert.equal(btn.disabled, false, "the button is back, so the row itself stays usable");

  fail = false;
  err.querySelector("button").dispatchEvent(new window.Event("click"));
  await new Promise((r) => setTimeout(r, 5));
  assert.equal(el.querySelector(".ocr-error"), null, "a retry that succeeds clears the message");
  assert.ok(rowFor(el, "German").querySelector("input[type=radio]"), "German is now selectable");
});

test("a retry removes a stale failure message before starting over", async () => {
  const { el, window } = await render();
  globalThis.__stubDownload = async () => { throw new Error("offline"); };
  const deu = rowFor(el, "German");
  deu.querySelector("button").dispatchEvent(new window.Event("click"));
  await new Promise((r) => setTimeout(r, 5));
  assert.ok(el.querySelector(".ocr-error"));
  // Pressing Download again (the row's own button) must not stack a second message.
  rowFor(el, "German").querySelector("button").dispatchEvent(new window.Event("click"));
  await new Promise((r) => setTimeout(r, 5));
  assert.equal(el.querySelectorAll(".ocr-error").length, 1);
});

// BUTTONS 2.0 section 3 rule 3: the Download button reserves the width of its widest state, so the row does not
// move as "Downloading N%" replaces "Download"; the glyph survives every caption change.
test("Download keeps a glyph and reserves the width of Downloading 100%", async () => {
  const { el, window } = await render();
  let progress;
  globalThis.__stubDownload = (code, onProgress) => new Promise((resolve) => { progress = (f) => onProgress({ progress: f }); globalThis.__resolveDownload = resolve; });
  const btn = rowFor(el, "German").querySelector("button");
  assert.ok(btn.querySelector("svg"), "action.download is drawn before the caption");
  const cap = btn.querySelector(".cap");
  assert.equal(cap.getAttribute("data-reserve"), "Downloading 100%");
  btn.dispatchEvent(new window.Event("click"));
  await new Promise((r) => setTimeout(r, 5));
  progress(0.42);
  assert.equal(cap.textContent, "Downloading 42%");
  assert.ok(btn.querySelector("svg"), "the glyph survives the caption change");
  assert.equal(btn.disabled, true, "a second click cannot start a second download");
  globalThis.__stubInstalled = ["eng", "deu"];
  globalThis.__resolveDownload();
  await new Promise((r) => setTimeout(r, 5));
  assert.ok(rowFor(el, "German").querySelector("input[type=radio]"));
});

test("an installed language is a radio whose label is the target; the retry carries its glyph", async () => {
  const { el, window } = await render();
  const row = rowFor(el, "English");
  assert.equal(row.querySelector("label.choice").contains(row.querySelector("input")), true);
  globalThis.__stubDownload = async () => { throw new Error("offline"); };
  rowFor(el, "German").querySelector("button").dispatchEvent(new window.Event("click"));
  await new Promise((r) => setTimeout(r, 5));
  const retry = el.querySelector(".ocr-error button");
  assert.ok(retry.querySelector("svg"), "action.retry is drawn before the caption");
  assert.equal(retry.textContent, "Retry");
});

test("missing selected pack keeps eng selectable, offers Download, and preserves preference on reinstall", async () => {
  const { el, window } = await render({ ocrLang: "deu", installed: ["eng"] });
  const engRadio = rowFor(el, "English").querySelector("input[type=radio]");
  assert.ok(engRadio, "built-in English remains selectable");
  assert.equal(engRadio.checked, false, "remembered preference is not overwritten to eng");

  const deuRow = rowFor(el, "German");
  assert.ok(!deuRow.querySelector("input"), "evicted pack is not selectable as a radio");
  const dlBtn = deuRow.querySelector("button");
  assert.equal(dlBtn.textContent, "Download");

  globalThis.__stubDownload = async () => {
    globalThis.__stubInstalled = ["eng", "deu"];
  };
  dlBtn.dispatchEvent(new window.Event("click"));
  await new Promise((r) => setTimeout(r, 5));

  const restoredRadio = rowFor(el, "German").querySelector("input[type=radio]");
  assert.ok(restoredRadio, "reinstalled pack becomes selectable again");
  assert.equal(restoredRadio.checked, true, "saved ocrLang preference is preserved after reinstall");
});

test("installed OCR choices and inline download errors keep compact desktop layout rules", () => {
  const css = readFileSync(new URL("../src/ui-components.css", import.meta.url), "utf8");
  assert.match(css, /\.ocr-lang > \.name \{[^}]*flex:\s*0 1 7\.5em;/,
    "non-installed language names keep a fixed column so Download buttons align");
  assert.match(css, /\.ocr-lang > \.choice \{[^}]*flex:\s*0 1 auto;/,
    "installed radio labels size to their content instead of wrapping (installed) in 7.5em");
  assert.doesNotMatch(css, /\.ocr-lang > \.choice,\s*\.ocr-lang > \.name/,
    "installed radio choices must not share the narrow 7.5em column with .name");
  assert.match(css, /\.ocr-error \{[^}]*width:\s*fit-content;[^}]*max-width:\s*min\(100%,\s*28em\);/,
    "inline error banner matches the OCR list width instead of stretching full viewport");
  assert.match(css, /\.ocr-error > span \{[^}]*flex:\s*0 1 auto;/,
    "inline error text does not grow to push Retry to the far right edge");
});