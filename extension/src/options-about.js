// options-about.js - the options page's About destination (SETTINGS-NAVIGATION 2.0 section 3 rules 3 and 4):
// the running version, the links, the resource index, the related projects and the diagnostics.
//
// Everything here is drawn from product-inventory.js and the manifest. Opening the page requests nothing,
// and the diagnostics leave the page only when the reader copies, shares or downloads them.
// The reviewed archive and clipboard summary share the same envelope (diagnostics.js).

import { AUTHOR, LINKS, UPDATE_SOURCES, RESOURCES, RELATED, guideHref } from "./product-inventory.js";
import { diagnosticArchive, DIAGNOSTIC_ENTRY, LOG_ENTRY, reportEnvelope } from "./diagnostics.js";
import { readLog } from "./log.js";
import { glyph } from "./glyphs.js";
import { getOptions } from "./options-store.js";
import { saveBlobFile } from "./save-file.js";
import { t, uiLang } from "./i18n.js";

const el = (id) => document.getElementById(id);
const msg = (key, fallback, ...args) => t(key, fallback, ...args);

// link builds an anchor for an inventory entry. A web address and a mail address carry the external marker
// (BUTTONS 2.0 section 2 rule 3) and open in a new tab; a file inside the package opens in a new tab too,
// without the marker, because it does not leave the extension.
function link(entry, label) {
  const a = document.createElement("a");
  a.href = entry.href;
  const text = document.createElement("span");
  text.textContent = label;
  a.append(text);
  if (!entry.local) {
    a.className = "uk-link ext";
    a.append(glyph("nav.open-external"));
  } else {
    a.className = "uk-link";
  }
  if (!entry.href.startsWith("mailto:")) {
    a.target = "_blank";
    a.rel = "noopener";
  }
  return a;
}

const labelOf = (entry) => (entry.key ? msg(entry.key, entry.fallback) : entry.name);

function listItem(child) {
  const li = document.createElement("li");
  li.append(child);
  return li;
}

function renderLinks() {
  el("about-author-link").replaceChildren(link(AUTHOR, AUTHOR.href));
  el("about-links").replaceChildren(...["licence", "notices", "privacy", "help", "site", "repository"]
    .map((id) => listItem(link(LINKS[id], labelOf(LINKS[id])))));
  const note = document.createElement("li");
  note.className = "label";
  note.textContent = msg("optUpdatesNote", "Updates arrive through your browser's extension store; the extension never checks by itself:");
  el("about-updates").replaceChildren(note, ...UPDATE_SOURCES.map((s) => listItem(link(s, labelOf(s)))));
  // The manual section of the diagnostics below (SITE-STRUCTURE 0.5 section 10), in the interface language when the
  // site publishes it, else English.
  const guide = link({ href: guideHref("logs", uiLang()) }, msg("guideLink", "Guide section"));
  guide.title = msg("guideLinkTitle", "Opens the part of the online manual about this in a new tab");
  el("about-support").replaceChildren(listItem(link(LINKS.support, labelOf(LINKS.support))), listItem(guide));
}

function cell(className, child) {
  const span = document.createElement("span");
  span.className = className;
  if (typeof child === "string") span.textContent = child; else if (child) span.append(child);
  return span;
}

function row(...cells) {
  const div = document.createElement("div");
  div.className = "res-row";
  div.append(...cells);
  return div;
}

function renderTables() {
  const res = [];
  for (const r of RESOURCES) {
    const licence = r.licence ? link({ href: r.licence, local: true }, msg("aboutLicence", "Licence")) : null;
    res.push(row(cell("res-name", r.name), cell("res-what", msg(r.key, r.fallback)), cell("res-link", licence)));
  }
  el("res-table").replaceChildren(...res);
  const rel = [];
  for (const r of RELATED) {
    rel.push(row(cell("res-name", r.name), cell("res-what", msg(r.key, r.fallback)), cell("res-link", link(r, msg("relOpen", "Open")))));
  }
  el("rel-table").replaceChildren(...rel);
}

// renderAbout (re)draws everything the language shows: it runs once at start and again after a language
// change, because the labels are built here and applyI18n reaches only static markup.
export function renderAbout() {
  const version = `v${chrome.runtime.getManifest().version}`;
  el("about-ver").textContent = version;
  renderLinks();
  renderTables();
}

function setDiagStatus(text) { el("diag-status").textContent = text; }

// The summary is the JSON diagnostic envelope (DIAGNOSTIC-REPORT 8 A) with the readable lines inside it,
// English whatever the interface language is, so the author reads one format.
async function summary() {
  return reportEnvelope(chrome.runtime.getManifest().version, await getOptions());
}

export function initDiagnostics() {
  el("copy-diag").addEventListener("click", async () => {
    const text = await summary();
    let ok = false;
    try {
      await navigator.clipboard.writeText(text);
      ok = true;
    } catch {
      // The clipboard API can be refused; fall back to a hidden textarea + execCommand.
      try {
        const ta = document.createElement("textarea");
        ta.value = text;
        ta.style.position = "fixed";
        ta.style.opacity = "0";
        document.body.appendChild(ta);
        ta.select();
        ok = document.execCommand("copy");
        document.body.removeChild(ta);
      } catch { ok = false; }
    }
    setDiagStatus(ok ? msg("optCopied", "Copied") : "");
  });
  const review = el("diag-review");
  const reviewButton = el("save-diag");
  const preview = el("diag-preview");
  const share = el("diag-share");
  const save = el("diag-download");
  const cancel = el("diag-cancel");
  const closeBtn = el("diag-close");
  const status = el("diag-review-status");
  const origClose = typeof review.close === "function" ? review.close.bind(review) : () => review.removeAttribute("data-open");
  review.close = () => {
    const wasOpen = review.hasAttribute("data-open");
    origClose();
    if (wasOpen) review.dispatchEvent(new Event("close"));
  };
  const closeReview = () => review.close();
  cancel?.addEventListener("click", closeReview);
  closeBtn?.addEventListener("click", closeReview);
  document.addEventListener("keydown", (ev) => {
    if (ev.key === "Escape" && review.hasAttribute("data-open")) {
      ev.preventDefault();
      ev.stopPropagation();
      review.close();
    }
  });
  let file;
  reviewButton.addEventListener("click", async () => {
    reviewButton.disabled = true;
    try {
      const text = await summary();
      const log = await readLog();
      file = diagnosticArchive(text, new Date(), log);
      el("diag-privacy").textContent = log
        ? msg("reportPrivacyLog", "This file contains app settings, a summary of your last conversion and the detailed log, which names the sites you used. Review it before sharing.")
        : msg("reportPrivacy", "This file contains app settings and a summary of your last conversion. Review it before sharing.");
      el("diag-facts").textContent = msg("reportFileFacts", "{1} ({2} bytes)", file.name, file.size);
      el("diag-entry").textContent = log ? `${DIAGNOSTIC_ENTRY}, ${LOG_ENTRY}` : DIAGNOSTIC_ENTRY;
      preview.textContent = log ? `${text}\n--- ${LOG_ENTRY} ---\n${log}` : text;
      share.hidden = typeof navigator.share !== "function" || !navigator.canShare?.({ files: [file] });
      share.disabled = false;
      save.disabled = false;
      status.textContent = "";
      setDiagStatus("");
      if (typeof review.open === "function") review.open();
      else review.setAttribute("data-open", "");
      cancel?.focus();
    } catch {
      preview.textContent = "";
      file = undefined;
      setDiagStatus(msg("reportBuildFailed", "Could not prepare diagnostics. Try again."));
      reviewButton.disabled = false;
    }
  });
  review.addEventListener("close", () => {
    preview.textContent = "";
    file = undefined;
    reviewButton.disabled = false;
    if (reviewButton.isConnected) reviewButton.focus();
  });
  share.addEventListener("click", async () => {
    share.disabled = true;
    save.disabled = true;
    try {
      await navigator.share({ files: [file] });
      if (review.hasAttribute("data-open")) review.close();
    } catch (error) {
      if (!review.hasAttribute("data-open")) return;
      if (error.name !== "AbortError") {
        share.hidden = true;
        status.textContent = msg("reportShareFailed", "Sharing is unavailable. Download the file and attach it to your message.");
      }
      share.disabled = false;
      save.disabled = false;
    }
  });
  save.addEventListener("click", () => {
    saveBlobFile(file.name, file);
    review.close();
    setDiagStatus(msg("optDiagSaved", "Diagnostics downloaded. Attach the ZIP to your message."));
  });
}
