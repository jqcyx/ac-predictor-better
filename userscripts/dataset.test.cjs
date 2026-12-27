const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const vm = require('node:vm');
const { execFileSync } = require('node:child_process');
const { gunzipSync } = require('node:zlib');

const root = path.resolve(__dirname, '..');
const fixture = fs.mkdtempSync(path.join(os.tmpdir(), 'predictor-dataset-'));
const site = path.join(fixture, 'site');
test.after(() => fs.rmSync(fixture, { recursive: true, force: true }));
execFileSync('go', ['test', '-count=1', '-run', '^TestPagesExportFixture$', '.'], {
    cwd: root, env: { ...process.env, PAGES_FIXTURE_DIR: site }, stdio: 'pipe',
});
const scriptFile = path.join(site, 'ac-predictor-better.user.js');
const script = fs.readFileSync(scriptFile, 'utf8');
const providerEnd = script.indexOf('// [start, end]');
const provider = script.slice(script.indexOf('// Native ac-predictor-better'), providerEnd);
const expected = JSON.parse(fs.readFileSync(path.join(site, 'expected-test-data')));
const baseURL = 'https://example.github.io/predictor';

function setup({ decoded = false, missingBlobOnce = false, prepared, manifestOverride = manifest => manifest, chunkDelay = 0, initialNow = Date.now(), locks } = {}) {
    let now = initialNow;
    let unavailable = false;
    const calls = [], warnings = [], errors = [];
    const idleTimers = new Map();
    function tick(ms) {
        now += ms;
        for (const [id, timer] of idleTimers) {
            if (timer.deadline > now) continue;
            idleTimers.delete(id);
            timer.fire();
        }
    }
    const context = vm.createContext({
        Date: { now: () => now, parse: Date.parse },
        Response, Blob, DecompressionStream, TextDecoder, Uint8Array, AbortController,
        navigator: { locks },
        setTimeout(resolve, delay) {
            if (delay !== 60000) return resolve();
            const id = Symbol();
            idleTimers.set(id, { deadline: now + delay, fire: resolve });
            return id;
        },
        clearTimeout: id => idleTimers.delete(id),
        caches: prepared && { open: async () => ({
            match: async key => prepared.get(key)?.clone(),
            put: async (key, response) => { prepared.set(key, response.clone()); },
            keys: async () => [...prepared.keys()].map(url => ({ url })),
            delete: async request => prepared.delete(request.url),
        }) },
        EManager: {
            addErrorMessage: message => errors.push(message),
            addWarningSet: message => warnings.push(message),
            print() {},
        },
        fetch: async (address, options) => {
            const url = new URL(address);
            assert.equal(url.origin, 'https://example.github.io');
            assert.ok(url.pathname.startsWith('/predictor/'));
            assert.equal(options.credentials, 'omit');
            calls.push(url.pathname);
            if (unavailable) return new Response(null, { status: 503 });
            const local = path.join(site, url.pathname.slice('/predictor/'.length));
            if (local.endsWith('.gz') && missingBlobOnce) {
                missingBlobOnce = false;
                return new Response(null, { status: 404 });
            }
            if (!fs.existsSync(local)) return new Response(null, { status: 404 });
            const bytes = fs.readFileSync(local);
            if (local.endsWith('manifest')) return Response.json(manifestOverride(JSON.parse(bytes)));
            if (decoded) return new Response(gunzipSync(bytes));
            const parts = [bytes.subarray(0, bytes.length >>> 1), bytes.subarray(bytes.length >>> 1)];
            return new Response(new ReadableStream({
                pull(controller) {
                    const part = parts.shift();
                    if (!part) return controller.close();
                    tick(chunkDelay);
                    assert.equal(options.signal.aborted, false);
                    controller.enqueue(part);
                },
            }, { highWaterMark: 0 }), { headers: { 'Content-Length': String(bytes.length) } });
        },
    });
    vm.runInContext(provider, context);
    return {
        run: source => vm.runInContext(source, context),
        tick,
        fail: () => { unavailable = true; },
        calls, warnings, errors, context,
    };
}

test('the common dataset matches Go APerf for recent, historical, equal-time, overlapping and unrated contests', async () => {
    const client = setup();
    const catalog = await client.run('loadContestCatalog()');
    assert.ok(catalog.some(contest => contest.contestScreenName === 'live'));
    for (const id of Object.keys(expected)) {
        const data = await client.run('getAPerfs(' + JSON.stringify(id) + ')');
        assert.deepEqual(JSON.parse(JSON.stringify(data)), expected[id], id);
    }
    assert.equal(client.run('getContestAPerf({}, "newUser", 1200)'), 1200);
    assert.equal(client.run('getContestAPerf({}, "toString", 1200)'), 1200);
});

test('concurrent reads share one snapshot and an unchanged manifest reuses the dictionary', async () => {
    const client = setup();
    const [first, second] = await Promise.all([
        client.run('getAPerfs("live")'), client.run('getAPerfs("live")'),
    ]);
    assert.strictEqual(first, second);
    assert.equal(first.lateEntrant, 2300);
    assert.equal(first.zero, 0);
    assert.equal(client.calls.filter(path => path.endsWith('.gz')).length, 1);
    client.tick(61000);
    assert.strictEqual(await client.run('getAPerfs("live")'), first);
    assert.equal(client.calls.filter(path => path.endsWith('.gz')).length, 1);
});

test('a replaced snapshot reloads the manifest and gzip already decoded by the host is accepted', async () => {
    const client = setup({ decoded: true, missingBlobOnce: true });
    const data = await client.run('getAPerfs("live")');
    assert.equal(data.lateEntrant, 2300);
    assert.deepEqual(client.calls.map(path => path.split('/')[2]), ['manifest', 'data', 'manifest', 'data']);
});

test('503 responses are retried with a bounded fallback and unknown contests produce an error', async () => {
    const client = setup();
    const data = await client.run('getAPerfs("live")');
    client.tick(61000);
    client.fail();
    assert.strictEqual(await client.run('getAPerfs("live")'), data);
    assert.equal(client.calls.filter(path => path.endsWith('/manifest')).length, 4);
    assert.equal(client.warnings.length, 1);
    client.tick(600000);
    await assert.rejects(client.run('getAPerfs("live")'));
    assert.equal(client.errors.length, 1);
    const fresh = setup();
    await assert.rejects(fresh.run('getAPerfs("missing")'));
    await assert.rejects(fresh.run('loadDatasetBlob("https://other.example/file")'));
});

test('preload reports byte progress, shares the active request and survives reopening', async () => {
    const prepared = new Map();
    const before = setup({ prepared, chunkDelay: 45000 });
    const [downloaded, data] = await Promise.all([
        before.run('const updates = []; getAPerfs("live", { onProgress: update => updates.push(update) })'),
        before.run('getAPerfs("live")'),
    ]);
    assert.strictEqual(downloaded, data);
    assert.equal(prepared.size, 1);
    assert.equal(data.lateEntrant, 2300);
    assert.equal(before.calls.filter(path => path.endsWith('.gz')).length, 1);
    const updates = before.run('updates');
    assert.ok(updates.some(({ loaded, total }) => loaded > 0 && loaded < total));
    assert.equal(updates.at(-1).loaded, updates.at(-1).total);

    const reopened = setup({ prepared, manifestOverride(manifest) {
        // Another result finished after this contest started, changing the last snapshot.
        const track = manifest.tracks.algorithm;
        track.ends.push(3001);
        track.checkpoints.pop();
        return manifest;
    } });
    assert.deepEqual(JSON.parse(JSON.stringify(await reopened.run('getAPerfs("live")'))), expected.live);
    assert.deepEqual(reopened.calls, ['/predictor/manifest']);
});

test('updated prior scores invalidate the saved dictionary and blocked storage is reported', async () => {
    const prepared = new Map();
    const original = setup({ prepared });
    await original.run('getAPerfs("live")');
    const refreshed = setup({ prepared, manifestOverride(manifest) {
        manifest.tracks.algorithm.revisions[131] = 'changed';
        return manifest;
    } });
    await refreshed.run('getAPerfs("live")');
    assert.equal(refreshed.calls.filter(path => path.endsWith('.gz')).length, 1);
    assert.equal([...prepared.values()][0].headers.get('X-APerf-Revision'), 'changed');
    const blocked = setup();
    await blocked.run('getAPerfs("live")');
    assert.equal(blocked.run('aperfCache.get("live").saved'), false);
});

function contestPage(client, pathname) {
    const createElement = () => ({
        style: {},
        setAttribute() {},
        removeAttribute() {},
        append(...items) { this.items = items; },
    });
    const body = createElement();
    let poll;
    client.context.document = {
        location: { pathname },
        body,
        createElement,
    };
    client.context.setInterval = callback => { poll = callback; return 1; };
    client.context.clearInterval = () => { poll = undefined; };
    return { body, poll: () => poll?.(), download: client.run('registerAPerfDownload()') };
}

test('an upcoming contest task page downloads automatically with a fixed noninteractive indicator', async () => {
    const client = setup({ initialNow: 2999000, prepared: new Map() });
    const { body, download } = contestPage(client, '/contests/live/tasks/live_a');
    await download;
    const [panel] = body.items;
    const [progress, , status] = panel.items;
    assert.match(panel.style.cssText, /position:fixed;left:12px;bottom:12px/);
    assert.match(panel.style.cssText, /pointer-events:none/);
    assert.equal(progress.value, 100);
    assert.match(status.textContent, /已保存/);
    assert.equal(client.calls.filter(path => path.endsWith('.gz')).length, 1);
});

test('automatic downloads skip finished contests and reuse a completed download in another tab', async () => {
    const finished = setup({ initialNow: 3100000 });
    await contestPage(finished, '/contests/live/submit').download;
    assert.deepEqual(finished.calls, ['/predictor/manifest']);

    const prepared = new Map();
    let tail = Promise.resolve();
    const locks = { request(_name, callback) {
        const request = tail.then(callback);
        tail = request.catch(() => {});
        return request;
    } };
    const options = { initialNow: 3000000, prepared, locks };
    const task = setup(options);
    const standings = setup(options);
    await Promise.all([
        contestPage(task, '/contests/live/tasks/live_a').download,
        contestPage(standings, '/contests/live/standings').download,
        standings.run('getAPerfs("live")'),
    ]);
    assert.equal([...task.calls, ...standings.calls].filter(path => path.endsWith('.gz')).length, 1);
});

test('a slow preload checks the current remote revision before saving', async () => {
    const prepared = new Map();
    let manifests = 0;
    const client = setup({ prepared, chunkDelay: 45000, manifestOverride(manifest) {
        if (++manifests > 1) manifest.tracks.algorithm.revisions[131] = 'recalculated';
        return manifest;
    } });
    await client.run('getAPerfs("live")');
    assert.equal(client.calls.filter(path => path.endsWith('.gz')).length, 2);
    assert.equal([...prepared.values()][0].headers.get('X-APerf-Revision'), 'recalculated');
});

test('a contest page refreshes its saved data after the remote history revision changes', async () => {
    const prepared = new Map();
    let revised = false;
    const client = setup({ initialNow: 3000000, prepared, manifestOverride(manifest) {
        if (revised) manifest.tracks.algorithm.revisions[131] = 'new-revision';
        return manifest;
    } });
    const page = contestPage(client, '/contests/live/tasks');
    await page.download;
    revised = true;
    client.tick(61000);
    await page.poll();
    assert.equal(client.calls.filter(path => path.endsWith('.gz')).length, 2);
    assert.equal([...prepared.values()][0].headers.get('X-APerf-Revision'), 'new-revision');
});

test('exported installers use the deployment base, including the previous Pages update URL', () => {
    for (const name of ['ac-predictor-better.user.js', 'ac-predictor-better-pages.user.js']) {
        const file = path.join(site, name);
        execFileSync(process.execPath, ['--check', file]);
        const code = fs.readFileSync(file, 'utf8');
        assert.ok(code.includes('const predictorService = ' + JSON.stringify(baseURL)));
        assert.match(code, new RegExp('@updateURL\\s+' + baseURL + '/' + name));
        assert.ok(!code.includes('__PREDICTOR_'));
    }
});

test('upstream response caches expire and defaults follow the contest type and date', () => {
    const code = script.slice(providerEnd, script.indexOf('const handlers ='));
    const context = vm.createContext({ Date, Map });
    vm.runInContext(code, context);
    assert.equal(vm.runInContext('new ContestDetails("ABC","abc500","algorithm",new Date("2026-11-28"),6000,new Range(-10000,1999)).defaultAPerf', context), 1200);
    assert.equal(vm.runInContext('new ContestDetails("AHC","ahc100","heuristic",new Date("2026-11-28"),6000,new Range(-10000,10000)).defaultAPerf', context), 1000);
    assert.equal(vm.runInContext('const cache = new Cache(-1); cache.set("x",1); cache.has("x")', context), false);
});
