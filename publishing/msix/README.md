# Microsoft Store (MSIX) packaging - doc-html-translate

Packaging artifacts for shipping **doc-html-translate** to the Microsoft Store via MSIX,
adapted from the reusable CyrFlip publishing playbook. The Store path is **free** (no
developer-account fee, no code-signing certificate to buy - Microsoft re-signs the MSIX
during certification) and a Store-signed build also reduces antivirus false positives.

| File | Role |
| --- | --- |
| [`AppxManifest.xml`](AppxManifest.xml) | Package manifest **template** - `runFullTrust`, file-type associations, visual assets. `{{...}}` placeholders are filled by the build script. |
| [`build-msix.ps1`](build-msix.ps1) | go build (CLI + GUI) → version remap → visual assets (`tools/icongen -msix`) → fill manifest → `makepri new` (`resources.pri`) → `makeappx pack` → read-back of the packed archive → optional self-sign. |
| [`identity.json`](identity.json) | The product's Store identity in one machine-readable file: `IdentityName`, `Publisher`, `PublisherDisplayName`, `StoreId`, `PackageFamilyName`, `IarcRatingId`. The build script reads it; a run that finds no file stops before it builds. |
| `staging/`, `out/` | Generated (git-ignored). `out/*.msix` without `_selftest` is what you upload. |

## What's in the package

Both binaries ship side by side, plus the manifest, the generated visual assets and the
`resources.pri` that resolves their qualified names (ICON-RENDER rule 9):

```
doc-html-ui.exe            ← GUI application (the launchable Start-menu tile)
doc-html-translate.exe     ← CLI: the GUI spawns it to do the actual conversion
AppxManifest.xml
resources.pri
Assets\Square44x44Logo.targetsize-{16,24,32,48,256}[_altform-unplated|_altform-lightunplated].png
Assets\Square44x44Logo.scale-*  StoreLogo.scale-*  Square71x71Logo.scale-*  Square150x150Logo.scale-*
Assets\Wide310x150Logo.scale-*  DocumentType.targetsize-* / scale-*   (scale-100 and scale-200)
```

The package declares **one application** (see `AppxManifest.xml`):

- **`DocHtmlUi`** -> `doc-html-ui.exe` - the launchable GUI, the only Start-menu tile, **and** the
  file-type-association handler. Double-clicking an associated document launches
  `doc-html-ui.exe "<path>"` (path as `argv[1]`, read into `initialFile` by
  `cmd/doc-html-ui/main.go`); the GUI opens pre-filled so the user can pick options before
  converting. `doc-html-translate.exe` still ships in the package (the GUI spawns it to convert),
  it just isn't a separate app entry.

The same application declares **one execution alias**, `doc-html-translate.exe` (the converter), so other
programs can call the Store copy by name: `convert` runs headless, and `open --in <file>` starts the window
program from the package. One application takes one alias extension, so the window program has none.

> **Why not a hidden CLI handler?** An earlier design declared a second `doc-html-translate.exe`
> application with `AppListEntry="none"` so a double-click converted immediately with no window.
> The Microsoft Store **rejects that** at upload ("The package specifies a headless app. You don't
> have permission to create a headless app" - it needs a `HeadlessAppBypass` waiver). So the Store
> build routes double-clicks to the GUI; the unpackaged `-register` HKCU flow
> (`internal/windowsreg/register_windows.go`) still routes them straight to the CLI for immediate
> conversion.

## Prerequisites

```powershell
winget install Microsoft.WindowsSDK.10.0.26100         # makeappx.exe + makepri.exe + signtool.exe
go install github.com/josephspurrier/goversioninfo/cmd/goversioninfo@latest   # v1.5.0+: IconPath lists three ICOs
```

(Go itself is already required to build the app.)

## 1. Build & verify locally

```powershell
.\publishing\msix\build-msix.ps1 -SelfSign
```

This builds, packs, self-signs, and prints two commands. To install on this machine:

```powershell
# once, as Administrator - trust the self-signed test cert:
Import-Certificate -FilePath 'publishing\msix\out\doc-html-translate-test.cer' -CertStoreLocation Cert:\LocalMachine\Root
# install (does NOT launch - start it from the Start menu afterwards):
Add-AppxPackage 'publishing\msix\out\SZA.Doc-HTML-Translate_<version>_x64_selftest.msix'
```

The package carries the Store identity `SZA.Doc-HTML-Translate` (from `identity.json`), so on a machine that has
the Store copy installed the self-signed one cannot replace it. To test beside the Store copy, pass a
test name: `-IdentityName SerZhyAle.DocHtmlTranslate` (what `reinstall.ps1` does).

Smoke test under the MSIX container: launch from Start, convert a sample `.epub`/`.pdf`, confirm the
browser opens the result; double-click an associated file in Explorer and confirm the GUI opens with
it pre-filled. Uninstall with `Get-AppxPackage SZA.Doc-HTML-Translate | Remove-AppxPackage` (or the
test name you passed).

## Publisher identity (SZA account - portable across products)

These two values are **account-wide** for the SZA publisher and identical for every SZA product,
so they live in `identity.json` and `build-msix.ps1` reads them - you do not pass them per build:

| Value | Setting | Note |
| --- | --- | --- |
| `CN=F98ACEDB-1E22-4C39-AF63-F9FCFE807DCD` | `Package/Identity/Publisher` (`-Publisher`) | tied to the account; same for all SZA products |
| `SZA` | `Package/Properties/PublisherDisplayName` (`-PublisherDisplayName`) | same for all SZA products |

Only `Package/Identity/Name` (`-IdentityName`) is **per-product**. This app's reserved name is
`SZA.Doc-HTML-Translate` - a frozen anchor, and the `IdentityName` of `identity.json`, so a Store build passes no identity.

## 2. Partner Center: account + identity

1. **Account settings → Programs → Windows → Get started** (NOT "Windows Desktop Applications").
   The SZA account already exists; registration was free (Individual).
2. **Create a new product → MSIX or PWA app** → reserve the app name (e.g. *doc-html-translate*).
3. **Product ▸ Product identity** → confirm the values match:
   - `Package/Identity/Name` → `SZA.Doc-HTML-Translate` (this product; `IdentityName` in `identity.json`)
   - `Package/Identity/Publisher` → must be `CN=F98ACEDB-1E22-4C39-AF63-F9FCFE807DCD` (`Publisher` in `identity.json`)
   - `Package/Properties/PublisherDisplayName` → must be `SZA` (`PublisherDisplayName` in `identity.json`)

   They must match **exactly** or the upload is rejected.

## 3. Build the Store package (unsigned) & upload

All three identity values come from `identity.json` (this product's reserved identity), so the Store build
passes only the release tag it packages:

```powershell
.\publishing\msix\build-msix.ps1 -Tag v26.0612.0124
```

`-Tag` takes the version from the tag and refuses to build unless HEAD is the tag's commit and the
working tree is clean (and fails if the build leaves it dirty): the package holds exactly the tree the
GitHub Release was built from. An unsigned build without `-Tag` is refused. No `-SelfSign` - upload the
**unsigned** `out\*.msix` (the `*_selftest.msix` test build is never uploaded); Microsoft signs it during certification.

The submission itself is the agent-run Store step of the release (`scripts/store/submit-submission.ps1`, ticket E0156,
WINDOWS-STORE section D, rules 19 to 26): it re-runs the read-only store preflight inline, refuses a pending submission
its own record does not hold, uploads this package into the draft, refreshes the thirteen `ReleaseNotes` from the
listing decks, proves the draft read-back, and commits for certification behind the distinct `-Commit` switch (the
commit is the owner's standing pre-authorization of 2026-11-17, recorded in ticket E0156 and the catalog registry; the
tag, winget and extension commits keep their own confirmations). An unavailable channel falls back to the manual path
(exit 2): this package, and the listing import folder built with refreshed notes, are handed over for a Partner Center
upload by hand. `identity.json` also holds the product's `StoreId` and
`PackageFamilyName`, which the read-only Store preflight reads: `scripts/release.ps1` prints its verdict (the
`store preflight` line - the sza plugin's shared `tools/Store-Preflight.ps1`, WINDOWS-STORE 0.4 section D) before the
tag. It is BLOCKED on a pending submission, a version not above the live one or a price that is not Free; it is MANUAL,
and never a block, when the channel is unconfigured, the credential is missing or expired or the token is refused - and
the preflight line itself still makes no write (the write lives in the channel step, which re-runs the preflight). After the
tag the channel step's evidence goes into `dev/release-verdicts/<version>.store-submission.jsonl` (rule 26) and
the release ledger (`dev/releases/`, via `scripts/release-ledger.ps1`, no account identifiers or secrets). The
credential is the owner's: configured in the owner's own terminal, never in this repository.

### Version mapping (important)

The app's stamp is `YY.MMDD.HHmm` (e.g. `26.0612.0124`). The Store requires a **4-part**
`Major.Minor.Build.0` version with **revision = 0** and each part ≤ 65535. The script maps:

```
26.0612.0124  →  26.612.124.0       (YY . MMDD . HHmm . 0)
```

Monotonic over time and unique per minute. A development build can override the stamp with
`-Stamp 26.0612.0124`; a release build takes it from `-Tag`.

## 4. Listing materials

| Item | Requirement | doc-html-translate |
| --- | --- | --- |
| **Privacy policy** | Required (the app reads your files & can call a translation API) | hosted page ready: paste `https://serzhyale.github.io/doc-html-translate/privacy.html` (source: [`../../site/privacy.html`](../../site/privacy.html)) |
| **Screenshots** | ≥ 1 PNG, **≥ 1366×768** | screenshot the GUI window converting a book |
| **Store logos** | Optional (falls back to package logos) | package logos are generated by the build script |
| **Description / features** | Required | templates below |
| **runFullTrust justification** | Required for every desktop MSIX, **~1000-char limit** | template below |
| **Age rating** | Short questionnaire → IARC rating | see IARC note below |
| **Pricing** | "Free" = base price in the Retail price dropdown | - |

### Age rating (IARC)

doc-html-translate has its **own** IARC rating - **Global Rating ID
`a759a909-53c4-8fef-8ef0-3f4f445d1125`** (the questionnaire was re-run for this app; the rating
went live on the Microsoft storefront on 2026-06-21). Reuse this ID for future doc-html-translate
updates whose questionnaire answers do not change; otherwise re-run the questionnaire. The machine-readable
copy of the ID is `IarcRatingId` in `identity.json`; change both together.

The SZA account also has an older portable ID `7d9b315a-f211-8505-80d0-3f4bee633770` (first
generated for FastMediaSorter). It does **not** apply here - doc-html-translate's answers
differed, so IARC generated this fresh per-product rating.

## 5. Submit → certification

A full-trust app that spawns child processes and serves a local port can draw extra review. The
runFullTrust justification + a clear description pre-empt most questions. Certification typically
takes a few business days.

---

## Known limitations / follow-ups for the Store build

- **Google translation key (Store-safe).** The MSIX install directory is **read-only**, so a
  `google_api.key` cannot sit next to the exe there. The CLI therefore also looks for the key at
  `%LOCALAPPDATA%\doc-html-translate\google_api.key` (a writable per-user path) - that is where Store
  users place it. The next-to-exe location still works for the unpackaged build. The free
  browser-translation flow and the local **Ollama** flow need no key at all.
- **`-register` is a no-op under MSIX** by design - `HKCU\Software\Classes` writes are virtualized
  and ignored. File associations come from the manifest instead (already declared).
- **MOBI/AZW3 still need Calibre** installed on the user's machine (runtime dependency, non-DRM only).
- **CBR/CB7 comics need 7-Zip** installed (runtime dependency); CBZ and CBT comics need nothing extra.
- **Output location:** writing the HTML next to the source file or to a user-chosen folder works
  under `runFullTrust`. Only `%LOCALAPPDATA%`/`HKCU` writes are redirected into the container - the
  app doesn't depend on those for externally-read output.

---

## Text templates (Store listing)

### Description
```
doc-html-translate converts documents - EPUB, PDF, MOBI, AZW3, FB2, RTF, TXT, Markdown, HTML and CBZ/CBR/CB7/CBT comics - into clean, local HTML you can read in any browser, with generated navigation and a real multi-level table of contents.

Open a file and the app extracts it to a self-contained HTML folder and opens it in your browser. The built-in reader has light/sepia/dark/night themes, adjustable text size and font, and remembers where you stopped. Read offline, or use your browser's built-in page translation to read in your own language - completely free. For automated translation it can optionally use the Google Cloud Translation API or a local Ollama model (with Ollama your text never leaves your machine).

It can also recognize text inside images (OCR) and overlay it as selectable, translatable text - English is bundled and more languages download on demand. Prefer one long page? Convert to a single HTML file with no table of contents.

It also reads comic archives (CBZ/CBR/CB7/CBT): each page opens in order with the speech-bubble text recognized (OCR) and overlaid so page translation works on it.

It runs as a small desktop app: pick a file, choose options, convert. Re-opening an already-converted book is instant. It needs nothing extra on Windows 10/11 (MOBI/AZW3 additionally require Calibre for non-DRM files, and CBR/CB7 comics require 7-Zip).

doc-html-translate runs entirely on your device, has no accounts and no telemetry, and is open source: https://github.com/SerZhyAle/doc-html-translate
```

### Product features (one per line, ≤ 200 chars each)
```
Convert EPUB, PDF, MOBI, AZW3, FB2, RTF, TXT, Markdown, HTML and CBZ/CBR/CB7/CBT comics to clean local HTML
Generated navigation and a real multi-level table of contents
Recognize text inside images (OCR) and overlay it as translatable text
Built-in reader: light/sepia/dark/night themes, text size and font, resume where you left off
Read offline in any browser, or translate the page free with the browser's built-in translator
Optional automated translation via Google Cloud or a local Ollama model
Convert to a single HTML page, or keep chapters with a table of contents
Re-opens an already-converted book instantly
Opens documents straight from Explorer via file associations
Open source - no accounts, no telemetry, no ads, no data collection
```

### runFullTrust justification (keep under ~1000 chars)
<!-- security-posture:begin msix-justification (rendered from docs/security-posture.json by scripts/security-posture.ps1 -Render; edit the rows there) -->
```
doc-html-translate is a full-trust Win32 desktop app (Go), not a UWP app, so runFullTrust is required to run as a normal desktop process and to use the Win32 capabilities its features depend on:
- Reading the documents the user opens and writing the converted HTML next to them or to a folder the user chooses.
- Launching the bundled command-line converter and the user's web browser to display the result.
- Calling Tesseract (for OCR), FileDO (carried filedo.exe: .fd-sec files, Recycle Bin), optional user-installed Calibre (MOBI/AZW3 fallback) and 7-Zip (CBR/CB7 fallback), and a local Ollama server when those optional features are used.
These capabilities are available only to full-trust desktop apps. The app runs locally, makes no network connections except optional user-initiated ones (Google Cloud Translation API, a local Ollama model, or downloading an extra OCR language from GitHub), and collects no user data. Open source: https://github.com/SerZhyAle/doc-html-translate
```
<!-- security-posture:end msix-justification -->

### Privacy policy (host as a page; paste the URL into Partner Center)
Paste the URL of the hosted page, https://serzhyale.github.io/doc-html-translate/privacy.html - it is
`privacy.html` in the repository root. Keep no copy of its text here: the facts it states (what the
app accesses, what it sends, what it writes) are rendered from the rows in `docs/security-posture.json`,
and a second copy is exactly what drifted before.

---

_Adapted from the CyrFlip MSIX playbook (`P:\WINDOWS\CyrFlip\STORE_PUBLISHING.md`)._
