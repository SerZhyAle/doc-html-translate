import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {test} from 'node:test';
import vm from 'node:vm';

const i18nSrc = readFileSync(new URL('./i18n.js', import.meta.url), 'utf8');
const uiHtml = readFileSync(new URL('./ui.html', import.meta.url), 'utf8');

const ALL_LANGS = ['en', 'ru', 'uk', 'de', 'it', 'es', 'fr', 'pt', 'hi', 'bn', 'zh', 'ar', 'ur'];
const CATALOG = [
    {code: 'eng', name: 'English', iso: 'en', size: 4113088, installed: true, bundled: true, removable: false},
    {code: 'rus', name: 'Русский', iso: 'ru', size: 3861738, installed: true, bundled: false, removable: true},
    {code: 'ukr', name: 'Українська', iso: 'uk', size: 3825102, installed: false, bundled: false, removable: false},
    {code: 'jpn', name: '日本語', iso: 'ja', size: 2471260, installed: false, bundled: false, removable: false},
    {code: 'jpn_vert', name: '日本語 (縦書き)', iso: '', size: 3037480, installed: false, bundled: false, removable: false},
    {code: 'deu', name: 'Deutsch', iso: 'de', size: 1525436, installed: false, bundled: false, removable: false},
    {code: 'fra', name: 'Français', iso: 'fr', size: 1130365, installed: false, bundled: false, removable: false},
    {code: 'spa', name: 'Español', iso: 'es', size: 2294433, installed: false, bundled: false, removable: false},
    {code: 'ita', name: 'Italiano', iso: 'it', size: 2701314, installed: false, bundled: false, removable: false},
    {code: 'por', name: 'Português', iso: 'pt', size: 1982756, installed: false, bundled: false, removable: false},
    {code: 'pol', name: 'Polski', iso: 'pl', size: 4765518, installed: false, bundled: false, removable: false},
    {code: 'chi_sim', name: '中文 (简体)', iso: 'zh', size: 2469156, installed: false, bundled: false, removable: false},
    {code: 'chi_tra', name: '中文 (繁體)', iso: '', size: 2366642, installed: false, bundled: false, removable: false},
    {code: 'kor', name: '한국어', iso: 'ko', size: 1677415, installed: false, bundled: false, removable: false},
];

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
        type: '',
        value: '',
        textContent: '',
        innerHTML: '',
        title: '',
        checked: false,
        disabled: false,
        dataset: {},
        style: {display: '', fontFamily: ''},
        children: [],
        options: [],
        className: 'hint',
        classList: {
            set: new Set(),
            add(c) { this.set.add(c); },
            remove(c) { this.set.delete(c); },
            contains(c) { return this.set.has(c); },
        },
        appendChild(ch) {
            this.children.push(ch);
            if (this.tagName === 'SELECT' && ch.tagName === 'OPTION') {
                this.options.push(ch);
                if (this.options.length === 1 && !this.value) this.value = ch.value;
            }
            return ch;
        },
        append(...chs) { chs.forEach(ch => this.appendChild(ch)); },
        replaceChildren() { this.children = []; this.options = []; },
        remove() {},
        setAttribute() {},
        get selectedIndex() { return this.options.findIndex(o => o.value === this.value); },
        querySelector(sel) {
            if (sel === 'span[data-i18n]') return this.children.find(c => c.tagName === 'SPAN') || null;
            return null;
        },
        querySelectorAll(sel) {
            if (sel === 'option[data-multi="1"]') return this.options.filter(o => o.dataset.multi === '1');
            if (sel === 'input:checked') return this.children.flatMap(l => l.children.filter(c => c.tagName === 'INPUT' && c.checked));
            return [];
        },
        addEventListener(ev, fn) { (listeners[ev] ||= []).push(fn); },
        dispatch(ev) { return Promise.all((listeners[ev] || []).map(fn => fn())); },
    };
    Object.defineProperty(node, 'innerHTML', {
        get() { return ''; },
        set(v) {
            if (v === '') { this.children = []; this.options = []; }
        },
        enumerable: true,
        configurable: true,
    });
    return node;
}

function makeHarness({catalog = CATALOG, downloadLines = null, removeResponse = null, confirmAnswer = true} = {}) {
    const els = {
        inputFile: makeEl('inputFile', 'input'),
        srcLang: makeEl('srcLang', 'select'),
        dstLang: makeEl('dstLang', 'select'),
        ocrLang: makeEl('ocrLang', 'select'),
        ocrDownloadSel: makeEl('ocrDownloadSel', 'select'),
        btnOcrDownload: makeEl('btnOcrDownload', 'button'),
        ocrStatus: makeEl('ocrStatus', 'div'),
        imageOcrBox: makeEl('imageOcrBox', 'div'),
        imgOcrLangList: makeEl('imgOcrLangList', 'div'),
        imgOcrHint: makeEl('imgOcrHint', 'div'),
        ocrPackList: makeEl('ocrPackList', 'div'),
        langSwitch: makeEl('langSwitch', 'select'),
    };
    els.inputFile.value = 'manga.cbz';
    const cap = makeEl('', 'span');
    cap.dataset.i18n = 'btnDownload';
    els.btnOcrDownload.appendChild(cap);
    els.srcLang.value = 'en';
    els.dstLang.value = 'ru';

    // The served catalog is a per-harness copy: a removal mutates it, so the reload really
    // sees the pack gone, and no test leaks state into the shared CATALOG fixture.
    const servedCatalog = catalog.map(x => ({...x}));
    const confirmCalls = [];
    const removedCalls = [];

    const statusSrc = extract('const liveStatus = {};', '// ── guide links');
    const applyLangSrc = extract('function applyLang(lang) {', 'function syncUiKitStrings(lang)');
    const ocrSrc = extract('// ── OCR languages ───────────────────────────────────────', '\nloadOcrLangs();');

    const sandbox = {
        console,
        setTimeout,
        clearTimeout,
        AbortController,
        TextDecoder,
        JSON,
        Map,
        Set,
        Object,
        Number,
        Math,
        String,
        Array,
        Promise,
        currentLang: 'en',
        queue: [],
        document: {
            documentElement: {lang: 'en', dir: 'ltr'},
            body: {style: {fontFamily: ''}},
            getElementById(id) { return els[id] || null; },
            querySelectorAll() { return []; },
            createElement(tag) { return makeEl('', tag); },
        },
        el(id) { return els[id] || null; },
        t(key, params) {
            const d = sandbox.I18N[sandbox.currentLang] || sandbox.I18N.en;
            const s = d[key] ?? sandbox.I18N.en[key];
            if (s == null) return key;
            return String(s).replace(/\{(\w+)\}/g, (m, k) => params && params[k] != null ? String(params[k]) : '');
        },
        confirmDialog(message, yesKey, kind, safe) {
            confirmCalls.push({message, yesKey, kind, safe});
            return Promise.resolve(confirmAnswer);
        },
        applyGuideLinks() {},
        renderProgressCount() {},
        renderAbout() {},
        renderResources() {},
        refreshOptHelp() {},
        reserveStacks() {},
        fillLangs() {},
        updateQueueProgress() {},
        renderQueue() {},
        renderRecent() {},
        syncUiKitStrings() {},
        updateCmdPreview() {},
        syncActivePreset() {},
        saveSettings() {},
        scheduleReadiness() {},
        api(url, opts) {
            if (url === '/api/ocr-langs') {
                return Promise.resolve({json: () => Promise.resolve(servedCatalog.map(x => ({...x})))});
            }
            if (url === '/api/ocr-remove') {
                const body = JSON.parse((opts && opts.body) || '{}');
                removedCalls.push(body.lang);
                if (removeResponse) {
                    const resp = typeof removeResponse === 'function' ? removeResponse(body.lang) : {...removeResponse};
                    return Promise.resolve({json: () => Promise.resolve(resp)});
                }
                const row = servedCatalog.find(x => x.code === body.lang);
                if (row) { row.installed = false; row.removable = false; }
                return Promise.resolve({json: () => Promise.resolve({ok: true})});
            }
            if (url === '/api/ocr-download' && downloadLines) {
                const enc = new TextEncoder();
                const chunks = downloadLines.map(l => enc.encode(JSON.stringify(l) + '\n'));
                let idx = 0;
                return Promise.resolve({
                    body: {
                        getReader() {
                            return {
                                read() {
                                    if (idx >= chunks.length) return Promise.resolve({done: true, value: undefined});
                                    return Promise.resolve({done: false, value: chunks[idx++]});
                                },
                            };
                        },
                    },
                });
            }
            throw new Error('unexpected api call: ' + url);
        },
    };
    vm.createContext(sandbox);
    vm.runInContext(i18nSrc + '\nthis.I18N = I18N; this.RTL_LANGS = RTL_LANGS; this.FONT_STACKS = FONT_STACKS;\n' + statusSrc + '\n' + applyLangSrc + '\n' + ocrSrc, sandbox);
    return {sandbox, els, confirmCalls, removedCalls};
}

test('i18n.js defines all 14 OCR language name keys and pack size key across all 13 UI languages', () => {
    const {sandbox} = makeHarness();
    for (const lang of ALL_LANGS) {
        const dict = sandbox.I18N[lang];
        assert(dict, `missing dictionary for ${lang}`);
        assert(dict.ocrPackSizeMb && dict.ocrPackSizeMb.includes('{n}'), `${lang}: missing or invalid ocrPackSizeMb`);
        for (const row of CATALOG) {
            const key = 'ocrLangName_' + row.code;
            assert(typeof dict[key] === 'string' && dict[key].trim().length > 0, `${lang}: missing ${key}`);
        }
    }
});

test('ocrLangLabel formats localized + native without duplicating identical names', () => {
    const {sandbox} = makeHarness();
    sandbox.ocrCatalog = CATALOG;
    sandbox.currentLang = 'en';
    assert.equal(sandbox.ocrLangLabel('eng', 'English'), 'English');
    assert.equal(sandbox.ocrLangLabel('jpn', '日本語'), 'Japanese (日本語)');
    assert.equal(sandbox.ocrLangLabel('jpn_vert', '日本語 (縦書き)'), 'Japanese - vertical (日本語 (縦書き))');
    assert.equal(sandbox.ocrLangLabel('chi_sim', '中文 (简体)'), 'Chinese (Simplified) (中文 (简体))');
    assert.equal(sandbox.ocrLangLabel('rus', 'Русский'), 'Russian (Русский)');

    sandbox.currentLang = 'ru';
    assert.equal(sandbox.ocrLangLabel('rus', 'Русский'), 'Русский');
    assert.equal(sandbox.ocrLangLabel('eng', 'English'), 'Английский (English)');
    assert.equal(sandbox.ocrLangLabel('jpn', '日本語'), 'Японский (日本語)');

    sandbox.currentLang = 'zh';
    assert.equal(sandbox.ocrLangLabel('chi_sim', '中文 (简体)'), '中文 (简体)');
    assert.equal(sandbox.ocrLangLabel('chi_tra', '中文 (繁體)'), '中文 (繁體)');
});

test('loadOcrLangs renders readable dropdowns, approximate MB sizes, and Convert checkboxes', async () => {
    const {sandbox, els} = makeHarness();
    await sandbox.loadOcrLangs();

    const ocrOpts = els.ocrLang.options.map(o => [o.value, o.textContent]);
    assert.deepEqual(ocrOpts, [
        ['', 'Automatic (source language)'],
        ['eng', 'English'],
        ['rus', 'Russian (Русский)'],
    ]);

    const jpnOpt = els.ocrDownloadSel.options.find(o => o.value === 'jpn');
    assert.equal(jpnOpt.textContent, 'Japanese (日本語) - ~2.4 MB');
    const fraOpt = els.ocrDownloadSel.options.find(o => o.value === 'fra');
    assert.equal(fraOpt.textContent, 'French (Français) - ~1.1 MB');
    const polOpt = els.ocrDownloadSel.options.find(o => o.value === 'pol');
    assert.equal(polOpt.textContent, 'Polish (Polski) - ~4.5 MB');

    assert.equal(sandbox.formatOcrPackSize(0), '');
    assert.equal(sandbox.ocrLangDownloadLabel({code: 'jpn', name: '日本語', size: 0}), 'Japanese (日本語)');

    const cbLabels = els.imgOcrLangList.children.map(lab => lab.children[1].textContent);
    assert.deepEqual(cbLabels, ['English', 'Russian (Русский)']);
    assert.equal(els.imgOcrHint.textContent, sandbox.t('hintImgOcrAuto'));

    els.ocrLang.dataset.want = 'eng+rus';
    sandbox.applyOcrWant();
    sandbox.renderImageOcrHint();
    assert.equal(els.imgOcrHint.textContent, 'Selected for image text recognition: English + Russian (Русский).');
});

test('status messages use readable language names without pack size and refresh live on applyLang()', async () => {
    const {sandbox, els} = makeHarness();
    await sandbox.loadOcrLangs();

    // Missing source language status (ocrLangMissing)
    els.srcLang.value = 'ja';
    sandbox.syncOcrLangToSource();
    assert.equal(els.ocrDownloadSel.value, 'jpn');
    assert.match(els.ocrStatus.textContent, /Japanese \(日本語\)/);
    assert.doesNotMatch(els.ocrStatus.textContent, /MB/);

    // Switch interface language to Russian: dropdowns, checkboxes, hint, and status refresh
    sandbox.applyLang('ru');
    assert.equal(els.ocrDownloadSel.value, 'jpn');
    assert.equal(els.ocrDownloadSel.options.find(o => o.value === 'jpn').textContent, 'Японский (日本語) - ~2.4 МБ');
    assert.equal(els.ocrLang.options.find(o => o.value === 'eng').textContent, 'Английский (English)');
    assert.equal(els.ocrLang.options.find(o => o.value === 'rus').textContent, 'Русский');
    assert.deepEqual(els.imgOcrLangList.children.map(lab => lab.children[1].textContent), ['Английский (English)', 'Русский']);
    assert.match(els.ocrStatus.textContent, /Японский \(日本語\)/);
    assert.doesNotMatch(els.ocrStatus.textContent, /МБ/);

    // Switch to French: size unit uses Mo
    sandbox.applyLang('fr');
    assert.equal(els.ocrDownloadSel.options.find(o => o.value === 'jpn').textContent, 'Japonais (日本語) - ~2.4 Mo');
});

test('download status messages omit pack size and keep ocrInstalledMsg across applyLang()', async () => {
    const {sandbox, els} = makeHarness({
        downloadLines: [
            {done: 1235630, total: 2471260},
            {ok: true},
        ],
    });
    const seen = [];
    const origSetStatus = sandbox.setStatus;
    sandbox.setStatus = (id, key, params, cls) => {
        seen.push({id, key, params: params ? {...params} : null});
        return origSetStatus(id, key, params, cls);
    };
    await sandbox.loadOcrLangs();
    els.ocrDownloadSel.value = 'jpn';
    await els.btnOcrDownload.dispatch('click');

    const dlStart = seen.find(s => s.key === 'ocrDownloading');
    assert.equal(dlStart.params.lang, 'Japanese (日本語)');
    assert.equal(dlStart.params.ocrLangCode, 'jpn');
    const dlPct = seen.find(s => s.key === 'ocrDownloadingPct');
    assert.equal(dlPct.params.lang, 'Japanese (日本語)');
    assert.equal(dlPct.params.pct, 50);

    assert.equal(els.ocrStatus.textContent, 'Japanese (日本語) installed.');
    assert.doesNotMatch(els.ocrStatus.textContent, /MB/);

    sandbox.applyLang('ru');
    assert.equal(els.ocrStatus.textContent, 'Язык «Японский (日本語)» установлен.');
});

test('download error status messages omit pack size', async () => {
    for (const [cause, key] of [['network', 'ocrDownloadFail'], ['mismatch', 'ocrDownloadMismatch']]) {
        const {sandbox, els} = makeHarness({
            downloadLines: [{ok: false, cause}],
        });
        await sandbox.loadOcrLangs();
        els.ocrDownloadSel.value = 'kor';
        await els.btnOcrDownload.dispatch('click');
        assert.equal(els.ocrStatus.textContent, sandbox.t(key, {lang: 'Korean (한국어)'}));
        assert.doesNotMatch(els.ocrStatus.textContent, /MB/);
    }
});

// D2HTML-0362: downloading any pack - including a non-source one - while the automatic entry is
// selected leaves both the selection and the remembered pick on Automatic.
test('downloading a non-source pack keeps the automatic entry automatic', async () => {
    const {sandbox, els} = makeHarness({
        downloadLines: [{done: 1235630, total: 2471260}, {ok: true}],
    });
    await sandbox.loadOcrLangs();
    assert.equal(els.ocrLang.value, '');
    els.srcLang.value = 'en';
    els.ocrDownloadSel.value = 'jpn';
    await els.btnOcrDownload.dispatch('click');
    assert.equal(els.ocrStatus.textContent, 'Japanese (日本語) installed.');
    assert.equal(els.ocrLang.value, '', 'the selection must stay on Automatic');
    assert.equal(els.ocrLang.dataset.want, '', 'the remembered pick must stay Automatic');
});

// D2HTML-0362: the installed-packs list names every installed pack with its size, marks the
// built-in one, and offers Remove only for downloaded packs.
test('installed packs list renders built-in vs removable items', async () => {
    const {sandbox, els} = makeHarness();
    await sandbox.loadOcrLangs();
    const rows = els.ocrPackList.children;
    assert.equal(rows.length, 2, 'eng and rus are installed');

    const [eng, rus] = rows;
    assert.equal(eng.children[0].textContent, 'English');
    assert.equal(eng.children[1].textContent, '~3.9 MB');
    assert.equal(eng.children[2].textContent, 'Built-in');
    assert.equal(eng.children[2].dataset.i18n, 'ocrPackBuiltin');
    assert.ok(!eng.children.some(c => c.tagName === 'BUTTON'), 'the built-in pack must have no Remove button');

    assert.equal(rus.children[0].textContent, 'Russian (Русский)');
    assert.equal(rus.children[1].textContent, '~3.7 MB');
    const btn = rus.children.find(c => c.tagName === 'BUTTON');
    assert.equal(btn.textContent, 'Remove');
    assert.equal(btn.dataset.i18n, 'btnOcrRemove');
});

// D2HTML-0362: removal asks first, then resets the selection and re-renders every control that
// showed the pack - the language select, the download select, the Convert checkbox list and the
// packs list itself.
test('removing a pack resets the selection and reloads every control', async () => {
    const {sandbox, els, confirmCalls, removedCalls} = makeHarness();
    await sandbox.loadOcrLangs();
    els.ocrLang.value = 'rus';
    els.ocrLang.dataset.want = 'rus';

    const btn = els.ocrPackList.children[1].children.find(c => c.tagName === 'BUTTON');
    await btn.dispatch('click');

    assert.equal(confirmCalls.length, 1);
    assert.equal(confirmCalls[0].yesKey, 'btnOcrRemove');
    assert.equal(confirmCalls[0].kind, 'danger');
    assert.equal(confirmCalls[0].safe, true, 'Cancel must be the recommended answer');
    assert.match(confirmCalls[0].message, /Russian \(Русский\)/);
    assert.deepEqual(removedCalls, ['rus']);

    assert.equal(els.ocrLang.value, '', 'a removed pick falls back to Automatic');
    assert.equal(els.ocrLang.dataset.want, '');
    assert.ok(els.ocrDownloadSel.options.some(o => o.value === 'rus'), 'the download select offers rus again');
    assert.equal(els.ocrPackList.children.length, 1, 'the packs list no longer names the removed pack');
    assert.deepEqual(els.imgOcrLangList.children.map(lab => lab.children[1].textContent), ['English']);
    assert.equal(els.ocrStatus.textContent, 'Russian (Русский) removed.');
});

test('removing a pack strips it from a multi-language selection and skips the removal on Cancel', async () => {
    // Cancel refuses without touching the server or the selection.
    const cancelled = makeHarness({confirmAnswer: false});
    await cancelled.sandbox.loadOcrLangs();
    cancelled.els.ocrLang.value = 'rus';
    cancelled.els.ocrLang.dataset.want = 'rus';
    const cancelBtn = cancelled.els.ocrPackList.children[1].children.find(c => c.tagName === 'BUTTON');
    await cancelBtn.dispatch('click');
    assert.deepEqual(cancelled.removedCalls, []);
    assert.equal(cancelled.els.ocrLang.value, 'rus');

    // A "+" selection keeps its remaining parts.
    const {sandbox, els} = makeHarness();
    await sandbox.loadOcrLangs();
    els.ocrLang.value = 'eng+rus';
    els.ocrLang.dataset.want = 'eng+rus';
    await els.ocrPackList.children[1].children.find(c => c.tagName === 'BUTTON').dispatch('click');
    assert.equal(els.ocrLang.dataset.want, 'eng');
});

test('a refused removal words the cause without changing the selection', async () => {
    const {sandbox, els, removedCalls} = makeHarness({removeResponse: {ok: false, cause: 'bundled'}});
    await sandbox.loadOcrLangs();
    els.ocrLang.value = 'rus';
    els.ocrLang.dataset.want = 'rus';
    await sandbox.removeOcrPack('rus');
    assert.deepEqual(removedCalls, ['rus']);
    assert.equal(els.ocrStatus.textContent, sandbox.t('ocrRemoveBundled', {lang: 'Russian (Русский)'}));
    assert.equal(els.ocrLang.value, 'rus', 'a refused removal must not touch the selection');

    const missing = makeHarness({removeResponse: {ok: false, cause: 'missing'}});
    await missing.sandbox.loadOcrLangs();
    await missing.sandbox.removeOcrPack('rus');
    assert.equal(missing.els.ocrStatus.textContent, missing.sandbox.t('ocrRemoveMissing', {lang: 'Russian (Русский)'}));

    const failed = makeHarness({removeResponse: {ok: false, cause: 'error', error: 'x'}});
    await failed.sandbox.loadOcrLangs();
    await failed.sandbox.removeOcrPack('rus');
    assert.equal(failed.els.ocrStatus.textContent, failed.sandbox.t('ocrRemoveFail', {lang: 'Russian (Русский)'}));

    for (const [cause, key] of [
        ['busy', 'ocrRemoveBusy'],
        ['cancelled', 'ocrRemoveCancelled'],
        ['denied', 'ocrRemoveDenied'],
        ['full', 'ocrRemoveFull'],
    ]) {
        const h = makeHarness({removeResponse: {ok: false, cause, error: 'RAW_FILEDO_ENGLISH_MESSAGE'}});
        await h.sandbox.loadOcrLangs();
        await h.sandbox.removeOcrPack('rus');
        assert.equal(h.els.ocrStatus.textContent, h.sandbox.t(key, {lang: 'Russian (Русский)'}));
        assert.doesNotMatch(h.els.ocrStatus.textContent, /RAW_FILEDO_ENGLISH_MESSAGE/);
    }
});
