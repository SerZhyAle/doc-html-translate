// save-failure.js - the one notice a page shows when the browser refuses to store the reader's
// settings or reading position (storage full or unavailable). The page keeps working with the
// values in memory; the notice says they will not survive it. One notice per page, however many
// writes fail.

import { t } from "./i18n.js";

const NOTICE_ID = "save-failed";

export function reportSaveFailure() {
  if (typeof document === "undefined" || !document.body) return;
  if (document.getElementById(NOTICE_ID)) return;
  const bar = document.createElement("div");
  bar.id = NOTICE_ID;
  bar.className = "uk-notice uk-notice-error save-failed";
  bar.setAttribute("role", "alert");
  const line = document.createElement("span");
  line.setAttribute("data-i18n", "storageSaveFailed");
  line.textContent = t("storageSaveFailed",
    "Settings and reading position could not be saved. Browser storage is full or unavailable.");
  bar.append(line);
  document.body.append(bar);
}
