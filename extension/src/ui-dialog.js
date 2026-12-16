// ui-dialog.js - the product's own confirmation dialog (BUTTONS 2.0 section 4 rules 4 and 5), used instead
// of the browser's confirm() so the answers read in the interface language, in the shared component, with
// the safe answer first and holding the focus.
//
// The answers read Cancel first, then the acting one; Cancel is neutral and focused when the action is
// irreversible, Enter from the dialog selects it, Escape takes the same no-action path, and focus returns
// to the control that opened the dialog. The acting button of an irreversible confirmation alone takes the
// danger face.

import { t } from "./i18n.js";
import { glyph } from "./glyphs.js";

let open = null;

function answer(value, glyphId, caption, className = "") {
  const btn = document.createElement("button");
  btn.type = "button";
  btn.value = value;
  btn.className = className ? `uk-btn uk-btn-answer ${className}` : "uk-btn uk-btn-answer";
  const text = document.createElement("span");
  text.textContent = caption;
  btn.append(glyph(glyphId), text);
  return btn;
}

// confirmDialog resolves true only for the acting answer. A second call while one is open resolves
// false without opening a second dialog, so overlapping calls cannot stack or share one answer.
export function confirmDialog({ title, message, confirmLabel, confirmGlyph, danger = false }) {
  if (open) return Promise.resolve(false);
  let resolveDialog;
  const pending = new Promise((resolve) => { resolveDialog = resolve; });
  open = pending;
  const invoker = document.activeElement;
  const dlg = document.createElement("sza-dialog");
  dlg.className = "uk-dialog-overlay dlg";
  dlg.setAttribute("role", "dialog");
  dlg.setAttribute("aria-modal", "true");
  dlg.setAttribute("aria-labelledby", "dlgTitle");
  dlg.setAttribute("aria-describedby", "dlgMessage");

  const card = document.createElement("div");
  card.className = "uk-dialog";
  card.setAttribute("data-width", "medium");

  const caption = document.createElement("div");
  caption.className = "uk-dialog-caption";
  const heading = document.createElement("h2");
  heading.className = "uk-dialog-title";
  heading.id = "dlgTitle";
  heading.textContent = title || t("dlgConfirmTitle", "Please confirm");
  const closeBtn = document.createElement("button");
  closeBtn.type = "button";
  closeBtn.className = "uk-btn uk-btn-flat uk-btn-icon secondary dlg-close";
  closeBtn.setAttribute("data-close", "");
  const closeLabel = t("dlgClose", "Close");
  closeBtn.setAttribute("aria-label", closeLabel);
  closeBtn.title = closeLabel;
  closeBtn.append(glyph("nav.close"));
  caption.append(heading, closeBtn);

  const bodyWrap = document.createElement("div");
  bodyWrap.className = "uk-dialog-body";
  const body = document.createElement("p");
  body.id = "dlgMessage";
  body.textContent = message;
  bodyWrap.append(body);

  const actions = document.createElement("div");
  actions.className = "uk-answer-row dlg-actions";
  const cancel = answer("no", "action.cancel", t("dlgCancel", "Cancel"));
  const act = answer("yes", confirmGlyph, confirmLabel, danger ? "uk-btn-destructive danger" : "");
  actions.append(cancel, act);
  card.append(caption, bodyWrap, actions);
  dlg.append(card);

  const origClose = typeof dlg.close === "function" ? dlg.close.bind(dlg) : () => dlg.removeAttribute("data-open");
  dlg.close = (val) => {
    if (val !== undefined) dlg.returnValue = val;
    const wasOpen = dlg.hasAttribute("data-open");
    origClose();
    if (wasOpen) dlg.dispatchEvent(new Event("close"));
  };
  const onKeyDown = (ev) => {
    if (ev.key === "Escape" && dlg.hasAttribute("data-open")) {
      ev.preventDefault();
      ev.stopPropagation();
      dlg.close("no");
    }
  };
  cancel.addEventListener("click", () => dlg.close("no"));
  act.addEventListener("click", () => dlg.close("yes"));
  closeBtn.addEventListener("click", () => dlg.close("no"));
  dlg.addEventListener("click", (ev) => {
    if (ev.target === dlg) dlg.close("no");
  });
  dlg.addEventListener("close", () => {
    document.removeEventListener("keydown", onKeyDown);
    const yes = dlg.returnValue === "yes";
    dlg.remove();
    open = null;
    if (invoker && invoker.isConnected) invoker.focus();
    resolveDialog(yes);
  }, { once: true });
  try {
    document.body.append(dlg);
    document.addEventListener("keydown", onKeyDown);
    if (typeof dlg.open === "function") dlg.open();
    else dlg.setAttribute("data-open", "");
    cancel.focus();
  } catch (error) {
    document.removeEventListener("keydown", onKeyDown);
    dlg.remove();
    open = null;
    return Promise.reject(error);
  }
  return pending;
}
