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

const preview = {ok: true, state: 'partial', preview: 'snapshot',
    paths: ['C:/App & Co/ui.exe', 'C:/App & Co/cli.exe'], processes: ['C:/App & Co/helper.exe']};

function makeDefenderHarness(result, consent = true, statusReply = preview, refreshed = {...preview, state: 'unknown'}) {
    function button() {
        return {
            disabled: true, attrs: {},
            setAttribute(k, v) { this.attrs[k] = v; },
            removeAttribute(k) { delete this.attrs[k]; },
        };
    }
    const status = makeStatusNode('defenderStatus', '', 'uk-row-desc hint');
    const elements = {btnDefenderExclude: button(), btnDefenderRemove: button(), defenderStatus: status};
    const calls = [], dialogs = [];
    const sandbox = {
        document: {getElementById: id => elements[id]},
        el: id => elements[id],
        t: key => key,
        async confirmDialog(...args) {
            dialogs.push(args);
            assert.equal(calls.length, 1);
            assert.equal(elements.btnDefenderRemove.disabled, true);
            return consent;
        },
        async api(url, opts) {
            calls.push([url, opts]);
            if (url === '/api/defender-status') return {json: async () => calls.length === 1 ? statusReply : refreshed};
            if (result instanceof Error) throw result;
            return {json: async () => result};
        },
    };
    const statusSrc = section('const liveStatus = {};', '// ── guide links');
    const defenderSrc = section('let defenderBusy =', '// One-time first-run question:');
    vm.runInNewContext(`${statusSrc}\n${defenderSrc}`, sandbox);
    function checkButtons(disabled) {
        for (const button of [elements.btnDefenderExclude, elements.btnDefenderRemove]) {
            assert.equal(button.disabled, disabled);
            assert.equal(button.attrs['aria-busy'], undefined);
        }
    }
    return {sandbox, status, calls, dialogs, checkButtons};
}

test('Store keeps the Windows tab and only hides integration', () => {
    const markup = section('id="page-windows"', '</section>');
    const integration = markup.slice(0, markup.lastIndexOf('<div', markup.indexOf('id="defenderSection"')));
    const tags = integration.slice(integration.indexOf('<div id="integrationSection"')).match(/<\/?div\b/g);
    assert.equal(tags.reduce((n, tag) => n + (tag === '<div' ? 1 : -1), 0), 0);
    assert.match(markup, /id="btnDefenderExclude"[^>]+changeDefender\(true\)/);
    assert.match(markup, /id="btnDefenderRemove"[^>]+changeDefender\(false\)/);
    const env = section('integrationHidden = !!d.packaged;', 'if (!d.cli)');
    const sandbox = {d: {}, integrationHidden: false, el: id => {
        assert.equal(id, 'integrationSection');
        return row;
    }};
    const row = {style: {}};
    vm.runInNewContext(section('const PAGES = [', '// Each page'), sandbox);
    for (const packaged of [true, false]) {
        sandbox.d.packaged = packaged;
        vm.runInNewContext(env, sandbox);
        assert.equal(row.style.display, packaged ? 'none' : '');
        assert.equal(sandbox.pageAvailable('windows'), true);
    }
    assert.match(page, /if \(!integrationHidden\) loadAssocStatus\(\);/);
    assert.match(page, /if \(integrationHidden \|\| !aboutFacts.cli/);
    assert.match(page, /if \(id === 'windows'\) loadDefenderStatus\(\);/);
});

test('Defender reads all four states and refuses an unavailable preview', async () => {
    for (const [state, key] of Object.entries({partial: 'defenderPartial', unknown: 'defenderUnknown',
        excluded: 'defenderAdded', 'not-excluded': 'defenderRemoved'})) {
        const h = makeDefenderHarness(null, false, {...preview, state});
        await h.sandbox.loadDefenderStatus();
        assert.equal(h.status.textContent, key);
        h.checkButtons(false);
    }
    for (const reply of [{notActive: true}, {ok: false}, {...preview, paths: [], processes: []}]) {
        const h = makeDefenderHarness(null, true, reply);
        await h.sandbox.loadDefenderStatus();
        await h.sandbox.changeDefender(true);
        assert.equal(h.status.textContent, reply.notActive ? 'defenderInactive' : 'defenderFail');
        assert.equal(h.calls.length, 1);
        h.checkButtons(true);
    }
});

for (const add of [true, false]) {
    const action = add ? 'exclude' : 'remove';
    test('Defender ' + action + ' shows both target lists and requires consent', async () => {
        for (const consent of [false, true]) {
            const h = makeDefenderHarness({...preview, state: add ? 'excluded' : 'not-excluded'}, consent);
            await h.sandbox.loadDefenderStatus();
            await Promise.all([h.sandbox.changeDefender(add), h.sandbox.changeDefender(!add), h.sandbox.loadDefenderStatus()]);
            assert.equal(h.dialogs.length, 1);
            const [message, label, kind, safe] = h.dialogs[0];
            assert.equal(label, add ? 'btnDefenderExclude' : 'btnDefenderRemove');
            assert.equal(safe, true);
            assert.equal(kind, 'primary');
            assert.equal(message, [label + '?', add ? 'defenderConfirm' : 'defenderRemoveConfirm', '', 'defenderPaths', ...preview.paths,
                '', 'defenderProcesses', ...preview.processes].join('\n'));
            assert.equal(h.calls[0][0], '/api/defender-status');
            assert.equal(h.calls.length, consent ? 3 : 1);
            if (consent) assert.equal(h.calls[2][0], '/api/defender-status');
            if (consent) {
                assert.equal(h.calls[1][0], '/api/defender-' + action);
                assert.equal(h.calls[1][1].method, 'POST');
                assert.equal(h.calls[1][1].headers['X-Defender-Preview'], preview.preview);
            }
            assert.equal(h.status.textContent, consent ? (add ? 'defenderAdded' : 'defenderRemoved') : 'defenderPartial');
            h.checkButtons(false);
        }
    });
}

test('Defender refresh reports a changed installation instead of reusing the verified status', async () => {
    const h = makeDefenderHarness({...preview, state: 'excluded'}, true, preview, {...preview, preview: 'changed'});
    await h.sandbox.loadDefenderStatus();
    await h.sandbox.changeDefender(true);
    assert.equal(h.status.textContent, 'defenderPartial');
    h.checkButtons(false);
});

test('Defender handles UAC cancellation, inactive service, verification and transport failures', async () => {
    for (const [reply, expected] of [[{cancelled: true}, 'defenderCancelled'], [{notActive: true}, 'defenderInactive'],
        [{error: 'denied'}, 'defenderFail'], [{ok: true, state: 'partial'}, 'defenderFail'], [new Error('offline'), 'defenderFail']]) {
        const h = makeDefenderHarness(reply);
        await h.sandbox.loadDefenderStatus();
        await h.sandbox.changeDefender(false);
        assert.equal(h.status.textContent, expected);
        h.checkButtons(!!reply.notActive);
    }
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
