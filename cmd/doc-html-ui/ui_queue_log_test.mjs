import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {test} from 'node:test';
import vm from 'node:vm';

const page = readFileSync(new URL('./ui.html', import.meta.url), 'utf8');
const i18nSrc = readFileSync(new URL('./i18n.js', import.meta.url), 'utf8');

function section(start, end) {
    const a = page.indexOf(start);
    const b = page.indexOf(end, a);
    assert(a >= 0 && b > a, `missing page section ${start}`);
    return page.slice(a, b);
}

function makeLogElement() {
    const entries = [];
    const node = {
        scrollHeight: 0,
        scrollTop: 0,
        clientHeight: 100,
        entries,
        get textContent() {
            return entries.map(e => e.text).join('');
        },
        set textContent(v) {
            entries.length = 0;
            if (v) entries.push({text: String(v), cls: ''});
        },
        appendChild(child) {
            entries.push({text: child.textContent, cls: child.className || ''});
        },
    };
    return node;
}

function makeQueueHarness({lang = 'en', readinessByInput = {}, streamResults = {}} = {}) {
    const logArea = makeLogElement();
    const listeners = new Map();
    const makeBtn = (id) => ({
        id,
        disabled: false,
        style: {display: ''},
        addEventListener(type, fn) { listeners.set(`${id}:${type}`, fn); },
    });
    const elements = {
        logArea,
        conversionProgress: {style: {display: ''}},
        queueConcurrency: {value: '1'},
        btnCancelQueue: makeBtn('btnCancelQueue'),
        btnRetryFailed: makeBtn('btnRetryFailed'),
    };
    const streamed = [];
    const sandbox = {
        console,
        Promise,
        currentLang: lang,
        queue: [],
        queueBusy: false,
        queueCancelAll: false,
        queueSecret: null,
        runAbort: null,
        runInFlight: false,
        QUEUE_RETRY_STATES: ['failed', 'blocked', 'cancelled'],
        document: {
            getElementById(id) { return elements[id] || null; },
            createElement() { return {className: '', textContent: ''}; },
            createTextNode(text) { return {textContent: text}; },
        },
        el(id) { return elements[id] || null; },
        setQueueControls() {},
        renderQueue() {},
        rememberRecent() {},
        collectRunConfig() { return {input: '', output: '', google: false, ollama: false}; },
        async fetchReadiness(cfg) {
            return readinessByInput[cfg.input] || {state: 'ready', issues: []};
        },
        async api(path) {
            if (path === '/api/output-status') {
                return {ok: true, json: async () => ({exists: false, paramsChanged: false})};
            }
            return {ok: true, json: async () => ({})};
        },
        async streamRun(cfg, hooks) {
            streamed.push(cfg.input);
            hooks.onLog('[1/4] Extracting..\n');
            return streamResults[cfg.input] || {end: {state: 'done'}, warning: false, reused: false, refused: false, logLines: []};
        },
        queueSucceeded() { return false; },
        async closeAfterSuccess() {},
        async confirmDialog() { return true; },
    };

    const i18nBody = i18nSrc + '\n';
    const tFn = section('function t(key, params)', '// Dynamic status lines');
    const readinessHelpers = section('const READINESS_ISSUE_KEYS', 'function renderReadiness(');
    const logAppender = section('function makeLogAppender(log)', '// streamRun starts one conversion');
    const stateHelpers = section('function itemStateText(it)', '// setQueueControls matches');
    const queueCore = section('function makeItemConfig(it, baseCfg)', '// openQueueResult opens');

    vm.runInNewContext(
        `${i18nBody}\n${tFn}\n${readinessHelpers}\n${logAppender}\n${stateHelpers}\n${queueCore}\nthis.READINESS_ISSUE_KEYS = READINESS_ISSUE_KEYS;`,
        sandbox,
    );
    return {sandbox, logArea, streamed, listeners};
}

test('unsupportedFormat readiness key and CLI failure classifier resolve in en and ru', () => {
    for (const [lang, wantReadiness, wantFail] of [
        ['en', 'Unsupported file format (.docx).', 'queueFailUnsupported'],
        ['ru', 'Формат файла не поддерживается (.docx).', 'queueFailUnsupported'],
    ]) {
        const {sandbox} = makeQueueHarness({lang});
        assert.equal(sandbox.READINESS_ISSUE_KEYS.unsupportedFormat, 'readinessUnsupportedFormat');
        const msg = sandbox.readinessIssueText({code: 'unsupportedFormat', level: 'action', detail: '.docx'});
        assert.ok(msg.includes(wantReadiness), `lang=${lang} got ${msg}`);

        const cls1 = sandbox.classifyQueueFailure(['Error: unsupported format ".docx" for 05-unsupported.docx - refusing to convert it as plain text']);
        assert.equal(cls1.code, 'unsupportedFormat');
        assert.equal(cls1.textKey, wantFail);
        const cls2 = sandbox.classifyQueueFailure(['report.dat looks like a ZIP archive - refusing to convert it into garbage']);
        assert.equal(cls2.code, 'unsupportedFormat');
        assert.equal(cls2.textKey, wantFail);
    }
});

test('outputPathTooLong readiness key, action, and CLI failure classifier resolve in en and ru', () => {
    for (const [lang, wantReadiness, sampleErr] of [
        ['en', '344 characters', 'Error: output path is too long for the browser (344 characters, limit 259) - choose a shorter folder in Output folder or with --folder'],
        ['ru', '344 символов', 'Error: путь вывода слишком длинный для браузера (344 символов, лимит 259) - выберите более короткую папку в поле «Папка вывода» или через -folder'],
    ]) {
        const {sandbox} = makeQueueHarness({lang});
        assert.equal(sandbox.READINESS_ISSUE_KEYS.outputPathTooLong, 'readinessOutputPathTooLong');
        const msg = sandbox.readinessIssueText({code: 'outputPathTooLong', level: 'action', detail: '344'});
        assert.ok(msg.includes(wantReadiness), `lang=${lang} got ${msg}`);
        const act = sandbox.readinessIssueAction({code: 'outputPathTooLong', level: 'action', detail: '344'});
        assert.ok(Array.isArray(act) && act[0] === 'readinessChooseOutput', `lang=${lang} missing action`);

        const cls = sandbox.classifyQueueFailure([sampleErr]);
        assert.equal(cls.code, 'outputPathTooLong');
        assert.equal(cls.textKey, 'queueFailOutputPathTooLong');
        assert.equal(cls.action, 'output');
    }
});

test('initial queue run and Retry failed log pre-flight-blocked items with header and reason', async () => {
    const readinessByInput = {
        'C:\\mix\\04-empty.epub': {state: 'action', issues: [{code: 'input', level: 'action', detail: ''}]},
        'C:\\mix\\05-unsupported.docx': {state: 'action', issues: [{code: 'unsupportedFormat', level: 'action', detail: '.docx'}]},
    };
    const {sandbox, logArea, streamed, listeners} = makeQueueHarness({lang: 'ru', readinessByInput});
    sandbox.queue = [
        {id: 1, input: 'C:\\mix\\01-book.epub', name: '01-book.epub', state: 'pending', cfg: null, issue: null, needsRebuild: false},
        {id: 2, input: 'C:\\mix\\02-report.pdf', name: '02-report.pdf', state: 'pending', cfg: null, issue: null, needsRebuild: false},
        {id: 3, input: 'C:\\mix\\03-notes.md', name: '03-notes.md', state: 'pending', cfg: null, issue: null, needsRebuild: false},
        {id: 4, input: 'C:\\mix\\04-empty.epub', name: '04-empty.epub', state: 'pending', cfg: null, issue: null, needsRebuild: false},
        {id: 5, input: 'C:\\mix\\05-unsupported.docx', name: '05-unsupported.docx', state: 'pending', cfg: null, issue: null, needsRebuild: false},
    ];

    await sandbox.runQueue();

    // Blocked items never enter streamRun, and both appear in #logArea with headers and reasons.
    assert.deepEqual(streamed, ['C:\\mix\\01-book.epub', 'C:\\mix\\02-report.pdf', 'C:\\mix\\03-notes.md']);
    assert.equal(sandbox.queue[3].state, 'blocked');
    assert.equal(sandbox.queue[4].state, 'blocked');

    const firstLog = logArea.textContent;
    assert.ok(firstLog.includes('--- 4/5 - 04-empty.epub ---'), `missing 04 header:\n${firstLog}`);
    assert.ok(firstLog.includes('Выберите существующий непустой файл.'), `missing 04 reason:\n${firstLog}`);
    assert.ok(firstLog.includes('--- 5/5 - 05-unsupported.docx ---'), `missing 05 header:\n${firstLog}`);
    assert.ok(firstLog.includes('Формат файла не поддерживается (.docx).'), `missing 05 reason:\n${firstLog}`);
    assert.ok(firstLog.includes('Очередь завершена: 3 готово, 2 с ошибкой, 0 отменено.'), `missing summary:\n${firstLog}`);

    // Retry failed clears #logArea and must still log both pre-flight-failed items before summary.
    const retryHandler = listeners.get('btnRetryFailed:click');
    assert.equal(typeof retryHandler, 'function');
    retryHandler();
    // Wait for the async runQueue kicked off by the click handler.
    while (sandbox.queueBusy) await new Promise(r => setImmediate(r));

    const retryLog = logArea.textContent;
    assert.equal(streamed.length, 3, 'Retry failed must not re-run already-done items');
    assert.ok(retryLog.includes('--- 4/5 - 04-empty.epub ---'), `retry missing 04 header:\n${retryLog}`);
    assert.ok(retryLog.includes('Выберите существующий непустой файл.'), `retry missing 04 reason:\n${retryLog}`);
    assert.ok(retryLog.includes('--- 5/5 - 05-unsupported.docx ---'), `retry missing 05 header:\n${retryLog}`);
    assert.ok(retryLog.includes('Формат файла не поддерживается (.docx).'), `retry missing 05 reason:\n${retryLog}`);
    assert.ok(retryLog.indexOf('--- 4/5 - 04-empty.epub ---') < retryLog.indexOf('Очередь завершена:'), 'blocked log must precede summary');
    assert.ok(logArea.entries.some(e => e.cls === 'log-err' && e.text.includes('.docx')), 'reason should use log-err styling');
});

test('queueWorker logs mid-queue item blocked on late prepareItem', async () => {
    const readinessByInput = {
        'C:\\mix\\late.zip': {state: 'action', issues: [{code: 'unsupportedFormat', level: 'action', detail: '.zip'}]},
    };
    const {sandbox, logArea} = makeQueueHarness({lang: 'en', readinessByInput});
    sandbox.queue = [
        {id: 1, input: 'C:\\mix\\late.zip', name: 'late.zip', state: 'pending', cfg: null, issue: null, needsRebuild: false},
    ];
    const log = sandbox.makeLogAppender(logArea);
    await sandbox.queueWorker(log, {input: '', output: '', google: false, ollama: false});

    assert.equal(sandbox.queue[0].state, 'blocked');
    const out = logArea.textContent;
    assert.ok(out.includes('--- 1/1 - late.zip ---'), `missing late header:\n${out}`);
    assert.ok(out.includes('Unsupported file format (.zip).'), `missing late reason:\n${out}`);
});
