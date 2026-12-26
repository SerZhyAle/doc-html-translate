import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {test} from 'node:test';
import vm from 'node:vm';

const page = readFileSync(new URL('./ui.html', import.meta.url), 'utf8');
const i18nSrc = readFileSync(new URL('./i18n.js', import.meta.url), 'utf8');

function section(start, end) {
    const a = page.indexOf(start);
    const b = page.indexOf(end, a);
    assert(a >= 0 && b > a, `missing page section ${start} .. ${end}`);
    return page.slice(a, b);
}

function loadDicts() {
    const ctx = vm.createContext({});
    vm.runInContext(i18nSrc + '\nthis.I18N = I18N;', ctx);
    return ctx.I18N;
}

function makeHarness({initialPath = '', lang = 'en', responses = [], closeChecked = true} = {}) {
    const dicts = loadDicts();
    let currentLang = lang;
    let queue = responses.slice();
    let timers = [];
    let closed = 0;

    const warnBox = {style: {display: 'none'}};
    const warnTxt = {textContent: ''};
    const elements = {
        settingsSaveWarn: warnBox,
        settingsSaveWarnText: warnTxt,
        chkCloseAfter: {checked: closeChecked},
    };

    const tFn = (key, params) => {
        const dict = dicts[currentLang] || dicts.en;
        const s = (dict[key] != null) ? dict[key] : dicts.en[key];
        if (s == null) return key;
        return String(s).replace(/\{(\w+)\}/g, (m, k) => params && params[k] != null ? String(params[k]) : '');
    };

    const ctx = vm.createContext({
        el: id => elements[id] || null,
        t: tFn,
        collectSettings: () => ({lang: currentLang}),
        setTimeout(fn) {
            timers.push(fn);
            return timers.length;
        },
        clearTimeout() {},
        api(url) {
            assert.equal(url, '/api/settings');
            const next = queue.shift();
            if (typeof next === 'function') return next();
            if (next instanceof Error) return Promise.reject(next);
            return Promise.resolve(next);
        },
        window: {close() { closed++; }},
    });

    const saveBlock = section('let settingsLoaded = false, saveTimer = null;', "\napi('/api/settings').then(");
    vm.runInContext(saveBlock, ctx);
    vm.runInContext(section('function singleSucceeded(', 'const MARK'), ctx);
    vm.runInContext(`settingsLoaded = true; settingsFilePath = ${JSON.stringify(initialPath)};`, ctx);

    return {
        warnBox,
        warnTxt,
        dicts,
        setLang(l) {
            currentLang = l;
            vm.runInContext('renderSettingsSaveWarn()', ctx);
        },
        enqueue(item) { queue.push(item); },
        async flushSave() {
            const fn = timers.shift();
            assert(fn, 'expected a scheduled save timer');
            fn();
            await flushMicrotasks();
        },
        triggerSave() {
            vm.runInContext('saveSettings()', ctx);
        },
        async closeAfterSuccess() {
            await vm.runInContext('closeAfterSuccess()', ctx);
        },
        getClosed: () => closed,
    };
}

async function flushMicrotasks() {
    for (let i = 0; i < 12; i++) {
        await Promise.resolve();
    }
}

test('settingsSaveWarn markup and wiring sit outside the header and hook applyLang/pagehide', () => {
    const cliPos = page.indexOf('id="cliWarn"');
    const warnPos = page.indexOf('id="settingsSaveWarn"');
    const shellPos = page.indexOf('<div class="uk-shell shell">');
    assert(cliPos > 0 && warnPos > cliPos && warnPos < shellPos,
        '#settingsSaveWarn must sit after #cliWarn and before .uk-shell');

    const tag = page.slice(page.lastIndexOf('<div', warnPos), page.indexOf('</div>', warnPos) + 6);
    assert(tag.includes('uk-notice uk-notice-error'), 'notice must use error styling');
    assert(tag.includes('role="alert"'), 'notice must carry role="alert"');
    assert(!tag.includes('data-help='), 'notice must not declare an unmapped data-help region');

    const applyLangBlock = section('function applyLang(lang)', 'function syncUiKitStrings');
    assert(applyLangBlock.includes('renderSettingsSaveWarn()'), 'applyLang must re-render active warning');

    const envBlock = section("api('/api/env').then(", "envReady = true;");
    assert(envBlock.includes('if (d.settingsPath) settingsFilePath = d.settingsPath;'),
        '/api/env handler must record settingsPath');

    const pagehideBlock = section("window.addEventListener('pagehide'", '// ── interface size');
    assert(pagehideBlock.includes('handleSettingsSaveResponse(r, seq)'),
        'pagehide flush must pass response to handleSettingsSaveResponse');
});

test('saveSettings surfaces HTTP 500 JSON path and clears on subsequent HTTP 200', async () => {
    const failPath = 'C:\\Users\\Тест\\AppData\\Local\\doc-html-translate\\ui-settings.json';
    const h = makeHarness({
        responses: [
            {ok: false, json: async () => ({error: 'denied', path: failPath, cause: 'permission'})},
            {ok: true},
        ],
    });

    h.triggerSave();
    await h.flushSave();
    assert.equal(h.warnBox.style.display, '');
    assert(h.warnTxt.textContent.includes(failPath), 'warning must name the failing file path');
    assert(h.warnTxt.textContent.includes('read-only'), 'English warning must explain what to do');

    h.triggerSave();
    await h.flushSave();
    assert.equal(h.warnBox.style.display, 'none');
    assert.equal(h.warnTxt.textContent, '');
});

test('non-JSON 500 and network failure fall back to settingsFilePath or settingsSaveFailNoPath', async () => {
    const envPath = 'C:\\data\\ui-settings.json';
    const withPath = makeHarness({
        initialPath: envPath,
        responses: [
            {ok: false, json: async () => { throw new Error('not json'); }},
            {ok: true},
            new Error('offline'),
        ],
    });
    withPath.triggerSave();
    await withPath.flushSave();
    assert.equal(withPath.warnBox.style.display, '');
    assert(withPath.warnTxt.textContent.includes(envPath));

    withPath.triggerSave();
    await withPath.flushSave();
    assert.equal(withPath.warnBox.style.display, 'none');

    withPath.triggerSave();
    await withPath.flushSave();
    assert.equal(withPath.warnBox.style.display, '');
    assert(withPath.warnTxt.textContent.includes(envPath));

    const noPath = makeHarness({
        initialPath: '',
        responses: [new Error('offline')],
    });
    noPath.triggerSave();
    await noPath.flushSave();
    assert.equal(noPath.warnBox.style.display, '');
    assert.equal(noPath.warnTxt.textContent, noPath.dicts.en.settingsSaveFailNoPath);
});

test('active warning re-renders when UI language switches', async () => {
    const failPath = 'C:\\cfg\\ui-settings.json';
    const h = makeHarness({
        lang: 'en',
        responses: [{ok: false, json: async () => ({path: failPath, cause: 'permission'})}],
    });
    h.triggerSave();
    await h.flushSave();
    assert.equal(h.warnTxt.textContent, h.dicts.en.settingsSaveFail.replace('{path}', failPath));

    h.setLang('ru');
    assert.equal(h.warnTxt.textContent, h.dicts.ru.settingsSaveFail.replace('{path}', failPath));

    h.setLang('uk');
    assert.equal(h.warnTxt.textContent, h.dicts.uk.settingsSaveFail.replace('{path}', failPath));
});

test('out-of-order failing save never re-shows warning after newer success', async () => {
    let resolveSlow;
    const h = makeHarness({
        responses: [
            () => new Promise(resolve => { resolveSlow = resolve; }),
            {ok: true},
        ],
    });

    h.triggerSave();
    await h.flushSave();
    h.triggerSave();
    await h.flushSave();
    assert.equal(h.warnBox.style.display, 'none');

    resolveSlow({ok: false, json: async () => ({path: 'C:\\old.json', cause: 'permission'})});
    await flushMicrotasks();
    assert.equal(h.warnBox.style.display, 'none');
    assert.equal(h.warnTxt.textContent, '');
});

test('closeAfterSuccess surfaces warning and keeps window open when save fails', async () => {
    const failPath = 'C:\\ro\\ui-settings.json';
    const h = makeHarness({
        closeChecked: true,
        responses: [{ok: false, json: async () => ({path: failPath, cause: 'permission'})}],
    });

    await h.closeAfterSuccess();
    assert.equal(h.getClosed(), 0);
    assert.equal(h.warnBox.style.display, '');
    assert(h.warnTxt.textContent.includes(failPath));
});
