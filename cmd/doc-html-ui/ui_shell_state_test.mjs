import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {test} from 'node:test';
import vm from 'node:vm';

const page = readFileSync(new URL('./ui.html', import.meta.url), 'utf8');

function section(start, end) {
    const a = page.indexOf(start);
    const b = page.indexOf(end, a);
    assert(a >= 0 && b > a, `missing page section ${start}`);
    return page.slice(a, b);
}

function makeStatusNode(id, initialText, initialClass = 'uk-check-desc opt-expl') {
    const node = {
        id,
        textContent: initialText,
        className: initialClass,
        classList: {
            contains(cls) {
                return node.className.split(/\s+/).includes(cls);
            },
        },
    };
    return node;
}

function makeHarness() {
    const elements = {
        chkShellEntries: {id: 'chkShellEntries', checked: false, disabled: false},
        chkShellConvertDocs: {id: 'chkShellConvertDocs', checked: false, disabled: true},
        chkShellConvertImages: {id: 'chkShellConvertImages', checked: false, disabled: true},
        chkShellAskParams: {id: 'chkShellAskParams', checked: true, disabled: true},
        chkShellOpenWithDocs: {id: 'chkShellOpenWithDocs', checked: false, disabled: true},
        chkShellOpenWithImages: {id: 'chkShellOpenWithImages', checked: false, disabled: true},
        chkDefaultHandler: {id: 'chkDefaultHandler', checked: false},
        btnDefaultApps: {id: 'btnDefaultApps', style: {display: 'none'}},
        shellStatus: makeStatusNode('shellStatus', 'shellHint'),
        registerStatus: makeStatusNode('registerStatus', 'registerHint'),
        viewerStatus: makeStatusNode('viewerStatus', '', 'uk-row-desc hint'),
    };
    const sandbox = {
        document: {
            getElementById(id) {
                return elements[id] || null;
            },
        },
        el(id) {
            return elements[id] || null;
        },
        t(key) {
            return key;
        },
    };
    const statusSrc = section('const liveStatus = {};', '// ── guide links');
    const assocSrc = section('function applyAssocState(d, action) {', 'function collectShellPayload() {');
    vm.runInNewContext(`${statusSrc}\n${assocSrc}`, sandbox);
    return {elements, sandbox};
}

test('initial load keeps neutral shellHint without claiming added or removed', () => {
    const {elements, sandbox} = makeHarness();
    sandbox.applyAssocState({state: 'none', shell: false, shellConfig: {enabled: false}}, null);
    assert.equal(elements.chkShellEntries.checked, false);
    assert.equal(elements.shellStatus.textContent, 'shellHint');
});

test('handler toggle with Explorer off keeps checkbox off and status consistent', () => {
    const {elements, sandbox} = makeHarness();
    sandbox.setStatus('shellStatus', 'shellRemoved', null, 'ok');
    sandbox.applyAssocState({state: 'default', shell: false, shellConfig: {enabled: false}}, 'register');
    assert.equal(elements.chkDefaultHandler.checked, true);
    assert.equal(elements.chkShellEntries.checked, false);
    assert.equal(elements.shellStatus.textContent, 'shellRemoved');
    assert.equal(elements.registerStatus.textContent, 'registerDone');
});

test('stale shellRemoved text is replaced with shellAdded when checkbox flips on', () => {
    const {elements, sandbox} = makeHarness();
    sandbox.setStatus('shellStatus', 'shellRemoved', null, 'ok');
    sandbox.applyAssocState({
        state: 'default',
        shell: true,
        shellConfig: {enabled: true, convertDocuments: true, convertInWindow: true},
    }, 'register');
    assert.equal(elements.chkShellEntries.checked, true);
    assert.equal(elements.shellStatus.textContent, 'shellAdded');
    assert.equal(elements.shellStatus.className, 'opt-expl ok');
});

function makeDefenderHarness(apiImpl) {
    const attrs = {};
    const btn = {
        id: 'btnDefenderExclude',
        disabled: false,
        setAttribute(k, v) { attrs[k] = v; },
        removeAttribute(k) { delete attrs[k]; },
        attrs,
    };
    const status = makeStatusNode('defenderStatus', 'hintDefenderExclude', 'uk-row-desc hint');
    const elements = {btnDefenderExclude: btn, defenderStatus: status};
    const sandbox = {
        document: {
            getElementById(id) { return elements[id] || null; },
        },
        el(id) { return elements[id] || null; },
        t(key) { return key; },
        api: apiImpl,
        serviceGone() {},
    };
    const statusSrc = section('const liveStatus = {};', '// ── guide links');
    const defenderSrc = section('async function addDefenderExclusion() {', '// One-time first-run question:');
    vm.runInNewContext(`${statusSrc}\n${defenderSrc}`, sandbox);
    return {btn, status, sandbox};
}

test('addDefenderExclusion handles success, cancel, and failure and restores button state', async () => {
    // 1. Success
    let h = makeDefenderHarness(async () => ({json: async () => ({ok: true})}));
    await h.sandbox.addDefenderExclusion();
    assert.equal(h.status.textContent, 'defenderAdded');
    assert.equal(h.status.className, 'uk-row-desc hint ok');
    assert.equal(h.btn.disabled, false);
    assert.equal(h.btn.attrs['aria-busy'], undefined);

    // 2. UAC cancelled
    h = makeDefenderHarness(async () => ({json: async () => ({ok: false, cancelled: true})}));
    await h.sandbox.addDefenderExclusion();
    assert.equal(h.status.textContent, 'defenderCancelled');
    assert.equal(h.status.className, 'uk-row-desc hint');
    assert.equal(h.btn.disabled, false);

    // 3. Failure
    h = makeDefenderHarness(async () => ({json: async () => ({ok: false, error: 'denied'})}));
    await h.sandbox.addDefenderExclusion();
    assert.equal(h.status.textContent, 'defenderFail');
    assert.equal(h.status.className, 'uk-row-desc hint fail');
    assert.equal(h.btn.disabled, false);
});

test('stale shellAdded text is replaced with shellRemoved when checkbox flips off', () => {
    const {elements, sandbox} = makeHarness();
    elements.chkShellEntries.checked = true;
    sandbox.setStatus('shellStatus', 'shellAdded', null, 'ok');
    sandbox.applyAssocState({
        state: 'none',
        shell: false,
        shellConfig: {enabled: false},
    }, 'unregister');
    assert.equal(elements.chkShellEntries.checked, false);
    assert.equal(elements.shellStatus.textContent, 'shellRemoved');
    assert.equal(elements.shellStatus.className, 'opt-expl ok');
});

test('setStatus preserves uk-row-desc hint layout class on viewerStatus across state changes', () => {
    const {elements, sandbox} = makeHarness();
    sandbox.setStatus('viewerStatus', 'viewerStatusTooOld', null, 'warn');
    assert.equal(elements.viewerStatus.className, 'uk-row-desc hint warn');
    sandbox.setStatus('viewerStatus', 'viewerStatusReady', null, 'ok');
    assert.equal(elements.viewerStatus.className, 'uk-row-desc hint ok');
    sandbox.setStatus('viewerStatus', 'viewerStatusNotFound', null, '');
    assert.equal(elements.viewerStatus.className, 'uk-row-desc hint');
});
