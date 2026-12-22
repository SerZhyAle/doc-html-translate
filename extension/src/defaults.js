// defaults.js - the single source of truth for the extension's stored `options`
// object. Imported by background.js, popup.js, options.js and viewer.js so the four
// can never drift. They used to each hardcode their own copy and background.js
// silently lacked the OCR fields (ocrImages/ocrLang). See ../../docs/PARITY.md
// ("Settings defaults"); keep these aligned with the desktop app's flag defaults.
export const DEFAULT_OPTIONS = {
  // Off by default: the extension no longer auto-intercepts PDF/EPUB/.. links. Users
  // opt in via the popup toggle, or convert on demand through the "Convert with
  // doc-html-translate" right-click menu (background.js). Mirrors the desktop app, where
  // the default-handler association is likewise an explicit opt-in. See docs/PARITY.md.
  enabledByDefault: false,
  siteMode: "all",
  disabledHosts: [],
  allowedHosts: [],
  sourceLang: "auto",
  theme: "light",
  ocrImages: false,
  ocrLang: "eng",
  // Off by default: a document's remote images and media are not fetched until the reader
  // allows them, per document from the viewer's notice or always from here. Opening a book
  // must not tell anyone it was opened. The desktop app has no equivalent - its output is a
  // local file the browser opens under its own rules (docs/PARITY.md).
  allowRemoteContent: false,
  // The detailed log for problem reports (log.js). Off by default: nothing is recorded until the
  // reader switches it on, and switching it off deletes what was recorded.
  detailedLog: false,
  // How this extension's own pages are drawn (ui-settings.js lists the values). The reading
  // theme above is the document's; these are the chrome's, and the desktop launcher keeps the
  // same four under the same meanings.
  uiSize: "ordinary",
  textSize: "ordinary",
  inputProfile: "auto",
  chromeTheme: "system",
};
