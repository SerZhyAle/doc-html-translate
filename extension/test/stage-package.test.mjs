import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { stagePackage } from "../scripts/stage-package.mjs";

const root = path.join(path.dirname(fileURLToPath(import.meta.url)), "..");

test("the store package carries Portuguese under the codes the store lists", async () => {
  const stage = fs.mkdtempSync(path.join(os.tmpdir(), "dht-stage-"));
  try {
    await stagePackage(root, stage, ["_locales"]);
    const read = (base, dir) => fs.readFileSync(path.join(base, "_locales", dir, "messages.json"), "utf8");
    for (const dir of ["pt", "pt_BR", "pt_PT"]) assert.equal(read(stage, dir), read(root, "pt"), dir);
    const packaged = fs.readdirSync(path.join(stage, "_locales")).sort();
    const source = fs.readdirSync(path.join(root, "_locales"));
    assert.deepEqual(packaged, [...source, "pt_BR", "pt_PT"].sort());
  } finally {
    fs.rmSync(stage, { recursive: true, force: true });
  }
});
