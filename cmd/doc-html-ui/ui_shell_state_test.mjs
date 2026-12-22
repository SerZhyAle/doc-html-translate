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
