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

function makeEl(tag, id = '') {
    const attrs = {};
    const listeners = {};
    const node = {
        tagName: tag.toUpperCase(),
        id,
        value: '',
        validity: {badInput: false},
        textContent: '',
        innerHTML: '',
        className: '',
        hidden: false,
        type: '',
        style: {display: ''},
        dataset: {},
        children: [],
        focused: false,
        scrolled: false,
        selected: false,
        setAttribute(k, v) { attrs[k] = String(v); },
        getAttribute(k) { return Object.prototype.hasOwnProperty.call(attrs, k) ? attrs[k] : null; },
        removeAttribute(k) { delete attrs[k]; },
        addEventListener(ev, fn) { (listeners[ev] ||= []).push(fn); },
        click() { for (const fn of listeners.click || []) fn(); },
        focus() { node.focused = true; },
        scrollIntoView() { node.scrolled = true; },
        select() { node.selected = true; },
        replaceChildren(...kids) { node.children = [...kids]; },
        appendChild(child) { node.children.push(child); return child; },
        append(...items) {
            for (const item of items) {
                node.children.push(typeof item === 'string' ? {textContent: item, children: []} : item);
            }
        },
    };
    return node;
}

function collectText(node) {
    if (!node) return '';
    const own = node.textContent || '';
    const kids = (node.children || []).map(collectText).join('');
    return own + kids;
}

function loadHarness(lang = 'en') {
    const els = {
        maxCost: makeEl('input', 'maxCost'),
        maxCostErr: makeEl('div', 'maxCostErr'),
        readiness: makeEl('div', 'readiness'),
        inputFile: makeEl('input', 'inputFile'),
    };
    els.maxCost.value = '0';
    els.maxCostErr.hidden = true;
    els.inputFile.value = 'book.epub';

    const pagesShown = [];
    const ctx = vm.createContext({
        currentLang: lang,
        lastReadiness: null,
        GUIDE_BY_ISSUE: {},
        el: id => els[id] || null,
        showPage: p => pagesShown.push(p),
        btnFace: (_icon, label) => label,
        isImageOrComicPath: () => false,
        guideFill: () => {},
        document: {
            createElement: tag => makeEl(tag),
            getElementById: id => els[id] || null,
        },
    });
    vm.runInContext(i18nSrc + '\nglobalThis.__I18N = I18N;', ctx);
    vm.runInContext(section('function t(key, params)', '// Dynamic status lines'), ctx);
    vm.runInContext(section('function isMaxCostInvalid(input)', '// ── live command-line preview'), ctx);
    vm.runInContext(section('const READINESS_ISSUE_KEYS', 'document.addEventListener(\'change\', updateCmdPreview);'), ctx);
    return {ctx, els, pagesShown};
}

test('#maxCost markup uses step="any" and wires #maxCostErr alert', () => {
    const m = page.match(/<input[^>]*id="maxCost"[^>]*>/);
    assert(m, 'missing #maxCost input');
    assert.match(m[0], /\bstep="any"/, '#maxCost must use step="any" so small decimal limits validate');
    assert.match(m[0], /\bmin="0"/, '#maxCost must keep min="0"');
    assert.match(m[0], /\baria-describedby="maxCostErr"/, '#maxCost must reference #maxCostErr');
    assert.match(page, /<div class="uk-row-desc field-error" id="maxCostErr" role="alert" hidden><\/div>/);
});

test('validateMaxCost accepts 0, empty, and small decimals like 0.0001; flags negative and badInput', () => {
    const {ctx, els} = loadHarness('uk');

    for (const ok of ['', '0', '0.0001', '2.5']) {
        els.maxCost.value = ok;
        els.maxCost.validity = {badInput: false};
        assert.equal(ctx.validateMaxCost(), true, `expected ${JSON.stringify(ok)} to be valid`);
        assert.equal(els.maxCost.getAttribute('aria-invalid'), null);
        assert.equal(els.maxCostErr.hidden, true);
        assert.equal(els.maxCostErr.textContent, '');
        assert.equal(ctx.maxCostValueForRequest(), ok);
    }

    for (const bad of ['-5', '-0.0001', 'abc', 'Infinity']) {
        els.maxCost.value = bad;
        els.maxCost.validity = {badInput: false};
        assert.equal(ctx.validateMaxCost(), false, `expected ${JSON.stringify(bad)} to be invalid`);
        assert.equal(els.maxCost.getAttribute('aria-invalid'), 'true');
        assert.equal(els.maxCostErr.hidden, false);
        assert.equal(els.maxCostErr.textContent, ctx.__I18N.uk.maxCostErr);
    }

    // Native <input type="number"> clears .value on garbage text and sets validity.badInput = true.
    els.maxCost.value = '';
    els.maxCost.validity = {badInput: true};
    assert.equal(ctx.validateMaxCost(), false);
    assert.equal(els.maxCost.getAttribute('aria-invalid'), 'true');
    assert.equal(els.maxCostErr.hidden, false);
    assert.equal(ctx.maxCostValueForRequest(), 'invalid');
});

test('renderReadiness blocks negative maxCost with action button and omits $0 limit line', () => {
    const {ctx, els, pagesShown} = loadHarness('uk');
    ctx.renderReadiness({
        state: 'action',
        issues: [{code: 'maxCost', severity: 'action', detail: '-5'}],
    });
    assert.match(els.readiness.className, /uk-notice-error/);
    const fullText = collectText(els.readiness);
    assert(fullText.includes(ctx.__I18N.uk.readinessMaxCost), `missing readinessMaxCost in ${fullText}`);
    assert(!fullText.includes('$0'), `must not show $0 limit when maxCost is invalid: ${fullText}`);

    // Find and click the Fix max cost button.
    const body = els.readiness.children[1];
    const row = body.children[1];
    const btn = row.children.find(c => c.tagName === 'BUTTON');
    assert(btn, 'missing action button for maxCost issue');
    btn.click();
    assert.deepEqual(pagesShown, ['advanced']);
    assert.equal(els.maxCost.focused, true);
    assert.equal(els.maxCost.scrolled, true);
});

test('renderReadiness uses plain hyphen for $0 and omits (0 - ...) parenthetical for non-zero limits', () => {
    for (const lang of ['en', 'ru', 'uk']) {
        const {ctx, els} = loadHarness(lang);
        ctx.renderReadiness({state: 'ready', googleLimit: '0'});
        const zeroText = collectText(els.readiness);
        assert(zeroText.includes('$0'), `${lang}: expected $0 in ${zeroText}`);
        assert(!/[—–…]|\.\.\./.test(zeroText), `${lang}: house style violation in ${zeroText}`);

        ctx.renderReadiness({state: 'ready', googleLimit: '0.0001'});
        const limitText = collectText(els.readiness);
        assert(limitText.includes('$0.0001'), `${lang}: expected $0.0001 in ${limitText}`);
        assert(!limitText.includes('(0'), `${lang}: non-zero limit should omit (0 ...) note in ${limitText}`);
        assert(!/[—–…]|\.\.\./.test(limitText), `${lang}: house style violation in ${limitText}`);
    }
});

test('i18n.js new and updated maxCost and Google key strings follow house text style in en, ru, uk', () => {
    const {ctx} = loadHarness('en');
    const keys = ['readinessCost', 'readinessCostLimit', 'readinessMaxCost', 'readinessFixMaxCost', 'maxCostErr', 'confirmNoKey', 'phGoogleKey'];
    for (const lang of ['en', 'ru', 'uk']) {
        for (const k of keys) {
            const v = ctx.__I18N[lang][k];
            assert(typeof v === 'string' && v.length > 0, `${lang}.${k} missing`);
            assert(!/[—–…]|\.\.\./.test(v), `${lang}.${k} breaks house text style: ${v}`);
        }
    }
});

test('syncEngineUI reveals and scrolls #googleKeySection on user selection, not on silent sync', () => {
    const googleKeySection = makeEl('div', 'googleKeySection');
    googleKeySection.style.display = 'none';
    const scrollCalls = [];
    googleKeySection.scrollIntoView = opts => {
        googleKeySection.scrolled = true;
        scrollCalls.push(opts);
    };
    const radios = [
        {value: 'chrome', checked: true, listeners: {}, addEventListener(ev, fn) { (this.listeners[ev] ||= []).push(fn); }},
        {value: 'google', checked: false, listeners: {}, addEventListener(ev, fn) { (this.listeners[ev] ||= []).push(fn); }},
    ];
    let refreshed = 0;
    const ctx = vm.createContext({
        document: {
            getElementById: id => id === 'googleKeySection' ? googleKeySection : null,
            querySelectorAll: sel => sel === 'input[name="engine"]' ? radios : [],
            querySelector: sel => sel === 'input[name="engine"]:checked' ? radios.find(r => r.checked) || null : null,
        },
        refreshGoogleKeyStatus: () => { refreshed++; },
    });
    vm.runInContext(section('// ── translation engine', '// ── Google API key'), ctx);

    // Silent sync (e.g. startup applySettings) shows the section without scrolling.
    radios[0].checked = false;
    radios[1].checked = true;
    ctx.syncEngineUI();
    assert.equal(googleKeySection.style.display, '');
    assert.equal(refreshed, 1);
    assert.equal(scrollCalls.length, 0);

    // User radio change to Google reveals and scrolls the section into view.
    for (const fn of radios[1].listeners.change || []) fn();
    assert.equal(googleKeySection.style.display, '');
    assert.equal(refreshed, 2);
    assert.equal(scrollCalls.length, 1);
    assert.equal(scrollCalls[0].block, 'nearest');

    // Switching back to Chrome hides the section and does not scroll.
    radios[1].checked = false;
    radios[0].checked = true;
    for (const fn of radios[0].listeners.change || []) fn();
    assert.equal(googleKeySection.style.display, 'none');
    assert.equal(scrollCalls.length, 1);
});
