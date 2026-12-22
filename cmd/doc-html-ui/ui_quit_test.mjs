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

function makeStream(chunks) {
    let i = 0;
    return {
        getReader() {
            return {
                async read() {
                    if (i < chunks.length) {
                        const value = chunks[i++];
                        return {value, done: false};
                    }
                    return {value: undefined, done: true};
                },
            };
        },
    };
}

function makePendingStream(signal) {
    return {
        getReader() {
            return {
                read() {
                    return new Promise((_, reject) => {
                        if (signal && signal.aborted) {
                            reject(new Error('aborted'));
                            return;
                        }
                        if (signal) {
                            signal.addEventListener('abort', () => reject(new Error('aborted')), {once: true});
                        }
                    });
                },
            };
        },
    };
}

function makeHarness(eventChunks) {
    const enc = new TextEncoder();
    const calls = [];
    const timeouts = [];
    let clearedIntervals = 0;
    let intervalFn = null;
    let closeCalls = 0;
    const signals = {};
    const opened = [];

    const sandbox = {
        AbortController,
        TextDecoder,
        setInterval(fn) {
            intervalFn = fn;
            return 42;
        },
        clearInterval(id) {
            if (id === 42) clearedIntervals++;
        },
        setTimeout(fn, ms) {
            timeouts.push({fn, ms});
            return timeouts.length;
        },
        window: {
            close() {
                closeCalls++;
            },
        },
        receiveOpenPaths(paths) {
            opened.push(Array.from(paths));
            return paths.length;
        },
        api(path, opts = {}) {
            calls.push({path, opts});
            if (path === '/api/alive') {
                signals.alive = opts.signal;
                return Promise.resolve({ok: true, body: makePendingStream(opts.signal)});
            }
            if (path === '/api/events') {
                signals.events = opts.signal;
                return Promise.resolve({
                    ok: true,
                    body: makeStream(eventChunks.map(s => enc.encode(s))),
                });
            }
            return Promise.resolve({ok: true});
        },
    };

    const src = section('let aliveOpen = false;', '// ── input file display');
    vm.runInNewContext(src, sandbox);
    return {
        calls,
        timeouts,
        signals,
        opened,
        getClearedIntervals: () => clearedIntervals,
        getCloseCalls: () => closeCalls,
        triggerPing: () => intervalFn && intervalFn(),
    };
}

async function flushMicrotasks() {
    for (let i = 0; i < 10; i++) {
        await Promise.resolve();
    }
}

test('quit event stops heartbeat, aborts streams, skips reconnect, and calls window.close()', async () => {
    const h = makeHarness(['\n', '{"type":"quit"}\n']);
    await flushMicrotasks();

    assert.equal(h.getCloseCalls(), 1);
    assert.equal(h.getClearedIntervals(), 1);
    assert.equal(h.signals.alive.aborted, true);
    assert.equal(h.signals.events.aborted, true);
    assert.equal(h.timeouts.length, 0);

    const pingsBefore = h.calls.filter(c => c.path === '/api/ping').length;
    h.triggerPing();
    const pingsAfter = h.calls.filter(c => c.path === '/api/ping').length;
    assert.equal(pingsAfter, pingsBefore);
});

test('open event still forwards paths and acks without closing window', async () => {
    const h = makeHarness(['\n', '{"type":"open","id":"ev-1","paths":["C:\\\\a.epub"]}\n']);
    await flushMicrotasks();

    assert.equal(h.getCloseCalls(), 0);
    assert.deepEqual(h.opened, [['C:\\a.epub']]);
    const ack = h.calls.find(c => c.path === '/api/events-ack');
    assert(ack, 'expected /api/events-ack call');
    assert.deepEqual(JSON.parse(ack.opts.body), {id: 'ev-1', queued: 1});
});
