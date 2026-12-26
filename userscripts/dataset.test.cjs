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

function setup({ decoded = false, missingBlobOnce = false } = {}) {
    let now = Date.now();
    let unavailable = false;
    const calls = [], warnings = [], errors = [];
    const context = vm.createContext({
        Date: { now: () => now, parse: Date.parse },
        Response, Blob, DecompressionStream, TextDecoder, Uint8Array, AbortSignal,
        setTimeout: resolve => { resolve(); },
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
            return new Response(decoded && local.endsWith('.gz') ? gunzipSync(bytes) : bytes);
        },
    });
    vm.runInContext(provider, context);
    return {
        run: source => vm.runInContext(source, context),
        tick: ms => { now += ms; },
        fail: () => { unavailable = true; },
        calls, warnings, errors,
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
