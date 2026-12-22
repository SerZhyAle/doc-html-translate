import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {test} from 'node:test';
import vm from 'node:vm';

const i18nSrc = readFileSync(new URL('./i18n.js', import.meta.url), 'utf8');
const uiHtml = readFileSync(new URL('./ui.html', import.meta.url), 'utf8');

const ALL_LANGS = ['en', 'ru', 'uk', 'de', 'it', 'es', 'fr', 'pt', 'hi', 'bn', 'zh', 'ar', 'ur'];
const AUTHOR_LANGS = new Set(['en', 'ru', 'uk']);
const NEW_KEYS = [
    'ocrTesseractChecking',
    'ocrTesseractFound',
    'ocrTesseractMissing',
    'ocrTesseractDownload',
    'ocrTesseractRecheck',
    'readinessComicOcrAuto',
    'prevResultUnencrypted',
    'resCheckedOnUse',
];
const TESSERACT_WIKI_URL = 'https://github.com/UB-Mannheim/tesseract/wiki';

function extract(start, end) {
    const a = uiHtml.indexOf(start);
    const b = uiHtml.indexOf(end, a);
    assert(a >= 0 && b > a, `missing section from ${JSON.stringify(start)} to ${JSON.stringify(end)}`);
    return uiHtml.slice(a, b);
}

function makeEl(id = '', tag = 'div') {
    const listeners = {};
    const node = {
        id,
        tagName: tag.toUpperCase(),
        value: '',
        textContent: '',
        innerHTML: '',
        hidden: false,
        disabled: false,
        dataset: {},
        style: {display: ''},
        children: [],
        className: '',
        attributes: {},
        appendChild(ch) {
            this.children.push(ch);
            return ch;
        },
        append(...chs) {
            chs.forEach(ch => {
                if (typeof ch === 'string') {
                    this.children.push({tagName: '#text', textContent: ch});
                } else {
                    this.children.push(ch);
                }
            });
        },
        replaceChildren(...chs) {
            this.children = [];
            this.append(...chs);
        },
        setAttribute(k, v) { this.attributes[k] = String(v); },
        removeAttribute(k) { delete this.attributes[k]; },
        focus() {},
        addEventListener(ev, fn) { (listeners[ev] ||= []).push(fn); },
        dispatch(ev) { return Promise.all((listeners[ev] || []).map(fn => fn())); },
    };
    return node;
}

function makeHarness({responses = [{tesseract: true, calibre: false, sevenzip: false, filedo: false}]} = {}) {
    const els = {
        inputFile: makeEl('inputFile', 'input'),
        readiness: makeEl('readiness', 'div'),
        ocrTesseractNotice: makeEl('ocrTesseractNotice', 'div'),
        ocrTesseractGlyph: makeEl('ocrTesseractGlyph', 'span'),
        ocrTesseractText: makeEl('ocrTesseractText', 'span'),
        ocrTesseractLink: makeEl('ocrTesseractLink', 'a'),
        btnOcrRecheck: makeEl('btnOcrRecheck', 'button'),
        'resSt-tesseract': makeEl('resSt-tesseract', 'span'),
        'resSt-calibre': makeEl('resSt-calibre', 'span'),
        'resSt-sevenzip': makeEl('resSt-sevenzip', 'span'),
        'resSt-filedo': makeEl('resSt-filedo', 'span'),
        'resSt-ollama': makeEl('resSt-ollama', 'span'),
        'page-convert': makeEl('page-convert', 'section'),
        'page-ocr': makeEl('page-ocr', 'section'),
        'page-about': makeEl('page-about', 'section'),
        'tab-convert': makeEl('tab-convert', 'button'),
        'tab-ocr': makeEl('tab-ocr', 'button'),
        'tab-about': makeEl('tab-about', 'button'),
    };
    els.ocrTesseractLink.hidden = true;
    els['page-ocr'].hidden = true;
    els['page-about'].hidden = true;

    const calls = {resources: 0, readinessForce: []};
    const isImgComicSrc = extract('const IMAGE_COMIC_EXTS =', 'function hasImageOrComicInput()');
    const renderReadinessSrc = extract('function renderReadiness(result) {', 'document.addEventListener(\'change\', updateCmdPreview);');
    const showPageSrc = extract('function showPage(id, opts) {', 'el(\'railList\').addEventListener');
    const resourcesSrc = extract('let resData = null;', '// ── keyboard shortcuts');

    const sandbox = {
        console,
        JSON,
        Set,
        Object,
        String,
        Array,
        Promise,
        currentLang: 'en',
        currentPage: 'convert',
        PAGES: ['convert', 'ocr', 'about'],
        pageSeen: new Set(['convert']),
        pageScrolls: {},
        restoring: true,
        lastReadiness: null,
        GUIDE_BY_ISSUE: {},
        document: {
            documentElement: {lang: 'en', dir: 'ltr'},
            body: {style: {fontFamily: ''}},
            getElementById(id) { return els[id] || null; },
            createElement(tag) { return makeEl('', tag); },
        },
        el(id) { return els[id] || null; },
        t(key, params) {
            const d = sandbox.I18N[sandbox.currentLang] || sandbox.I18N.en;
            const s = d[key] ?? sandbox.I18N.en[key];
            if (s == null) return key;
            return String(s).replace(/\{(\w+)\}/g, (m, k) => params && params[k] != null ? String(params[k]) : '');
        },
        pageAvailable() { return true; },
        pageAnchor() { return null; },
        restorePageScroll() {},
        reserveStacks() {},
        refreshAboutLogs() {},
        closeDrawer() {},
        saveSettings() {},
        readinessIssueText(issue) { return issue.code; },
        readinessIssueAction() { return null; },
        guideFill() {},
        btnFace(g, l) { return l; },
        scheduleReadiness(force) { calls.readinessForce.push(!!force); },
        api(url) {
            if (url === '/api/resources') {
                const idx = Math.min(calls.resources, responses.length - 1);
                calls.resources++;
                const payload = responses[idx];
                if (payload instanceof Error) return Promise.reject(payload);
                return Promise.resolve({json: () => Promise.resolve({...payload})});
            }
            throw new Error('unexpected api call: ' + url);
        },
    };
    vm.createContext(sandbox);
    vm.runInContext(
        i18nSrc +
        '\nthis.I18N = I18N;\n' +
        isImgComicSrc + '\n' +
        renderReadinessSrc + '\n' +
        resourcesSrc + '\n' +
        showPageSrc,
        sandbox,
    );
    return {sandbox, els, calls};
}

test('i18n.js defines comic-aware hintOCR and all Tesseract/readiness keys across 13 languages', () => {
    const {sandbox} = makeHarness();
    for (const lang of ALL_LANGS) {
        const dict = sandbox.I18N[lang];
        assert(dict, `missing dictionary for ${lang}`);
        assert(typeof dict.hintOCR === 'string' && dict.hintOCR.includes('CBZ/CBR/CB7/CBT'), `${lang}: hintOCR must list CBZ/CBR/CB7/CBT`);
        for (const key of NEW_KEYS) {
            const val = dict[key];
            assert(typeof val === 'string' && val.trim().length > 0, `${lang}: missing or empty ${key}`);
            if (AUTHOR_LANGS.has(lang)) {
                assert(!val.includes('...'), `${lang}.${key}: contains ASCII ellipsis '...'`);
                assert(!val.includes('\u2026'), `${lang}.${key}: contains ellipsis char`);
                assert(!val.includes('\u2014'), `${lang}.${key}: contains em dash`);
                assert(!val.includes('\u2013'), `${lang}.${key}: contains en dash`);
            } else if (lang !== 'zh') {
                assert(!val.includes('...'), `${lang}.${key}: contains ASCII ellipsis '...'`);
            }
        }
        if (AUTHOR_LANGS.has(lang)) {
            assert(!dict.hintOCR.includes('...'), `${lang}.hintOCR: contains '...'`);
            assert(!dict.hintOCR.includes('\u2026'), `${lang}.hintOCR: contains ellipsis char`);
            assert(!dict.hintOCR.includes('\u2014'), `${lang}.hintOCR: contains em dash`);
            assert(!dict.hintOCR.includes('\u2013'), `${lang}.hintOCR: contains en dash`);
        }
    }
});

test('ui.html markup fallback hintOCR and Tesseract download URL match repo sources', () => {
    const {sandbox} = makeHarness();
    const mHint = uiHtml.match(/id="chkOCRD"[^>]*>([^<]+)</);
    assert(mHint, 'missing #chkOCRD fallback text');
    assert.equal(mHint[1], sandbox.I18N.en.hintOCR);

    const mLink = uiHtml.match(/id="ocrTesseractLink"[^>]*href="([^"]+)"/);
    assert(mLink, 'missing #ocrTesseractLink href');
    assert.equal(mLink[1], TESSERACT_WIKI_URL);

    const aboutMatches = uiHtml.match(new RegExp(TESSERACT_WIKI_URL.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), 'g')) || [];
    assert.equal(aboutMatches.length, 2, 'Tesseract wiki URL must appear in both #ocrTesseractLink and #resTable');
});

test('page-ocr Tesseract status strip reflects checking, missing, found and keeps About in sync', async () => {
    const {sandbox, els} = makeHarness({
        responses: [
            {tesseract: false, calibre: true, sevenzip: false, filedo: false},
            {tesseract: true, calibre: true, sevenzip: false, filedo: false},
        ],
    });

    sandbox.renderOcrTesseractStatus();
    assert.equal(els.ocrTesseractNotice.className, 'uk-notice uk-notice-info');
    assert.equal(els.ocrTesseractText.textContent, sandbox.I18N.en.ocrTesseractChecking);
    assert.equal(els.ocrTesseractLink.hidden, true);

    await sandbox.loadResources();
    assert.equal(els.ocrTesseractNotice.className, 'uk-notice uk-notice-warning');
    assert.equal(els.ocrTesseractGlyph.className, 'gi gi-status-warning');
    assert.equal(els.ocrTesseractText.textContent, sandbox.I18N.en.ocrTesseractMissing);
    assert.equal(els.ocrTesseractLink.hidden, false);
    assert.equal(els['resSt-tesseract'].textContent, sandbox.I18N.en.resMissing);

    await sandbox.loadResources();
    assert.equal(els.ocrTesseractNotice.className, 'uk-notice uk-notice-success');
    assert.equal(els.ocrTesseractGlyph.className, 'gi gi-status-ok');
    assert.equal(els.ocrTesseractText.textContent, sandbox.I18N.en.ocrTesseractFound);
    assert.equal(els.ocrTesseractLink.hidden, true);
    assert.equal(els['resSt-tesseract'].textContent, sandbox.I18N.en.resFound);
    assert.equal(els['resSt-ollama'].textContent, sandbox.I18N.en.resCheckedOnUse);
    assert.equal(els['resSt-ollama'].className, 'res-state muted');
});

test('Re-check refreshes /api/resources and /api/readiness, and showPage(ocr) lazy-loads once', async () => {
    const {sandbox, els, calls} = makeHarness({
        responses: [
            {tesseract: false, calibre: false, sevenzip: false, filedo: false},
            {tesseract: true, calibre: false, sevenzip: false, filedo: false},
        ],
    });

    sandbox.showPage('ocr');
    await new Promise(r => setImmediate(r));
    assert.equal(calls.resources, 1);
    assert.equal(els.ocrTesseractNotice.className, 'uk-notice uk-notice-warning');

    sandbox.showPage('convert');
    sandbox.showPage('ocr');
    await new Promise(r => setImmediate(r));
    assert.equal(calls.resources, 1, 'navigating back to page-ocr skips duplicate fetch once loaded');

    await els.btnOcrRecheck.dispatch('click');
    assert.equal(calls.resources, 2);
    assert.deepEqual(calls.readinessForce, [true]);
    assert.equal(els.ocrTesseractNotice.className, 'uk-notice uk-notice-success');
    assert.equal(els.btnOcrRecheck.disabled, false);
});

test('renderReadiness appends comic/image auto-OCR line only when ready and comic/image selected', () => {
    const {sandbox, els} = makeHarness();

    for (const p of ['manga.cbz', 'issue.CBR', 'vol.cb7', 'scan.cbt', 'page.png', 'photo.JPG', 'art.webp', 'img.jxl']) {
        els.inputFile.value = p;
        sandbox.renderReadiness({state: 'ready', issues: []});
        const body = els.readiness.children[1];
        const autoLine = body.children.find(c => c.dataset && c.dataset.ocrReady === '1');
        assert(autoLine, `expected auto-OCR confirmation for ${p}`);
        assert.equal(autoLine.textContent, sandbox.I18N.en.readinessComicOcrAuto);
    }

    for (const p of ['', 'book.epub', 'report.pdf', 'story.fb2', 'notes.txt', 'doc.mobi']) {
        els.inputFile.value = p;
        sandbox.renderReadiness({state: 'ready', issues: []});
        const body = els.readiness.children[1];
        const autoLine = body.children.find(c => c.dataset && c.dataset.ocrReady === '1');
        assert.equal(autoLine, undefined, `must not append auto-OCR confirmation for ${p || '<empty>'}`);
    }

    for (const state of ['optional', 'action']) {
        els.inputFile.value = 'manga.cbz';
        sandbox.renderReadiness({state, issues: [{code: 'tesseract', level: state}]});
        const body = els.readiness.children[1];
        const autoLine = body.children.find(c => c.dataset && c.dataset.ocrReady === '1');
        assert.equal(autoLine, undefined, `must not append auto-OCR confirmation in state ${state}`);
    }
});

test('language switch re-renders both page-ocr status and Convert comic OCR confirmation', async () => {
    const {sandbox, els} = makeHarness({
        responses: [{tesseract: true, calibre: false, sevenzip: false, filedo: false}],
    });
    await sandbox.loadResources();
    els.inputFile.value = 'manga.cbz';
    sandbox.renderReadiness({state: 'ready', issues: []});

    sandbox.currentLang = 'ru';
    sandbox.renderResources();
    sandbox.renderReadiness(sandbox.lastReadiness);

    assert.equal(els.ocrTesseractText.textContent, sandbox.I18N.ru.ocrTesseractFound);
    assert.equal(els['resSt-ollama'].textContent, sandbox.I18N.ru.resCheckedOnUse);
    assert.equal(els['resSt-ollama'].className, 'res-state muted');
    const body = els.readiness.children[1];
    const autoLine = body.children.find(c => c.dataset && c.dataset.ocrReady === '1');
    assert.equal(autoLine.textContent, sandbox.I18N.ru.readinessComicOcrAuto);
});
