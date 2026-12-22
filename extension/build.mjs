// build.mjs - dev tooling for the extension.
//
//   node build.mjs vendor   copy the pieces of pdfjs-dist we ship into vendor/
//   node build.mjs zip      produce a store-ready dist/doc-html-translate-extension.zip
//   node build.mjs stamp    write the version into manifest.json + package.json: the clock, or on a store tag the tag's
//   node build.mjs record-version   record a new store version in ../docs/release-notes.json, before the store tags
//
// We vendor the *non-minified* pdfjs build on purpose: Chrome Web Store review is
// friendlier to readable third-party code than to minified blobs, and the size cost
// (~3 MB) is irrelevant for a locally-installed extension.

import { cp, mkdir, readFile, rm, stat, writeFile } from "node:fs/promises";
import { existsSync } from "node:fs";
import { gunzipSync } from "node:zlib";
import { createHash } from "node:crypto";
import { spawnSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import { dirname, join, resolve } from "node:path";
import { assertExtensionArtifactVersion, isStoreVersion, versionFromInstant, versionFromTag, withRecordedVersion } from "./scripts/release-version.mjs";
import { stagePackage } from "./scripts/stage-package.mjs";

const root = dirname(fileURLToPath(import.meta.url));
const pdfjs = join(root, "node_modules", "pdfjs-dist");
const tesseract = join(root, "node_modules", "tesseract.js");
const tesseractCore = join(root, "node_modules", "tesseract.js-core");
const vendor = join(root, "vendor");

// tessdata_fast is tesseract.js's own default host; the English data is fetched once
// at build time so English OCR ships fully offline (see the OCR spec's privacy note).
// Version 4.0.0 must match ocr-lang.js CDN_LANG_PATH and the desktop app's pinned
// tessdata version (internal/ocr/tessdata.go cdnBase) - see ../docs/PARITY.md ("OCR").
const TESSDATA_BASE = "https://tessdata.projectnaptha.com/4.0.0_fast";
// SHA-256 of the decompressed eng.traineddata: tessdata_fast 4.0.0, the same bytes as the
// desktop edition's build/tessdata/eng.traineddata. A shipped model is code-adjacent - the
// store package carries it - so a changed upstream file fails the build instead of shipping.
const ENG_TRAINEDDATA_SHA256 = "7d4322bd2a7749724879683fc3912cb542f19906c83bcc1a52132556427170b2";
const TESSDATA_TIMEOUT_MS = 60000;

async function vendorPdfjs() {
  if (!existsSync(pdfjs)) {
    console.error("pdfjs-dist not installed. Run `npm install` first.");
    process.exit(1);
  }
  await rm(vendor, { recursive: true, force: true });
  await mkdir(vendor, { recursive: true });

  // Runtime files: the main entry + the worker. ES module builds.
  await cp(join(pdfjs, "build", "pdf.mjs"), join(vendor, "pdf.mjs"));
  await cp(join(pdfjs, "build", "pdf.worker.mjs"), join(vendor, "pdf.worker.mjs"));

  // Character maps (CJK etc.) and standard-font fallbacks improve text extraction
  // quality for PDFs that don't embed their fonts. Pointed at via getDocument().
  await cp(join(pdfjs, "cmaps"), join(vendor, "cmaps"), { recursive: true });
  await cp(join(pdfjs, "standard_fonts"), join(vendor, "standard_fonts"), { recursive: true });

  // From pdfjs 5 the JBIG2 and JPEG2000 image decoders and the QCMS colour engine live
  // in WASM modules fetched at runtime from `wasmUrl` (and the ICC profile from
  // `iccUrl`) instead of being compiled into the worker. JBIG2/JPX are exactly what
  // scanned PDFs use, so failing to ship these silently breaks the documents this
  // extension exists for. Both dirs are passed to getDocument() in viewer.js; the
  // manifest CSP already allows 'wasm-unsafe-eval'.
  await cp(join(pdfjs, "wasm"), join(vendor, "wasm"), { recursive: true });
  await cp(join(pdfjs, "iccs"), join(vendor, "iccs"), { recursive: true });

  // Carry the upstream licence next to the vendored code.
  await cp(join(pdfjs, "LICENSE"), join(vendor, "LICENSE.pdfjs"));

  const version = JSON.parse(
    await import("node:fs/promises").then((fs) =>
      fs.readFile(join(pdfjs, "package.json"), "utf8"),
    ),
  ).version;
  console.log(`Vendored pdfjs-dist@${version} into vendor/`);
}

// Vendor the Tesseract.js OCR engine + bundled English data into vendor/tesseract/.
// Runs after vendorPdfjs() (which wipes vendor/), so it only writes its own subtree.
//
// minimum_chrome_version 105 guarantees WASM SIMD, and tesseract.js runs LSTM-only by
// default, so the single self-contained core `tesseract-core-simd-lstm.wasm.js` (wasm
// embedded) is the only core file the worker ever importScripts() - no need to ship the
// ~30 MB of non-SIMD / combined variants.
async function vendorTesseract() {
  if (!existsSync(tesseract) || !existsSync(tesseractCore)) {
    console.error("tesseract.js / tesseract.js-core not installed. Run `npm install` first.");
    process.exit(1);
  }
  const out = join(vendor, "tesseract");
  const langDir = join(out, "lang");
  await mkdir(langDir, { recursive: true });

  // Main-thread ESM entry + the worker script (loaded via workerPath at runtime).
  await cp(join(tesseract, "dist", "tesseract.esm.min.js"), join(out, "tesseract.esm.min.js"));
  await cp(join(tesseract, "dist", "worker.min.js"), join(out, "worker.min.js"));

  // The one core build the SIMD + LSTM-only path uses.
  await cp(
    join(tesseractCore, "tesseract-core-simd-lstm.wasm.js"),
    join(out, "tesseract-core-simd-lstm.wasm.js"),
  );

  // Neutralize Tesseract.js's baked-in CDN fallbacks. worker.min.js / tesseract.esm.min.js
  // ship jsdelivr defaults for corePath (the WASM core), the worker script and langPath; the
  // engine would importScripts()/import() them only when those paths are not supplied. We
  // always supply explicit local paths (ocr-lang.js workerAssets/workerOptions), so the
  // defaults are dead code - but Chrome Web Store MV3 review scans the *packaged* bytes and
  // rejects a `https://cdn.jsdelivr.net/...` load of executable code as "remotely hosted
  // code" (traineddata and other data are exempt; JS/WASM is not). Rewrite the CDN base to an
  // extension-local path so no remote-code URL ships. Behaviour is unchanged because the
  // defaults are never taken; the assertion fails the build if a Tesseract.js upgrade adds a
  // new remote default, so we catch it here rather than at store review.
  const cdnBase = "https://cdn.jsdelivr.net/npm/";
  const localBase = "vendor/tesseract/";
  for (const name of ["worker.min.js", "tesseract.esm.min.js"]) {
    const p = join(out, name);
    const sanitized = (await readFile(p, "utf8")).replaceAll(cdnBase, localBase);
    await writeFile(p, sanitized);
    if (/https?:\/\/[^\s"'`]*cdn\.jsdelivr\.net/.test(sanitized)) {
      console.error(`${name}: a jsdelivr CDN reference survived sanitization - Tesseract.js changed its remote defaults; update build.mjs.`);
      process.exit(1);
    }
  }

  // Bundled English data: fetch the gzipped tessdata_fast file once and store it
  // decompressed so the runtime loads it with gzip:false and no network.
  // The digest pins the decompressed file, not the gzip bytes, so a mirror that recompresses
  // the same model still passes and one that serves a different model does not.
  const url = `${TESSDATA_BASE}/eng.traineddata.gz`;
  let resp;
  try {
    resp = await fetch(url, { signal: AbortSignal.timeout(TESSDATA_TIMEOUT_MS) });
  } catch (e) {
    console.error(`Failed to fetch ${url}: ${e.message}`);
    process.exit(1);
  }
  if (!resp.ok) {
    console.error(`Failed to fetch ${url}: ${resp.status} ${resp.statusText}`);
    process.exit(1);
  }
  const gz = new Uint8Array(await resp.arrayBuffer());
  const data = gunzipSync(gz);
  const digest = createHash("sha256").update(data).digest("hex");
  if (digest !== ENG_TRAINEDDATA_SHA256) {
    console.error(`eng.traineddata digest mismatch: got ${digest}, pinned ${ENG_TRAINEDDATA_SHA256}. ` +
      "Verify the new file and update ENG_TRAINEDDATA_SHA256 in build.mjs deliberately.");
    process.exit(1);
  }
  await writeFile(join(langDir, "eng.traineddata"), data);

  // Carry the upstream licences next to the vendored code.
  await cp(join(tesseract, "LICENSE.md"), join(out, "LICENSE.tesseract"));
  await cp(join(tesseractCore, "LICENSE"), join(out, "LICENSE.tesseract-core"));

  const version = JSON.parse(
    await import("node:fs/promises").then((fs) =>
      fs.readFile(join(tesseract, "package.json"), "utf8"),
    ),
  ).version;
  console.log(
    `Vendored tesseract.js@${version} + eng.traineddata (${(data.length / 1024 / 1024).toFixed(1)} MB) into vendor/tesseract/`,
  );
}

// Vendor the marked Markdown->HTML converter (single ESM file). Runs after the
// pdfjs/tesseract vendoring (which wiped vendor/), so it only adds its own files.
async function vendorMarked() {
  const marked = join(root, "node_modules", "marked");
  if (!existsSync(marked)) {
    console.error("marked not installed. Run `npm install` first.");
    process.exit(1);
  }
  await cp(join(marked, "lib", "marked.esm.js"), join(vendor, "marked.esm.js"));
  // marked shipped LICENSE.md up to v12 and LICENSE from v18; accept either so the
  // vendored copy always carries the upstream licence.
  const markedLicence = ["LICENSE.md", "LICENSE"].map((n) => join(marked, n)).find((p) => existsSync(p));
  if (!markedLicence) {
    console.error("marked: no LICENSE/LICENSE.md found - update build.mjs.");
    process.exit(1);
  }
  await cp(markedLicence, join(vendor, "LICENSE.marked"));
  const version = JSON.parse(
    await import("node:fs/promises").then((fs) =>
      fs.readFile(join(marked, "package.json"), "utf8"),
    ),
  ).version;
  console.log(`Vendored marked@${version} into vendor/`);
}

// Vendor the foliate-js MOBI/KF8 reader for MOBI and AZW3. mobi.js is self-contained
// (no local imports) and receives its unzlib via the constructor, so only that one
// module plus fflate (KF8 font decompression) need vendoring. Pinned via package.json.
async function vendorFoliate() {
  const foliate = join(root, "node_modules", "foliate-js");
  const fflate = join(root, "node_modules", "fflate");
  if (!existsSync(foliate) || !existsSync(fflate)) {
    console.error("foliate-js / fflate not installed. Run `npm install` first.");
    process.exit(1);
  }
  const out = join(vendor, "foliate");
  await mkdir(out, { recursive: true });
  await cp(join(foliate, "mobi.js"), join(out, "mobi.js"));
  await cp(join(foliate, "LICENSE"), join(out, "LICENSE.foliate"));
  await cp(join(fflate, "esm", "browser.js"), join(vendor, "fflate.js"));
  await cp(join(fflate, "LICENSE"), join(vendor, "LICENSE.fflate"));
  const version = JSON.parse(
    await import("node:fs/promises").then((fs) =>
      fs.readFile(join(foliate, "package.json"), "utf8"),
    ),
  ).version;
  console.log(`Vendored foliate-js@${version} mobi.js + fflate into vendor/`);
}

// Exactly what the extension needs at runtime. An allow-list (not a deny-list) so
// dev/listing artifacts - store/, README.md, tests - can never silently leak into
// the store package.
const PACKAGE = ["manifest.json", "_locales", "src", "vendor", "icons"];

async function zip() {
  // The package is broken without the vendored pdfjs build; fail loudly rather
  // than shipping a viewer whose `import ../vendor/pdf.mjs` 404s.
  if (!existsSync(join(root, "vendor", "pdf.mjs"))) {
    console.error("vendor/pdf.mjs missing - run `npm run vendor` before zipping.");
    process.exit(1);
  }
  for (const file of ["decode.js", "utils.js", "LICENSE", "THIRD-PARTY-NOTICES.txt", "codec/dec/jxl_dec.js", "codec/dec/jxl_dec.wasm"]) {
    if (!existsSync(join(vendor, "jxl", file))) throw new Error(`JPEG XL decoder missing: ${file}; run npm run vendor`);
  }
  // The overlay and palette rules are generated from ../internal/appearance; a package built from
  // a region nobody regenerated would ship a plate the desktop app does not draw.
  const fresh = spawnSync(process.execPath, [join(root, "scripts", "gen-appearance.mjs"), "--check"], { stdio: "inherit" });
  if (fresh.status !== 0) {
    console.error("generated appearance is stale - run `npm run appearance` before zipping.");
    process.exit(1);
  }
  for (const e of PACKAGE) {
    if (!existsSync(join(root, e))) {
      console.error(`required package entry missing: ${e}`);
      process.exit(1);
    }
  }

  const manifestVer = JSON.parse(await readFile(join(root, "manifest.json"), "utf8")).version;
  const pkgVer = JSON.parse(await readFile(join(root, "package.json"), "utf8")).version;
  if (!isStoreVersion(manifestVer) || manifestVer !== pkgVer) {
    console.error(`version mismatch before zip: manifest.json=${manifestVer}, package.json=${pkgVer}`);
    process.exit(1);
  }

  const dist = join(root, "dist");
  await mkdir(dist, { recursive: true });
  const out = join(dist, "doc-html-translate-extension.zip");
  await rm(out, { force: true });
  const stage = join(dist, "stage");
  await stagePackage(root, stage, PACKAGE);

  // Dependency-free zip, cross-platform so CI can run on cheap Linux runners:
  //   - Windows (dev machines): PowerShell Compress-Archive.
  //   - Linux/macOS (CI, ubuntu-latest): the `zip` CLI, run from `stage` so the
  //     entries land at the archive root (matching Compress-Archive's layout).
  let r;
  if (process.platform === "win32") {
    const paths = PACKAGE.map((e) => `'${resolve(stage, e).replace(/'/g, "''")}'`).join(",");
    const ps = `Compress-Archive -Path ${paths} -DestinationPath '${out.replace(/'/g, "''")}' -Force`;
    r = spawnSync("powershell", ["-NoProfile", "-Command", ps], { stdio: "inherit" });
  } else {
    // -r recurse dirs, -q quiet; relative entry names preserved via cwd: stage.
    r = spawnSync("zip", ["-r", "-q", out, ...PACKAGE], { cwd: stage, stdio: "inherit" });
  }
  await rm(stage, { recursive: true, force: true });
  if (r.status !== 0) {
    console.error("zip failed");
    process.exit(1);
  }
  const zipBytes = await readFile(out);
  try {
    assertExtensionArtifactVersion(zipBytes, manifestVer);
  } catch (err) {
    await rm(out, { force: true });
    console.error(`Artifact version read-back failed (deleted ${out}): ${err.message}`);
    process.exit(1);
  }
  const { size } = await stat(out);
  console.log(`Wrote ${out} (${(size / 1024 / 1024).toFixed(1)} MB, verified manifest.json version ${manifestVer})`);
}

async function verifyZip(zipPathArg, expectedArg) {
  const zipPath = zipPathArg ? resolve(process.cwd(), zipPathArg) : join(root, "dist", "doc-html-translate-extension.zip");
  const expected = expectedArg || JSON.parse(await readFile(join(root, "manifest.json"), "utf8")).version;
  const zipBytes = await readFile(zipPath);
  const actual = assertExtensionArtifactVersion(zipBytes, expected);
  console.log(`Read-back OK: ${zipPath} carries manifest.json version ${actual}`);
}

const notesPath = join(root, "..", "docs", "release-notes.json");

// The version of this build. publish-cws.yml and publish-edge.yml set EXTENSION_RELEASE_TAG to the tag they run on, and
// the store build stamps the version that tag names (scripts/release-version.mjs); a local build stamps the clock, so
// chrome://extensions tells which build is loaded. Writes manifest.json + package.json in lockstep.
async function buildVersion() {
  const tag = process.env.EXTENSION_RELEASE_TAG;
  if (!tag) return versionFromInstant(new Date());
  const notes = JSON.parse(await readFile(notesPath, "utf8"));
  return versionFromTag(tag, notes.extension?.version);
}

async function recordVersion() {
  const version = versionFromInstant(new Date());
  await writeFile(notesPath, withRecordedVersion(await readFile(notesPath, "utf8"), version));
  console.log(`Recorded extension version ${version} in docs/release-notes.json.`);
  console.log(`Next: commit via build-local.ps1 -Release, tag ext-cws-v${version} and ext-edge-v${version}, then run scripts/release-notes.ps1 -Render to update the site.`);
}

// Ship only the decoder and its local WASM, with the upstream licence.
async function vendorJxl() {
  const source = join(root, "node_modules", "@jsquash", "jxl");
  const target = join(vendor, "jxl");
  await mkdir(join(target, "codec", "dec"), { recursive: true });
  for (const file of ["decode.js", "utils.js", "LICENSE", "codec/dec/jxl_dec.js", "codec/dec/jxl_dec.wasm"]) {
    await cp(join(source, file), join(target, file));
  }
  await cp(join(root, "..", "THIRD-PARTY-NOTICES.txt"), join(target, "THIRD-PARTY-NOTICES.txt"));
  console.log("Vendored @jsquash/jxl decoder into vendor/jxl/");
}

async function stamp() {
  const version = await buildVersion();
  for (const file of ["manifest.json", "package.json"]) {
    const path = join(root, file);
    const json = JSON.parse(await readFile(path, "utf8"));
    json.version = version;
    await writeFile(path, JSON.stringify(json, null, 2) + "\n");
  }
  console.log(`Stamped version ${version} (manifest.json + package.json).`);
  return version;
}

const cmd = process.argv[2];
if (cmd === "stamp") { await stamp(); }
else if (cmd === "record-version") { await recordVersion(); }
else if (cmd === "vendor") { await vendorPdfjs(); await vendorTesseract(); await vendorMarked(); await vendorFoliate(); await vendorJxl(); }
else if (cmd === "vendor-jxl") await vendorJxl();
else if (cmd === "zip") await zip();
else if (cmd === "verify-zip") await verifyZip(process.argv[3], process.argv[4]);
else {
  console.error("usage: node build.mjs <stamp|record-version|vendor|vendor-jxl|zip|verify-zip>");
  process.exit(1);
}
