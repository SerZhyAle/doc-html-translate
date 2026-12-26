import test from "node:test";
import assert from "node:assert/strict";
import { isDrmEncryption } from "../src/epub.js";

const wrap = (alg) =>
  `<encryption><enc:EncryptedData><enc:EncryptionMethod Algorithm="${alg}"/></enc:EncryptedData></encryption>`;

test("DRM is told apart from font obfuscation", () => {
  assert.equal(isDrmEncryption(wrap("http://www.w3.org/2001/04/xmlenc#aes128-cbc")), true);
  assert.equal(isDrmEncryption(wrap("http://www.idpf.org/2008/embedding")), false);
  assert.equal(isDrmEncryption(wrap("http://ns.adobe.com/pdf/enc#RC")), false);
  assert.equal(isDrmEncryption("<encryption/>"), false);
});
