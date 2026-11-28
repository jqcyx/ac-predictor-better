// Native ac-predictor-better Pages connection: full dictionaries, no legacy contest files.
const predictorService = __PAGES_BASE_URL__;
const aperfCache = new Map();
const aperfRequests = new Map();
const aperfFreshMs = 60 * 1000;
const aperfFallbackMs = 10 * 60 * 1000;
let pagesManifestCache;
let pagesManifestRequest;

function getContestAPerf(dictionary, user, defaultAPerf) {
    return Object.prototype.hasOwnProperty.call(dictionary, user) && Number.isFinite(dictionary[user])
        ? dictionary[user] : defaultAPerf;
}

async function requestPages(path, compressed = false) {
    for (let attempt = 0; attempt < 3; attempt++) {
        try {
            const response = await fetch(`${predictorService}/${path}`, {
                credentials: 'omit', cache: compressed ? 'default' : 'no-cache', signal: AbortSignal.timeout(60000)
            });
            if (!response.ok) throw Object.assign(new Error(`Pages HTTP ${response.status}`), { permanent: response.status >= 400 && response.status < 500 && response.status !== 429 });
            if (!compressed) return await response.json();
            const bytes = new Uint8Array(await response.arrayBuffer());
            // Browsers may already have decoded a host's Content-Encoding header.
            const body = bytes[0] === 0x1f && bytes[1] === 0x8b
                ? await new Response(new Blob([bytes]).stream().pipeThrough(new DecompressionStream('gzip'))).text()
                : new TextDecoder().decode(bytes);
            return JSON.parse(body);
        } catch (error) {
            if (error.permanent || attempt === 2) throw error;
            await new Promise(resolve => setTimeout(resolve, 2000 * (attempt + 1)));
        }
    }
}

async function loadPagesManifest() {
    if (pagesManifestCache && Date.now() - pagesManifestCache.fetchedAt < aperfFreshMs) return pagesManifestCache.data;
    if (pagesManifestRequest) return pagesManifestRequest;
    pagesManifestRequest = (async () => {
        try {
            const data = await requestPages(`manifest?t=${Math.floor(Date.now() / aperfFreshMs)}`);
            if (data?.version !== 1 || !Array.isArray(data.contests) || !data.tracks) throw new Error('不支持的 Pages 数据格式');
            if (Date.now() - Date.parse(data.generatedAt) > 2 * 60 * 60 * 1000) {
                EManager.addWarningSet(`Pages 数据超过两小时未更新（${data.generatedAt}），APerf 可能缺少最近赛果。`);
                EManager.print();
            }
            pagesManifestCache = { data, fetchedAt: Date.now() };
            return data;
        } finally { pagesManifestRequest = undefined; }
    })();
    return pagesManifestRequest;
}

async function loadContestCatalog() {
    return (await loadPagesManifest()).contests;
}

function roundAPerf(value) {
    const scaled = value * 100;
    const floor = Math.floor(scaled);
    const fraction = scaled - floor;
    return (fraction < 0.5 ? floor : fraction > 0.5 ? floor + 1 : floor % 2 === 0 ? floor : floor + 1) / 100;
}

async function loadPagesBlob(path) {
    if (!/^data\/[a-f0-9]{64}\.gz$/.test(path)) throw new Error('无效的 Pages 数据路径');
    return requestPages(path, true);
}

async function reconstructPagesAPerfs(manifest, contestScreenName) {
    const contest = manifest.contests.find(c => c.contestScreenName === contestScreenName);
    if (!contest) throw new Error(`Pages 尚未同步比赛 ${contestScreenName}`);
    if (contest.ratedrange[0] > contest.ratedrange[1]) return Object.create(null);
    const track = manifest.tracks[contest.contestType];
    if (!track || !Array.isArray(track.ends) || !Array.isArray(track.blocks) || !Array.isArray(track.checkpoints)) throw new Error('Pages 比赛类型数据缺失');
    // Exclude contests ending at or after this contest's start, including overlaps.
    let lo = 0, hi = track.ends.length;
    while (lo < hi) { const mid = (lo + hi) >>> 1; if (track.ends[mid] < contest.startTime) lo = mid + 1; else hi = mid; }
    const count = lo;
    let checkpoint;
    for (const entry of track.checkpoints) if (entry.count <= count && (!checkpoint || entry.count > checkpoint.count)) checkpoint = entry;
    const users = Object.create(null);
    let applied = 0;
    if (checkpoint) {
        const snapshot = await loadPagesBlob(checkpoint.path);
        for (const [user, average] of Object.entries(snapshot)) {
            if (!Number.isFinite(average.Sum) || !Number.isFinite(average.Weight) || average.Weight <= 0) throw new Error('Pages 快照损坏');
            users[user] = { Sum: average.Sum, Weight: average.Weight };
        }
        applied = checkpoint.count;
    }
    for (const block of track.blocks) {
        if (block.start + block.count <= applied || block.start >= count) continue;
        const events = await loadPagesBlob(block.path);
        if (!Array.isArray(events) || events.length !== block.count || block.start > applied) throw new Error('Pages 历史增量缺失');
        for (let i = Math.max(0, applied - block.start); i < events.length && applied < count; i++) {
            const event = events[i];
            if (event.end !== track.ends[applied]) throw new Error('Pages 历史时间不一致');
            for (const [user, perf] of Object.entries(event.rows)) {
                if (!Number.isFinite(perf)) throw new Error('Pages 历史分数损坏');
                const previous = users[user] || { Sum: 0, Weight: 0 };
                users[user] = { Sum: 0.9 * previous.Sum + perf, Weight: 0.9 * previous.Weight + 1 };
            }
            applied++;
        }
    }
    if (applied !== count) throw new Error('Pages 历史不完整');
    const dictionary = Object.create(null);
    for (const [user, average] of Object.entries(users)) dictionary[user] = roundAPerf(average.Sum / average.Weight);
    return dictionary;
}

async function getAPerfs(contestScreenName) {
    const cached = aperfCache.get(contestScreenName);
    if (cached && Date.now() - cached.fetchedAt < aperfFreshMs) return cached.data;
    if (aperfRequests.has(contestScreenName)) return aperfRequests.get(contestScreenName);
    const request = (async () => {
        try {
            let manifest = await loadPagesManifest();
            let data;
            let identity;
            for (let attempt = 0; attempt < 2; attempt++) {
                try {
                    // A new schedule may change the contest's historical cutoff.
                    const contest = manifest.contests.find(c => c.contestScreenName === contestScreenName);
                    identity = JSON.stringify({ contest, track: manifest.tracks[contest?.contestType] });
                    if (cached && cached.identity === identity) { cached.fetchedAt = Date.now(); return cached.data; }
                    data = await reconstructPagesAPerfs(manifest, contestScreenName);
                    break;
                } catch (error) {
                    if (attempt === 1) throw error;
                    // A deployment can replace old content hashes between requests.
                    pagesManifestCache = undefined;
                    manifest = await loadPagesManifest();
                }
            }
            aperfCache.clear();
            aperfCache.set(contestScreenName, { data, identity, fetchedAt: Date.now() });
            return data;
        } catch (error) {
            if (cached && Date.now() - cached.fetchedAt <= aperfFallbackMs) {
                EManager.addWarningSet('Pages 暂时不可用，临时使用本页最近 10 分钟内的 APerf；新用户使用默认值。');
                EManager.print();
                return cached.data;
            }
            EManager.addErrorMessage(`Pages APerf 获取失败：${error.message}`);
            EManager.print();
            throw error;
        } finally { aperfRequests.delete(contestScreenName); }
    })();
    aperfRequests.set(contestScreenName, request);
    return request;
}
