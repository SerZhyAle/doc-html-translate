import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {test} from 'node:test';
import vm from 'node:vm';

const page = readFileSync(new URL('./ui.html', import.meta.url), 'utf8');
function section(start, end) {
    const a = page.indexOf(start), b = page.indexOf(end, a);
    assert(a >= 0 && b > a, `missing page section ${start}`);
    return page.slice(a, b);
}

// The guide link table and resolver (SITE-STRUCTURE 0.5 section 10) that openDialog reads for a dialog's section.
const guideSection = 'let currentLang = "en";\n' + section('const GUIDE_SECTIONS', 'function applyLang(lang)');

function deferred() {
    let resolve;
    const promise = new Promise(r => { resolve = r; });
    return {promise, resolve};
}

function harness() {
    const opened = [];
    const answers = [];
    const streams = new Map();
    const listeners = new Map();
    const dlg = {
        returnValue: '',
        dataset: {},
        attrs: {},
        setAttribute(k, v) { this.attrs[k] = v; },
        removeAttribute(k) { delete this.attrs[k]; },
        hasAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k); },
        addEventListener(event, fn) { listeners.set(event, fn); },
        dispatchEvent(ev) { const fn = listeners.get(ev.type); if (fn) fn(ev); },
        open() { this.setAttribute('data-open', ''); opened.push(title.textContent); },
        close() { this.removeAttribute('data-open'); listeners.get('close')(); },
    };
    const title = {textContent: ''};
    const message = {textContent: ''};
    const actions = {innerHTML: '', lastChild: null, appendChild(btn) { this.lastChild = btn; }};
    const elements = {dlg, dlgTitle: title, dlgMsg: message, dlgActions: actions, dlgHelp: {hidden: true},
        dlgGuideRow: {hidden: true}, dlgGuide: {}};
    const context = vm.createContext({
        Promise, AbortController, TextDecoder, console, Event: class Event { constructor(t) { this.type = t; } },
        el: id => elements[id],
        document: {createElement: () => ({focus() {}})},
        t: key => key,
        api: async (path, opts) => {
            if (path === '/api/answer') { answers.push(JSON.parse(opts.body)); return {}; }
            assert.equal(path, '/api/run');
            const cfg = JSON.parse(opts.body);
            return {ok: true, body: {getReader: () => ({read: () => streams.get(cfg.input).promise})}};
        },
    });
    vm.runInContext(guideSection, context);
    vm.runInContext(section('const BTN_GLYPHS', '// informDialog shows'), context);
    vm.runInContext('const MARK = "\\x1edht:";\n' +
        section('async function streamRun(cfg, hooks)', 'async function runConvert()') +
        section('async function askForTheRun(cfg, q, run)', '// reportRunEnd words'), context);
    const streamRun = vm.runInContext('streamRun', context);
    const openDialog = vm.runInContext('openDialog', context);
    const hooks = {onLog() {}, onStage() {}, onCount() {}, onRefused() {}, onAbort() {}};
    function start(input) {
        streams.set(input, deferred());
        return streamRun({input, output: input + '.html'}, hooks);
    }
    function finish(input, question) {
        const marker = question ? `\x1edht:ask ${JSON.stringify({title: question, message: question})}\n` : '';
        let first = true;
        const stream = streams.get(input);
        stream.resolve({value: new TextEncoder().encode(marker), done: false});
        stream.promise = new Promise(resolve => {
            stream.end = () => resolve({done: true});
        });
    }
    return {start, finish, streams, opened, answers, dlg, openDialog};
}

const tick = () => new Promise(resolve => setImmediate(resolve));

test('diagnostic review waits for a choice and never offers mail above the ceiling', async () => {
    const calls = [];
    const choice = deferred();
    const button = {addEventListener() {}};
    const archive = {style: {}, addEventListener() {}};
    const elements = {btnSendLogs: button, btnOpenArchive: archive, grpSupport: {}, dlgReportStatus: {}};
    let dialog;
    const context = vm.createContext({
        el: id => elements[id],
        showPage() {},
        setStatus() {},
        serviceGone(error) { throw error; },
        t: key => key,
        window: {addEventListener() {}, removeEventListener() {}},
        api: async (route, options) => {
            calls.push([route, options.body && JSON.parse(options.body)]);
            if (route === '/api/report') return {json: async () => ({
                ok: true, path: 'report.zip', name: 'report.zip', bytes: 16000000,
                entries: [{name:'logs/old.log', status:'omitted'}], canMail: false,
            })};
            return {ok:true, json:async () => ({result:'cancelled'})};
        },
        openDialog(options) { dialog = options; return choice.promise; },
    });
    vm.runInContext(section('// Diagnostic report review and handoff.', '// Deleting the logs'), context);
    const task = vm.runInContext('sendLogs()', context);
    await tick();
    assert.deepEqual(calls, [['/api/report', undefined]]);
    assert.match(dialog.message, /logs\/old\.log - reportEntry_omitted/);
    assert.match(dialog.message, /reportTooLarge/);
    assert.equal(Array.from(dialog.buttons, b => b.id).join(','), 'cancel,inspect,save');
    choice.resolve('cancel');
    await task;
    assert.equal(calls[1][0], '/api/report-review');
    assert.equal(calls[1][1].action, 'cancel');
    assert.equal(button.disabled, false);
});

test('ending one parallel run leaves the other cost question unanswered', async () => {
    const h = harness();
    const a = h.start('A'), b = h.start('B');
    await tick();
    h.finish('B', 'B cost');
    await tick();
    assert.deepEqual(h.opened, ['B cost']);
    h.finish('A', 'A cost');
    await tick();
    h.streams.get('A').end();
    await a;
    assert.deepEqual(h.opened, ['B cost']);
    assert.deepEqual(h.answers, []);
    h.dlg.returnValue = 'yes';
    h.dlg.close();
    await tick();
    assert.equal(h.answers.length, 1);
    assert.equal(h.answers[0].input, 'B');
    assert.equal(h.answers[0].yes, true);
    h.streams.get('B').end();
    await b;
});

test('a queued cost question is discarded when its run ends', async () => {
    const h = harness();
    const blocker = h.openDialog({title: 'blocker', buttons: [{id: 'ok', key: 'ok'}], cancel: 'ok'});
    await tick();
    const a = h.start('A');
    await tick();
    h.finish('A', 'A cost');
    await tick();
    h.streams.get('A').end();
    await a;
    h.dlg.returnValue = 'ok';
    h.dlg.close();
    await blocker;
    await tick();
    assert.deepEqual(h.opened, ['blocker']);
    assert.deepEqual(h.answers, []);
});

test('an unanswered visible question is withdrawn with its own run', async () => {
    const h = harness();
    const a = h.start('A');
    await tick();
    h.finish('A', 'A cost');
    await tick();
    h.streams.get('A').end();
    await a;
    await tick();
    assert.deepEqual(h.opened, ['A cost']);
    assert.deepEqual(h.answers, []);
});

// APP-BEHAVIOUR rule 3: while the first run is still preparing - readiness, the key check, the
// rebuild question, all before its stream exists - a second press (or Ctrl+Enter) starts nothing,
// and the button stays disabled until the first run's outcome is in.
test('a second Convert press during the first run starts nothing', async () => {
    const btn = {disabled: false};
    const started = [];
    let finish;
    const context = vm.createContext({
        queue: [], queueBusy: false, runAbort: null,
        el: id => { assert.equal(id, 'btnRun'); return btn; },
        runQueue: () => started.push('queue'),
        convertSingle: () => { started.push('single'); return new Promise(resolve => { finish = resolve; }); },
    });
    vm.runInContext(section('function runPressed()', '// makeLogAppender returns') +
        section('async function runConvert()', '// convertSingle is one'), context);
    const runPressed = vm.runInContext('runPressed', context);
    runPressed();
    assert.equal(btn.disabled, true, 'the button is disabled before the first await');
    runPressed();
    runPressed();
    assert.deepEqual(started, ['single']);
    finish();
    await tick();
    assert.equal(btn.disabled, false);
    runPressed();
    assert.deepEqual(started, ['single', 'single']);
});

// APP-BEHAVIOUR rule 7: formatting never throws; a missing, null or undefined argument renders a
// blank, never "{name}" or "undefined"; a missing translation falls back to English, then the key.
test('formatting renders a missing argument blank', () => {
    const context = vm.createContext({
        currentLang: 'xx',
        I18N: {en: {pair: '{a} and {b}', zero: 'n={n}', plain: 'no {x} here'}, xx: {pair: '{a} & {b}'}},
    });
    vm.runInContext(section('function t(key, params)', '// Dynamic status lines'), context);
    const t = vm.runInContext('t', context);
    assert.equal(t('pair', {a: 'A'}), 'A & ');
    assert.equal(t('pair', {a: 'A', b: undefined}), 'A & ');
    assert.equal(t('pair', {a: null, b: 'B'}), ' & B');
    assert.equal(t('zero', {n: 0}), 'n=0');
    assert.equal(t('plain'), 'no  here');
    assert.equal(t('missing'), 'missing');
    assert.equal(t(''), '');
});

// A FileDO secret file's password: the one modal dialog with a masked field. The field is made for
// the question, Enter confirms with the primary button, the value goes to /api/secret and nowhere
// else, and the field is wiped and removed when the dialog closes.
function secretHarness() {
    const secrets = [], opened = [];
    const listeners = new Map();
    let primaryClicks = 0, lastBox = null, lastInput = null;
    const fakeEl = (tag) => {
        const e = {tag, children: [], handlers: {}, value: '', textContent: '', className: '', attrs: {}, removed: false, clicks: 0,
            focus() {}, click() { e.clicks++; }, append(...c) { e.children.push(...c); },
            replaceChildren(...c) { e.children = c; },
            setAttribute(k, v) { e.attrs[k] = v; }, removeAttribute(k) { delete e.attrs[k]; },
            addEventListener(ev, fn) { e.handlers[ev] = fn; },
            remove() { e.removed = true; }};
        return e;
    };
    const dlg = {returnValue: '', dataset: {}, addEventListener(ev, fn) { listeners.set(ev, fn); },
        open() { opened.push(true); }, close() { listeners.get('close')(); }};
    const actions = {innerHTML: '', lastChild: null, buttons: [],
        appendChild(b) { this.lastChild = b; this.buttons.push(b); },
        before(box) { lastBox = box; lastInput = box.children[1]; }};
    const dlgBody = {appendChild(box) { lastBox = box; lastInput = box.children[1]; }};
    const dlgMsg = fakeEl('p');
    const guideRow = {hidden: true}, guide = {};
    const elements = {dlg, dlgBody, dlgTitle: {textContent: ''}, dlgMsg, dlgActions: actions, dlgHelp: {hidden: true},
        dlgGuideRow: guideRow, dlgGuide: guide};
    const context = vm.createContext({
        Promise, console,
        el: id => elements[id],
        document: {createElement: fakeEl},
        t: key => key,
        api: async (path, opts) => { secrets.push({path, body: JSON.parse(opts.body)}); return {}; },
    });
    vm.runInContext(guideSection, context);
    vm.runInContext('let queueBusy = false;', context);
    vm.runInContext(section('const BTN_GLYPHS', '// informDialog shows') +
        section('let queueSecret = null;', '// APP-BEHAVIOUR rule 6'), context);
    return {
        ask: (q) => vm.runInContext('askSecretForTheRun', context)({input: 'A.fd-sec', output: ''}, q, {active: true}),
        setQueue: (busy) => vm.runInContext(`queueBusy = ${busy}`, context),
        queueSecret: () => vm.runInContext('queueSecret', context),
        secrets, opened, dlg, dlgMsg, actions, guideRow, guide,
        setLang: (lang) => vm.runInContext(`currentLang = ${JSON.stringify(lang)}`, context),
        box: () => lastBox, input: () => lastInput,
    };
}

// SITE-STRUCTURE 0.5 section 10 (D2HTML-0170): the secret-file question links the manual section on secret files, in the
// interface language when the site publishes it and in English otherwise.
test('the password dialog links the secret-files section of the manual in the right language', async () => {
    for (const [lang, page] of [['en', 'docs.html'], ['uk', 'docs.uk.html'], ['de', 'docs.html']]) {
        const h = secretHarness();
        h.setLang(lang);
        const done = h.ask({title: 'FileDO secret file', message: 'Enter it', retry: false});
        await tick();
        assert.equal(h.guideRow.hidden, false, `${lang}: the guide row is shown`);
        // The address itself is held by ui.html's table (configs/site-held-addresses.jsonl); this test names only its tail.
        assert.ok(h.guide.href.startsWith('https://') && h.guide.href.endsWith(`/${page}#secret-files`), `${lang}: ${h.guide.href}`);
        h.dlg.returnValue = 'cancel';
        h.dlg.close();
        await done;
    }
});

test('the password dialog sends the typed value to /api/secret and wipes its field', async () => {
    const h = secretHarness();
    const done = h.ask({title: 'FileDO secret file', message: 'Enter it', retry: false});
    await tick();
    assert.equal(h.opened.length, 1);
    const input = h.input();
    // Ticket 117: not type=password (a formless password field that leaves the DOM before a request
    // makes the browser offer to save it); the mask is drawn by the stylesheet rule asserted below.
    assert.equal(input.type, 'text', 'the browser password manager must not see a password field');
    assert.match(page, /\.dlg-secret input \{[^}]*-webkit-text-security: disc;/, 'the field is masked by CSS');
    assert.equal(input.autocomplete, 'off');
    assert.equal(input.autocapitalize, 'off');
    assert.equal(input.spellcheck, false);
    assert.equal(input.attrs.dir, 'ltr');
    assert.equal(h.box().children[0].htmlFor, 'dlgSecretInput', 'the field has a label');
    input.value = 'typed "pw"';
    h.dlg.returnValue = 'open';
    h.dlg.close();
    await done;
    assert.equal(h.secrets.length, 1);
    assert.equal(h.secrets[0].path, '/api/secret');
    assert.deepEqual(h.secrets[0].body, {input: 'A.fd-sec', output: '', value: 'typed "pw"'});
    assert.equal(input.value, '', 'the field is wiped');
    assert.equal(h.box().removed, true, 'and removed');
    assert.equal(h.queueSecret(), null, 'a single conversion never keeps the password');
});

test('Enter in the password field presses the primary button', async () => {
    const h = secretHarness();
    const done = h.ask({title: 't', message: 'm'});
    await tick();
    let prevented = false;
    h.input().handlers.keydown({key: 'a', preventDefault() { prevented = true; }});
    // BUTTONS 2.0 section 4 rule 4: the answers read Cancel first and the affirmative last, so the primary
    // (Open) is the second button and Enter never presses Cancel.
    assert.equal(h.actions.buttons[1].clicks, 0);
    h.input().handlers.keydown({key: 'Enter', preventDefault() { prevented = true; }});
    assert.equal(h.actions.buttons[1].clicks, 1);
    assert.equal(h.actions.buttons[0].clicks, 0, 'Enter does not press Cancel');
    assert.equal(prevented, true);
    h.dlg.returnValue = 'cancel';
    h.dlg.close();
    await done;
});

test('cancelling the password dialog sends a cancel, never a value', async () => {
    const h = secretHarness();
    const done = h.ask({title: 't', message: 'm'});
    await tick();
    h.input().value = 'typed but cancelled';
    h.dlg.returnValue = 'cancel';
    h.dlg.close();
    await done;
    assert.deepEqual(h.secrets[0].body, {input: 'A.fd-sec', output: '', cancel: true});
});

test('a queue types the password once and asks again only after a wrong one', async () => {
    const h = secretHarness();
    h.setQueue(true);
    const first = h.ask({title: 't', message: 'm', retry: false});
    await tick();
    h.input().value = 'queue-pw';
    h.dlg.returnValue = 'open';
    h.dlg.close();
    await first;
    assert.equal(h.queueSecret(), 'queue-pw');

    // The next container gets the held password with no dialog.
    await h.ask({title: 't', message: 'm', retry: false});
    assert.equal(h.opened.length, 1, 'no second dialog');
    assert.equal(h.secrets[1].body.value, 'queue-pw');

    // A container it did not open comes back with retry set and asks again.
    const retry = h.ask({title: 't', message: 'm', retry: true});
    await tick();
    assert.equal(h.opened.length, 2);
    h.input().value = 'other-pw';
    h.dlg.returnValue = 'open';
    h.dlg.close();
    await retry;
    assert.equal(h.queueSecret(), 'other-pw');
    assert.equal(h.secrets[2].body.value, 'other-pw');
});

test('wrong-password retry styles dlgMsg as an error notice and marks secretInput invalid until typed', async () => {
    const h = secretHarness();

    // Initial prompt: plain message, no alert role, no aria-invalid.
    const first = h.ask({title: 'FileDO secret file', message: 'Enter the password for diary.fd-sec', retry: false});
    await tick();
    assert.equal(h.dlgMsg.className, '');
    assert.equal(h.dlgMsg.attrs.role, undefined);
    assert.equal(h.dlgMsg.textContent, 'Enter the password for diary.fd-sec');
    assert.equal(h.input().attrs['aria-invalid'], undefined);
    h.dlg.returnValue = 'open';
    h.dlg.close();
    await first;

    // Retry prompt: error notice with status-error icon, role=alert, and aria-invalid on input.
    const retry = h.ask({title: 'FileDO secret file', message: 'That password did not open diary.fd-sec', retry: true});
    await tick();
    assert.equal(h.dlgMsg.className, 'uk-notice uk-notice-error');
    assert.equal(h.dlgMsg.attrs.role, 'alert');
    assert.equal(h.dlgMsg.children.length, 2);
    assert.equal(h.dlgMsg.children[0].className, 'gi gi-status-error');
    assert.equal(h.dlgMsg.children[0].attrs['aria-hidden'], 'true');
    assert.equal(h.dlgMsg.children[1].className, 'uk-notice-text');
    assert.equal(h.dlgMsg.children[1].textContent, 'That password did not open diary.fd-sec');
    assert.equal(h.input().attrs['aria-invalid'], 'true');
    h.input().handlers.input();
    assert.equal(h.input().attrs['aria-invalid'], undefined, 'typing clears aria-invalid');
    h.dlg.returnValue = 'cancel';
    h.dlg.close();
    await retry;

    // Subsequent non-retry prompt resets error styling and alert role.
    const next = h.ask({title: 'FileDO secret file', message: 'Enter the password for next.fd-sec', retry: false});
    await tick();
    assert.equal(h.dlgMsg.className, '');
    assert.equal(h.dlgMsg.attrs.role, undefined);
    assert.equal(h.dlgMsg.textContent, 'Enter the password for next.fd-sec');
    h.dlg.returnValue = 'cancel';
    h.dlg.close();
    await next;
});
test('close-after-conversion waits for a successful result and saves the current choice', async () => {
    let checked = true, closed = 0, saved = null, ok = true;
    const context = vm.createContext({
        el: () => ({checked}), saveTimer: 0, clearTimeout() {},
        collectSettings: () => ({closeAfter: checked}),
        api: async (url, options) => { assert.equal(url, '/api/settings'); saved = JSON.parse(options.body); return {ok}; },
        window: {close() { closed++; }},
    });
    vm.runInContext(section('function singleSucceeded(', 'const MARK'), context);
    const single = vm.runInContext('singleSucceeded', context);
    const queue = vm.runInContext('queueSucceeded', context);
    const close = vm.runInContext('closeAfterSuccess', context);
    assert.equal(single({end: {state: 'done'}}, true), true);
    assert.equal(single({end: {state: 'failed', code: 4}}, true), true);
    assert.equal(single({end: {state: 'failed', code: 4}}, false), false);
    for (const res of [null, {refused: true, end: {state: 'done'}}, {end: {state: 'cancelled'}}, {end: {state: 'failed', code: 2}}]) assert.equal(single(res, true), false);
    assert.equal(queue([{state: 'done'}, {state: 'skipped'}]), true);
    for (const state of ['pending', 'failed', 'cancelled', 'blocked']) assert.equal(queue([{state: 'done'}, {state}]), false);
    assert.equal(queue([{state: 'skipped'}]), false);
    checked = false; await close(); assert.equal(closed, 0); assert.equal(saved, null);
    checked = true; ok = false; await close(); assert.equal(closed, 0);
    ok = true; await close(); assert.deepEqual(saved, {closeAfter: true}); assert.equal(closed, 1);
});

test('sza-dialog answer buttons apply UiKit classes, set returnValue, and close', async () => {
    const listeners = new Map(), attrs = {};
    const buttons = [];
    const dlg = {
        returnValue: '', dataset: {},
        setAttribute(k, v) { attrs[k] = v; },
        removeAttribute(k) { delete attrs[k]; },
        hasAttribute(k) { return Object.prototype.hasOwnProperty.call(attrs, k); },
        addEventListener(ev, fn) { listeners.set(ev, fn); },
        dispatchEvent(ev) { const fn = listeners.get(ev.type); if (fn) fn(ev); },
        open() { this.setAttribute('data-open', ''); },
        close() { const w = this.hasAttribute('data-open'); this.removeAttribute('data-open'); if (w) listeners.get('close')(); },
    };
    const actions = {innerHTML: '', lastChild: null, appendChild(b) { this.lastChild = b; buttons.push(b); }};
    const elements = {dlg, dlgTitle: {textContent: ''}, dlgMsg: {textContent: ''}, dlgActions: actions, dlgHelp: {hidden: true},
        dlgGuideRow: {hidden: true}, dlgGuide: {}};
    const context = vm.createContext({
        Promise, console, Event: class Event { constructor(t) { this.type = t; } },
        el: id => elements[id],
        document: {createElement: () => ({handlers: {}, focus() {}, addEventListener(ev, fn) { this.handlers[ev] = fn; }})},
        t: key => key,
    });
    vm.runInContext(guideSection, context);
    vm.runInContext(section('const BTN_GLYPHS', '// informDialog shows'), context);
    const pending = vm.runInContext('openDialog', context)({
        title: 'Delete?', message: 'Sure?', surface: 'dlg-confirm',
        buttons: [
            {id: 'no', key: 'btnCancel', glyph: 'action.cancel', focus: true},
            {id: 'yes', key: 'btnDeletePrev', kind: 'danger', glyph: 'action.delete'},
        ],
        cancel: 'no',
    });
    await tick();
    assert.equal(dlg.hasAttribute('data-open'), true);
    assert.ok(buttons[0].className.includes('uk-btn-primary'));
    assert.ok(buttons[1].className.includes('uk-btn-destructive'));
    buttons[1].handlers.click();
    const res = await pending;
    assert.equal(res, 'yes');
    assert.equal(dlg.hasAttribute('data-open'), false);
});

test('openDialog sets autofocus and recovers focus from container or window focus without stealing from inside', async () => {
    const dlgListeners = new Map();
    const winListeners = new Map();
    const attrs = {};
    const buttons = [];
    const rafQueue = [];
    const cancelledRaf = [];
    const doc = {
        activeElement: null,
        body: {tag: 'BODY'},
        createElement: () => {
            const btn = {
                attrs: {}, handlers: {}, clicks: 0, focusCalls: 0,
                setAttribute(k, v) { btn.attrs[k] = v; },
                addEventListener(ev, fn) { btn.handlers[ev] = fn; },
                focus() { btn.focusCalls++; doc.activeElement = btn; },
                click() { btn.clicks++; if (btn.handlers.click) btn.handlers.click(); },
            };
            return btn;
        },
    };
    const dlg = {
        returnValue: '', dataset: {},
        contains(node) { return node === dlg || buttons.includes(node); },
        setAttribute(k, v) { attrs[k] = v; },
        removeAttribute(k) { delete attrs[k]; },
        hasAttribute(k) { return Object.prototype.hasOwnProperty.call(attrs, k); },
        addEventListener(ev, fn) {
            if (!dlgListeners.has(ev)) dlgListeners.set(ev, new Set());
            dlgListeners.get(ev).add(fn);
        },
        removeEventListener(ev, fn) {
            const s = dlgListeners.get(ev);
            if (s) s.delete(fn);
        },
        dispatchEvent(ev) {
            const s = dlgListeners.get(ev.type);
            if (s) for (const fn of [...s]) fn(ev);
        },
        open() { this.setAttribute('data-open', ''); },
        close() {
            const w = this.hasAttribute('data-open');
            this.removeAttribute('data-open');
            if (w) this.dispatchEvent(new context.Event('close'));
        },
    };
    const actions = {innerHTML: '', lastChild: null, appendChild(b) { this.lastChild = b; buttons.push(b); }};
    const elements = {dlg, dlgTitle: {textContent: ''}, dlgMsg: {textContent: ''}, dlgActions: actions, dlgHelp: {hidden: true},
        dlgGuideRow: {hidden: true}, dlgGuide: {}, btnRun: {disabled: false, offsetParent: {}, focus() { doc.activeElement = this; }}};
    const win = {
        addEventListener(ev, fn) {
            if (!winListeners.has(ev)) winListeners.set(ev, new Set());
            winListeners.get(ev).add(fn);
        },
        removeEventListener(ev, fn) {
            const s = winListeners.get(ev);
            if (s) s.delete(fn);
        },
        dispatch(ev) {
            const s = winListeners.get(ev);
            if (s) for (const fn of [...s]) fn({type: ev});
        },
    };
    const context = vm.createContext({
        Promise, console, Event: class Event { constructor(t) { this.type = t; } },
        el: id => elements[id],
        document: doc,
        window: win,
        requestAnimationFrame: fn => { rafQueue.push(fn); return rafQueue.length; },
        cancelAnimationFrame: id => { cancelledRaf.push(id); },
        t: key => key,
    });
    vm.runInContext(guideSection, context);
    vm.runInContext(section('const BTN_GLYPHS', '// informDialog shows'), context);
    const pending = vm.runInContext('openDialog', context)({
        title: 'Cost?', message: 'Spend?', surface: 'dlg-cost',
        buttons: [
            {id: 'no', key: 'costNo', glyph: 'action.cancel', focus: true},
            {id: 'yes', key: 'costYes', kind: 'danger', glyph: 'action.translate'},
        ],
        cancel: 'no',
    });
    await tick();
    assert.equal(buttons[0].autofocus, true);
    assert.equal(buttons[0].attrs.autofocus, '');
    assert.equal(doc.activeElement, buttons[0]);
    assert.equal(rafQueue.length, 1);

    // Simulate Chromium dropping focus on the dialog container before rAF runs.
    doc.activeElement = dlg;
    rafQueue[0]();
    assert.equal(doc.activeElement, buttons[0]);

    // If user tabbed to the second answer inside the dialog, window focus must not steal it.
    doc.activeElement = buttons[1];
    const focusCallsBefore = buttons[0].focusCalls;
    win.dispatch('focus');
    assert.equal(doc.activeElement, buttons[1]);
    assert.equal(buttons[0].focusCalls, focusCallsBefore);

    // If focus is on the dialog container or body, dlg focus and window focus recover it to safe answer.
    doc.activeElement = dlg;
    dlg.dispatchEvent(new context.Event('focus'));
    assert.equal(doc.activeElement, buttons[0]);
    doc.activeElement = doc.body;
    win.dispatch('focus');
    assert.equal(doc.activeElement, buttons[0]);

    dlg.returnValue = 'no';
    dlg.close();
    const res = await pending;
    assert.equal(res, 'no');
    assert.equal(winListeners.get('focus').size, 0);
    assert.equal(dlgListeners.get('focus').size, 0);
    assert.equal(cancelledRaf.length, 0);
});

test('openDialog cancels pending animation frame on early close and Enter fallback clicks safe button from container', async () => {
    const dlgListeners = new Map();
    const docListeners = new Map();
    const winListeners = new Map();
    const attrs = {};
    const buttons = [];
    const rafQueue = [];
    const cancelledRaf = [];
    const doc = {
        activeElement: null,
        body: {tag: 'BODY'},
        querySelector: () => null,
        addEventListener(ev, fn) { docListeners.set(ev, fn); },
        createElement: () => {
            const btn = {
                attrs: {}, handlers: {}, clicks: 0,
                setAttribute(k, v) { btn.attrs[k] = v; },
                addEventListener(ev, fn) { btn.handlers[ev] = fn; },
                focus() { doc.activeElement = btn; },
                click() { btn.clicks++; if (btn.handlers.click) btn.handlers.click(); },
            };
            return btn;
        },
    };
    const dlg = {
        returnValue: '', dataset: {},
        contains(node) { return node === dlg || buttons.includes(node); },
        setAttribute(k, v) { attrs[k] = v; },
        removeAttribute(k) { delete attrs[k]; },
        hasAttribute(k) { return Object.prototype.hasOwnProperty.call(attrs, k); },
        addEventListener(ev, fn) {
            if (!dlgListeners.has(ev)) dlgListeners.set(ev, new Set());
            dlgListeners.get(ev).add(fn);
        },
        removeEventListener(ev, fn) {
            const s = dlgListeners.get(ev);
            if (s) s.delete(fn);
        },
        dispatchEvent(ev) {
            const s = dlgListeners.get(ev.type);
            if (s) for (const fn of [...s]) fn(ev);
        },
        open() { this.setAttribute('data-open', ''); },
        close() {
            const w = this.hasAttribute('data-open');
            this.removeAttribute('data-open');
            if (w) this.dispatchEvent(new context.Event('close'));
        },
    };
    const actions = {innerHTML: '', lastChild: null, appendChild(b) { this.lastChild = b; buttons.push(b); }};
    const btnRun = {disabled: false, offsetParent: {}, focus() { doc.activeElement = btnRun; }};
    const elements = {dlg, dlgTitle: {textContent: ''}, dlgMsg: {textContent: ''}, dlgActions: actions, dlgHelp: {hidden: true},
        dlgGuideRow: {hidden: true}, dlgGuide: {}, btnRun};
    const win = {
        addEventListener(ev, fn) {
            if (!winListeners.has(ev)) winListeners.set(ev, new Set());
            winListeners.get(ev).add(fn);
        },
        removeEventListener(ev, fn) {
            const s = winListeners.get(ev);
            if (s) s.delete(fn);
        },
    };
    const context = vm.createContext({
        Promise, console, Event: class Event { constructor(t) { this.type = t; } },
        el: id => elements[id],
        document: doc,
        window: win,
        requestAnimationFrame: fn => { rafQueue.push(fn); return rafQueue.length; },
        cancelAnimationFrame: id => { cancelledRaf.push(id); },
        t: key => key,
    });
    vm.runInContext(guideSection, context);
    vm.runInContext(section('const BTN_GLYPHS', '// informDialog shows'), context);
    vm.runInContext('let runAbort = null, queueBusy = false;\n' +
        section('// ── keyboard shortcuts ──────────────────────────────────', '</script>'), context);

    const pending = vm.runInContext('openDialog', context)({
        title: 'Failed', message: 'Cause', surface: 'dlg-run-failed',
        buttons: [
            {id: 'close', key: 'dlgClose', glyph: 'nav.close', focus: true},
            {id: 'retry', key: 'btnRetry', kind: 'ok', glyph: 'action.retry'},
        ],
        cancel: 'close',
    });
    await tick();
    // Simulate focus stuck on the dialog container; Enter on document triggers safe button and cancels pending rAF.
    doc.activeElement = dlg;
    let prevented = false;
    docListeners.get('keydown')({key: 'Enter', preventDefault() { prevented = true; }});
    const res = await pending;
    assert.equal(prevented, true);
    assert.equal(res, 'close');
    assert.equal(buttons[0].clicks, 1);
    assert.deepEqual(cancelledRaf, [1]);
    assert.equal(doc.activeElement, btnRun);
});

test('setQueueControls swaps btnRun and btnCancel cleanly across queue phases', () => {
    const cap = {dataset: {i18n: 'btnCancel'}, textContent: 'btnCancel'};
    const doc = {
        activeElement: null,
        querySelectorAll: () => [],
    };
    const btnRun = {style: {display: ''}, disabled: false, focus() { doc.activeElement = btnRun; }};
    const btnCancel = {
        style: {display: 'none'},
        disabled: false,
        querySelector(sel) { return sel === 'span[data-i18n]' ? cap : null; },
        focus() { doc.activeElement = btnCancel; },
    };
    const btnCancelQueue = {style: {display: 'none'}};
    const btnRetryFailed = {disabled: false};
    const btnQueueClear = {disabled: false};
    const queueConcurrency = {disabled: false};
    const elements = {btnRun, btnCancel, btnCancelQueue, btnRetryFailed, btnQueueClear, queueConcurrency};
    const reserveCalls = [];
    const context = vm.createContext({
        QUEUE_RETRY_STATES: ['failed', 'blocked', 'cancelled'],
        queue: [{state: 'done'}, {state: 'failed'}],
        queueBusy: false,
        runInFlight: false,
        runTarget: null,
        dlgOpen: null,
        document: doc,
        el: id => elements[id],
        t: key => key,
        reserveStacks: () => reserveCalls.push(cap.dataset.i18n),
    });
    vm.runInContext(section('function setQueueControls() {', '\nfunction makeItemConfig('), context);

    // Starting a queue hides #btnRun, shows #btnCancel ("btnCancelCurrent") and moves focus from #btnRun.
    doc.activeElement = btnRun;
    context.queueBusy = true;
    context.setQueueControls();
    assert.equal(btnRun.style.display, 'none');
    assert.equal(btnRun.disabled, true);
    assert.equal(btnCancel.style.display, '');
    assert.equal(btnCancel.disabled, false);
    assert.equal(cap.dataset.i18n, 'btnCancelCurrent');
    assert.equal(cap.textContent, 'btnCancelCurrent');
    assert.equal(btnCancelQueue.style.display, '');
    assert.equal(doc.activeElement, btnCancel);
    assert.deepEqual(reserveCalls, ['btnCancelCurrent']);

    // Repeated updates during a running queue do not steal focus from another control.
    const otherControl = {};
    doc.activeElement = otherControl;
    context.setQueueControls();
    assert.equal(btnRun.style.display, 'none');
    assert.equal(btnCancel.style.display, '');
    assert.equal(doc.activeElement, otherControl);

    // Finishing the queue restores #btnRun, hides #btnCancel and resets its label to "btnCancel".
    doc.activeElement = btnCancel;
    context.queueBusy = false;
    context.setQueueControls();
    assert.equal(btnRun.style.display, '');
    assert.equal(btnRun.disabled, false);
    assert.equal(btnCancel.style.display, 'none');
    assert.equal(cap.dataset.i18n, 'btnCancel');
    assert.equal(cap.textContent, 'btnCancel');
    assert.equal(btnCancelQueue.style.display, 'none');
    assert.equal(btnRetryFailed.disabled, false);
    assert.equal(doc.activeElement, btnRun);

    // If a single conversion is active, setQueueControls keeps #btnRun hidden and #btnCancel as-is.
    btnRun.style.display = 'none';
    btnCancel.style.display = '';
    btnCancel.disabled = true;
    context.runTarget = {input: 'a.epub', output: ''};
    context.runInFlight = true;
    context.setQueueControls();
    assert.equal(btnRun.style.display, 'none');
    assert.equal(btnRun.disabled, true);
    assert.equal(btnCancel.style.display, '');
    assert.equal(btnCancel.disabled, true);
});

test('diagnostic review gives Save its glyph, refreshes log count, and keeps primary emphasis only on Cancel', async () => {
    const saveSvg = readFileSync(new URL('../../assets/glyphs/action.save.svg', import.meta.url), 'utf8');
    const savePath = saveSvg.match(/<path[^>]*\sd="([^"]+)"/)[1];
    const calls = [];
    let refreshed = 0;
    const choice = deferred();
    const button = {addEventListener() {}};
    const archive = {style: {}, addEventListener() {}};
    const elements = {btnSendLogs: button, btnOpenArchive: archive, grpSupport: {}, dlgReportStatus: {}};
    let dialog;
    const context = vm.createContext({
        el: id => elements[id],
        showPage() {},
        setStatus() {},
        refreshAboutLogs() { refreshed++; },
        serviceGone(error) { throw error; },
        t: key => key,
        window: {addEventListener() {}, removeEventListener() {}},
        api: async (route, options) => {
            calls.push([route, options.body && JSON.parse(options.body)]);
            if (route === '/api/report') return {json: async () => ({
                ok: true, path: 'report.zip', name: 'report.zip', bytes: 3104,
                entries: [{name:'logs/run.log', status:''}], canMail: true,
            })};
            return {ok: true, json: async () => ({result: 'cancelled'})};
        },
        openDialog(options) { dialog = options; return choice.promise; },
    });
    vm.runInContext(section('// Diagnostic report review and handoff.', '// Deleting the logs'), context);
    const task = vm.runInContext('sendLogs()', context);
    await tick();
    assert.equal(refreshed, 1);
    assert.equal(dialog.buttons.map(b => b.id).join(','), 'cancel,inspect,save,mail');
    assert.equal(dialog.buttons.find(b => b.id === 'save').glyph, 'action.save');
    assert.equal(dialog.buttons.find(b => b.id === 'mail').glyph, 'action.email');
    assert.equal(dialog.buttons.find(b => b.id === 'mail').kind, undefined);
    choice.resolve('cancel');
    await task;

    // Render those buttons through openDialog to confirm every button gets an SVG glyph and only Cancel is primary.
    const listeners = new Map(), attrs = {}, rendered = [];
    const dlg = {
        returnValue: '', dataset: {},
        setAttribute(k, v) { attrs[k] = v; },
        removeAttribute(k) { delete attrs[k]; },
        hasAttribute(k) { return Object.prototype.hasOwnProperty.call(attrs, k); },
        addEventListener(ev, fn) { listeners.set(ev, fn); },
        dispatchEvent(ev) { const fn = listeners.get(ev.type); if (fn) fn(ev); },
        open() { this.setAttribute('data-open', ''); },
        close() { const w = this.hasAttribute('data-open'); this.removeAttribute('data-open'); if (w) listeners.get('close')(); },
    };
    const actions = {innerHTML: '', lastChild: null, appendChild(b) { this.lastChild = b; rendered.push(b); }};
    const dlgEls = {dlg, dlgTitle: {textContent: ''}, dlgMsg: {textContent: ''}, dlgActions: actions,
        dlgHelp: {hidden: true}, dlgGuideRow: {hidden: true}, dlgGuide: {}};
    const dlgCtx = vm.createContext({
        Promise, console, Event: class Event { constructor(t) { this.type = t; } },
        el: id => dlgEls[id],
        document: {createElement: () => ({handlers: {}, focus() {}, addEventListener(ev, fn) { this.handlers[ev] = fn; }})},
        t: key => key,
    });
    vm.runInContext(guideSection, dlgCtx);
    vm.runInContext(section('const BTN_GLYPHS', '// informDialog shows'), dlgCtx);
    assert.ok(vm.runInContext("BTN_GLYPHS['action.save']", dlgCtx).includes(`d="${savePath}"`));
    const pending = vm.runInContext('openDialog', dlgCtx)({...dialog, buttons: dialog.buttons});
    await tick();
    assert.equal(rendered.length, 4);
    for (const btn of rendered) {
        assert.match(btn.innerHTML, /<svg class="glyph(?: mirror)?"/, `missing glyph on ${btn.value}`);
    }
    assert.equal(rendered[0].className.includes('uk-btn-primary'), true);
    assert.equal(rendered[1].className.includes('uk-btn-primary'), false);
    assert.equal(rendered[2].className.includes('uk-btn-primary'), false);
    assert.equal(rendered[3].className.includes('uk-btn-primary'), false);
    dlg.returnValue = 'cancel';
    dlg.close();
    await pending;
});

test('refreshAboutLogs updates #aboutLogs from /api/env, handles unknown null, and ignores stale responses', async () => {
    const first = deferred();
    const second = deferred();
    const queue = [first.promise, second.promise];
    const aboutLogs = {textContent: ''};
    const nodes = {
        aboutEd: {textContent: ''},
        aboutEng: {textContent: ''},
        aboutLogs,
        updateControls: {style: {display: ''}},
        updateStatus: {textContent: '', append() {}},
    };
    const context = vm.createContext({
        document: {getElementById: id => nodes[id] || null},
        t: (key, params) => params ? `${key}:${params[1]}:${params[2]}` : key,
        api: async route => {
            assert.equal(route, '/api/env');
            return queue.shift();
        },
    });
    vm.runInContext(section('const aboutFacts =', '// The button stays enabled'), context);
    const p1 = vm.runInContext('refreshAboutLogs()', context);
    const p2 = vm.runInContext('refreshAboutLogs()', context);
    second.resolve({ok: true, json: async () => ({logs: {count: 7, bytes: 3104}})});
    await p2;
    assert.equal(aboutLogs.textContent, 'aboutLogsHeld:7:3 KB');

    // A stale earlier response must not overwrite the newer count.
    first.resolve({ok: true, json: async () => ({logs: {count: 4, bytes: 1024}})});
    await p1;
    assert.equal(aboutLogs.textContent, 'aboutLogsHeld:7:3 KB');

    // An unreadable store (null) renders as unknown, never zero.
    queue.push(Promise.resolve({ok: true, json: async () => ({logs: null})}));
    await vm.runInContext('refreshAboutLogs()', context);
    assert.equal(aboutLogs.textContent, 'aboutLogsUnknown');

    assert.match(page, /if \(id === 'about'\) \{ loadResources\(\); refreshAboutLogs\(\); \}/);
    assert.match(page, /reportRunEnd\([\s\S]*?if \(typeof refreshAboutLogs === 'function'\) refreshAboutLogs\(\);/);
    assert.match(page, /itemStateText\(it\)[\s\S]*?renderQueue\(\);\n\s*if \(typeof refreshAboutLogs === 'function'\) refreshAboutLogs\(\);/);
});

test('Escape inside SzaDialog declines cost dialog without bubbling to cancelPressed', async () => {
    const uikitCode = readFileSync(new URL('./uikit/sza-uikit.js', import.meta.url), 'utf8');
    const docListeners = new Map();
    const answers = [];
    let cancelCalls = 0;
    const buttons = [];
    const customEls = new Map();

    class FakeHTMLElement {
        constructor() {
            this.attrs = {};
            this.listeners = new Map();
            this.returnValue = '';
            this.dataset = {};
        }
        setAttribute(k, v) { this.attrs[k] = v; }
        removeAttribute(k) { delete this.attrs[k]; }
        hasAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k); }
        addEventListener(ev, fn) {
            if (!this.listeners.has(ev)) this.listeners.set(ev, new Set());
            this.listeners.get(ev).add(fn);
        }
        removeEventListener(ev, fn) {
            const s = this.listeners.get(ev);
            if (s) s.delete(fn);
        }
        dispatchEvent(ev) {
            const s = this.listeners.get(ev.type);
            if (s) for (const fn of [...s]) fn(ev);
        }
        querySelector() { return buttons[0] || null; }
        querySelectorAll() { return buttons; }
        contains(node) { return node === this || buttons.includes(node); }
    }

    const doc = {
        activeElement: null,
        body: {tagName: 'BODY'},
        documentElement: {setAttribute() {}, getAttribute() { return ''; }},
        addEventListener(ev, fn) {
            if (!docListeners.has(ev)) docListeners.set(ev, new Set());
            docListeners.get(ev).add(fn);
        },
        querySelector(sel) {
            if (sel === 'sza-dialog[data-open]') return dlg.hasAttribute('data-open') ? dlg : null;
            return null;
        },
        createElement(tag) {
            const btn = {
                tagName: tag.toUpperCase(),
                disabled: false,
                attrs: {},
                handlers: {},
                clicks: 0,
                setAttribute(k, v) { btn.attrs[k] = v; },
                addEventListener(ev, fn) { btn.handlers[ev] = fn; },
                focus() { doc.activeElement = btn; },
                click() { btn.clicks++; if (btn.handlers.click) btn.handlers.click(); },
            };
            return btn;
        },
    };
    const win = {
        addEventListener() {},
        removeEventListener() {},
        matchMedia: () => ({matches: false, addEventListener() {}}),
        customElements: {define(name, cls) { customEls.set(name, cls); }},
    };
    const uikitCtx = vm.createContext({
        window: win,
        document: doc,
        HTMLElement: FakeHTMLElement,
        console,
    });
    vm.runInContext(uikitCode, uikitCtx);
    const SzaDialog = customEls.get('sza-dialog');
    assert.ok(SzaDialog, 'sza-uikit.js must register sza-dialog');

    const dlg = new SzaDialog();
    dlg.connectedCallback();
    const actions = {innerHTML: '', lastChild: null, appendChild(b) { this.lastChild = b; buttons.push(b); }};
    const btnRun = {disabled: false, offsetParent: {}, focus() { doc.activeElement = btnRun; }};
    const elements = {
        dlg, dlgTitle: {textContent: ''}, dlgMsg: {textContent: ''}, dlgActions: actions,
        dlgHelp: {hidden: true}, dlgGuideRow: {hidden: true}, dlgGuide: {}, btnRun,
    };

    const context = vm.createContext({
        Promise, AbortController, console,
        Event: class Event { constructor(t) { this.type = t; } },
        el: id => elements[id],
        document: doc,
        window: win,
        t: key => key,
        transientOpen: () => false,
        closeTransient() {},
        runPressed() {},
        cancelPressed() { cancelCalls++; },
        api: async (path, opts) => {
            if (path === '/api/answer') answers.push(JSON.parse(opts.body));
            return {};
        },
    });
    vm.runInContext(guideSection, context);
    vm.runInContext(section('const BTN_GLYPHS', '// informDialog shows'), context);
    vm.runInContext(section('async function askForTheRun(cfg, q, run)', '// The password of a FileDO'), context);
    vm.runInContext('let runAbort = new AbortController(), queueBusy = false;\n' +
        section('// ── keyboard shortcuts ──────────────────────────────────', '</script>'), context);

    const run = {active: true};
    const askTask = vm.runInContext('askForTheRun', context)(
        {input: 'book.epub', output: 'out'},
        {title: 'Cost', message: 'Spend $0.04?'},
        run,
    );
    await tick();
    assert.equal(dlg.hasAttribute('data-open'), true);
    assert.equal(doc.activeElement, buttons[0]);

    // Simulate Escape keydown bubbling from <sza-dialog> to document (honoring stopPropagation).
    let stopped = false, prevented = false;
    const escEv = {
        type: 'keydown',
        key: 'Escape',
        ctrlKey: false,
        metaKey: false,
        shiftKey: false,
        get defaultPrevented() { return prevented; },
        preventDefault() { prevented = true; },
        stopPropagation() { stopped = true; },
    };
    dlg.dispatchEvent(escEv);
    if (!stopped) {
        for (const fn of (docListeners.get('keydown') || [])) fn(escEv);
    }
    await askTask;
    assert.equal(prevented, true);
    assert.equal(stopped, true);
    assert.equal(dlg.hasAttribute('data-open'), false);
    assert.equal(answers.length, 1);
    assert.equal(answers[0].yes, false);
    assert.equal(cancelCalls, 0, 'Escape on dlg-cost must not cancel the running conversion');

    // Once the dialog is closed, pressing Escape during an active conversion still cancels it.
    let cancelPrevented = false;
    const escRunEv = {
        type: 'keydown',
        key: 'Escape',
        ctrlKey: false,
        metaKey: false,
        shiftKey: false,
        get defaultPrevented() { return cancelPrevented; },
        preventDefault() { cancelPrevented = true; },
        stopPropagation() {},
    };
    for (const fn of (docListeners.get('keydown') || [])) fn(escRunEv);
    assert.equal(cancelPrevented, true);
    assert.equal(cancelCalls, 1);
});

test('Enter on focused button inside dlg-cost clicks focused button without breaking links or Ctrl+Enter', async () => {
    const dlgListeners = new Map();
    const docListeners = new Map();
    const attrs = {};
    let buttons = [];
    const answers = [];
    let runCalls = 0, cancelCalls = 0;

    const doc = {
        activeElement: null,
        body: {tagName: 'BODY'},
        querySelector(sel) {
            if (sel === 'sza-dialog[data-open]') return dlg.hasAttribute('data-open') ? dlg : null;
            return null;
        },
        addEventListener(ev, fn) { docListeners.set(ev, fn); },
        createElement(tag) {
            const btn = {
                tagName: tag.toUpperCase(),
                disabled: false,
                attrs: {},
                handlers: {},
                clicks: 0,
                setAttribute(k, v) { btn.attrs[k] = v; },
                addEventListener(ev, fn) { btn.handlers[ev] = fn; },
                focus() { doc.activeElement = btn; },
                click() { btn.clicks++; if (btn.handlers.click) btn.handlers.click(); },
            };
            return btn;
        },
    };
    const guideLink = {tagName: 'A', disabled: false, clicks: 0, click() { this.clicks++; }};
    const dlg = {
        returnValue: '', dataset: {},
        contains(node) { return node === dlg || node === guideLink || buttons.includes(node); },
        setAttribute(k, v) { attrs[k] = v; },
        removeAttribute(k) { delete attrs[k]; },
        hasAttribute(k) { return Object.prototype.hasOwnProperty.call(attrs, k); },
        addEventListener(ev, fn) {
            if (!dlgListeners.has(ev)) dlgListeners.set(ev, new Set());
            dlgListeners.get(ev).add(fn);
        },
        removeEventListener(ev, fn) {
            const s = dlgListeners.get(ev);
            if (s) s.delete(fn);
        },
        dispatchEvent(ev) {
            const s = dlgListeners.get(ev.type);
            if (s) for (const fn of [...s]) fn(ev);
        },
        open() { this.setAttribute('data-open', ''); },
        close() {
            const w = this.hasAttribute('data-open');
            this.removeAttribute('data-open');
            if (w) this.dispatchEvent(new context.Event('close'));
        },
    };
    const actions = {
        _innerHTML: '',
        set innerHTML(v) { this._innerHTML = v; if (v === '') buttons = []; },
        get innerHTML() { return this._innerHTML; },
        lastChild: null,
        appendChild(b) { this.lastChild = b; buttons.push(b); },
    };
    const btnRun = {disabled: false, offsetParent: {}, focus() { doc.activeElement = btnRun; }};
    const elements = {
        dlg, dlgTitle: {textContent: ''}, dlgMsg: {textContent: ''}, dlgActions: actions,
        dlgHelp: {hidden: true}, dlgGuideRow: {hidden: true}, dlgGuide: guideLink, btnRun,
    };
    const context = vm.createContext({
        Promise, console,
        Event: class Event { constructor(t) { this.type = t; } },
        el: id => elements[id],
        document: doc,
        window: {addEventListener() {}, removeEventListener() {}},
        t: key => key,
        transientOpen: () => false,
        closeTransient() {},
        runPressed() { runCalls++; },
        cancelPressed() { cancelCalls++; },
        api: async (path, opts) => {
            if (path === '/api/answer') answers.push(JSON.parse(opts.body));
            return {};
        },
    });
    vm.runInContext(guideSection, context);
    vm.runInContext(section('const BTN_GLYPHS', '// informDialog shows'), context);
    vm.runInContext(section('async function askForTheRun(cfg, q, run)', '// The password of a FileDO'), context);
    vm.runInContext('let runAbort = {}, queueBusy = false;\n' +
        section('// ── keyboard shortcuts ──────────────────────────────────', '</script>'), context);

    const askForTheRun = vm.runInContext('askForTheRun', context);
    const sendDocKey = (key, extra = {}) => {
        let prevented = false;
        const ev = {
            key,
            ...extra,
            get defaultPrevented() { return prevented; },
            preventDefault() { prevented = true; },
            stopPropagation() {},
        };
        docListeners.get('keydown')(ev);
        return prevented;
    };

    // 1. Focused safe button ("costNo"): Enter clicks it, declines translation, never cancels conversion.
    const ask1 = askForTheRun({input: 'a.txt', output: 'out'}, {title: 'Cost', message: '$0.04'}, {active: true});
    await tick();
    assert.equal(doc.activeElement, buttons[0]);
    assert.equal(sendDocKey('Enter', {ctrlKey: true}), false, 'Ctrl+Enter is ignored while dialog is open');
    assert.equal(runCalls, 0);
    assert.equal(dlg.hasAttribute('data-open'), true);

    assert.equal(sendDocKey('Enter'), true);
    await ask1;
    assert.equal(buttons[0].clicks, 1);
    assert.equal(buttons[1].clicks, 0);
    assert.equal(answers[0].yes, false);
    assert.equal(cancelCalls, 0);

    // 2. Tabbed to acting button ("costYes"): Enter clicks the focused button, not the safe one.
    const ask2 = askForTheRun({input: 'b.txt', output: 'out'}, {title: 'Cost', message: '$0.04'}, {active: true});
    await tick();
    buttons[1].focus();
    assert.equal(sendDocKey('Enter'), true);
    await ask2;
    assert.equal(buttons[0].clicks, 0);
    assert.equal(buttons[1].clicks, 1);
    assert.equal(answers[1].yes, true);

    // 3. Focused guide <a> link inside #dlg: Enter is left to native link activation.
    const ask3 = askForTheRun({input: 'c.txt', output: 'out'}, {title: 'Cost', message: '$0.04'}, {active: true});
    await tick();
    doc.activeElement = guideLink;
    assert.equal(sendDocKey('Enter'), false);
    assert.equal(dlg.hasAttribute('data-open'), true);
    assert.equal(guideLink.clicks, 0);
    dlg.close();
    await ask3;
    assert.equal(answers[2].yes, false);
});
