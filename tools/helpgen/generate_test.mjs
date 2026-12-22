import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { captureThemePair, commitStage } from './generate.mjs';
import { loadDictionary } from './dict.mjs';
import { Pager, renderPage } from './render.mjs';
import { pinPoint } from './shots.mjs';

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

test('dialog help copy decks place #dlgHelp pin on the left clear of body text', () => {
  const repoRoot = path.resolve(import.meta.dirname, '..', '..');
  for (const name of ['run-failed.json', 'cost-question.json', 'secret-file-password.json']) {
    const deck = JSON.parse(fs.readFileSync(path.join(repoRoot, 'tools', 'helpgen', 'copy', name), 'utf8'));
    const helpEl = deck.elements.find((e) => e.id === 'help');
    assert.ok(helpEl, `${name}: missing help element`);
    assert.equal(helpEl.sel, '#dlgHelp', `${name}: help selector`);
    assert.equal(helpEl.pin, 'l', `${name}: #dlgHelp pin must sit left of the icon`);
  }

  // Measured #dlgHelp header box in a 520x256 dialog capture; body text begins at y >= 64.
  const helpBox = { x: 439, y: 24.5, width: 24, height: 24 };
  const pt = pinPoint(helpBox, 'l');
  assert.deepEqual(pt, { x: 421, y: 36.5 });
  const pinRadius = 14; // 28px pin
  assert.ok(pt.x + pinRadius < helpBox.x, 'pin must clear the #dlgHelp button on the right');
  assert.ok(pt.y + pinRadius < 64, 'pin must stay above dialog body text');
});

test('help.css and help-map.json mirrors are byte-identical and carry layout fixes', () => {
  const repoRoot = path.resolve(import.meta.dirname, '..', '..');
  const cssVendor = fs.readFileSync(path.join(repoRoot, 'tools', 'helpgen', 'vendor', 'help.css'));
  const cssEmbed = fs.readFileSync(path.join(repoRoot, 'cmd', 'doc-html-ui', 'help', 'help.css'));
  const cssSite = fs.readFileSync(path.join(repoRoot, 'site', 'help', 'help.css'));
  assert.ok(cssVendor.equals(cssEmbed), 'embedded help.css must match vendor/help.css byte-for-byte');
  assert.ok(cssVendor.equals(cssSite), 'site help.css must match vendor/help.css byte-for-byte');

  const cssText = cssVendor.toString('utf8');
  assert.match(cssText, /details\.el\s+\.full\s+ul,\s*details\.el\s+\.full\s+ol\s*\{[^}]*padding-inline-start\s*:/);
  assert.match(cssText, /\.shot\s+\.frame\s*\{[^}]*width\s*:\s*fit-content[^}]*max-width\s*:\s*100%[^}]*margin-inline\s*:\s*auto/);
  assert.doesNotMatch(cssText, /\.shot\s+img\s*\{[^}]*(?:^|[\s;])width\s*:\s*100%/);

  const mapEmbed = fs.readFileSync(path.join(repoRoot, 'cmd', 'doc-html-ui', 'help', 'help-map.json'));
  const mapSite = fs.readFileSync(path.join(repoRoot, 'site', 'help', 'help-map.json'));
  assert.ok(mapEmbed.equals(mapSite), 'site help-map.json must match embedded help-map.json byte-for-byte');
});

test('rendered Settings help bullets all end with a period in en, ru and uk', () => {
  const repoRoot = path.resolve(import.meta.dirname, '..', '..');
  const page = JSON.parse(fs.readFileSync(path.join(repoRoot, 'tools', 'helpgen', 'copy', 'settings.json'), 'utf8'));
  const chrome = JSON.parse(fs.readFileSync(path.join(repoRoot, 'tools', 'helpgen', 'copy', 'chrome.json'), 'utf8')).locales;
  const committed = JSON.parse(fs.readFileSync(path.join(repoRoot, 'cmd', 'doc-html-ui', 'help', 'captures.json'), 'utf8'));
  const dict = loadDictionary();
  const pages = new Set(['converter', 'settings', 'cost-question', 'secret-file-password', 'run-failed']);

  for (const locale of ['en', 'ru', 'uk']) {
    const pg = new Pager({ dict, chrome: chrome[locale], locale, source: 'en' });
    const html = renderPage({
      page,
      pg,
      pages,
      captures: committed.captures[`${locale}/settings`],
      version: committed.version,
      date: committed.date,
    });
    const elementsBlock = html.split('<div class="elements">')[1].split('<h2>')[0];
    const bullets = [...elementsBlock.matchAll(/<li><b>[^<]+<\/b> - (.*?)<\/li>/g)];
    assert.ok(bullets.length >= 20, `${locale}: expected >=20 settings bullets, got ${bullets.length}`);
    for (const [, body] of bullets) {
      assert.match(body, /\.$/, `${locale}: bullet missing trailing period: ${body}`);
    }
  }
});
