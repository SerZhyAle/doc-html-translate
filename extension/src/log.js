// log.js - the detailed log a reader switches on to report a problem (ticket D2HTML-0376). Off by
// default: while the `detailedLog` option is false nothing is kept.
//
// What is kept is what the extension did and what failed. Never a document's name or text, never an
// address's path or query: scrub() runs over every line before it is stored. The log stays in
// chrome.storage.local, is bounded, and leaves the device only inside the diagnostics ZIP the
// reader saves or shares.

export const LOG_KEY = "debugLog";
export const LOG_MESSAGE = "dht-log";
export const MAX_LOG_LINES = 2000;
export const MAX_LOG_CHARS = 400_000;
const MAX_LINE = 600;

const DOCUMENT_EXTS = "pdf|epub|mobi|azw3|fb2|rtf|txt|md|html?|xhtml|cbz|cbr|cb7|cbt|jpe?g|png|gif|webp|avif|jxl|bmp|tiff?|svg|mp4|webm|ogv|mov|mp3|m4a|ogg|wav|weba|zip";
// Our own pages (ext:/src/viewer.html) are code, not the reader's documents.
const FILE_NAME = new RegExp(`(?<!ext:/src/)(?<![\\w-])[^\\s\\\\/:"'<>|?*()\\[\\]]+\\.(${DOCUMENT_EXTS})(?![\\w.])`, "gi");
// A name with spaces is recognizable only by its frame: in quotes, or after "skipped".
const QUOTED_NAME = new RegExp(`(["'])[^"'<>/\\\\]*\\.(${DOCUMENT_EXTS})\\1`, "gi");
const SKIPPED_NAME = new RegExp(`(\\bskipped )[^:<>]*?\\.(${DOCUMENT_EXTS})(?![\\w.])`, "gi");
const ADDRESS = /\b(?:blob:)?(?:https?|file|chrome-extension|moz-extension|extension):\/\/[^\s"'<>)]*|\bdata:[^\s"'<>)]+/gi;
const DISK_PATH = /\b[A-Za-z]:[\\/][^"'<>|\r\n]*/g;

const extensionOf = (path) => {
  const m = /\.([A-Za-z0-9]{1,8})$/.exec(path);
  return m ? `.${m[1].toLowerCase()}` : "";
};

// scrubAddress keeps what tells one failure from another - the scheme, the host and the file type -
// and drops what names a document. The extension's own files keep their path: it is our code.
function scrubAddress(raw) {
  if (/^data:/i.test(raw)) return `data:${raw.slice(5).split(/[;,]/)[0]};..`;
  const blob = /^blob:/i.test(raw);
  let url;
  try { url = new URL(blob ? raw.slice(5) : raw); } catch { return "<address>"; }
  const prefix = blob ? "blob:" : "";
  if (/extension:$/i.test(url.protocol)) return `${prefix}ext:${url.pathname}`;
  const rest = url.pathname.length > 1 ? `/*${extensionOf(url.pathname)}` : "/";
  return `${prefix}${url.protocol}//${url.host}${rest}`;
}

export function scrub(text) {
  return String(text)
    .replace(ADDRESS, scrubAddress)
    .replace(DISK_PATH, (p) => `<path>${extensionOf(p)}`)
    .replace(QUOTED_NAME, (_, q, ext) => `${q}<document>.${ext.toLowerCase()}${q}`)
    .replace(SKIPPED_NAME, (_, lead, ext) => `${lead}<document>.${ext.toLowerCase()}`)
    // A name the passes above left behind. The /*.ext they wrote is not one.
    .replace(FILE_NAME, (_, ext) => `<document>.${ext.toLowerCase()}`);
}

function describe(value) {
  if (value == null) return String(value);
  if (value instanceof Error || (typeof value === "object" && value.message && value.stack)) {
    const where = String(value.stack || "").split("\n").slice(1, 4).map((s) => s.trim()).join(" | ");
    return `${value.name || "Error"}: ${value.message}${where ? ` [${where}]` : ""}`;
  }
  if (typeof value === "object") {
    try { return JSON.stringify(value); } catch { return "<unprintable>"; }
  }
  return String(value);
}

export function formatLine(area, parts, now = new Date()) {
  const text = scrub(parts.map(describe).join(" ")).replace(/[\r\n]+/g, " ");
  return `${now.toISOString()} ${area}: ${text}`.slice(0, MAX_LINE);
}

export function trimLines(lines) {
  let chars = 0;
  let from = lines.length;
  while (from > 0 && lines.length - from < MAX_LOG_LINES && chars + lines[from - 1].length + 1 <= MAX_LOG_CHARS) {
    from--;
    chars += lines[from].length + 1;
  }
  return from ? lines.slice(from) : lines;
}

// Writes are read-modify-write and several contexts log at once, so they take one lock across the
// extension's origin; where the browser has no locks, one queue per context.
let tail = Promise.resolve();
function exclusive(task) {
  const locks = globalThis.navigator?.locks;
  if (locks?.request) return locks.request("dht-debug-log", task);
  const run = tail.then(task);
  tail = run.catch(() => {});
  return run;
}

const storage = () => globalThis.chrome?.storage?.local;

// appendLine stores one finished line if the reader has the log switched on.
export async function appendLine(line) {
  const local = storage();
  if (!local) return;
  await exclusive(async () => {
    const got = await local.get(["options", LOG_KEY]);
    if (!got.options?.detailedLog) return;
    await local.set({ [LOG_KEY]: trimLines([...(got[LOG_KEY] || []), line]) });
  });
}

// logEvent records one step. It never throws and nothing waits on it: the log explains a failure and
// must never cause one. The offscreen recognizer host has no storage, so its lines go to the worker.
export function logEvent(area, ...parts) {
  try {
    const line = formatLine(area, parts);
    if (storage()) return appendLine(line).catch(() => {});
    const sent = globalThis.chrome?.runtime?.sendMessage?.({ type: LOG_MESSAGE, line });
    sent?.catch?.(() => {});
  } catch { /* the log is a side channel */ }
  return Promise.resolve();
}

export async function readLog() {
  try {
    const got = await storage().get(LOG_KEY);
    return (got[LOG_KEY] || []).map((line) => `${line}\n`).join("");
  } catch {
    return "";
  }
}

export async function clearLog() {
  const local = storage();
  if (!local?.remove) return;
  await exclusive(() => local.remove(LOG_KEY));
}

// initLog makes a context report: its warnings and errors, and whatever it did not catch. Every
// console.warn and console.error already in the code is part of the log without naming it twice.
export function initLog(area) {
  const scope = globalThis;
  if (scope.__dhtLog) return;
  scope.__dhtLog = true;
  for (const level of ["warn", "error"]) {
    const original = console[level].bind(console);
    console[level] = (...args) => {
      original(...args);
      logEvent(area, level.toUpperCase(), ...args);
    };
  }
  scope.addEventListener?.("error", (e) => logEvent(area, "UNCAUGHT", e.error || e.message || "resource failed to load"));
  scope.addEventListener?.("unhandledrejection", (e) => logEvent(area, "UNHANDLED", e.reason));
}
