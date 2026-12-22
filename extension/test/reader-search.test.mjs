import test from 'node:test';
import assert from 'node:assert/strict';
import { parseHTML } from 'linkedom';
import { occurrences, isSearchChord, setupReaderSearch } from '../src/reader-search.js';

test('search matches non-Latin and RTL text without changing its content', () => {
  assert.deepEqual(occurrences('مرحبًا بالعالم مرحبًا', 'مرحبًا', 'ar'), [0, 15]);
  assert.deepEqual(occurrences('東京と東京', '東京', 'ja'), [0, 3]);
});

test('search uses the document locale for case', () => {
  assert.deepEqual(occurrences('I ı İ i', 'ı', 'tr'), [0, 2]);
  assert.deepEqual(occurrences('I ı İ i', 'i', 'tr'), [4, 6]);
});

test('match offsets stay in the original string when lowering changes length', () => {
  // İ lowers to two code units under most locales, so the lowered haystack is longer
  // than its source; every reported offset must still point into the ORIGINAL string,
  // or the highlight would land one character short of the match.
  assert.deepEqual(occurrences('İstanbul izmir', 'izmir', 'en'), [9]);
});

// INPUT-PARITY `search`: Ctrl+F, or Cmd+F on macOS, with no Alt and no Shift.
test('the search chord is Ctrl+F, or Cmd+F on macOS, and nothing near it', () => {
  const key = (props) => ({ key: 'f', code: 'KeyF', ctrlKey: false, metaKey: false, altKey: false, shiftKey: false, ...props });
  assert.equal(isSearchChord(key({ ctrlKey: true }), false), true);
  assert.equal(isSearchChord(key({ ctrlKey: true, key: 'F' }), false), true, 'Caps Lock does not change the chord');
  assert.equal(isSearchChord(key({ ctrlKey: true, shiftKey: true }), false), false);
  assert.equal(isSearchChord(key({ ctrlKey: true, altKey: true }), false), false, 'AltGr arrives as Ctrl+Alt');
  assert.equal(isSearchChord(key({ metaKey: true }), false), false, 'the Windows key belongs to the system');
  assert.equal(isSearchChord(key({ metaKey: true }), true), true);
  assert.equal(isSearchChord(key({ ctrlKey: true }), true), false, 'on macOS the chord is Cmd+F');
  assert.equal(isSearchChord(key({ ctrlKey: true, key: 'а' }), false), true, 'a Cyrillic layout is matched by the physical key');
  assert.equal(isSearchChord(key({ ctrlKey: true, key: 'u' }), false), false, 'a Latin layout is matched by the letter it types');
  assert.equal(isSearchChord(key({ ctrlKey: true, key: 'g', code: 'KeyG' }), false), false);
});

// mountSearch renders the viewer's search markup and wires it. linkedom has no focus model, so
// focus() and select() are recorded by hand and document.activeElement follows focus().
function mountSearch() {
  const { document, window } = parseHTML(`<!doctype html><html><body>
    <button id="btn-search" type="button" aria-expanded="false">Search</button>
    <section id="search-panel" hidden>
      <input id="search-input" type="search">
      <select id="search-scope"><option value="page">This page</option></select>
      <button id="search-close" type="button">Close</button>
      <p id="search-status"></p><ol id="search-results"></ol>
    </section>
    <button id="elsewhere" type="button">Elsewhere</button>
    <main id="content"><p>Plain prose.</p></main></body></html>`);
  globalThis.document = document;
  let active = document.body;
  Object.defineProperty(document, 'activeElement', { configurable: true, get: () => active });
  const input = document.getElementById('search-input');
  const state = { selected: 0 };
  for (const el of [input, document.getElementById('btn-search'), document.getElementById('elsewhere')]) {
    el.focus = () => { active = el; };
  }
  input.select = () => { state.selected++; };
  setupReaderSearch({
    root: document.getElementById('content'),
    beforeWholeBook: async () => {},
    scopeLabel: () => 'this page',
    translate: (k, fallback) => fallback,
  });
  // Node reports the host platform as the browser would ("MacIntel" on macOS), so the chord
  // under test is the one the module expects here.
  const mac = /Mac|iP(hone|ad|od)/.test(globalThis.navigator?.platform || '');
  const press = (target, props) => {
    const event = new window.Event('keydown', { bubbles: true, cancelable: true });
    Object.assign(event, { code: '', ctrlKey: false, metaKey: false, altKey: false, shiftKey: false }, props);
    target.dispatchEvent(event);
    return event;
  };
  const chord = mac ? { key: 'f', code: 'KeyF', metaKey: true } : { key: 'f', code: 'KeyF', ctrlKey: true };
  return { document, input, state, press, chord, focus: (el) => el.focus() };
}

test('Ctrl+F opens the reader search with the field focused and its text selected', () => {
  const { document, input, state, press, chord, focus } = mountSearch();
  const panel = document.getElementById('search-panel');
  focus(document.getElementById('elsewhere'));
  const event = press(document.getElementById('elsewhere'), chord);
  assert.equal(event.defaultPrevented, true, 'the chord is taken from the browser');
  assert.equal(panel.hidden, false);
  assert.equal(document.getElementById('btn-search').getAttribute('aria-expanded'), 'true');
  assert.equal(document.activeElement, input);
  assert.equal(state.selected, 1);

  // With the panel already open but focus elsewhere, the chord brings the focus back.
  focus(document.getElementById('elsewhere'));
  assert.equal(press(document.getElementById('elsewhere'), chord).defaultPrevented, true);
  assert.equal(document.activeElement, input);
  assert.equal(state.selected, 2);

  // Esc still closes the panel.
  press(input, { key: 'Escape' });
  assert.equal(panel.hidden, true);
});

test('Ctrl+F from inside the search field is left to the browser', () => {
  const { document, input, state, press, chord, focus } = mountSearch();
  focus(document.getElementById('elsewhere'));
  press(document.getElementById('elsewhere'), chord);
  assert.equal(document.activeElement, input);
  const selectedBefore = state.selected;
  const again = press(input, chord);
  assert.equal(again.defaultPrevented, false, "the browser's own find bar opens");
  assert.equal(state.selected, selectedBefore);
  assert.equal(document.getElementById('search-panel').hidden, false);
});

function mountCoverageSearch(contentHtml, { onRunOcr } = {}) {
  const { document, window } = parseHTML(`<!doctype html><html><body>
    <button id="btn-search" type="button" aria-expanded="false">Search</button>
    <section id="search-panel">
      <input id="search-input" type="search">
      <select id="search-scope">
        <option value="page">This page</option>
        <option value="book">Whole book</option>
      </select>
      <button id="search-close" type="button">Close</button>
      <p id="search-status"></p>
      <button id="search-ocr" type="button" hidden>Recognize text in images</button>
      <ol id="search-results"></ol>
    </section>
    <main id="content">${contentHtml}</main></body></html>`);
  globalThis.document = document;
  globalThis.NodeFilter = window.NodeFilter || { SHOW_TEXT: 4 };
  document.createRange = () => {
    let startNode, startOffset, endOffset;
    return {
      setStart(n, o) { startNode = n; startOffset = o; },
      setEnd(_n, o) { endOffset = o; },
      surroundContents(mark) {
        const text = startNode.nodeValue;
        const before = text.slice(0, startOffset);
        const mid = text.slice(startOffset, endOffset);
        const after = text.slice(endOffset);
        mark.textContent = mid;
        const parent = startNode.parentNode;
        if (before) parent.insertBefore(document.createTextNode(before), startNode);
        parent.insertBefore(mark, startNode);
        if (after) parent.insertBefore(document.createTextNode(after), startNode);
        parent.removeChild(startNode);
      },
    };
  };
  const input = document.getElementById('search-input');
  const scope = document.getElementById('search-scope');
  const status = document.getElementById('search-status');
  const ocrBtn = document.getElementById('search-ocr');
  const results = document.getElementById('search-results');
  const format = (tpl, ...args) => args.reduce((s, v, i) => s.replace(`{${i + 1}}`, String(v)), tpl);
  setupReaderSearch({
    root: document.getElementById('content'),
    beforeWholeBook: async () => {},
    scopeLabel: (v) => (v === 'book' ? 'Whole book' : 'This page'),
    translate: (_k, fallback, ...args) => format(fallback, ...args),
    onRunOcr,
  });
  let scopeValState = 'page';
  Object.defineProperty(scope, 'value', {
    configurable: true,
    get: () => scopeValState,
    set: (v) => { scopeValState = v; },
  });
  const runSearch = async (query, scopeVal = 'book') => {
    input.value = query;
    scope.value = scopeVal;
    scope.dispatchEvent(new window.Event('change'));
    await new Promise((r) => setTimeout(r, 0));
  };
  return { document, window, input, scope, status, ocrBtn, results, runSearch };
}

test('plain and illustrated text books show plain no-matches with no OCR hint', async () => {
  const { status, ocrBtn, runSearch } = mountCoverageSearch(
    `<section data-page="1"><div class="page-label">Page 1</div><p>Ordinary prose with picture.</p><img src="fig.png"></section>`,
    { onRunOcr: async () => {} },
  );
  await runSearch('absent', 'book');
  assert.equal(status.textContent, 'No matches found - Whole book');
  assert.equal(ocrBtn.hidden, true);
});

test('all-image book explains missing searchable text and offers direct OCR button', async () => {
  let ocrCalls = 0;
  const { document, window, status, ocrBtn, results, runSearch } = mountCoverageSearch(
    `<section data-page="1"><div class="page-label">Page 1</div><div class="pdf-page-pending"></div></section>
     <section data-page="2"><div class="page-label">Page 2</div><img src="scan2.png"></section>`,
    {
      onRunOcr: async () => {
        ocrCalls++;
        const sec = document.querySelector('section[data-page="2"]');
        const plate = document.createElement('span');
        plate.className = 'ocr-plate';
        plate.textContent = 'Target phrase on scan';
        sec.append(plate);
      },
    },
  );
  await runSearch('Target', 'book');
  assert.match(status.textContent, /No searchable text/);
  assert.equal(ocrBtn.hidden, false);

  // Clicking the direct OCR button runs OCR and re-runs the search automatically.
  ocrBtn.dispatchEvent(new window.Event('click'));
  await new Promise((r) => setTimeout(r, 10));
  assert.equal(ocrCalls, 1);
  assert.equal(results.querySelectorAll('li').length, 1);
  assert.match(status.textContent, /Matches: 1 - Whole book/);
  assert.match(status.textContent, /Unsearchable image pages: 1/);
  assert.equal(ocrBtn.hidden, true);
});

test('mixed book reports partial coverage honestly and updates by scope', async () => {
  const { document, status, ocrBtn, runSearch } = mountCoverageSearch(
    `<section data-page="1"><div class="page-label">Page 1</div><p>Searchable chapter text.</p></section>
     <section data-page="2"><div class="page-label">Page 2</div><img src="scan.png"></section>`,
    { onRunOcr: async () => {} },
  );
  const sections = [...document.querySelectorAll('section[data-page]')];
  sections[0].getBoundingClientRect = () => ({ top: 0 });
  sections[1].getBoundingClientRect = () => ({ top: 500 });

  // Existing word in whole-book scope: shows matches + unobtrusive partial coverage note.
  await runSearch('Searchable', 'book');
  assert.equal(status.textContent, 'Matches: 1 - Whole book (Unsearchable image pages: 1)');
  assert.equal(ocrBtn.hidden, true);

  // Missing word in whole-book scope: explains partial coverage + offers OCR button.
  await runSearch('Missing', 'book');
  assert.match(status.textContent, /No matches in searchable text \(Whole book - unsearchable image pages: 1\)/);
  assert.equal(ocrBtn.hidden, false);

  // Scope switched to current page (page 1, which has text): plain no-matches, no OCR button.
  await runSearch('Missing', 'page');
  assert.equal(status.textContent, 'No matches found - This page');
  assert.equal(ocrBtn.hidden, true);

  // Scroll to page 2 (image-only) and search current page: page-level image empty state + OCR button.
  sections[0].getBoundingClientRect = () => ({ top: -500 });
  sections[1].getBoundingClientRect = () => ({ top: 0 });
  await runSearch('Missing', 'page');
  assert.match(status.textContent, /This page is an image without recognized text/);
  assert.equal(ocrBtn.hidden, false);

  // Empty query keeps search bar uncluttered.
  await runSearch('', 'book');
  assert.equal(status.textContent, 'Enter text to search');
  assert.equal(ocrBtn.hidden, true);
});

test('Ctrl+F is ignored while search trigger sits inside a hidden toolbar group (D2HTML-0320)', () => {
  const { document, press, chord, focus } = mountSearch();
  const btn = document.getElementById('btn-search');
  const group = document.createElement('div');
  group.hidden = true;
  btn.parentNode.insertBefore(group, btn);
  group.appendChild(btn);
  const panel = document.getElementById('search-panel');
  focus(document.getElementById('elsewhere'));
  const event = press(document.getElementById('elsewhere'), chord);
  assert.equal(event.defaultPrevented, false);
  assert.equal(panel.hidden, true);
  assert.equal(btn.getAttribute('aria-expanded'), 'false');
});

test('search highlight inside a bare flex .ocr-plate wraps text in .ocr-text instead of splitting flex items', async () => {
  const { document, runSearch } = mountCoverageSearch(
    `<section data-page="1"><div class="ocr-overlay"><div class="ocr-plate">HARROW MUST BE WAITING</div></div></section>`,
  );
  await runSearch('HARROW', 'book');
  const plate = document.querySelector('.ocr-plate');
  const mark = document.querySelector('mark.reader-search-hit');
  assert.ok(mark, 'match must be highlighted');
  assert.equal(mark.textContent, 'HARROW');
  assert.equal(plate.children.length, 1, '.ocr-plate must keep a single flex child');
  assert.equal(plate.firstElementChild.className, 'ocr-text');
  assert.equal(mark.parentElement, plate.firstElementChild, '<mark> must sit inside span.ocr-text');
});
