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

function matchesSimple(el, sel) {
    if (!el || typeof el !== 'object') return false;
    sel = sel.trim();
    const parts = sel.split(/\s+/);
    if (parts.length > 1) {
        if (!matchesSimple(el, parts[parts.length - 1])) return false;
        let cur = el.parentNode;
        for (let i = parts.length - 2; i >= 0; i--) {
            while (cur && !matchesSimple(cur, parts[i])) cur = cur.parentNode;
            if (!cur) return false;
            cur = cur.parentNode;
        }
        return true;
    }
    const tagMatch = sel.match(/^([a-z0-9]+)/i);
    if (tagMatch && el.tagName !== tagMatch[1].toUpperCase()) return false;
    const attrMatches = [...sel.matchAll(/\[([^=\]]+)="([^"]*)"\]/g)];
    for (const [, k, v] of attrMatches) {
        if (k.startsWith('data-')) {
            const dk = k.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase());
            if (String(el.dataset[dk]) !== v && el.getAttribute(k) !== v) return false;
        } else if (el.getAttribute(k) !== v) {
            return false;
        }
    }
    const idMatch = sel.match(/#([A-Za-z0-9_-]+)/);
    if (idMatch && el.id !== idMatch[1]) return false;
    const clsMatches = [...sel.matchAll(/\.([A-Za-z0-9_-]+)/g)];
    for (const [, c] of clsMatches) {
        if (!el.classList.contains(c)) return false;
    }
    return true;
}

function nodeText(n) {
    if (!n) return '';
    if (n.nodeType === 3) return n.textContent || '';
    if (n.children && n.children.length) return n.children.map(nodeText).join('');
    return n.textContent || '';
}

function makeNode(tag, doc, id = '') {
    let ownText = '';
    const node = {
        tagName: tag.toUpperCase(),
        id,
        value: '',
        get textContent() {
            return node.children.length ? node.children.map(nodeText).join('') : ownText;
        },
        set textContent(v) {
            for (const ch of node.children) ch.parentNode = null;
            node.children = [];
            ownText = v == null ? '' : String(v);
        },
        title: '',
        href: '',
        type: '',
        disabled: false,
        innerHTML: '',
        style: {display: ''},
        dataset: {},
        attrs: {},
        listeners: {},
        parentNode: null,
        children: [],
        classList: {
            add(...cs) {
                const set = new Set((node.className || '').split(/\s+/).filter(Boolean));
                for (const c of cs) if (c) set.add(c);
                node.className = [...set].join(' ');
            },
            remove(...cs) {
                const set = new Set((node.className || '').split(/\s+/).filter(Boolean));
                for (const c of cs) set.delete(c);
                node.className = [...set].join(' ');
            },
            contains(c) {
                return (node.className || '').split(/\s+/).filter(Boolean).includes(c);
            },
        },
        className: '',
        setAttribute(k, v) {
            node.attrs[k] = String(v);
            if (k === 'id') node.id = String(v);
            if (k.startsWith('data-')) {
                const dk = k.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase());
                node.dataset[dk] = String(v);
            }
        },
        getAttribute(k) {
            if (k === 'id') return node.id || null;
            return Object.prototype.hasOwnProperty.call(node.attrs, k) ? node.attrs[k] : null;
        },
        removeAttribute(k) {
            delete node.attrs[k];
        },
        appendChild(ch) {
            if (typeof ch === 'string') ch = makeText(ch, doc);
            if (ch.parentNode && ch.parentNode !== node) ch.remove();
            ch.parentNode = node;
            node.children.push(ch);
            return ch;
        },
        append(...items) {
            for (const item of items) node.appendChild(item);
        },
        replaceChildren(...items) {
            for (const ch of node.children) ch.parentNode = null;
            node.children = [];
            for (const item of items) node.appendChild(item);
        },
        remove() {
            if (!node.parentNode) return;
            const i = node.parentNode.children.indexOf(node);
            if (i >= 0) node.parentNode.children.splice(i, 1);
            node.parentNode = null;
        },
        contains(other) {
            let cur = other;
            while (cur) {
                if (cur === node) return true;
                cur = cur.parentNode;
            }
            return false;
        },
        closest(sel) {
            let cur = node;
            while (cur) {
                if (matchesSimple(cur, sel)) return cur;
                cur = cur.parentNode;
            }
            return null;
        },
        querySelectorAll(sel) {
            const sels = sel.split(',').map(s => s.trim()).filter(Boolean);
            const out = [];
            const walk = (n) => {
                for (const ch of n.children) {
                    if (sels.some(s => matchesSimple(ch, s))) out.push(ch);
                    walk(ch);
                }
            };
            walk(node);
            return out;
        },
        querySelector(sel) {
            return node.querySelectorAll(sel)[0] || null;
        },
        addEventListener(type, fn) {
            (node.listeners[type] ||= []).push(fn);
        },
        click() {
            for (const fn of node.listeners.click || []) fn({preventDefault() {}, stopPropagation() {}});
        },
        focus() {
            doc.activeElement = node;
        },
        scrollIntoView() {},
    };
    return node;
}

function makeText(text, doc) {
    return {
        nodeType: 3,
        textContent: String(text),
        parentNode: null,
        children: [],
        remove() {
            if (!this.parentNode) return;
            const i = this.parentNode.children.indexOf(this);
            if (i >= 0) this.parentNode.children.splice(i, 1);
            this.parentNode = null;
        },
    };
}

function makeDeferred() {
    let resolve;
    const promise = new Promise(r => { resolve = r; });
    return {promise, resolve};
}

function makeHarness({
    lang = 'en',
    cfgOverrides = {},
    previewHandler = async () => ({ok: true, json: async () => ({cmd: 'doc-html-translate'})}),
    readinessHandler = async () => ({state: 'ready', issues: []}),
    outputStatusHandler = async () => ({exists: false, paramsChanged: false}),
    streamHandler = async () => ({end: {state: 'done'}, warning: false, reused: false, refused: false, logLines: []}),
} = {}) {
    const doc = {
        activeElement: null,
        documentElement: {lang, dir: 'ltr'},
        body: {style: {fontFamily: ''}},
        createElement(tag) { return makeNode(tag, doc); },
        createTextNode(text) { return makeText(text, doc); },
        getElementById(id) { return elements[id] || null; },
        querySelectorAll(sel) { return sel === '.qdel' ? elements.queueList.querySelectorAll('.qdel') : []; },
        addEventListener() {},
    };
    const elements = {
        inputFile: makeNode('input', doc, 'inputFile'),
        outputFolder: makeNode('input', doc, 'outputFolder'),
        dropZone: makeNode('button', doc, 'dropZone'),
        dropEmpty: makeNode('span', doc, 'dropEmpty'),
        dropFilled: makeNode('span', doc, 'dropFilled'),
        dropName: makeNode('span', doc, 'dropName'),
        dropSub: makeNode('span', doc, 'dropSub'),
        cmdLine: makeNode('div', doc, 'cmdLine'),
        readiness: makeNode('div', doc, 'readiness'),
        dropStatus: makeNode('div', doc, 'dropStatus'),
        conversionProgress: makeNode('div', doc, 'conversionProgress'),
        queueSection: makeNode('div', doc, 'queueSection'),
        queueProgress: makeNode('span', doc, 'queueProgress'),
        queueList: makeNode('ol', doc, 'queueList'),
        queueNotice: makeNode('div', doc, 'queueNotice'),
        queueConcurrency: makeNode('select', doc, 'queueConcurrency'),
        btnQueueClear: makeNode('button', doc, 'btnQueueClear'),
        btnRetryFailed: makeNode('button', doc, 'btnRetryFailed'),
        btnCancelQueue: makeNode('button', doc, 'btnCancelQueue'),
        btnRun: makeNode('button', doc, 'btnRun'),
        btnCancel: makeNode('button', doc, 'btnCancel'),
        recentSection: makeNode('div', doc, 'recentSection'),
        recentList: makeNode('ul', doc, 'recentList'),
        logArea: makeNode('div', doc, 'logArea'),
        ocrDownloadSel: makeNode('select', doc, 'ocrDownloadSel'),
        googleKeySection: makeNode('div', doc, 'googleKeySection'),
        googleKey: makeNode('input', doc, 'googleKey'),
        ollamaModel: makeNode('input', doc, 'ollamaModel'),
    };
    const btnCancelCap = makeNode('span', doc);
    btnCancelCap.dataset.i18n = 'btnCancel';
    elements.btnCancel.appendChild(btnCancelCap);
    elements.btnCancel.querySelector = (sel) => sel === 'span[data-i18n]' ? btnCancelCap : null;
    elements.dropFilled.style.display = 'none';
    elements.queueSection.style.display = 'none';
    elements.queueNotice.style.display = 'none';
    elements.recentSection.style.display = 'none';
    elements.queueConcurrency.value = '1';
    elements.btnRetryFailed.disabled = true;

    const timers = [];
    let timerSeq = 0;
    const apiCalls = [];
    const readinessCalls = [];
    const confirmCalls = [];
    const streamCalls = [];
    let cfgState = Object.assign({
        noTranslate: true,
        google: false,
        ollama: false,
        ollamaModel: '',
        maxCost: '',
        srcLang: 'en',
        ocr: false,
        ocrLang: '',
        output: '',
    }, cfgOverrides);

    const sandbox = {
        console,
        Promise,
        Set,
        Array,
        JSON,
        Math,
        parseInt,
        currentLang: lang,
        restoring: false,
        dlgOpen: null,
        runAbort: null,
        runTarget: null,
        runInFlight: false,
        queue: [],
        queueSeq: 0,
        queueBusy: false,
        queueCancelAll: false,
        queueSecret: null,
        QUEUE_RETRY_STATES: ['failed', 'blocked', 'cancelled'],
        GUIDE_SECTIONS: {
            'external-tools': {en: 'https://example.test/en#external-tools', ru: 'https://example.test/ru#external-tools'},
            'flags': {en: 'https://example.test/en#flags', ru: 'https://example.test/ru#flags'},
            'quick-start': {en: 'https://example.test/en#quick-start', ru: 'https://example.test/ru#quick-start'},
            'secret-files': {en: 'https://example.test/en#secret-files', ru: 'https://example.test/ru#secret-files'},
        },
        GUIDE_BY_ISSUE: {
            calibre: 'external-tools',
            sevenzip: 'external-tools',
            tesseract: 'flags',
            ocrData: 'flags',
            googleKey: 'quick-start',
            ollamaService: 'quick-start',
            ollamaModel: 'quick-start',
            filedo: 'secret-files',
            fdsecScreen: 'secret-files',
        },
        document: doc,
        el(id) { return elements[id] || null; },
        btnFace(_glyph, label) { return String(label); },
        setStatus(id, key) { if (elements[id]) elements[id].textContent = key ? sandbox.t(key) : ''; },
        syncImageOcrVisibility() {},
        scheduleOutputStatus() {},
        renderRecent() {},
        rememberRecent() {},
        showPage() {},
        reserveStacks() {},
        queueSucceeded() { return false; },
        async closeAfterSuccess() {},
        async confirmDialog(msg) { confirmCalls.push(msg); return true; },
        setTimeout(fn) {
            const id = ++timerSeq;
            timers.push({id, fn, cleared: false});
            return id;
        },
        clearTimeout(id) {
            const t = timers.find(x => x.id === id);
            if (t) t.cleared = true;
        },
        collectRunConfig() {
            return Object.assign({}, cfgState, {input: elements.inputFile.value, output: elements.outputFolder.value});
        },
        async api(path, opts) {
            apiCalls.push({path, opts});
            if (path === '/api/preview') return previewHandler(opts);
            if (path === '/api/readiness') {
                const cfg = JSON.parse(opts.body);
                readinessCalls.push(cfg);
                const result = await readinessHandler(cfg);
                if (!result) return {ok: false, json: async () => ({})};
                return {ok: true, json: async () => result};
            }
            if (path === '/api/output-status') {
                return {ok: true, json: async () => outputStatusHandler(JSON.parse(opts.body))};
            }
            if (path === '/api/google-key') {
                return {ok: true, json: async () => ({exists: true})};
            }
            return {ok: true, json: async () => ({})};
        },
        async streamRun(cfg, hooks) {
            streamCalls.push(cfg.input);
            if (hooks && hooks.onLog) hooks.onLog('[1/4] Converting..\n');
            return streamHandler(cfg, hooks);
        },
    };

    const tFn = section('function t(key, params)', '// Dynamic status lines');
    const isImgComicFn = section('const IMAGE_COMIC_EXTS =', 'function hasImageOrComicInput()');
    const guideFn = section('function guideUrl(id, lang)', 'function applyGuideLinks()');
    const inputFn = section('function setInputPath(p) {', '// ── drag & drop into the window');
    const previewFn = section('let cmdTimer = null;', 'document.addEventListener(\'change\', updateCmdPreview);');
    const runPressedFn = section('function runPressed()', '// makeLogAppender returns');
    const logFn = section('function makeLogAppender(log)', '// streamRun starts one conversion');
    const queueFn = section('function addPickedPaths(paths) {', '// openQueueResult opens');

    vm.runInNewContext(
        `${i18nSrc}\n${tFn}\n${isImgComicFn}\n${guideFn}\n${inputFn}\n${previewFn}\n${runPressedFn}\n${logFn}\n${queueFn}\n` +
        `this.getQueue = () => queue;\nthis.getNoticeKey = () => queueNoticeKey;\nthis.setLang = (l) => { currentLang = l; };\n`,
        sandbox,
    );

    async function flushTimers(rounds = 3, {wait = true} = {}) {
        for (let r = 0; r < rounds; r++) {
            const pending = timers.filter(t => !t.cleared);
            for (const t of pending) {
                t.cleared = true;
                if (wait) await t.fn();
                else t.fn();
            }
            await new Promise(res => setImmediate(res));
        }
    }

    return {
        doc,
        elements,
        sandbox,
        apiCalls,
        readinessCalls,
        confirmCalls,
        streamCalls,
        setCfg(patch) { cfgState = Object.assign({}, cfgState, patch); },
        flushTimers,
        getQueue: () => sandbox.getQueue(),
        getNoticeKey: () => sandbox.getNoticeKey(),
    };
}

test('markup places active queue above Recent with queueNotice and dropSub', () => {
    const qPos = page.indexOf('id="queueSection"');
    const rPos = page.indexOf('id="recentSection"');
    assert(qPos >= 0 && rPos > qPos, 'queueSection must appear before recentSection');

    const qEnd = page.indexOf('<!-- Recent documents', qPos);
    const qBlock = page.slice(qPos, qEnd);
    assert(qBlock.includes('id="queueNotice"'), 'queueNotice must be inside queueSection');
    assert(qBlock.includes('role="status"'), 'queueNotice must have role="status"');
    assert(qBlock.includes('aria-live="polite"'), 'queueNotice must have aria-live="polite"');
    assert(page.includes('id="dropSub"'), 'dropSub must exist inside dropFilled');
});

test('drop box shows queued file count across add, remove, clear, and language switch', () => {
    const h = makeHarness({lang: 'en'});
    h.sandbox.addPickedPaths(['C:\\Books\\01.epub']);
    assert.equal(h.elements.dropName.textContent, '01.epub');
    assert.equal(h.elements.dropSub.textContent, 'click to choose another file');

    h.sandbox.addPickedPaths([
        'C:\\Books\\01.epub',
        'C:\\Books\\02.pdf',
        'C:\\Books\\03.md',
        'C:\\Books\\04.txt',
        'C:\\Books\\05.docx',
    ]);
    assert.equal(h.getQueue().length, 5);
    assert.equal(h.elements.dropName.textContent, '5 files in queue - 01.epub');
    assert.equal(h.elements.dropSub.textContent, 'click to add more files');

    h.sandbox.setLang('ru');
    h.sandbox.renderQueue();
    assert.equal(h.elements.dropName.textContent, 'Файлов в очереди: 5 - 01.epub');
    assert.equal(h.elements.dropSub.textContent, 'щёлкните, чтобы добавить ещё файлы');

    // Adding a 6th file updates the count.
    h.sandbox.receiveOpenPaths(['C:\\Books\\06.fb2']);
    assert.equal(h.getQueue().length, 6);
    assert.equal(h.elements.dropName.textContent, 'Файлов в очереди: 6 - 01.epub');

    // Removing the currently selected item promotes queue[0] and updates the count.
    h.sandbox.setInputPath('C:\\Books\\01.epub');
    const delBtn = h.elements.queueList.querySelector('li[data-qid="1"] .qdel');
    delBtn.click();
    assert.equal(h.getQueue().length, 5);
    assert.equal(h.elements.inputFile.value, 'C:\\Books\\02.pdf');
    assert.equal(h.elements.dropName.textContent, 'Файлов в очереди: 5 - 02.pdf');

    // Removing down to 1 item returns to single-file drop box wording.
    while (h.getQueue().length > 1) {
        h.elements.queueList.querySelector('.qdel').click();
    }
    assert.equal(h.getQueue().length, 1);
    assert.equal(h.elements.dropName.textContent, h.getQueue()[0].name);
    assert.equal(h.elements.dropSub.textContent, 'щёлкните, чтобы выбрать другой файл');

    // Clearing a multi-file queue hides queueSection.
    h.sandbox.addPickedPaths(['C:\\Books\\extra.epub']);
    assert.equal(h.elements.queueSection.style.display, '');
    h.elements.btnQueueClear.click();
    assert.equal(h.getQueue().length, 0);
    assert.equal(h.elements.queueSection.style.display, 'none');
});

test('preview failure does not block selected-file or queue-wide inline readiness', async () => {
    const byFile = {
        'C:\\mix\\01-ok.epub': {state: 'ready', issues: []},
        'C:\\mix\\02-ocr.cbz': {state: 'optional', issues: [{code: 'tesseract', level: 'optional', detail: ''}]},
        'C:\\mix\\03-empty.epub': {state: 'action', issues: [{code: 'input', level: 'action', detail: ''}]},
        'C:\\mix\\04-bad.docx': {state: 'action', issues: [{code: 'unsupportedFormat', level: 'action', detail: '.docx'}]},
        'C:\\mix\\05-comic.cbr': {state: 'action', issues: [{code: 'sevenzip', level: 'action', detail: ''}]},
    };
    const h = makeHarness({
        lang: 'en',
        previewHandler: async () => { throw new Error('preview unavailable'); },
        readinessHandler: async (cfg) => byFile[cfg.input] || {state: 'ready', issues: []},
    });

    h.sandbox.addPickedPaths(Object.keys(byFile));
    await h.flushTimers();

    // Retry failed stays disabled before any conversion run.
    assert.equal(h.elements.btnRetryFailed.disabled, true);

    const rows = h.elements.queueList.querySelectorAll('.qitem');
    assert.equal(rows.length, 5);
    assert.equal(rows[0].classList.contains('is-precheck-ready'), true);
    assert.equal(rows[0].querySelector('.qstate').textContent, 'Ready');
    assert.equal(rows[0].querySelector('.qsel').getAttribute('aria-describedby'), null);

    assert.equal(rows[1].classList.contains('is-precheck-warn'), true);
    assert.equal(rows[1].querySelector('.qstate').textContent, 'Warning');
    assert.ok(rows[1].querySelector('.qnote').id.startsWith('qnote-'));
    assert.equal(rows[1].querySelector('.qsel').getAttribute('aria-describedby'), rows[1].querySelector('.qnote').id);
    assert.ok(rows[1].querySelector('.qnote button'), 'ocr warning should include action button');
    assert.ok(rows[1].querySelector('.qnote a'), 'ocr warning should include guide link');

    assert.equal(rows[2].classList.contains('is-precheck-action'), true);
    assert.equal(rows[2].querySelector('.qstate').textContent, 'Action needed');
    assert.equal(rows[2].querySelector('.qsel').getAttribute('aria-describedby'), rows[2].querySelector('.qnote').id);

    assert.equal(rows[3].classList.contains('is-precheck-action'), true);
    assert.ok(rows[3].querySelector('.qnote').textContent.includes('.docx'));

    assert.equal(rows[4].classList.contains('is-precheck-action'), true);
    assert.ok(rows[4].querySelector('.qnote a'), 'sevenzip issue should include guide link');

    // Selecting another row with unchanged settings does not trigger redundant queue-wide fetches.
    const before = h.readinessCalls.length;
    h.sandbox.setInputPath('C:\\mix\\04-bad.docx');
    await h.flushTimers();
    assert.equal(h.readinessCalls.length, before, 'cached selected item and unchanged queue should reuse readiness');
    assert.ok(h.elements.readiness.textContent.includes('.docx'));
});

test('late readiness responses are ignored after removal, settings change, or run start', async () => {
    const deferredByFile = {
        'C:\\late\\a.epub': makeDeferred(),
        'C:\\late\\b.epub': makeDeferred(),
        'C:\\late\\c.epub': makeDeferred(),
    };
    const h = makeHarness({
        readinessHandler: async (cfg) => {
            const d = deferredByFile[cfg.input];
            return d ? d.promise : {state: 'ready', issues: []};
        },
    });

    h.sandbox.addPickedPaths(Object.keys(deferredByFile));
    await h.flushTimers(1, {wait: false});

    // 1. Remove a.epub before its response arrives.
    h.elements.queueList.querySelector('li[data-qid="1"] .qdel').click();
    deferredByFile['C:\\late\\a.epub'].resolve({state: 'action', issues: [{code: 'unsupportedFormat', level: 'action', detail: '.bad'}]});
    await new Promise(r => setImmediate(r));
    assert.equal(h.getQueue().some(it => it.input === 'C:\\late\\a.epub'), false);

    // 2. Change settings while b.epub is in flight; stale response must be discarded.
    h.setCfg({google: true});
    deferredByFile['C:\\late\\b.epub'].resolve({state: 'action', issues: [{code: 'sevenzip', level: 'action', detail: ''}]});
    await new Promise(r => setImmediate(r));
    const itemB = h.getQueue().find(it => it.input === 'C:\\late\\b.epub');
    assert.equal(itemB.readiness, null);

    // 3. Start queue run (queueBusy = true); late c.epub response must be ignored.
    h.sandbox.queueBusy = true;
    deferredByFile['C:\\late\\c.epub'].resolve({state: 'optional', issues: [{code: 'tesseract', level: 'optional', detail: ''}]});
    await new Promise(r => setImmediate(r));
    const itemC = h.getQueue().find(it => it.input === 'C:\\late\\c.epub');
    assert.equal(itemC.readiness, null);
});

test('force refresh re-checks pending items and focus is preserved cleanly', async () => {
    let tesseractReady = false;
    const h = makeHarness({
        readinessHandler: async () => (tesseractReady
            ? {state: 'ready', issues: []}
            : {state: 'optional', issues: [{code: 'tesseract', level: 'optional', detail: ''}]}),
    });

    h.sandbox.addPickedPaths(['C:\\f\\1.cbz', 'C:\\f\\2.cbz']);
    await h.flushTimers();
    const row1 = h.elements.queueList.querySelector('li[data-qid="1"]');
    assert.equal(row1.querySelector('.qstate').textContent, 'Warning');

    // Focus a row button; patchQueueRow must keep focus on the exact same node.
    const selBtn = row1.querySelector('.qsel');
    selBtn.focus();
    tesseractReady = true;
    h.sandbox.scheduleReadiness(true);
    await h.flushTimers();
    assert.equal(h.doc.activeElement, selBtn, 'patchQueueRow must not replace or steal focus from .qsel');
    assert.equal(row1.querySelector('.qstate').textContent, 'Ready');
    assert.equal(row1.querySelector('.qnote'), null);

    // renderQueue must preserve focus inside #queueList and never steal focus from outside.
    const delBtn = row1.querySelector('.qdel');
    delBtn.focus();
    h.sandbox.renderQueue();
    assert.equal(h.doc.activeElement.classList.contains('qdel'), true);
    assert.equal(String(h.doc.activeElement.closest('.qitem').dataset.qid), '1');

    h.elements.outputFolder.focus();
    h.sandbox.renderQueue();
    assert.equal(h.doc.activeElement, h.elements.outputFolder, 'renderQueue must not steal focus from outside #queueList');
});

test('Convert on a finished queue shows rerun notice without clearing log or dispatching workers', async () => {
    const h = makeHarness({lang: 'en', cfgOverrides: {google: true}});
    h.sandbox.addPickedPaths(['C:\\done\\1.epub', 'C:\\done\\2.epub', 'C:\\done\\3.epub']);
    const q = h.getQueue();
    q[0].state = 'done';
    q[1].state = 'failed';
    q[2].state = 'cancelled';
    h.elements.logArea.textContent = 'existing run log';
    h.sandbox.renderQueue();

    h.sandbox.runPressed();
    await new Promise(r => setImmediate(r));
    assert.equal(h.elements.logArea.textContent, 'existing run log', 'finished queue click must not clear logArea');
    assert.equal(h.streamCalls.length, 0);
    assert.equal(h.confirmCalls.length, 0);
    assert.equal(h.apiCalls.filter(c => c.path === '/api/google-key').length, 0);
    assert.equal(h.elements.queueNotice.style.display, '');
    assert.ok(h.elements.queueNotice.textContent.includes('Retry failed'));
    assert.ok(h.elements.queueNotice.textContent.toLowerCase().includes('cancelled'));

    // Language switch updates the notice text in Russian.
    h.sandbox.setLang('ru');
    h.sandbox.renderQueueNotice();
    assert.ok(h.elements.queueNotice.textContent.includes('Повтор неудачных'));
    assert.ok(h.elements.queueNotice.textContent.includes('отменённые'));

    // Adding a new file clears the notice.
    h.sandbox.addPickedPaths(['C:\\done\\4.epub']);
    assert.equal(h.elements.queueNotice.style.display, 'none');

    // All-done queue shows all-done notice.
    for (const it of h.getQueue()) it.state = 'done';
    h.sandbox.renderQueue();
    h.sandbox.runPressed();
    await new Promise(r => setImmediate(r));
    assert.equal(h.getNoticeKey(), 'queueFinishedAllDoneNotice');
    assert.equal(h.elements.queueNotice.style.display, '');

    // Clear all hides the notice.
    h.elements.btnQueueClear.click();
    assert.equal(h.elements.queueNotice.style.display, 'none');
});
