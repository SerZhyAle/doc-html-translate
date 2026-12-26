// options-store.js - the one place the extension pages read and write the stored `options`
// object and the interface's remembered state. popup.js, options.js and ocr-lang-ui.js each used
// to carry their own copy of the options pair.
//
// `options` and `uiState` are separate storage keys on purpose. Every write of `options` makes
// background.js rebuild the interception rules and refresh every tab's badge; the page and group
// memory changes on each navigation click, and a click on a settings rail must not run an
// operation (SETTINGS-NAVIGATION 4 rule 3).

import { DEFAULT_OPTIONS } from "./defaults.js";
import { normalizeUiState } from "./ui-settings.js";
import { reportSaveFailure } from "./save-failure.js";

export async function getOptions() {
  const got = await chrome.storage.local.get("options");
  return { ...DEFAULT_OPTIONS, ...(got.options || {}) };
}

export async function setOptions(opts) {
  try {
    await chrome.storage.local.set({ options: opts });
  } catch (err) {
    reportSaveFailure();
    throw err;
  }
}

let optionsWriteTail = Promise.resolve();

// updateOptions serializes read-modify-write updates to `options` so rapid consecutive edits
// never clobber each other. A rejected write rejects its own caller without poisoning later writes.
export function updateOptions(patchOrUpdater) {
  const run = optionsWriteTail.then(async () => {
    const opts = await getOptions();
    if (typeof patchOrUpdater === "function") {
      const result = patchOrUpdater(opts);
      const next = result && typeof result === "object" ? result : opts;
      await setOptions(next);
      return next;
    }
    Object.assign(opts, patchOrUpdater);
    await setOptions(opts);
    return opts;
  });
  optionsWriteTail = run.catch(() => {});
  return run;
}

export function flushOptionsWrites() {
  return optionsWriteTail;
}

export async function getUiState() {
  try {
    return normalizeUiState((await chrome.storage.local.get("uiState")).uiState);
  } catch {
    return normalizeUiState(null);
  }
}

// setUiState merges a patch into the remembered state. `groups` and `scroll` merge key by key,
// so two pages saving different groups never undo each other. Writes run one after another: each
// is a read-modify-write, and unawaited callers would overwrite each other's keys.
let writeTail = Promise.resolve();

function queueUiWrite(buildPayload) {
  const run = writeTail.then(async () => {
    const state = await getUiState();
    const { uiState, extra } = await buildPayload(state);
    try {
      await chrome.storage.local.set({ ...(extra && typeof extra === "object" ? extra : {}), uiState: normalizeUiState(uiState) });
    } catch (err) {
      reportSaveFailure();
      throw err;
    }
  });
  writeTail = run.catch(() => {});
  return run;
}

export function setUiState(patch) {
  return queueUiWrite((state) => {
    const next = { ...state, ...patch };
    if (patch.groups) next.groups = { ...state.groups, ...patch.groups };
    if (patch.scroll) next.scroll = { ...(state.scroll || {}), ...patch.scroll };
    return { uiState: next };
  });
}

// replaceUiState replaces `page` and `groups` while keeping the device's `scroll` anchors,
// serialized on `writeTail` so debounced setUiState writes cannot race with import or reset.
// When `extra` carries `options`, it also barriers `optionsWriteTail` so queued option edits
// cannot race with the replacement.
export function replaceUiState(ui, extra = {}) {
  const hasOptions = Boolean(extra && typeof extra === "object" && "options" in extra);
  let releaseOptions = null;
  let prevOptionsTail = null;
  if (hasOptions) {
    prevOptionsTail = optionsWriteTail;
    const optionsGate = new Promise((resolve) => { releaseOptions = resolve; });
    optionsWriteTail = optionsWriteTail.then(() => optionsGate);
  }
  const run = queueUiWrite(async (state) => {
    if (prevOptionsTail) await prevOptionsTail;
    return {
      extra,
      uiState: { ...state, page: ui?.page, groups: ui?.groups || {} },
    };
  });
  return releaseOptions ? run.finally(releaseOptions) : run;
}
