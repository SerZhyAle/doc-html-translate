import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";

const root = path.resolve(import.meta.dirname, "..");

test("viewer.html, viewer.css, viewer.js and locales wire collapsible reader toolbar", () => {
  const html = fs.readFileSync(path.join(root, "src", "viewer.html"), "utf8");
  const css = fs.readFileSync(path.join(root, "src", "viewer.css"), "utf8");
  const js = fs.readFileSync(path.join(root, "src", "viewer.js"), "utf8");

  assert.match(html, /id="btn-bar-collapse"/);
  assert.match(html, /id="btn-bar-expand"/);
  assert.match(html, /data-glyph="nav\.collapse"/);
  assert.match(html, /data-glyph="nav\.expand"/);
  assert.match(html, /data-i18n-aria="vHideToolbar"/);
  assert.match(html, /data-i18n-aria="vShowToolbar"/);

  assert.match(css, /html\.bar-collapsed #toolbar\s*\{\s*display:\s*none;\s*\}/);
  assert.match(css, /html\.bar-collapsed #btn-bar-expand\s*\{\s*display:\s*inline-flex;\s*\}/);
  assert.match(css, /@media print\s*\{\s*#btn-bar-expand\s*\{\s*display:\s*none !important;\s*\}\s*\}/);

  assert.match(js, /barCollapsed:\s*false/);
  assert.match(js, /bar-collapsed/);
  assert.match(js, /btn-bar-collapse/);
  assert.match(js, /btn-bar-expand/);

  const locales = ["en", "ru", "uk", "de", "it", "es", "fr", "pt", "ar", "hi", "bn", "ur", "zh_CN"];
  for (const loc of locales) {
    const msgs = JSON.parse(fs.readFileSync(path.join(root, "_locales", loc, "messages.json"), "utf8"));
    assert.ok(msgs.vHideToolbar?.message, `${loc} missing vHideToolbar`);
    assert.ok(msgs.vShowToolbar?.message, `${loc} missing vShowToolbar`);
  }
});
