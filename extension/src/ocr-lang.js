// ocr-lang.js - the single authority for OCR languages: the offline English path,
// on-demand download + IndexedDB caching of other languages, and installed-state.
//
// English ships inside the extension. Downloads use Tesseract.js's IndexedDB cache,
// which recognition reads locally without giving the worker a remote language path.

import Tesseract from "../vendor/tesseract/tesseract.esm.min.js";
import { t } from "./i18n.js";

const { createWorker } = Tesseract;

// Supported OCR languages. `code` is the Tesseract traineddata name; jpn_vert is the
// vertical-text model used for manga. This catalog is shared with the desktop app's
// internal/ocr/tessdata.go `Available` - keep the two in sync (see ../../docs/PARITY.md).
export const LANGS = [
  { code: "eng", name: "English" },
  { code: "rus", name: "Русский" },
  { code: "ukr", name: "Українська" },
  { code: "jpn", name: "日本語" },
  { code: "jpn_vert", name: "日本語 (縦書き)" },
  { code: "deu", name: "Deutsch" },
  { code: "fra", name: "Français" },
  { code: "spa", name: "Español" },
  { code: "ita", name: "Italiano" },
  { code: "por", name: "Português" },
  { code: "pol", name: "Polski" },
  { code: "chi_sim", name: "中文 (简体)" },
  { code: "chi_tra", name: "中文 (繁體)" },
  { code: "kor", name: "한국어" },
];

// langLabel renders a "+"-joined language string for a reader: each code keeps its traineddata
// name and gains the catalog's display name where there is one, so a line about "rus" also says
// Russian. The code stays first because it is what the user picks from the list. Twin of the
// desktop app's ocr.LangLabel (internal/ocr/tessdata.go) - see ../../docs/PARITY.md.
export function langLabel(lang) {
  const parts = String(lang || "")
    .split("+")
    .map((c) => c.trim())
    .filter(Boolean)
    .map((c) => {
      const known = LANGS.find((l) => l.code === c);
      return known ? `${c} (${known.name})` : c;
    });
  return parts.length ? parts.join(" + ") : String(lang || "");
}

// Languages that ship inside the extension package (fully offline, no network).
const BUNDLED = ["eng"];

// tessdata_fast on tesseract.js's own default host - matches the bundled eng build.
// Version 4.0.0 must match build.mjs TESSDATA_BASE and the desktop app's pinned tessdata
// version (internal/ocr/tessdata.go cdnBase) so recognition matches - see ../../docs/PARITY.md.
const CDN_LANG_PATH = "https://tessdata.projectnaptha.com/4.0.0_fast";

function isBundled(code) {
  return BUNDLED.includes(code);
}

// Directory that directly contains the bundled eng.traineddata.
function localLangPath() {
  return chrome.runtime.getURL("vendor/tesseract/lang/");
}

// Vendored engine asset paths, shared by the recognition worker (Phase 03) and the
// download prewarm below. workerBlobURL:false keeps the worker a direct extension URL
// (MV3 CSP disallows wrapping it in a blob:).
function workerAssets() {
  return {
    workerPath: chrome.runtime.getURL("vendor/tesseract/worker.min.js"),
    corePath: chrome.runtime.getURL("vendor/tesseract/tesseract-core-simd-lstm.wasm.js"),
    workerBlobURL: false,
  };
}

// Tesseract.js 7's browser adapter uses idb-keyval's default store and the "./"
// cache prefix. Reading that store directly preserves packs downloaded by older builds.
const modelKey = (code) => `./${code}.traineddata`;

function requestResult(request) {
  return new Promise((resolve, reject) => {
    request.onsuccess = () => resolve(request.result);
    request.onerror = () => reject(request.error);
  });
}

async function readModelCache(read) {
  const open = indexedDB.open("keyval-store");
  open.onupgradeneeded = () => open.result.createObjectStore("keyval");
  const db = await requestResult(open);
  try {
    return await read(db.transaction("keyval").objectStore("keyval"));
  } finally {
    db.close();
  }
}

export async function getInstalledLangs() {
  try {
    const keys = new Set(await readModelCache((cache) => requestResult(cache.getAllKeys())));
    return LANGS.filter(({ code }) => isBundled(code) || keys.has(modelKey(code))).map(({ code }) => code);
  } catch {
    return [...BUNDLED];
  }
}

async function requireCachedLanguage(code) {
  const key = await readModelCache((cache) => requestResult(cache.getKey(modelKey(code))));
  if (key !== undefined) return;
  throw new Error(t("ocrPackMissing", "Download {1} again in the OCR language settings for this extension.", langLabel(code)));
}

export async function createRecognitionWorker(lang, logger = () => {}) {
  const optional = lang.split("+").filter((code) => !isBundled(code));
  await Promise.all(optional.map(requireCachedLanguage));
  return startWorker(lang, {
    ...workerAssets(),
    langPath: localLangPath(),
    gzip: false,
    cacheMethod: optional.length ? "readOnly" : "none",
    logger,
  });
}

// In Tesseract.js 7, startup errors after the initial worker load reach errorHandler
// without rejecting createWorker's own promise.
function startWorker(code, options) {
  return new Promise((resolve, reject) => {
    createWorker(code, 1, {
      ...options,
      errorHandler: (error) => reject(new Error(String(error))),
    }).then(resolve, reject);
  });
}

// The download worker initializes the model and writes it through the SDK cache.
// The SDK can succeed in memory even if storage failed, so confirm the cache entry.
export async function downloadLang(code, onProgress = () => {}) {
  if (isBundled(code)) return;
  if (!LANGS.some((lang) => lang.code === code)) throw new Error("Unsupported OCR language");
  const worker = await startWorker(code, {
    ...workerAssets(),
    langPath: CDN_LANG_PATH,
    gzip: true,
    cacheMethod: "write",
    logger: onProgress,
  });
  await worker.terminate();
  await requireCachedLanguage(code);
}
