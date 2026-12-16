import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { captureThemePair, commitStage } from './generate.mjs';

function writeRel(root, rel, content) {
  const f = path.join(root, rel);
  fs.mkdirSync(path.dirname(f), { recursive: true });
  fs.writeFileSync(f, content);
}

function readTree(root) {
  const out = {};
  const walk = (dir) => {
    for (const e of fs.readdirSync(dir, { withFileTypes: true })) {
      const p = path.join(dir, e.name);
      if (e.isDirectory()) walk(p);
      else out[path.relative(root, p).split(path.sep).join('/')] = fs.readFileSync(p, 'utf8');
    }
  };
  if (fs.existsSync(root)) walk(root);
  return out;
}

test('captureThemePair retries transient size mismatch and succeeds on matching retry', async () => {
  let calls = 0;
  const retries = [];
  const res = await captureThemePair({
    label: 'ru/run-failed/dialog',
    elements: [{ id: 'close' }],
    maxAttempts: 3,
    onRetry: (attempt, err) => retries.push({ attempt, msg: err.message }),
    captureTheme: async (theme) => {
      calls++;
      if (calls === 1 && theme === 'dark') {
        return { w: 1200, h: 220, pins: { close: { x: 10, y: 10 } }, png: Buffer.from('bad') };
      }
      return { w: 520, h: 256, pins: { close: { x: 20, y: 80 } }, png: Buffer.from(theme) };
    },
  });
  assert.equal(retries.length, 1);
  assert.match(retries[0].msg, /1200x220 vs 520x256/);
  assert.equal(res.dark.w, 520);
  assert.equal(res.light.h, 256);
});

test('captureThemePair retries retryable subresource/layout errors and fails non-retryable errors immediately', async () => {
  let attempts = 0;
  const ok = await captureThemePair({
    label: 'ru/run-failed/dialog',
    elements: [],
    maxAttempts: 3,
    captureTheme: async (theme) => {
      if (theme === 'dark' && attempts++ === 0) {
        const err = new Error('stylesheets not loaded (/uikit/sza-uikit.css)');
        err.retryable = true;
        throw err;
      }
      return { w: 520, h: 256, pins: {}, png: Buffer.from(theme) };
    },
  });
  assert.equal(ok.dark.w, 520);

  let nonRetryCalls = 0;
  await assert.rejects(
    () => captureThemePair({
      label: 'ru/run-failed/dialog',
      elements: [],
      maxAttempts: 3,
      captureTheme: async () => {
        nonRetryCalls++;
        throw new Error('leak detected');
      },
    }),
    /leak detected/
  );
  assert.equal(nonRetryCalls, 1);
});

test('commitStage commits full run, removes stale files, preserves help-map.json, and mirrors identically', () => {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'helpgen-test-'));
  try {
    const stageDir = path.join(tmp, 'stage');
    const helpDir = path.join(tmp, 'help');
    const mirrorDir = path.join(tmp, 'mirror');

    writeRel(helpDir, 'help-map.json', '{"source":true}\n');
    writeRel(helpDir, 'en/old-page.html', 'stale');
    writeRel(helpDir, 'obsolete/removed.png', 'stale');
    writeRel(mirrorDir, 'en/old-page.html', 'stale');

    writeRel(stageDir, 'en/run-failed.html', 'new-en');
    writeRel(stageDir, 'ru/run-failed.html', 'new-ru');
    writeRel(stageDir, 'freshness.json', '{"digest":"abc"}\n');

    const written = new Set(['en/run-failed.html', 'ru/run-failed.html', 'freshness.json']);
    const { removed } = commitStage({ stageDir, helpDir, mirrorDir, written, fullSet: true });

    assert.deepEqual(removed.sort(), ['en/old-page.html', 'obsolete/removed.png']);
    assert.equal(fs.existsSync(stageDir), false);
    assert.equal(fs.existsSync(path.join(helpDir, 'obsolete')), false);

    const helpTree = readTree(helpDir);
    const mirrorTree = readTree(mirrorDir);
    assert.deepEqual(helpTree, {
      'help-map.json': '{"source":true}\n',
      'en/run-failed.html': 'new-en',
      'ru/run-failed.html': 'new-ru',
      'freshness.json': '{"digest":"abc"}\n',
    });
    assert.deepEqual(mirrorTree, helpTree);
  } finally {
    fs.rmSync(tmp, { recursive: true, force: true });
  }
});

test('commitStage partial run preserves untouched locales and mirrors merged set', () => {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'helpgen-partial-'));
  try {
    const stageDir = path.join(tmp, 'stage');
    const helpDir = path.join(tmp, 'help');
    const mirrorDir = path.join(tmp, 'mirror');

    writeRel(helpDir, 'help-map.json', '{"source":true}\n');
    writeRel(helpDir, 'en/run-failed.html', 'keep-en');
    writeRel(helpDir, 'ru/run-failed.html', 'old-ru');
    writeRel(mirrorDir, 'help-map.json', '{"source":true}\n');
    writeRel(mirrorDir, 'en/run-failed.html', 'keep-en');
    writeRel(mirrorDir, 'ru/run-failed.html', 'old-ru');

    writeRel(stageDir, 'ru/run-failed.html', 'new-ru');
    const written = new Set(['ru/run-failed.html']);
    const { removed } = commitStage({ stageDir, helpDir, mirrorDir, written, fullSet: false });

    assert.deepEqual(removed, []);
    const helpTree = readTree(helpDir);
    assert.deepEqual(helpTree, {
      'help-map.json': '{"source":true}\n',
      'en/run-failed.html': 'keep-en',
      'ru/run-failed.html': 'new-ru',
    });
    assert.deepEqual(readTree(mirrorDir), helpTree);
  } finally {
    fs.rmSync(tmp, { recursive: true, force: true });
  }
});
