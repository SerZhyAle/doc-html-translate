// The detailed log (log.js, ticket D2HTML-0376): off means nothing is kept, on means the steps are
// kept without the names and addresses of what the reader opened.

import test from "node:test";
import assert from "node:assert/strict";

const store = {};
globalThis.chrome = {
  storage: {
    local: {
      get: async (keys) => Object.fromEntries([].concat(keys).filter((k) => k in store).map((k) => [k, store[k]])),
      set: async (obj) => Object.assign(store, obj),
      remove: async (key) => { delete store[key]; },
    },
  },
};

const { scrub, logEvent, readLog, clearLog, trimLines, MAX_LOG_LINES, MAX_LOG_CHARS } = await import("../src/log.js");

test("nothing is kept while the log is off", async () => {
  store.options = { detailedLog: false };
  await logEvent("worker", "menu", "save-media");
  assert.equal(await readLog(), "");
});

test("an event is kept while the log is on and dropped by clearLog", async () => {
  store.options = { detailedLog: true };
  await Promise.all([logEvent("a", "one"), logEvent("b", "two", { pages: 3 })]);
  const text = await readLog();
  assert.match(text, /^\S+Z a: one$/m);
  assert.match(text, /^\S+Z b: two \{"pages":3\}$/m);
  await clearLog();
  assert.equal(await readLog(), "");
});

test("addresses keep the host and file type only", () => {
  assert.equal(scrub("got https://cdn.example.com/u/ann/My%20Diagnosis.pdf?token=abc"),
    "got https://cdn.example.com/*.pdf");
  assert.equal(scrub("src blob:https://video.example/0b1c-22"), "src blob:https://video.example/*");
  assert.equal(scrub("file:///C:/Users/ann/Secret%20plan.epub"), "file:///*.epub");
  assert.equal(scrub("data:image/png;base64,AAAA"), "data:image/png;..");
});

test("the extension's own files stay readable", () => {
  assert.equal(scrub("at chrome-extension://abcdef/src/viewer.js:12:3"), "at ext:/src/viewer.js:12:3");
  assert.equal(scrub("chrome-extension://abcdef/src/viewer.html?file=https%3A%2F%2Fx.test%2Fa.pdf"), "ext:/src/viewer.html");
});

test("document names and disk paths are replaced", () => {
  assert.equal(scrub("comic: skipped My Holiday page 01.jpg is too large"), "comic: skipped <document>.jpg is too large");
  assert.equal(scrub('cannot open "Tax return 2026.pdf"'), 'cannot open "<document>.pdf"');
  assert.equal(scrub("bad chapter-1.xhtml"), "bad <document>.xhtml");
  assert.equal(scrub("open C:\\Users\\ann\\My Books\\a.fb2"), "open <path>.fb2");
});

test("the log is bounded by lines and characters, keeping the newest", () => {
  const many = Array.from({ length: MAX_LOG_LINES + 5 }, (_, i) => String(i));
  assert.equal(trimLines(many).length, MAX_LOG_LINES);
  assert.equal(trimLines(many).at(-1), String(MAX_LOG_LINES + 4));
  const long = Array.from({ length: 1000 }, () => "x".repeat(599));
  assert.ok(trimLines(long).join("\n").length <= MAX_LOG_CHARS);
});
