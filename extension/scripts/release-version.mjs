// The extension's version, as the stores read it: YY.MDD.Hmm, three integers with no leading zero, because Chrome and
// Edge refuse "26.0702.1342" (the desktop stamp 26.0702.1342 maps to 26.702.1342). Still monotonic: mmdd 101..1231,
// hhmm 0..2359.
//
// A store release pins it (canon RELEASE_AND_DISTRIBUTION section 4, PACKAGE-VERSIONING E1-E4, ticket E0111 F15): the
// instant is recorded in docs/release-notes.json before the tag, the ext-cws-v / ext-edge-v tag names it, and the CI build
// stamps exactly that - so the site can show the version before the stores do, and no run invents a later one.

import { inflateRawSync } from "node:zlib";

const VERSION = /^\d{2}\.[1-9]\d{2,3}\.(0|[1-9]\d{0,3})$/;
const STORE_TAG = /^ext-(?:cws|edge)-v(.+)$/;
const RECORDED = /("extension":\s*\{\s*"version":\s*")([^"]*)(")/;

export function versionFromInstant(d) {
  const yy = d.getFullYear() % 100;
  const mmdd = (d.getMonth() + 1) * 100 + d.getDate();
  const hhmm = d.getHours() * 100 + d.getMinutes();
  return `${yy}.${mmdd}.${hhmm}`;
}

export function isStoreVersion(v) {
  return typeof v === "string" && VERSION.test(v);
}

// The version a store tag releases. The tag must name the recorded version: a tag that does not was cut from a tree whose
// site shows something else, and it stops here rather than publish.
export function versionFromTag(tag, recorded) {
  const m = STORE_TAG.exec(tag);
  if (!m) throw new Error(`${tag} is not an ext-cws-v<version> or ext-edge-v<version> tag`);
  if (!isStoreVersion(m[1])) throw new Error(`${tag}: '${m[1]}' is not the stores' integer shape YY.MDD.Hmm`);
  if (m[1] !== recorded) {
    throw new Error(`${tag} names ${m[1]}, but docs/release-notes.json records extension.version ${recorded}: run node extension/build.mjs record-version, commit, tag that version, then run scripts/release-notes.ps1 -Render`);
  }
  return m[1];
}

function parts(v) {
  return v.split(".").map(Number);
}

function isLater(a, b) {
  const [x, y] = [parts(a), parts(b)];
  for (let i = 0; i < x.length; i++) {
    if (x[i] !== y[i]) return x[i] > y[i];
  }
  return false;
}

// docs/release-notes.json with the extension's version replaced, every other byte kept. A later release orders above an
// earlier one on each channel (PACKAGE-VERSIONING E3), so a version that does not is refused.
export function withRecordedVersion(notesText, version) {
  const m = RECORDED.exec(notesText);
  if (!m) throw new Error('docs/release-notes.json has no "extension": {"version": ..} member');
  if (isStoreVersion(m[2]) && !isLater(version, m[2])) {
    throw new Error(`${version} does not order above the recorded extension.version ${m[2]}`);
  }
  return notesText.replace(RECORDED, `$1${version}$3`);
}

// Read an entry by name from a ZIP buffer without external dependencies (PACKAGE-VERSIONING P5 / E4).
export function readZipEntry(zipBytes, entryName) {
  const buf = Buffer.isBuffer(zipBytes) ? zipBytes : Buffer.from(zipBytes);
  const target = entryName.replaceAll("\\", "/");
  let eocd = -1;
  const minOffset = Math.max(0, buf.length - 65557);
  for (let i = buf.length - 22; i >= minOffset; i--) {
    if (buf.readUInt32LE(i) === 0x06054b50) {
      eocd = i;
      break;
    }
  }
  if (eocd < 0) throw new Error("not a valid ZIP archive: missing End of Central Directory");

  const entryCount = buf.readUInt16LE(eocd + 10);
  let pos = buf.readUInt32LE(eocd + 16);
  for (let i = 0; i < entryCount; i++) {
    if (pos + 46 > buf.length || buf.readUInt32LE(pos) !== 0x02014b50) {
      throw new Error("corrupt ZIP Central Directory");
    }
    const method = buf.readUInt16LE(pos + 10);
    const compSize = buf.readUInt32LE(pos + 20);
    const nameLen = buf.readUInt16LE(pos + 28);
    const extraLen = buf.readUInt16LE(pos + 30);
    const commentLen = buf.readUInt16LE(pos + 32);
    const localOffset = buf.readUInt32LE(pos + 42);
    const name = buf.toString("utf8", pos + 46, pos + 46 + nameLen).replaceAll("\\", "/");
    if (name === target) {
      if (localOffset + 30 > buf.length || buf.readUInt32LE(localOffset) !== 0x04034b50) {
        throw new Error(`corrupt local header for ${target}`);
      }
      const lNameLen = buf.readUInt16LE(localOffset + 26);
      const lExtraLen = buf.readUInt16LE(localOffset + 28);
      const dataStart = localOffset + 30 + lNameLen + lExtraLen;
      const compressed = buf.subarray(dataStart, dataStart + compSize);
      if (method === 0) return Buffer.from(compressed);
      if (method === 8) return inflateRawSync(compressed);
      throw new Error(`${target}: unsupported ZIP compression method ${method}`);
    }
    pos += 46 + nameLen + extraLen + commentLen;
  }
  throw new Error(`${target} is missing from the ZIP archive`);
}

export function readManifestVersionFromZip(zipBytes) {
  const raw = readZipEntry(zipBytes, "manifest.json").toString("utf8");
  let parsed;
  try {
    parsed = JSON.parse(raw);
  } catch (err) {
    throw new Error(`manifest.json in ZIP is invalid JSON: ${err.message}`);
  }
  return parsed.version;
}

export function assertExtensionArtifactVersion(zipBytes, expectedVersion) {
  const actual = readManifestVersionFromZip(zipBytes);
  if (!isStoreVersion(actual)) {
    throw new Error(`packaged manifest.json version '${actual}' does not match store shape YY.MDD.Hmm`);
  }
  if (expectedVersion !== undefined && actual !== expectedVersion) {
    throw new Error(`packaged manifest.json version '${actual}' does not match expected '${expectedVersion}'`);
  }
  return actual;
}
