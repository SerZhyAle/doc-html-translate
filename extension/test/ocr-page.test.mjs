import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { register } from "node:module";
import { parseHTML } from "linkedom";

const overlayStub = `
export const ocrLangToHtmlLang = (code) => ({ jpn: "ja", jpn_vert: "ja", eng: "en" })[code] || "en";
export const makeBadge = () => document.createElement("span");
export const overlayImage = async (...args) => globalThis.__overlayImage(...args);
`;
const langStub = `export const langLabel = (code) => code;`;
const hooks = `
export async function resolve(specifier, context, next) {
  if (/(^|\\/)ocr-overlay\\.js/.test(specifier))
    return { url: "data:text/javascript," + encodeURIComponent(${JSON.stringify(overlayStub)}), shortCircuit: true };
  if (/(^|\\/)ocr-lang\\.js/.test(specifier))
    return { url: "data:text/javascript," + encodeURIComponent(${JSON.stringify(langStub)}), shortCircuit: true };
  return next(specifier, context);
}
`;
register(`data:text/javascript,${encodeURIComponent(hooks)}`, import.meta.url);

test("image OCR declares the chosen Japanese source language before recognition", async () => {
  const html = readFileSync(new URL("../src/ocr.html", import.meta.url), "utf8");
  const { document, window } = parseHTML(html);
  assert.equal(document.documentElement.hasAttribute("lang"), false,
    "the initial page must not declare English while OCR is pending");

  globalThis.document = document;
  globalThis.window = window;
  globalThis.location = { search: "?src=https%3A%2F%2Fexample.test%2Fimage.png" };
  globalThis.chrome = {
    storage: { local: { get: async () => ({ options: { ocrLang: "jpn" } }) } },
    i18n: { getMessage: () => "" },
  };
  let called = false;
  globalThis.__overlayImage = async (_src, options) => {
    called = true;
    assert.equal(options.lang, "jpn");
    assert.equal(document.documentElement.lang, "ja");
    assert.equal(document.querySelector('meta[http-equiv="content-language"]').content, "ja");
    const result = document.createElement("div");
    return result;
  };

  await import("../src/ocr.js");
  assert.equal(called, true);
  assert.equal(document.documentElement.lang, "ja");
});

test("image OCR progress updates the bar without duplicating or leaking raw engine status", async () => {
  const html = readFileSync(new URL("../src/ocr.html", import.meta.url), "utf8");
  const { document, window } = parseHTML(html);
  globalThis.document = document;
  globalThis.window = window;
  globalThis.location = { search: "?src=https%3A%2F%2Fexample.test%2Fimage.png" };
  globalThis.chrome = {
    storage: { local: { get: async () => ({ options: { ocrLang: "eng" } }) } },
    i18n: { getMessage: (k) => (k === "ocrProgress" ? "Recognizing text.." : "") },
  };
  const seen = [];
  globalThis.__overlayImage = async (_src, options) => {
    options.onProgress({ status: "loading language traineddata", progress: 0.2 });
    seen.push({
      text: document.getElementById("status-text").textContent,
      width: document.getElementById("progress-bar").style.width,
    });
    options.onProgress({ status: "recognizing text", progress: 0.65 });
    seen.push({
      text: document.getElementById("status-text").textContent,
      width: document.getElementById("progress-bar").style.width,
    });
    return document.createElement("div");
  };

  await import("../src/ocr.js?case=progress");
  assert.deepEqual(seen, [
    { text: "Recognizing text..", width: "20%" },
    { text: "Recognizing text..", width: "65%" },
  ]);
});

test("image OCR keeps the bar after completion with language label and Hide/Show text toggle", async () => {
  const html = readFileSync(new URL("../src/ocr.html", import.meta.url), "utf8");
  const css = readFileSync(new URL("../src/ocr.css", import.meta.url), "utf8");
  assert.doesNotMatch(css, /#status\.done\s*\{\s*display:\s*none/, "status bar stays visible after recognition completes");
  assert.match(css, /#status\.done\s+#progress-bar\s*\{\s*display:\s*none/, "progress bar hides after completion");

  const { document, window } = parseHTML(html);
  globalThis.document = document;
  globalThis.window = window;
  globalThis.location = { search: "?src=https%3A%2F%2Fexample.test%2Fcomic.png" };
  globalThis.chrome = {
    storage: { local: { get: async () => ({ options: { ocrLang: "jpn" } }) } },
    i18n: { getMessage: () => "" },
  };
  globalThis.__overlayImage = async () => document.createElement("div");

  await import("../src/ocr.js?case=toggle");
  await new Promise((r) => setTimeout(r, 10));
  const status = document.getElementById("status");
  const langEl = document.getElementById("ocr-lang");
  const toggleBtn = document.getElementById("btn-ocr-toggle");
  assert.equal(status.classList.contains("done"), true);
  assert.equal(langEl.hidden, false);
  assert.equal(langEl.textContent, "jpn");
  assert.equal(toggleBtn.hidden, false);
  assert.equal(toggleBtn.querySelector(".cap").textContent, "Hide text");
  assert.equal(document.documentElement.classList.contains("ocr-layer-off"), false);

  toggleBtn.dispatchEvent(new window.Event("click"));
  assert.equal(document.documentElement.classList.contains("ocr-layer-off"), true);
  assert.equal(toggleBtn.querySelector(".cap").textContent, "Show text");

  toggleBtn.dispatchEvent(new window.Event("click"));
  assert.equal(document.documentElement.classList.contains("ocr-layer-off"), false);
  assert.equal(toggleBtn.querySelector(".cap").textContent, "Hide text");
});

test("image OCR hides the Hide text toggle when no text plates were found", async () => {
  const html = readFileSync(new URL("../src/ocr.html", import.meta.url), "utf8");
  const { document, window } = parseHTML(html);
  globalThis.document = document;
  globalThis.window = window;
  globalThis.location = { search: "?src=https%3A%2F%2Fexample.test%2Fblank.png" };
  globalThis.chrome = {
    storage: { local: { get: async () => ({ options: { ocrLang: "eng" } }) } },
    i18n: { getMessage: () => "" },
  };
  globalThis.__overlayImage = async () => {
    const el = document.createElement("div");
    el.classList.add("ocr-empty");
    return el;
  };

  await import("../src/ocr.js?case=empty");
  await new Promise((r) => setTimeout(r, 10));
  assert.equal(document.getElementById("status").classList.contains("done"), true);
  assert.equal(document.getElementById("ocr-lang").hidden, false);
  assert.equal(document.getElementById("btn-ocr-toggle").hidden, true);
});

test("a refused whole-page run is explained, with the way to allow it", async () => {
  const html = readFileSync(new URL("../src/ocr.html", import.meta.url), "utf8");
  const { document, window } = parseHTML(html);
  globalThis.document = document;
  globalThis.window = window;
  window.top = window.self = window;
  globalThis.location = { search: "?blocked=page" };
  globalThis.chrome = { i18n: { getMessage: () => "" } };
  globalThis.__overlayImage = async () => { throw new Error("must not run"); };

  await import("../src/ocr.js?case=blocked-page");
  await new Promise((r) => setTimeout(r, 10));
  const mount = document.getElementById("ocr-mount");
  assert.match(mount.textContent, /This page is a local file/);
  assert.equal(mount.querySelector("button").textContent, "Open the extensions page");
});
