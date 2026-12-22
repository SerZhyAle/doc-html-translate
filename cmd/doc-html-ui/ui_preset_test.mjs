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

function makeSelect(id, initialValue = '', options = []) {
    const el = {
        id,
        value: initialValue,
        dataset: {},
        options: options.map(v => ({value: v})),
        children: [],
        listeners: {},
        addEventListener(ev, fn) { (this.listeners[ev] ||= []).push(fn); },
        replaceChildren() { this.children = []; this.options = []; },
        appendChild(child) {
            this.children.push(child);
            if (child.tag === 'option') this.options.push(child);
            if (child.tag === 'optgroup') this.options.push(...child.children);
        },
    };
    return el;
}

function makeNode(tag) {
    return {
        tag,
        value: '',
        label: '',
        textContent: '',
        children: [],
        appendChild(c) { this.children.push(c); },
    };
}

function presetHarness(overrides = {}) {
    const radios = ['chrome', 'google', 'ollama', 'none'].map(v => ({
        name: 'engine',
        value: v,
        checked: v === 'chrome',
    }));
    const elements = {
        outputFolder: {id: 'outputFolder', value: 'C:\\Books\\Out'},
        srcLang: makeSelect('srcLang', 'en', ['en', 'ja', 'ru']),
        dstLang: makeSelect('dstLang', 'ru', ['ru', 'uk', 'en']),
        splitSize: {id: 'splitSize', value: '0'},
        tocDepth: {id: 'tocDepth', value: '0'},
        maxCost: {id: 'maxCost', value: ''},
        ollamaModel: {id: 'ollamaModel', value: 'qwen2.5:7b'},
        ollamaParallel: {id: 'ollamaParallel', value: '2'},
        ollamaCtx: {id: 'ollamaCtx', value: '8192'},
        chkSingle: {id: 'chkSingle', checked: true},
        chkNoOpen: {id: 'chkNoOpen', checked: false},
        chkForce: {id: 'chkForce', checked: false},
        chkVerbose: {id: 'chkVerbose', checked: false},
        chkOCR: {id: 'chkOCR', checked: false},
        ocrLang: makeSelect('ocrLang', '', ['', 'eng', 'jpn', 'rus']),
        presetSelect: makeSelect('presetSelect'),
        presetSummary: {id: 'presetSummary', textContent: ''},
        btnPresetSave: {id: 'btnPresetSave', disabled: false, addEventListener() {}},
        btnPresetUpdate: {id: 'btnPresetUpdate', disabled: true, addEventListener() {}},
        btnPresetRename: {id: 'btnPresetRename', disabled: true, addEventListener() {}},
        btnPresetDelete: {id: 'btnPresetDelete', disabled: true, addEventListener() {}},
    };
    const saves = [];
    const previews = [];
    let promptAnswer = null;
    let confirmAnswer = true;
    const confirmCalls = [];
    const docListeners = {};

    const dict = {
        presetFreeLocal: 'Free local reading',
        presetComicsOcr: 'Comics / scans with OCR',
        presetOllamaLocal: 'Local Ollama translation',
        presetCustom: 'Custom',
        presetGroupBuiltIn: 'Built-in',
        presetGroupSaved: 'Saved',
        engChrome: 'Chrome (free)',
        engGoogle: 'Google Cloud',
        engOllama: 'Ollama (local)',
        engNone: "Don't translate",
        presetSumOcrOn: 'OCR: {lang}',
        presetSumOcrAuto: 'auto',
        presetSumOcrOff: 'OCR: off',
        presetSumSingle: 'Single page',
        presetSumMulti: 'Multi-page',
        presetSumOpen: 'Open after',
        presetSumNoOpen: "Don't open",
        presetSumForce: 'Force rebuild',
        chkVerbose: 'Verbose log',
        presetSumSplit: 'Split size: {n} chars',
        presetSumTocDepth: 'TOC depth: {n}',
        presetSumMaxCost: 'Max cost: ${n}',
        presetErrEmpty: 'Enter a preset name.',
        presetErrDuplicate: 'A preset with this name already exists. Choose a different name.',
        confirmPresetDelete: 'Delete preset "{name}"?',
    };

    const ctx = vm.createContext({
        Date, Number, Set, Object, String, Array, Promise,
        el: id => elements[id],
        document: {
            createElement: tag => makeNode(tag),
            querySelectorAll: sel => sel === 'input[name="engine"]' ? radios : [],
            addEventListener(ev, fn) { (docListeners[ev] ||= []).push(fn); },
        },
        restoring: false,
        ocrCatalog: [{code: 'eng', installed: true}, {code: 'jpn', installed: true}],
        currentEngine: () => (radios.find(r => r.checked) || {value: 'chrome'}).value,
        ocrLangSetting: () => ({ocrLangChoice: elements.ocrLang.value}),
        t: (key, vars) => {
            let s = dict[key] || key;
            if (vars) for (const [k, v] of Object.entries(vars)) s = s.replace(`{${k}}`, v);
            return s;
        },
        syncEngineUI() {},
        syncOcrLangToSource() {},
        applyOcrWant() {},
        renderImageOcrBox() {},
        saveSettings: () => saves.push(true),
        updateCmdPreview: () => previews.push(true),
        promptDialog: async opts => {
            if (overrides.onPrompt) return overrides.onPrompt(opts);
            if (typeof promptAnswer === 'function') return promptAnswer(opts);
            return promptAnswer;
        },
        confirmDialog: async (msg, yesKey, kind, safe) => {
            confirmCalls.push({msg, yesKey, kind, safe});
            return confirmAnswer;
        },
    });

    const presetCode = section('// ── named conversion presets (D2HTML-0221)', '// ── end named conversion presets');
    vm.runInContext(presetCode, ctx);
    vm.runInContext('initPresetsAfterLoad();', ctx);

    return {
        ctx,
        elements,
        radios,
        saves,
        previews,
        confirmCalls,
        docListeners,
        setPromptAnswer: v => { promptAnswer = v; },
        setConfirmAnswer: v => { confirmAnswer = v; },
    };
}

test('built-in presets switch options and summary immediately without changing or showing output folder', () => {
    const h = presetHarness();
    assert.equal(h.elements.presetSelect.value, 'builtin:free-local');
    assert.match(h.elements.presetSummary.textContent, /Chrome \(free\).*OCR: off/);
    assert.doesNotMatch(h.elements.presetSummary.textContent, /Books\\Out|Output:/);
    assert.equal(h.elements.btnPresetDelete.disabled, true);
    assert.equal(h.elements.btnPresetRename.disabled, true);

    vm.runInContext("selectPreset('builtin:comics-ocr');", h.ctx);
    assert.equal(h.elements.chkOCR.checked, true);
    assert.equal(h.elements.outputFolder.value, 'C:\\Books\\Out');
    assert.match(h.elements.presetSummary.textContent, /OCR: auto/);
    assert.doesNotMatch(h.elements.presetSummary.textContent, /Books\\Out|Output:/);
    assert.equal(h.elements.btnPresetDelete.disabled, true);

    vm.runInContext("selectPreset('builtin:ollama-local');", h.ctx);
    assert.equal(h.radios.find(r => r.value === 'ollama').checked, true);
    assert.equal(h.elements.chkOCR.checked, false);
    assert.equal(h.elements.ollamaModel.value, 'qwen2.5:7b');
    assert.equal(h.elements.outputFolder.value, 'C:\\Books\\Out');
    assert.match(h.elements.presetSummary.textContent, /Ollama \(local\) \(en -> ru, qwen2\.5:7b\)/);
    assert.doesNotMatch(h.elements.presetSummary.textContent, /Books\\Out|Output:/);
});

test('manual tweaks switch to Custom while output folder changes keep active preset and summary', () => {
    const h = presetHarness();
    assert.equal(h.elements.presetSelect.value, 'builtin:free-local');
    const summaryBefore = h.elements.presetSummary.textContent;

    // Output folder change neither switches preset to Custom nor alters summary.
    h.elements.outputFolder.value = 'D:\\Converted';
    for (const fn of h.docListeners.change) fn({target: h.elements.outputFolder});
    for (const fn of h.docListeners.input) fn({target: h.elements.outputFolder});
    assert.equal(h.elements.presetSelect.value, 'builtin:free-local');
    assert.equal(h.elements.presetSummary.textContent, summaryBefore);
    assert.doesNotMatch(h.elements.presetSummary.textContent, /Converted|Output:/);

    // Tweaking OCR switches to Custom.
    h.elements.chkOCR.checked = true;
    h.elements.ocrLang.value = 'jpn';
    for (const fn of h.docListeners.change) fn({target: h.elements.ocrLang});
    assert.equal(h.elements.presetSelect.value, '__custom__');
    assert.match(h.elements.presetSummary.textContent, /OCR: jpn/);
});

test('summary omits default and invalid numeric options and shows non-default stored values', () => {
    const h = presetHarness();
    assert.doesNotMatch(h.elements.presetSummary.textContent, /Split size:|TOC depth:|Max cost:|Verbose log/);

    h.elements.splitSize.value = '-5';
    h.elements.tocDepth.value = 'abc';
    h.elements.maxCost.value = '0';
    for (const fn of h.docListeners.input) fn({target: h.elements.splitSize});
    assert.doesNotMatch(h.elements.presetSummary.textContent, /Split size:|TOC depth:|Max cost:/);

    // Sparse built-in preset does not pin splitSize/tocDepth, so editing them keeps the match and updates summary.
    h.elements.splitSize.value = '50000';
    h.elements.tocDepth.value = '2';
    h.elements.maxCost.value = '2.5';
    h.elements.chkVerbose.checked = true;
    for (const fn of h.docListeners.input) fn({target: h.elements.splitSize});
    assert.equal(h.elements.presetSelect.value, 'builtin:free-local');
    assert.match(h.elements.presetSummary.textContent, /Verbose log/);
    assert.match(h.elements.presetSummary.textContent, /Split size: 50000 chars/);
    assert.match(h.elements.presetSummary.textContent, /TOC depth: 2/);
    assert.match(h.elements.presetSummary.textContent, /Max cost: \$2\.5/);

    for (const fn of h.docListeners.change) fn({target: h.elements.tocDepth});
    assert.match(h.elements.presetSummary.textContent, /TOC depth: 2/);
});

test('save and restore round-trip custom splitSize and tocDepth in summary and trigger Custom on edit', async () => {
    const h = presetHarness();
    h.elements.splitSize.value = '40000';
    h.elements.tocDepth.value = '3';
    h.elements.outputFolder.value = 'E:\\NeverShown';
    h.setPromptAnswer('Long chapters');
    await vm.runInContext('savePresetAs()', h.ctx);

    const savedList = vm.runInContext('userPresets', h.ctx);
    assert.equal(savedList[0].opts.splitSize, '40000');
    assert.equal(savedList[0].opts.tocDepth, '3');
    assert.match(h.elements.presetSummary.textContent, /Split size: 40000 chars/);
    assert.match(h.elements.presetSummary.textContent, /TOC depth: 3/);
    assert.doesNotMatch(h.elements.presetSummary.textContent, /NeverShown|Output:/);

    // Saved preset pins splitSize/tocDepth, so tweaking either switches to Custom and enables Update.
    h.elements.splitSize.value = '60000';
    for (const fn of h.docListeners.change) fn({target: h.elements.splitSize});
    assert.equal(h.elements.presetSelect.value, '__custom__');
    assert.equal(h.elements.btnPresetUpdate.disabled, false);
    assert.match(h.elements.presetSummary.textContent, /Split size: 60000 chars/);

    const h2 = presetHarness();
    h2.elements.outputFolder.value = 'Z:\\OtherOut';
    const serialized = JSON.parse(JSON.stringify({activePreset: savedList[0].id, presets: savedList}));
    vm.runInContext(`restorePresetsFromSettings(${JSON.stringify(serialized)});`, h2.ctx);
    vm.runInContext(`selectPreset(${JSON.stringify(serialized.activePreset)});`, h2.ctx);
    assert.equal(h2.elements.splitSize.value, '40000');
    assert.equal(h2.elements.tocDepth.value, '3');
    assert.equal(h2.elements.outputFolder.value, 'Z:\\OtherOut');
    assert.match(h2.elements.presetSummary.textContent, /Split size: 40000 chars - TOC depth: 3/);
    assert.doesNotMatch(h2.elements.presetSummary.textContent, /OtherOut|NeverShown|Output:/);
});

test('save, persist/restore round-trip, update, rename, delete, and name validation', async () => {
    const h = presetHarness();

    // Configure Google + OCR jpn + Force rebuild, save as "Japanese manga".
    h.radios.forEach(r => { r.checked = r.value === 'google'; });
    h.elements.srcLang.value = 'ja';
    h.elements.dstLang.value = 'en';
    h.elements.chkOCR.checked = true;
    h.elements.ocrLang.value = 'jpn';
    h.elements.chkForce.checked = true;
    h.elements.outputFolder.value = 'E:\\SecretOutput';

    h.setPromptAnswer('Japanese manga');
    await vm.runInContext('savePresetAs()', h.ctx);

    const savedList = vm.runInContext('userPresets', h.ctx);
    assert.equal(savedList.length, 1);
    assert.equal(savedList[0].name, 'Japanese manga');
    assert.equal(savedList[0].opts.engine, 'google');
    assert.equal(savedList[0].opts.ocrLangChoice, 'jpn');
    assert.equal(savedList[0].opts.force, true);
    assert.equal('output' in savedList[0].opts, false, 'output folder must never be saved in a preset');
    assert.equal('googleKey' in savedList[0].opts, false, 'googleKey must never be saved in a preset');
    assert.equal(h.elements.btnPresetRename.disabled, false);
    assert.equal(h.elements.btnPresetDelete.disabled, false);

    // Validation rejects empty and duplicate names (case-insensitive, built-in and saved).
    assert.equal(vm.runInContext("validatePresetName('   ', '')", h.ctx), 'Enter a preset name.');
    assert.equal(vm.runInContext("validatePresetName('japanese manga', '')", h.ctx), 'A preset with this name already exists. Choose a different name.');
    assert.equal(vm.runInContext("validatePresetName('Free local reading', '')", h.ctx), 'A preset with this name already exists. Choose a different name.');
    assert.equal(vm.runInContext(`validatePresetName('Japanese manga', '${savedList[0].id}')`, h.ctx), '');

    // Tweak an option -> Custom, Update button becomes enabled -> Update updates preset in place.
    h.elements.chkNoOpen.checked = true;
    for (const fn of h.docListeners.change) fn({target: h.elements.chkNoOpen});
    assert.equal(h.elements.presetSelect.value, '__custom__');
    assert.equal(h.elements.btnPresetUpdate.disabled, false);
    vm.runInContext('updateActivePreset();', h.ctx);
    assert.equal(h.elements.presetSelect.value, savedList[0].id);
    assert.equal(savedList[0].opts.noOpen, true);

    // Rename user preset.
    h.setPromptAnswer('JP Manga Google');
    await vm.runInContext('renameActivePreset()', h.ctx);
    assert.equal(savedList[0].name, 'JP Manga Google');

    // Simulate reload into a fresh window with a DIFFERENT output folder.
    const serialized = JSON.parse(JSON.stringify({
        activePreset: vm.runInContext('activePresetId', h.ctx),
        presets: savedList,
    }));
    const h2 = presetHarness();
    h2.elements.outputFolder.value = 'Z:\\GlobalOut';
    vm.runInContext(`restorePresetsFromSettings(${JSON.stringify(serialized)});`, h2.ctx);
    vm.runInContext(`selectPreset(${JSON.stringify(serialized.activePreset)});`, h2.ctx);
    assert.equal(h2.radios.find(r => r.value === 'google').checked, true);
    assert.equal(h2.elements.ocrLang.value, 'jpn');
    assert.equal(h2.elements.chkNoOpen.checked, true);
    assert.equal(h2.elements.outputFolder.value, 'Z:\\GlobalOut', 'restoring a preset must keep global output folder');

    // Delete uses destructive confirmation with safe=true.
    h2.setConfirmAnswer(true);
    await vm.runInContext('deleteActivePreset()', h2.ctx);
    assert.equal(h2.confirmCalls.length, 1);
    assert.equal(h2.confirmCalls[0].kind, 'danger');
    assert.equal(h2.confirmCalls[0].safe, true);
    assert.equal(vm.runInContext('userPresets.length', h2.ctx), 0);
});

test('running queue freezes options at start even when preset changes mid-queue', async () => {
    const startedCfgs = [];
    let currentEngineVal = 'chrome';
    let currentOcrVal = false;
    let firstItemStarted;
    const firstItemGate = new Promise(r => { firstItemStarted = r; });
    let releaseFirstItem;
    const firstItemDone = new Promise(r => { releaseFirstItem = r; });

    const queue = [
        {input: 'a.epub', name: 'a.epub', state: 'pending'},
        {input: 'b.epub', name: 'b.epub', state: 'pending'},
    ];
    const elements = {
        conversionProgress: {style: {}},
        logArea: {textContent: ''},
        queueConcurrency: {value: '1'},
    };
    const ctx = vm.createContext({
        Object, Math, parseInt, Promise,
        queue,
        queueBusy: false,
        runAbort: null,
        runInFlight: false,
        queueCancelAll: false,
        queueSecret: null,
        el: id => elements[id],
        document: {getElementById: id => elements[id]},
        setQueueControls() {},
        renderQueue() {},
        rememberRecent() {},
        makeLogAppender: () => () => {},
        t: key => key,
        summaryCounts: () => ({}),
        queueSucceeded: () => false,
        closeAfterSuccess: async () => {},
        itemStateText: () => 'done',
        classifyQueueFailure: () => null,
        fetchReadiness: async () => ({state: 'ready'}),
        api: async () => ({json: async () => ({exists: false})}),
        collectRunConfig: () => ({
            input: '',
            output: 'C:\\Out',
            google: currentEngineVal === 'google',
            ollama: currentEngineVal === 'ollama',
            ocr: currentOcrVal,
        }),
        streamRun: async cfg => {
            startedCfgs.push(Object.assign({}, cfg));
            if (cfg.input === 'a.epub') {
                firstItemStarted();
                await firstItemDone;
            }
            return {end: {state: 'done'}, warning: false, logLines: []};
        },
    });

    const queueCode = section('function makeItemConfig(it, baseCfg)', '// cancelOneItem stops');
    vm.runInContext(queueCode, ctx);

    const runPromise = vm.runInContext('runQueue()', ctx);
    await firstItemGate;

    // Simulate switching preset mid-queue to Ollama + OCR.
    currentEngineVal = 'ollama';
    currentOcrVal = true;

    releaseFirstItem();
    await runPromise;

    assert.equal(startedCfgs.length, 2);
    assert.equal(startedCfgs[0].ollama, false);
    assert.equal(startedCfgs[0].ocr, false);
    assert.equal(startedCfgs[1].ollama, false, 'second item must keep queue-start options');
    assert.equal(startedCfgs[1].ocr, false, 'second item must keep queue-start OCR option');
});

test('preset summary shows automatic OCR for comics and standalone images even when chkOCR is unchecked', () => {
    const h = presetHarness();
    h.elements.inputFile = {id: 'inputFile', value: ''};
    h.ctx.queue = [];
    const imgDetectCode = section('const IMAGE_COMIC_EXTS =', 'function currentOcrLangValue()');
    vm.runInContext(imgDetectCode, h.ctx);

    // Non-image book with chkOCR unchecked -> OCR: off.
    h.elements.chkOCR.checked = false;
    h.elements.inputFile.value = 'C:\\Books\\novel.epub';
    vm.runInContext('renderPresetSummary();', h.ctx);
    assert(h.elements.presetSummary.textContent.includes('OCR: off'), h.elements.presetSummary.textContent);

    // Comic archive with chkOCR unchecked -> OCR: auto (never OCR: off).
    h.elements.inputFile.value = 'C:\\Comics\\nyoka-comic-3pages.cbz';
    vm.runInContext('renderPresetSummary();', h.ctx);
    assert(h.elements.presetSummary.textContent.includes('OCR: auto'), h.elements.presetSummary.textContent);
    assert(!h.elements.presetSummary.textContent.includes('OCR: off'), h.elements.presetSummary.textContent);

    // Standalone image with explicit OCR language -> OCR: jpn.
    h.elements.inputFile.value = 'C:\\Images\\nyoka-page.png';
    h.elements.ocrLang.value = 'jpn';
    vm.runInContext('renderPresetSummary();', h.ctx);
    assert(h.elements.presetSummary.textContent.includes('OCR: jpn'), h.elements.presetSummary.textContent);

    // Switching back to EPUB restores OCR: off.
    h.elements.inputFile.value = 'C:\\Books\\novel.epub';
    vm.runInContext('renderPresetSummary();', h.ctx);
    assert(h.elements.presetSummary.textContent.includes('OCR: off'), h.elements.presetSummary.textContent);
});
