// The extension's store version is pinned to its tag (ticket E0111 F15, PACKAGE-VERSIONING E1-E4).
import test from "node:test";
import assert from "node:assert/strict";
import { deflateRawSync } from "node:zlib";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { spawnSync } from "node:child_process";
import {
  assertExtensionArtifactVersion,
  isStoreVersion,
  readManifestVersionFromZip,
  versionFromInstant,
  versionFromTag,
  withRecordedVersion,
} from "../scripts/release-version.mjs";

const extRoot = dirname(dirname(fileURLToPath(import.meta.url)));

// Minimal dependency-free ZIP builder for deterministic artifact read-back tests.
function buildTestZip(entries, { deflate = false } = {}) {
  const localParts = [];
  const centralParts = [];
  let offset = 0;
  for (const { name, data } of entries) {
    const nameBuf = Buffer.from(name, "utf8");
    const raw = Buffer.isBuffer(data) ? data : Buffer.from(data, "utf8");
    const payload = deflate ? deflateRawSync(raw) : raw;
    const method = deflate ? 8 : 0;

    const lfh = Buffer.alloc(30);
    lfh.writeUInt32LE(0x04034b50, 0);
    lfh.writeUInt16LE(20, 4);
    lfh.writeUInt16LE(method, 8);
    lfh.writeUInt32LE(payload.length, 18);
    lfh.writeUInt32LE(raw.length, 22);
    lfh.writeUInt16LE(nameBuf.length, 26);
    localParts.push(lfh, nameBuf, payload);

    const cdh = Buffer.alloc(46);
    cdh.writeUInt32LE(0x02014b50, 0);
    cdh.writeUInt16LE(20, 4);
    cdh.writeUInt16LE(20, 6);
    cdh.writeUInt16LE(method, 10);
    cdh.writeUInt32LE(payload.length, 20);
    cdh.writeUInt32LE(raw.length, 24);
    cdh.writeUInt16LE(nameBuf.length, 28);
    cdh.writeUInt32LE(offset, 42);
    centralParts.push(cdh, nameBuf);

    offset += lfh.length + nameBuf.length + payload.length;
  }
  const cd = Buffer.concat(centralParts);
  const eocd = Buffer.alloc(22);
  eocd.writeUInt32LE(0x06054b50, 0);
  eocd.writeUInt16LE(entries.length, 8);
  eocd.writeUInt16LE(entries.length, 10);
  eocd.writeUInt32LE(cd.length, 12);
  eocd.writeUInt32LE(offset, 16);
  return Buffer.concat([...localParts, cd, eocd]);
}

test("the stamp is three integers with no leading zero", () => {
  assert.equal(versionFromInstant(new Date(2026, 6, 2, 13, 42)), "26.702.1342");
  assert.equal(versionFromInstant(new Date(2026, 9, 21, 0, 41)), "26.1021.41");
  assert.equal(versionFromInstant(new Date(2026, 0, 1, 0, 0)), "26.101.0");
  assert.equal(isStoreVersion("26.702.1342"), true);
  assert.equal(isStoreVersion("26.1021.41"), true);
  assert.equal(isStoreVersion("26.0702.1342"), false);
  assert.equal(isStoreVersion("26.1021.041"), false);
  assert.equal(isStoreVersion("26.1021"), false);
  assert.equal(isStoreVersion(undefined), false);
});

test("a store tag releases the version it names, when that is the recorded one", () => {
  assert.equal(versionFromTag("ext-cws-v26.1108.1530", "26.1108.1530"), "26.1108.1530");
  assert.equal(versionFromTag("ext-edge-v26.1108.1530", "26.1108.1530"), "26.1108.1530");
});

test("a tag that names another version, or none, stops the build", () => {
  assert.throws(() => versionFromTag("ext-cws-v26.1108.1530", "26.1021.41"), /records extension\.version 26\.1021\.41/);
  assert.throws(() => versionFromTag("ext-cws-v26.1021", "26.1021.41"), /integer shape/);
  assert.throws(() => versionFromTag("v26.1021.0300", "26.1021.41"), /is not an ext-cws-v/);
  assert.throws(() => versionFromTag("ext-cws-v26.0702.1342", "26.0702.1342"), /integer shape/);
});

test("recording replaces the version and keeps every other byte", () => {
  const before = '{\r\n  "link": {"en": "x"},\r\n  "extension": {"version": "26.1021.41"},\r\n  "releases": []\r\n}\r\n';
  const after = withRecordedVersion(before, "26.1108.1530");
  assert.equal(after, before.replace("26.1021.41", "26.1108.1530"));
});

test("recording refuses a version that does not order above the recorded one", () => {
  const notes = '{"extension": {"version": "26.1108.1530"}}';
  assert.throws(() => withRecordedVersion(notes, "26.1108.1530"), /does not order above/);
  assert.throws(() => withRecordedVersion(notes, "26.1021.41"), /does not order above/);
  assert.match(withRecordedVersion(notes, "26.1108.1531"), /26\.1108\.1531/);
  assert.match(withRecordedVersion(notes, "27.101.0"), /27\.101\.0/);
});

test("recording refuses a source with no extension member", () => {
  assert.throws(() => withRecordedVersion('{"releases": []}', "26.1108.1530"), /no "extension"/);
});

test("fixed instants and monotonic channel ordering hold across chrome and edge", () => {
  // Contract section 2 example: 2026-09-26 23:22 -> 26.926.2322
  const contractSample = versionFromInstant(new Date(2026, 8, 26, 23, 22));
  assert.equal(contractSample, "26.926.2322");
  assert.equal(versionFromTag(`ext-cws-v${contractSample}`, contractSample), "26.926.2322");
  assert.equal(versionFromTag(`ext-edge-v${contractSample}`, contractSample), "26.926.2322");

  const instants = [
    new Date(2026, 0, 1, 0, 0),
    new Date(2026, 0, 1, 0, 59),
    new Date(2026, 0, 1, 1, 0),
    new Date(2026, 0, 31, 23, 59),
    new Date(2026, 1, 1, 0, 0),
    new Date(2026, 8, 30, 23, 59),
    new Date(2026, 9, 1, 0, 0),
    new Date(2026, 11, 31, 23, 59),
    new Date(2027, 0, 1, 0, 0),
  ];
  const cmp = (a, b) => {
    const pa = a.split(".").map(Number);
    const pb = b.split(".").map(Number);
    for (let i = 0; i < 3; i++) {
      if (pa[i] !== pb[i]) return pa[i] - pb[i];
    }
    return 0;
  };
  for (let i = 1; i < instants.length; i++) {
    const prev = versionFromInstant(instants[i - 1]);
    const cur = versionFromInstant(instants[i]);
    assert.equal(isStoreVersion(prev), true);
    assert.equal(isStoreVersion(cur), true);
    assert.ok(cmp(prev, cur) < 0, `expected ${prev} < ${cur}`);
    assert.equal(versionFromTag(`ext-cws-v${cur}`, cur), cur);
    assert.equal(versionFromTag(`ext-edge-v${cur}`, cur), cur);
  }
});

test("extension ZIP artifact read-back verifies manifest.json version and rejects mismatches", () => {
  for (const deflate of [false, true]) {
    const okZip = buildTestZip([{ name: "manifest.json", data: JSON.stringify({ version: "26.1212.215" }) }], { deflate });
    assert.equal(readManifestVersionFromZip(okZip), "26.1212.215");
    assert.equal(assertExtensionArtifactVersion(okZip, "26.1212.215"), "26.1212.215");
    assert.throws(() => assertExtensionArtifactVersion(okZip, "26.1212.216"), /does not match expected/);
  }
  const badShapeZip = buildTestZip([{ name: "manifest.json", data: JSON.stringify({ version: "26.0702.1342" }) }]);
  assert.throws(() => assertExtensionArtifactVersion(badShapeZip, "26.0702.1342"), /does not match store shape/);
  const noManifestZip = buildTestZip([{ name: "other.txt", data: "hi" }]);
  assert.throws(() => assertExtensionArtifactVersion(noManifestZip, "26.1212.215"), /manifest\.json is missing/);
  const badJsonZip = buildTestZip([{ name: "manifest.json", data: "{not-json" }]);
  assert.throws(() => assertExtensionArtifactVersion(badJsonZip, "26.1212.215"), /invalid JSON/);
});

test("committed manifest.json and package.json agree and pass build.mjs verify-zip", () => {
  const manifestRaw = readFileSync(join(extRoot, "manifest.json"), "utf8");
  const pkgRaw = readFileSync(join(extRoot, "package.json"), "utf8");
  const manifest = JSON.parse(manifestRaw);
  const pkg = JSON.parse(pkgRaw);
  assert.equal(isStoreVersion(manifest.version), true);
  assert.equal(manifest.version, pkg.version);

  const dir = mkdtempSync(join(tmpdir(), "dht-ext-zip-"));
  try {
    const zipPath = join(dir, "ext.zip");
    writeFileSync(zipPath, buildTestZip([{ name: "manifest.json", data: manifestRaw }], { deflate: true }));
    const ok = spawnSync(process.execPath, [join(extRoot, "build.mjs"), "verify-zip", zipPath, manifest.version], { encoding: "utf8" });
    assert.equal(ok.status, 0, ok.stderr || ok.stdout);
    assert.match(ok.stdout, new RegExp(`Read-back OK:.*${manifest.version.replaceAll(".", "\\.")}`));

    const bad = spawnSync(process.execPath, [join(extRoot, "build.mjs"), "verify-zip", zipPath, "26.101.0"], { encoding: "utf8" });
    assert.notEqual(bad.status, 0);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
