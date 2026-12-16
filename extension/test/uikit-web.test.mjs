// Vendored Sza.UiKit.Web 0.1.0 integration guards (D2HTML-0184): verifies byte-for-byte identity
// with cmd/doc-html-ui/uikit/, MV3 CSP compliance (no eval or remote URLs), HTML wiring order
// across extension UI pages (with ocr-host.html intentionally excluded), and runtime API behavior.

import test from "node:test";
import assert from "node:assert/strict";
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import vm from "node:vm";
import { parseHTML } from "linkedom";

const extRoot = path.join(import.meta.dirname, "..");
const extUiKit = path.join(extRoot, "src", "uikit");
const guiUiKit = path.join(extRoot, "..", "cmd", "doc-html-ui", "uikit");

const VENDORED_FILES = [
  "tokens.css",
  "glyphs.css",
  "sza-uikit.css",
  "sza-uikit.js",
  "sza-uikit.mjs",
  "VERSION.json",
  "LICENSE.txt",
  "COVERAGE.md",
];

const UI_PAGES = ["options.html", "popup.html", "viewer.html", "save.html", "ocr.html"];

test("vendored Sza.UiKit.Web files match VERSION.json and cmd/doc-html-ui/uikit byte-for-byte", () => {
  const version = JSON.parse(fs.readFileSync(path.join(extUiKit, "VERSION.json"), "utf8"));
  assert.equal(version.library, "Sza.UiKit.Web");
  assert.equal(version.version, "0.1.0");
  assert.equal(version.tokenSource, "Sza.UiKit 0.3.0");
  assert.equal(version.governingContract, "PAGE-STYLE 3.15");

  for (const name of VENDORED_FILES) {
    const extBytes = fs.readFileSync(path.join(extUiKit, name));
    const guiBytes = fs.readFileSync(path.join(guiUiKit, name));
    const extHash = crypto.createHash("sha256").update(extBytes).digest("hex");
    const guiHash = crypto.createHash("sha256").update(guiBytes).digest("hex");
    assert.equal(extHash, guiHash, `uikit/${name} drifted between extension/src and cmd/doc-html-ui`);
  }
});

test("vendored Sza.UiKit.Web scripts and styles satisfy MV3 CSP with zero remote or eval calls", () => {
  for (const name of ["tokens.css", "glyphs.css", "sza-uikit.css", "sza-uikit.js", "sza-uikit.mjs"]) {
    const text = fs.readFileSync(path.join(extUiKit, name), "utf8");
    for (const bad of ["eval(", "new Function(", "http://", "https://", "fetch(", "XMLHttpRequest"]) {
      assert.ok(!text.includes(bad), `uikit/${name} contains forbidden MV3 pattern ${bad}`);
    }
  }
});

test("extension UI pages wire Sza.UiKit.Web in order and ocr-host.html stays UI-less", () => {
  for (const file of UI_PAGES) {
    const html = fs.readFileSync(path.join(extRoot, "src", file), "utf8");
    assert.match(html, /<html[^>]*\bdata-uk-profile="ordinary"/, `${file}: missing data-uk-profile`);
    const tokIdx = html.indexOf('<link rel="stylesheet" href="uikit/tokens.css">');
    const glyIdx = html.indexOf('<link rel="stylesheet" href="uikit/glyphs.css">');
    const cssIdx = html.indexOf('<link rel="stylesheet" href="uikit/sza-uikit.css">');
    assert.ok(tokIdx >= 0 && glyIdx > tokIdx && cssIdx > glyIdx, `${file}: uikit stylesheet order`);
    assert.ok(html.includes('<script src="uikit/sza-uikit.js"></script>'), `${file}: missing classic sza-uikit.js`);
    assert.doesNotMatch(html, /<script(?![^>]*\bsrc=)/, `${file}: inline script`);
  }
  const host = fs.readFileSync(path.join(extRoot, "src", "ocr-host.html"), "utf8");
  assert.ok(!host.includes("uikit/"), "ocr-host.html is UI-less and must not load uikit assets");
});

test("sza-uikit.js initializes cleanly in a DOM and handles themes, RTL, and strings", () => {
  const { document, window } = parseHTML("<!doctype html><html lang=\"en\" data-uk-profile=\"ordinary\"><body></body></html>");
  const code = fs.readFileSync(path.join(extUiKit, "sza-uikit.js"), "utf8");
  const ctx = vm.createContext({
    document,
    window,
    HTMLElement: window.HTMLElement,
    customElements: window.customElements,
    navigator: {},
    setTimeout,
    clearTimeout,
  });
  ctx.window.document = document;
  vm.runInContext(code, ctx);
  const kit = ctx.window.SzaUiKit;
  assert.ok(kit);
  assert.equal(kit.version, "0.1.0");
  kit.setTheme("light");
  assert.equal(document.documentElement.getAttribute("data-theme"), "light");
  kit.setLang("ar");
  assert.equal(document.documentElement.getAttribute("dir"), "rtl");
  kit.setLang("ur");
  assert.equal(document.documentElement.getAttribute("dir"), "rtl");
  kit.setLang("en");
  assert.equal(document.documentElement.getAttribute("dir"), "ltr");
  assert.equal(kit.t("Копировать"), "Copy");
});

test("extension UI pages migrate to Sza.UiKit.Web component forms with start-aligned rail", () => {
  const optionsHtml = fs.readFileSync(path.join(extRoot, "src", "options.html"), "utf8");
  for (const cls of ["uk-shell", "uk-rail", "uk-nav-row", "uk-page-header", "uk-group", "uk-row", "uk-check", "uk-btn", "<sza-dialog"]) {
    assert.ok(optionsHtml.includes(cls), `options.html missing ${cls}`);
  }
  const optionsCss = fs.readFileSync(path.join(extRoot, "src", "options.css"), "utf8");
  assert.match(optionsCss, /justify-content:\s*flex-start;/, "rail rows stay start-aligned");
  assert.match(optionsCss, /text-align:\s*start;/, "rail rows align text to start");

  const popupHtml = fs.readFileSync(path.join(extRoot, "src", "popup.html"), "utf8");
  for (const cls of ["uk-page-header", "uk-notice", "uk-btn", "uk-check", "uk-group"]) {
    assert.ok(popupHtml.includes(cls), `popup.html missing ${cls}`);
  }
  const viewerHtml = fs.readFileSync(path.join(extRoot, "src", "viewer.html"), "utf8");
  for (const cls of ["uk-command-bar", "uk-btn", "uk-select", "uk-number", "uk-input", "uk-status-line"]) {
    assert.ok(viewerHtml.includes(cls), `viewer.html missing ${cls}`);
  }
  const saveHtml = fs.readFileSync(path.join(extRoot, "src", "save.html"), "utf8");
  for (const cls of ["uk-page-header", "uk-status-line", "uk-notice", "uk-btn"]) {
    assert.ok(saveHtml.includes(cls), `save.html missing ${cls}`);
  }
  const ocrHtml = fs.readFileSync(path.join(extRoot, "src", "ocr.html"), "utf8");
  for (const cls of ["uk-status-line", "uk-page"]) {
    assert.ok(ocrHtml.includes(cls), `ocr.html missing ${cls}`);
  }
  const ocrDoc = parseHTML(ocrHtml).document;
  assert.equal(ocrDoc.documentElement.hasAttribute("lang"), false, "ocr.html keeps chrome lang unset");
});
