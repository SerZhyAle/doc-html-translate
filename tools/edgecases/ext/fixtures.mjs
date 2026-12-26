// Fixtures of the extension edge-case run: documents that are damaged, locked, huge or oddly named.
// Built in memory, so the run needs no book from anywhere. Node builtins only.
import { createHash } from "node:crypto";
import { deflateRawSync, deflateSync, crc32 } from "node:zlib";

// zip writes an archive; `encrypted` sets the general-purpose bit a password-protected entry carries.
export function zip(entries) {
  const locals = [];
  const central = [];
  let offset = 0;
  for (const { name, data, store, encrypted } of entries) {
    const nameBuf = Buffer.from(name, "utf8");
    const raw = Buffer.from(data);
    const body = store ? raw : deflateRawSync(raw);
    const flags = 0x0800 | (encrypted ? 1 : 0);
    const local = Buffer.alloc(30);
    local.writeUInt32LE(0x04034b50, 0);
    local.writeUInt16LE(20, 4);
    local.writeUInt16LE(flags, 6);
    local.writeUInt16LE(store ? 0 : 8, 8);
    local.writeUInt32LE(crc32(raw), 14);
    local.writeUInt32LE(body.length, 18);
    local.writeUInt32LE(raw.length, 22);
    local.writeUInt16LE(nameBuf.length, 26);
    locals.push(local, nameBuf, body);
    const dir = Buffer.alloc(46);
    dir.writeUInt32LE(0x02014b50, 0);
    dir.writeUInt16LE(20, 4);
    dir.writeUInt16LE(20, 6);
    local.copy(dir, 8, 6, 30);
    dir.writeUInt32LE(offset, 42);
    central.push(dir, nameBuf);
    offset += local.length + nameBuf.length + body.length;
  }
  const dirBuf = Buffer.concat(central);
  const eocd = Buffer.alloc(22);
  eocd.writeUInt32LE(0x06054b50, 0);
  eocd.writeUInt16LE(entries.length, 8);
  eocd.writeUInt16LE(entries.length, 10);
  eocd.writeUInt32LE(dirBuf.length, 12);
  eocd.writeUInt32LE(offset, 16);
  return Buffer.concat([...locals, dirBuf, eocd]);
}

const xhtml = (body) => `<?xml version="1.0" encoding="utf-8"?><html xmlns="http://www.w3.org/1999/xhtml" lang="en"><head><title>t</title></head><body>${body}</body></html>`;

// epub returns a two-chapter book; `encryption` adds META-INF/encryption.xml with that algorithm over `target`.
export function epub({ title = "Edge book", encryption = null, target = "OEBPS/c1.xhtml", scramble = false, encryptedFlag = false } = {}) {
  const chapter = (n) => xhtml(`<h1>Chapter ${n}</h1><p>The quick brown fox jumps over the lazy dog in chapter ${n}. <a href="c${3 - n}.xhtml">other chapter</a></p>`);
  const c1 = scramble ? createHash("sha512").update("x").digest() : chapter(1);
  const entries = [
    { name: "mimetype", data: "application/epub+zip", store: true },
    { name: "META-INF/container.xml", data: `<?xml version="1.0"?><container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="OEBPS/o.opf" media-type="application/oebps-package+xml"/></rootfiles></container>` },
    { name: "OEBPS/o.opf", data: `<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="i"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:identifier id="i">x</dc:identifier><dc:title>${title.replace(/&/g, "&amp;").replace(/</g, "&lt;")}</dc:title><dc:language>en</dc:language></metadata><manifest><item id="a" href="c1.xhtml" media-type="application/xhtml+xml"/><item id="b" href="c2.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="a"/><itemref idref="b"/></spine></package>` },
    { name: "OEBPS/c1.xhtml", data: c1, encrypted: encryptedFlag },
    { name: "OEBPS/c2.xhtml", data: chapter(2), encrypted: encryptedFlag },
  ];
  if (encryption) entries.push({ name: "META-INF/encryption.xml", data: `<?xml version="1.0"?><encryption xmlns="urn:oasis:names:tc:opendocument:xmlns:container" xmlns:enc="http://www.w3.org/2001/04/xmlenc#"><enc:EncryptedData><enc:EncryptionMethod Algorithm="${encryption}"/><enc:CipherData><enc:CipherReference URI="${target}"/></enc:CipherData></enc:EncryptedData></encryption>` });
  return zip(entries);
}

// png returns a grayscale picture of the given size: white with a black bar, cheap to compress.
export function png(width, height) {
  const raw = Buffer.alloc((width + 1) * height, 0xff);
  for (let y = 0; y < height; y++) raw[y * (width + 1)] = 0;
  for (let y = 10; y < Math.min(height, 40); y++) raw.fill(0, y * (width + 1) + 11, y * (width + 1) + Math.min(width, 200));
  const chunk = (type, data) => {
    const body = Buffer.concat([Buffer.from(type, "ascii"), data]);
    const out = Buffer.alloc(body.length + 8);
    out.writeUInt32BE(data.length, 0);
    body.copy(out, 4);
    out.writeUInt32BE(crc32(body), body.length + 4);
    return out;
  };
  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(width, 0);
  ihdr.writeUInt32BE(height, 4);
  ihdr[8] = 8;
  return Buffer.concat([Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]), chunk("IHDR", ihdr), chunk("IDAT", deflateSync(raw)), chunk("IEND", Buffer.alloc(0))]);
}

const PAD = Buffer.from("28bf4e5e4e758a4164004e56fffa01082e2e00b6d0683e802f0ca9fe6453697a", "hex");
const md5 = (...parts) => createHash("md5").update(Buffer.concat(parts)).digest();
function rc4(key, data) {
  const s = Array.from({ length: 256 }, (_, i) => i);
  for (let i = 0, j = 0; i < 256; i++) {
    j = (j + s[i] + key[i % key.length]) & 255;
    [s[i], s[j]] = [s[j], s[i]];
  }
  const out = Buffer.alloc(data.length);
  for (let n = 0, i = 0, j = 0; n < data.length; n++) {
    i = (i + 1) & 255;
    j = (j + s[i]) & 255;
    [s[i], s[j]] = [s[j], s[i]];
    out[n] = data[n] ^ s[(s[i] + s[j]) & 255];
  }
  return out;
}

// pdf returns a text PDF of `pages` pages; with `password` it is locked by the standard 40-bit handler.
export function pdf(pages = 3, password = "") {
  const id = md5(Buffer.from("edgecases"));
  const pad = (p) => Buffer.concat([Buffer.from(p, "latin1"), PAD]).subarray(0, 32);
  let key = null;
  let encrypt = "";
  if (password) {
    const o = rc4(md5(pad(password + "-owner")).subarray(0, 5), pad(password));
    const p = Buffer.alloc(4);
    p.writeInt32LE(-4);
    key = md5(pad(password), o, p, id).subarray(0, 5);
    encrypt = `<< /Filter /Standard /V 1 /R 2 /O <${o.toString("hex")}> /U <${rc4(key, PAD).toString("hex")}> /P -4 >>`;
  }
  const objects = [];
  const ids = Array.from({ length: pages }, (_, i) => 4 + i * 2);
  objects[1] = Buffer.from("<< /Type /Catalog /Pages 2 0 R >>");
  objects[2] = Buffer.from(`<< /Type /Pages /Kids [${ids.map((n) => `${n} 0 R`).join(" ")}] /Count ${pages} >>`);
  objects[3] = Buffer.from("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>");
  ids.forEach((n, i) => {
    const lines = Array.from({ length: 30 }, (_, l) => `(Page ${i + 1} line ${l + 1}: the quick brown fox jumps over the lazy dog.) Tj T*`);
    let body = Buffer.from(`BT /F1 11 Tf 15 TL 72 720 Td ${lines.join("\n")} ET`, "latin1");
    if (key) {
      const num = Buffer.from([(n + 1) & 255, ((n + 1) >> 8) & 255, ((n + 1) >> 16) & 255, 0, 0]);
      body = rc4(md5(key, num).subarray(0, 10), body);
    }
    objects[n] = Buffer.from(`<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 3 0 R >> >> /Contents ${n + 1} 0 R >>`);
    objects[n + 1] = Buffer.concat([Buffer.from(`<< /Length ${body.length} >>\nstream\n`), body, Buffer.from("\nendstream")]);
  });
  const chunks = [Buffer.from("%PDF-1.4\n")];
  let offset = chunks[0].length;
  const offsets = [];
  for (let n = 1; n < objects.length; n++) {
    offsets[n] = offset;
    const obj = Buffer.concat([Buffer.from(`${n} 0 obj\n`), objects[n], Buffer.from("\nendobj\n")]);
    chunks.push(obj);
    offset += obj.length;
  }
  let xref = `xref\n0 ${objects.length}\n0000000000 65535 f \n`;
  for (let n = 1; n < objects.length; n++) xref += `${String(offsets[n]).padStart(10, "0")} 00000 n \n`;
  const hex = id.toString("hex");
  const trailer = `trailer\n<< /Size ${objects.length} /Root 1 0 R /ID [<${hex}><${hex}>]${encrypt ? ` /Encrypt ${encrypt}` : ""} >>\nstartxref\n${offset}\n%%EOF\n`;
  chunks.push(Buffer.from(xref + trailer));
  return Buffer.concat(chunks);
}
