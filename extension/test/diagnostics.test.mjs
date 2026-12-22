// The diagnostics report is the browser edition's whole answer to "send the author some
// evidence". It has to carry enough to act on and nothing the user did not agree to hand over,
// so both halves are pinned here: the fields that must be present, and the ones that must not.

import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { strFromU8, unzipSync } from "../vendor/fflate.js";

const root = path.join(import.meta.dirname, "..");
const LOCALES = ["en", "ru", "uk", "de", "it", "es", "fr", "pt", "ar", "hi", "bn", "ur", "zh_CN"];

test("review ZIP contains the exact diagnostic envelope", async () => {
  const { diagnosticArchive, DIAGNOSTIC_ENTRY, reportEnvelope } = await import("../src/diagnostics.js");
  const envelope = await reportEnvelope("1.2.3", {});
  const file = diagnosticArchive(envelope, new Date("2026-12-07T01:02:03Z"));
  assert.equal(file.name, "doc-html-translate-logs-20261207-010203.zip");
  assert.equal(file.type, "application/zip");
  const entries = unzipSync(new Uint8Array(await file.arrayBuffer()));
  assert.deepEqual(Object.keys(entries), [DIAGNOSTIC_ENTRY]);
  assert.equal(strFromU8(entries[DIAGNOSTIC_ENTRY]), envelope);
});

test("the review ZIP carries the detailed log as its own entry when one was kept", async () => {
  const { diagnosticArchive, DIAGNOSTIC_ENTRY, LOG_ENTRY } = await import("../src/diagnostics.js");
  const file = diagnosticArchive("{}\n", new Date("2026-12-07T01:02:03Z"), "a line\n");
  const entries = unzipSync(new Uint8Array(await file.arrayBuffer()));
  assert.deepEqual(Object.keys(entries), [DIAGNOSTIC_ENTRY, LOG_ENTRY]);
  assert.equal(strFromU8(entries[LOG_ENTRY]), "a line\n");
});

// diagnostics.js reads chrome.storage and navigator; stub both before importing it.
const store = {};
globalThis.chrome = {
  storage: {
    local: {
      get: async (key) => (key in store ? { [key]: store[key] } : {}),
      set: async (obj) => Object.assign(store, obj),
    },
  },
  i18n: { getUILanguage: () => "en" },
};
// Node ships its own read-only `navigator`, so the browser's has to be defined over it.
Object.defineProperty(globalThis, "navigator", {
  value: { platform: "Win32", userAgent: "Mozilla/5.0 Test" },
  configurable: true,
});

const { recordRun, readRun, reportText, reportEnvelope, SCHEMA_VERSION } = await import("../src/diagnostics.js");

test("reportText names the version and the last format", async () => {
  await recordRun({ format: "epub", pages: 42 });

  const text = await reportText("26.811.1600", { theme: "dark", disabledHosts: ["example.com", "example.org"] });
  assert.match(text, /version: 26\.811\.1600/);
  assert.match(text, /last format: epub/);
  assert.match(text, /last pages: 42/);
  assert.match(text, /theme: dark/);
});

test("the report carries no URL and no host name", async () => {
  await recordRun({ format: "pdf", pages: 3 });

  const text = await reportText("26.811.1600", {
    disabledHosts: ["secret-intranet.example.com"], allowedHosts: ["private-library.example.com"], siteMode: "allowlist",
  });
  assert.ok(!text.includes("http"), `report contains a URL:\n${text}`);
  assert.ok(!text.includes("secret-intranet.example.com"), `report names a disabled host:\n${text}`);
  assert.ok(!text.includes("private-library.example.com"), `report names an allowed host:\n${text}`);
  // The count is what a report needs; which sites someone reads is not diagnostic.
  assert.match(text, /disabled hosts: 1/);
  assert.match(text, /allowed hosts: 1/);
  assert.match(text, /site mode: allowlist/);
});

test("recordRun keeps no document identity and truncates the error", async () => {
  await recordRun({ format: "fb2", pages: 7, error: "x".repeat(500) });

  const run = await readRun();
  assert.deepEqual(Object.keys(run).sort(), ["at", "error", "format", "pages"]);
  assert.equal(run.error.length, 200);
});

test("the About block's keys exist in every locale", () => {
  for (const dir of LOCALES) {
    const messages = JSON.parse(fs.readFileSync(path.join(root, "_locales", dir, "messages.json"), "utf8"));
    for (const key of ["optAbout", "btnCopyDiag", "optCopied", "diagHint", "btnSaveDiag", "reportFileFacts",
      "reportPrivacy", "reportPreview", "reportCancel", "reportDownload", "reportShare",
      "reportBuildFailed", "reportShareFailed", "optDiagSaved"]) {
      assert.ok(key in messages, `${dir}: missing key ${key}`);
      assert.ok(messages[key].message.trim() !== "", `${dir}: empty message for ${key}`);
    }
  }
});

test("a new run forgets the previous run's error and page count", async () => {
  await recordRun({ format: "pdf" });
  await recordRun({ pages: 12 });
  await recordRun({ error: "Couldn't open this PDF" });
  await recordRun({ format: "epub" });
  const run = await readRun();
  assert.equal(run.format, "epub");
  assert.equal(run.error, "");
  assert.equal(run.pages, 0);
});

test("unawaited writes land in call order without overwriting each other", async () => {
  recordRun({ format: "txt" });
  recordRun({ pages: 3 });
  await recordRun({ error: "late" });
  const run = await readRun();
  assert.deepEqual([run.format, run.pages, run.error], ["txt", 3, "late"]);
});

test("reportText emits strictly count-only host metrics and expected fields only", async () => {
  await recordRun({ format: "epub", pages: 50, error: "" });
  const text = await reportText("26.811.1600", {
    theme: "light",
    disabledHosts: ["a.com", "b.com"],
    allowedHosts: ["c.com"],
  });
  const lines = text.trim().split("\n");
  const fieldKeys = lines.map((l) => l.split(":")[0].trim());
  const expectedKeys = [
    "edition", "version", "platform", "user agent", "interface language",
    "auto reflow", "site mode", "theme", "source language", "ocr", "ocr language",
    "disabled hosts", "allowed hosts", "last format", "last pages", "last error", "last run at",
  ];
  assert.deepEqual(fieldKeys, expectedKeys);
  // Disabled and allowed hosts must be numeric counts only
  const disabledLine = lines.find((l) => l.startsWith("disabled hosts:"));
  const allowedLine = lines.find((l) => l.startsWith("allowed hosts:"));
  assert.equal(disabledLine, "disabled hosts: 2");
  assert.equal(allowedLine, "allowed hosts: 1");
});

// DIAGNOSTIC-REPORT 8 A: the clipboard carries the single JSON envelope, and the readable lines
// travel inside it (8 B). It stays count-only like the text.
test("reportEnvelope is the JSON envelope with the readable lines beside the facts", async () => {
  await recordRun({ format: "epub", pages: 12, error: "" });
  const raw = await reportEnvelope("26.811.1600", {
    theme: "dark", disabledHosts: ["secret-intranet.example.com", "b.com"], allowedHosts: ["private-library.example.com"],
  });
  const env = JSON.parse(raw);
  assert.equal(env.schemaVersion, SCHEMA_VERSION);
  assert.equal(env.schemaVersion, 1);
  assert.match(env.timestamp, /^\d{4}-\d\d-\d\dT/);
  assert.deepEqual(env.app, { id: "doc-html-translate", version: "26.811.1600", edition: "browser extension" });
  assert.equal(env.environment.platform, "Win32");
  assert.equal(env.options.theme, "dark");
  assert.equal(env.options.disabledHosts, 2);
  assert.equal(env.options.allowedHosts, 1);
  assert.deepEqual(env.lastRun, { format: "epub", pages: 12, error: "", at: env.lastRun.at });
  // The readable lines are exactly reportText's, so the two carriers cannot drift.
  assert.deepEqual(env.report, (await reportText("26.811.1600", {
    theme: "dark", disabledHosts: ["secret-intranet.example.com", "b.com"], allowedHosts: ["private-library.example.com"],
  })).trimEnd().split("\n"));
  assert.ok(!raw.includes("secret-intranet.example.com") && !raw.includes("private-library.example.com"),
    `the envelope names a host:\n${raw}`);
  assert.ok(!raw.includes("http"), `the envelope contains a URL:\n${raw}`);
});
