import { test } from "node:test";
import assert from "node:assert/strict";
import { register } from "node:module";

const stub = "export default { createWorker: (...args) => globalThis.createOcrWorker(...args) };";
const hooks = `
export async function resolve(specifier, context, next) {
  if (specifier.endsWith("/tesseract.esm.min.js")) {
    return { url: "data:text/javascript," + encodeURIComponent(${JSON.stringify(stub)}), shortCircuit: true };
  }
  return next(specifier, context);
}
`;
register(`data:text/javascript,${encodeURIComponent(hooks)}`, import.meta.url);

const { createRecognitionWorker, downloadLang, getInstalledLangs } = await import("../src/ocr-lang.js");

function fakeBrowser(keys = []) {
  const cached = new Set(keys);
  const calls = [];
  const request = (result) => {
    const operation = { result };
    queueMicrotask(() => operation.onsuccess());
    return operation;
  };
  globalThis.indexedDB = {
    open(name) {
      assert.equal(name, "keyval-store");
      return request({
        close() {},
        transaction: () => ({
          objectStore(name) {
            assert.equal(name, "keyval");
            return {
              getKey: (key) => request(cached.has(key) ? key : undefined),
              getAllKeys: () => request([...cached]),
            };
          },
        }),
      });
    },
  };
  globalThis.chrome = {
    runtime: { getURL: (path) => `chrome-extension://test/${path}` },
    storage: { local: { get: async () => ({ ocrInstalledLangs: ["deu"] }) } },
    i18n: { getMessage: () => "" },
  };
  globalThis.createOcrWorker = async (lang, _oem, options) => {
    calls.push({ lang, options });
    return { terminate: async () => {} };
  };
  return { cached, calls };
}

test("eviction removes the language from discovery and prevents a recognition download", async () => {
  const { cached, calls } = fakeBrowser(["./deu.traineddata"]);
  assert.deepEqual(await getInstalledLangs(), ["eng", "deu"]);
  cached.clear();
  assert.deepEqual(await getInstalledLangs(), ["eng"]);
  await assert.rejects(createRecognitionWorker("deu"), /Download deu/);
  assert.equal(calls.length, 0);
});

test("recognition uses bundled or cached models and only explicit download gets a CDN path", async () => {
  const { calls } = fakeBrowser(["./deu.traineddata"]);
  await createRecognitionWorker("eng");
  await createRecognitionWorker("deu");
  await downloadLang("deu");
  assert.deepEqual(calls.map(({ lang, options }) => [lang, options.langPath, options.cacheMethod]), [
    ["eng", "chrome-extension://test/vendor/tesseract/lang/", "none"],
    ["deu", "chrome-extension://test/vendor/tesseract/lang/", "readOnly"],
    ["deu", "https://tessdata.projectnaptha.com/4.0.0_fast", "write"],
  ]);
});

test("download surfaces a failed cache write and the next attempt can install the pack", async () => {
  const { cached } = fakeBrowser();
  await assert.rejects(downloadLang("deu"), /Download deu/);
  assert.deepEqual(await getInstalledLangs(), ["eng"]);
  globalThis.createOcrWorker = async () => {
    cached.add("./deu.traineddata");
    return { terminate: async () => {} };
  };
  await downloadLang("deu");
  assert.deepEqual(await getInstalledLangs(), ["eng", "deu"]);
});

test("an SDK initialization failure reaches the downloader without a pending worker promise", async () => {
  fakeBrowser();
  globalThis.createOcrWorker = (_lang, _oem, options) => {
    options.errorHandler("initialization failed");
    return new Promise(() => {});
  };
  await assert.rejects(downloadLang("deu"), /initialization failed/);
});
