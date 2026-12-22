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

function makeElement(id, extra = {}) {
    return {
        id,
        value: '',
        textContent: '',
        title: '',
        style: {display: ''},
        children: [],
        classList: {
            set: new Set(),
            add(c) { this.set.add(c); },
            remove(c) { this.set.delete(c); },
            contains(c) { return this.set.has(c); },
        },
        replaceChildren() { this.children = []; },
        appendChild(ch) { this.children.push(ch); return ch; },
        addEventListener() {},
        ...extra,
    };
}

function makeHarness({outputStatusResp = {exists: false, paramsChanged: false}} = {}) {
    const elements = {
        inputFile: makeElement('inputFile'),
        outputFolder: makeElement('outputFolder'),
        dropName: makeElement('dropName'),
        dropEmpty: makeElement('dropEmpty'),
        dropFilled: makeElement('dropFilled', {style: {display: 'none'}}),
        dropZone: makeElement('dropZone'),
        dropStatus: makeElement('dropStatus'),
        conversionProgress: makeElement('conversionProgress', {style: {display: 'none'}}),
        progressStage: makeElement('progressStage'),
        progressCount: makeElement('progressCount'),
        prevResultHint: makeElement('prevResultHint', {style: {display: 'none'}}),
        prevResultText: makeElement('prevResultText'),
        prevResultDir: makeElement('prevResultDir'),
        prevDirRow: makeElement('prevDirRow'),
        prevUnencryptedNotice: makeElement('prevUnencryptedNotice', {style: {display: 'none'}}),
        recentSection: makeElement('recentSection', {style: {display: 'none'}}),
        recentList: makeElement('recentList'),
        btnRecentClear: makeElement('btnRecentClear'),
        btnQueueClear: makeElement('btnQueueClear'),
    };
    let saveCalls = 0;
    const statusCalls = [];
    let currentOutputResp = outputStatusResp;
    const sandbox = {
        setTimeout(fn) { return fn; },
        clearTimeout() {},
        restoring: false,
        runInFlight: false,
        runAbort: null,
        progressCountData: null,
        queue: [],
        queueSeq: 0,
        queueBusy: false,
        document: {
            getElementById(id) { return elements[id] || null; },
            addEventListener() {},
            createElement(tag) {
                return makeElement(tag);
            },
        },
        el(id) { return elements[id] || null; },
        t(key) { return key; },
        syncImageOcrVisibility() {},
        updateCmdPreview() {},
        renderQueue() {},
        renderProgressCount() { elements.progressCount.textContent = sandbox.progressCountData ? 'count' : ''; },
        setStatus(id, key) {
            statusCalls.push({id, key});
            if (elements[id]) elements[id].textContent = key;
        },
        showPage() {},
        saveSettings() { saveCalls++; },
        collectRunConfig() {
            return {input: elements.inputFile.value, output: elements.outputFolder.value};
        },
        async api(path) {
            if (path === '/api/output-status') {
                return {json: async () => currentOutputResp};
            }
            throw new Error(`unexpected api call: ${path}`);
        },
    };

    const inputSrc = section('function setInputPath(p) {', '// ── drag & drop into the window');
    const prevSrc = section('let outputStatus = {exists: false, paramsChanged: false};', '// Open the finished result:');
    const pickSrc = section('function addPickedPaths(paths) {', 'el(\'btnQueueClear\')');
    const recentSrc = section('const RECENT_MAX = 8;', '// The page cannot stat a path');

    vm.runInNewContext(
        `${inputSrc}\n${prevSrc}\n${pickSrc}\n${recentSrc}\n` +
        `this.getRecentDocs = () => recentDocs;\n` +
        `this.setFreshResult = (v) => { freshResult = v; };\n`,
        sandbox,
    );
    return {
        elements,
        sandbox,
        getRecentDocs: () => Array.from(sandbox.getRecentDocs()),
        getSaveCalls: () => saveCalls,
        setOutputResp: (r) => { currentOutputResp = r; },
    };
}

test('picking a first file does not add it to Recent or show recentSection', () => {
    const {elements, sandbox, getRecentDocs, getSaveCalls} = makeHarness();
    sandbox.addPickedPaths(['C:\\Books\\first.epub']);
    assert.equal(elements.inputFile.value, 'C:\\Books\\first.epub');
    assert.deepEqual(getRecentDocs(), []);
    assert.equal(elements.recentSection.style.display, 'none');
    assert.equal(getSaveCalls(), 0);
});

test('opening files via association does not add them to Recent before conversion', () => {
    const {elements, sandbox, getRecentDocs} = makeHarness();
    sandbox.receiveOpenPaths(['C:\\Books\\a.epub']);
    assert.deepEqual(getRecentDocs(), []);
    assert.equal(elements.recentSection.style.display, 'none');
    sandbox.receiveOpenPaths(['C:\\Books\\b.epub']);
    assert.deepEqual(getRecentDocs(), []);
    assert.equal(sandbox.queue.length, 2);
});

test('sole recent file matching selected input stays hidden until another file or empty input', () => {
    const {elements, sandbox, getRecentDocs} = makeHarness();
    sandbox.setInputPath('C:\\Books\\first.epub');
    sandbox.rememberRecent(['C:\\Books\\first.epub']);
    assert.deepEqual(getRecentDocs(), ['C:\\Books\\first.epub']);
    assert.equal(elements.recentSection.style.display, 'none');
    assert.equal(elements.recentList.children.length, 0);

    // Switching to another file reveals the previous converted file in Recent.
    sandbox.setInputPath('C:\\Books\\second.epub');
    assert.equal(elements.recentSection.style.display, '');
    assert.equal(elements.recentList.children.length, 1);

    // Converting the second file makes 2 entries, so Recent stays visible.
    sandbox.rememberRecent(['C:\\Books\\second.epub']);
    assert.equal(elements.recentSection.style.display, '');
    assert.equal(elements.recentList.children.length, 2);
});

test('fresh conversion hides prevResultText while keeping prevResultHint and output path visible', async () => {
    const {elements, sandbox, setOutputResp} = makeHarness();
    sandbox.setInputPath('C:\\Books\\first.epub');
    setOutputResp({exists: true, paramsChanged: false, outputDir: 'C:\\Books\\first'});

    // Simulate fresh non-reused conversion completion.
    sandbox.setFreshResult(true);
    await sandbox.checkOutputStatus();
    assert.equal(elements.prevResultHint.style.display, '');
    assert.equal(elements.prevResultText.style.display, 'none');
    assert.equal(elements.prevResultDir.textContent, 'C:\\Books\\first');
    assert.equal(elements.prevDirRow.style.display, '');

    // Re-selecting the file resets freshResult and shows "already exists".
    sandbox.setInputPath('C:\\Books\\first.epub');
    await sandbox.checkOutputStatus();
    assert.equal(elements.prevResultHint.style.display, '');
    assert.equal(elements.prevResultText.style.display, '');
});

test('reused run or option change keeps prevResultText visible', async () => {
    const {elements, sandbox, setOutputResp} = makeHarness();
    sandbox.setInputPath('C:\\Books\\first.epub');
    setOutputResp({exists: true, paramsChanged: false, outputDir: 'C:\\Books\\first'});

    // Reused run: freshResult stays false.
    sandbox.setFreshResult(false);
    await sandbox.checkOutputStatus();
    assert.equal(elements.prevResultHint.style.display, '');
    assert.equal(elements.prevResultText.style.display, '');

    // Fresh run, then user changes an option (triggers scheduleOutputStatus).
    sandbox.setFreshResult(true);
    await sandbox.checkOutputStatus();
    assert.equal(elements.prevResultText.style.display, 'none');
    sandbox.scheduleOutputStatus();
    await sandbox.checkOutputStatus();
    assert.equal(elements.prevResultText.style.display, '');
});

test('prevUnencryptedNotice appears only when a converted result exists for a .fd-sec input', async () => {
    const {elements, sandbox, setOutputResp} = makeHarness();

    // Regular EPUB with existing output: notice stays hidden.
    sandbox.setInputPath('C:\\Books\\book.epub');
    setOutputResp({exists: true, paramsChanged: false, outputDir: 'C:\\Books\\book'});
    await sandbox.checkOutputStatus();
    assert.equal(elements.prevResultHint.style.display, '');
    assert.equal(elements.prevUnencryptedNotice.style.display, 'none');

    // Secret .fd-sec file with existing output (both fresh and prior): notice is visible.
    sandbox.setInputPath('C:\\Vault\\diary.fd-sec');
    setOutputResp({exists: true, paramsChanged: false, outputDir: 'C:\\Vault\\diary'});
    sandbox.setFreshResult(true);
    await sandbox.checkOutputStatus();
    assert.equal(elements.prevResultHint.style.display, '');
    assert.equal(elements.prevUnencryptedNotice.style.display, '');

    // Uppercase extension is also recognized.
    sandbox.setInputPath('C:\\Vault\\NOTES.FD-SEC');
    await sandbox.checkOutputStatus();
    assert.equal(elements.prevUnencryptedNotice.style.display, '');

    // Once deleted (exists: false), notice hides.
    setOutputResp({exists: false, paramsChanged: false});
    await sandbox.checkOutputStatus();
    assert.equal(elements.prevResultHint.style.display, 'none');
    assert.equal(elements.prevUnencryptedNotice.style.display, 'none');
});

test('selecting a new file clears stale Conversion complete status when idle', () => {
    const {elements, sandbox} = makeHarness();
    sandbox.setInputPath('C:\\Images\\nyoka-page.png');

    // Simulate a finished conversion leaving Conversion complete. visible.
    elements.conversionProgress.style.display = '';
    elements.progressStage.textContent = 'progressDone';
    elements.progressCount.textContent = '1 / 1';
    sandbox.progressCountData = {done: 1, total: 1, stage: 'recognizing'};

    // Picking a new file clears and hides conversionProgress.
    sandbox.setInputPath('C:\\Images\\sample.jxl');
    assert.equal(elements.conversionProgress.style.display, 'none');
    assert.equal(elements.progressStage.textContent, '');
    assert.equal(elements.progressCount.textContent, '');
    assert.equal(sandbox.progressCountData, null);

    // While a conversion is in flight, previewing a file does not hide live progress.
    sandbox.runInFlight = true;
    elements.conversionProgress.style.display = '';
    elements.progressStage.textContent = 'progressConverting';
    sandbox.setInputPath('C:\\Images\\another.png');
    assert.equal(elements.conversionProgress.style.display, '');
    assert.equal(elements.progressStage.textContent, 'progressConverting');
});

test('unrelated input and change events keep freshResult suppressed while output-affecting controls reset it', async () => {
    const {elements, sandbox, setOutputResp} = makeHarness();
    sandbox.setInputPath('C:\\Books\\sample.txt');
    setOutputResp({exists: true, paramsChanged: false, outputDir: 'C:\\Books\\sample'});

    sandbox.setFreshResult(true);
    await sandbox.checkOutputStatus();
    assert.equal(elements.prevResultText.style.display, 'none');

    // Unrelated controls (including Google key input and Show toggle) keep suppression intact.
    for (const target of [
        {id: 'googleKey'},
        {id: 'chkRevealKey'},
        {id: 'themeSwitch'},
        {id: 'maxCost'},
        {id: 'chkNoOpen'},
    ]) {
        sandbox.scheduleOutputStatus({target});
    }
    await sandbox.checkOutputStatus();
    assert.equal(elements.prevResultText.style.display, 'none');

    // Output-affecting controls (including engine radios, presets, and #imageOcrBox) reset freshResult.
    const relevantTargets = [
        {id: 'inputFile'},
        {id: 'outputFolder'},
        {id: 'presetSelect'},
        {id: 'srcLang'},
        {id: 'dstLang'},
        {id: 'ollamaModel'},
        {id: 'chkOCR'},
        {id: 'ocrLang'},
        {id: 'chkSingle'},
        {id: 'splitSize'},
        {id: 'tocDepth'},
        {name: 'engine'},
        {id: '', closest: (sel) => sel === '#imageOcrBox' ? {} : null},
    ];
    for (const target of relevantTargets) {
        sandbox.setFreshResult(true);
        await sandbox.checkOutputStatus();
        assert.equal(elements.prevResultText.style.display, 'none');
        sandbox.scheduleOutputStatus({target});
        await sandbox.checkOutputStatus();
        assert.equal(elements.prevResultText.style.display, '', `expected reset for ${target.id || target.name || 'imageOcrBox'}`);
    }
});

test('typing into googleKey clears only the empty-save error status', async () => {
    const listeners = {};
    const googleKey = makeElement('googleKey', {
        addEventListener(type, fn) { (listeners[type] ||= []).push(fn); },
    });
    const googleKeyStatus = makeElement('googleKeyStatus', {className: 'hint'});
    googleKeyStatus.classList = {
        contains(c) { return (googleKeyStatus.className || '').split(/\s+/).filter(Boolean).includes(c); },
    };
    const sandbox = {
        I18N: {
            en: {
                googleKeyEnterFirst: 'Enter a key before saving.',
                googleKeyNone: 'No key saved yet.',
                googleKeyUnusable: 'Saved key cannot be opened.',
            },
        },
        currentLang: 'en',
        el(id) {
            if (id === 'googleKey') return googleKey;
            if (id === 'googleKeyStatus') return googleKeyStatus;
            return null;
        },
        document: {
            getElementById(id) {
                if (id === 'googleKey') return googleKey;
                if (id === 'googleKeyStatus') return googleKeyStatus;
                return null;
            },
        },
        scheduleReadiness() {},
        serviceGone() {},
        api: async () => ({ok: true, json: async () => ({exists: true})}),
    };
    const tSrc = section('function t(key, params)', '// Dynamic status lines');
    const statusSrc = section('const liveStatus = {};', '// ── guide links');
    const saveSrc = section('async function saveGoogleKey() {', '// ── Windows integration');
    vm.runInNewContext(`${tSrc}\n${statusSrc}\n${saveSrc}\nthis.getStatus = () => liveStatus['googleKeyStatus'];\n`, sandbox);

    assert.ok(listeners.input && listeners.input.length === 1, 'googleKey input listener must be registered');

    // Empty save shows red error; typing clears text, .fail class, and records empty liveStatus key.
    await sandbox.saveGoogleKey();
    assert.equal(googleKeyStatus.textContent, 'Enter a key before saving.');
    assert.equal(googleKeyStatus.className, 'hint fail');
    googleKey.value = 'A';
    for (const fn of listeners.input) fn({target: googleKey});
    assert.equal(googleKeyStatus.textContent, '');
    assert.equal(googleKeyStatus.className, 'hint');
    assert.equal(sandbox.getStatus().key, '');

    // Non-empty-save statuses remain visible while typing.
    sandbox.setStatus('googleKeyStatus', 'googleKeyNone', null, 'warn');
    for (const fn of listeners.input) fn({target: googleKey});
    assert.equal(googleKeyStatus.textContent, 'No key saved yet.');
    assert.equal(googleKeyStatus.className, 'hint warn');

    sandbox.setStatus('googleKeyStatus', 'googleKeyUnusable', null, 'fail');
    for (const fn of listeners.input) fn({target: googleKey});
    assert.equal(googleKeyStatus.textContent, 'Saved key cannot be opened.');
    assert.equal(googleKeyStatus.className, 'hint fail');
});

test('reserveStacks resets runStack minWidth before remeasuring so Convert shrinks after Large/Touch', () => {
    let runNaturalWidth = 380;
    let cancelNaturalWidth = 310;
    const runStack = {
        style: {minWidth: ''},
        children: [],
    };
    const makeBtn = (getNatural) => ({
        style: {display: '', minWidth: ''},
        getBoundingClientRect() {
            const floor = parseFloat(runStack.style.minWidth) || 0;
            return {width: Math.max(getNatural(), floor)};
        },
    });
    const btnRun = makeBtn(() => runNaturalWidth);
    const btnCancel = makeBtn(() => cancelNaturalWidth);
    btnCancel.style.display = 'none';
    runStack.children = [btnRun, btnCancel];

    const pageConvert = {hidden: false};
    const pageOcr = {hidden: true};
    const sandbox = {
        el(id) {
            if (id === 'runStack') return runStack;
            if (id === 'page-convert') return pageConvert;
            if (id === 'page-ocr') return pageOcr;
            return null;
        },
        t(key) { return key; },
    };
    const src = section('function reserveStacks() {', '// ── pages: the rail and the pane');
    vm.runInNewContext(src, sandbox);

    // First measurement at Large + Touch reserves 380px.
    sandbox.reserveStacks();
    assert.equal(runStack.style.minWidth, '380px');
    assert.equal(btnRun.style.display, '');
    assert.equal(btnCancel.style.display, 'none');

    // Returning to ordinary pointer or shorter locale shrinks the stack to the new widest state.
    runNaturalWidth = 168;
    cancelNaturalWidth = 142;
    sandbox.reserveStacks();
    assert.equal(runStack.style.minWidth, '168px');
    assert.equal(btnRun.style.display, '');
    assert.equal(btnCancel.style.display, 'none');
});
